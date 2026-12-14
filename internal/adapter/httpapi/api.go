// Package httpapi exposes the ingest endpoint and the internal endpoints
// (ADR 0004, ADR 0006, ADR 0010, ADR 0017).
package httpapi

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// Limits fixed by ADR 0010.
const (
	MaxBodyBytes   = 2 << 20
	RequestTimeout = 8 * time.Second
	// maxDrainBytes is how much of an oversized body is read and thrown away
	// before answering: closing with unread bytes resets the connection, and
	// a client or proxy still sending gets an error instead of the 202
	// (ADR 0006). Past it the connection is closed anyway.
	maxDrainBytes = 4 * MaxBodyBytes
)

// Ingester runs the ingest use case.
type Ingester interface {
	Execute(ctx context.Context, req usecase.IngestRequest) (usecase.IngestResult, error)
}

// Authenticator turns a bearer token into a principal; any error means 401.
type Authenticator interface {
	Verify(raw string) (usecase.Principal, error)
}

// API serves POST /v1/tenants/{tenant}/events.
type API struct {
	Ingest  Ingester
	Auth    Authenticator
	Log     *slog.Logger
	Metrics *Metrics
	Rate    rate.Limit
	Burst   int
	// Dashboard is optional: without it the dashboard routes are not served.
	Dashboard *Dashboard
	slots     chan struct{}
	limiters  sync.Map // jti → *rate.Limiter
}

// NewAPI bounds concurrent ingests to maxInFlight; beyond it requests get 503.
func NewAPI(ingest Ingester, auth Authenticator, log *slog.Logger, metrics *Metrics, limit rate.Limit, burst, maxInFlight int) *API {
	return &API{
		Ingest: ingest, Auth: auth, Log: log, Metrics: metrics, Rate: limit, Burst: burst,
		slots: make(chan struct{}, maxInFlight),
	}
}

// Handler returns the public routes wrapped in tracing, recovery and logging.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/tenants/{tenant}/events", a.ingest)
	if a.Dashboard != nil {
		a.Dashboard.register(mux, a)
	}
	return a.middleware(mux)
}

// errorCode is the stable code returned to clients; details stay in the log.
type errorCode string

const (
	codeNotFound         errorCode = "not_found"
	codeInvalidRequest   errorCode = "invalid_request"
	codeUnauthenticated  errorCode = "unauthenticated"
	codeForbidden        errorCode = "forbidden"
	codeRateLimited      errorCode = "rate_limited"
	codeBusy             errorCode = "busy"
	codeStoreUnavailable errorCode = "store_unavailable"
	codeInternal         errorCode = "internal"
)

// statusOf is the single table mapping errors to responses (ADR 0017).
var statusOf = map[errorCode]int{
	codeNotFound:         http.StatusNotFound,
	codeInvalidRequest:   http.StatusBadRequest,
	codeUnauthenticated:  http.StatusUnauthorized,
	codeForbidden:        http.StatusForbidden,
	codeRateLimited:      http.StatusTooManyRequests,
	codeBusy:             http.StatusServiceUnavailable,
	codeStoreUnavailable: http.StatusServiceUnavailable,
	codeInternal:         http.StatusInternalServerError,
}

func codeOf(err error) errorCode {
	switch {
	case errors.Is(err, usecase.ErrForbidden):
		return codeForbidden
	case errors.Is(err, usecase.ErrStoreUnavailable):
		return codeStoreUnavailable
	case errors.Is(err, usecase.ErrInvalidReportRequest):
		return codeInvalidRequest
	case errors.Is(err, usecase.ErrFeedBusy):
		return codeBusy
	default:
		return codeInternal
	}
}

// requestLog collects the fields of the single log line of a request.
type requestLog struct {
	tenant, source string
	result         usecase.IngestResult
	cause          error
	// stream marks a long-lived response, kept out of the latency histogram.
	stream bool
}

type logKey struct{}

func logOf(r *http.Request) *requestLog {
	l, _ := r.Context().Value(logKey{}).(*requestLog)
	return l
}

func (a *API) ingest(w http.ResponseWriter, r *http.Request) {
	rl := logOf(r)
	tenant := r.PathValue("tenant")
	if !entity.ValidTenantSlug(tenant) {
		a.fail(w, r, codeNotFound, errors.New("invalid tenant slug"))
		return
	}
	rl.tenant = tenant

	principal, err := a.Auth.Verify(bearer(r))
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer`)
		a.fail(w, r, codeUnauthenticated, err)
		return
	}
	rl.source = principal.Source
	if !a.limiter(principal.TokenID).Allow() {
		w.Header().Set("Retry-After", "1")
		a.fail(w, r, codeRateLimited, errors.New("token over its rate limit"))
		return
	}
	// The upload is bounded by the server's ReadTimeout. It happens before
	// taking a slot and starting the deadline: a slow client must neither
	// hold a slot meant for the database nor eat into its own time budget.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	var tooLarge *http.MaxBytesError
	if err != nil && !errors.As(err, &tooLarge) {
		a.fail(w, r, codeInternal, err) // the client went away mid-body
		return
	}
	size := len(body)
	if tooLarge != nil {
		drained, _ := io.Copy(io.Discard, io.LimitReader(r.Body, maxDrainBytes))
		size = int(max(r.ContentLength, tooLarge.Limit+1+drained))
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		w.Header().Set("Retry-After", "1")
		a.fail(w, r, codeBusy, errors.New("too many requests in flight"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), RequestTimeout)
	defer cancel()
	result, err := a.Ingest.Execute(ctx, usecase.IngestRequest{
		TenantSlug: tenant, Principal: principal, Body: body, BodyTooLarge: tooLarge != nil, BodySize: size,
	})
	if err != nil {
		a.fail(w, r, codeOf(err), err)
		return
	}
	rl.result = result
	a.Metrics.EventsAccepted.Add(int64(result.Accepted))
	a.Metrics.EventsDuplicate.Add(int64(result.Duplicates))
	a.Metrics.EventsRejected.Add(int64(result.Rejected))
	a.Metrics.EventsMismatched.Add(int64(result.Mismatched))
	writeJSON(w, http.StatusAccepted, map[string]int{
		"accepted": result.Accepted, "duplicates": result.Duplicates, "rejected": result.Rejected,
	})
}

func bearer(r *http.Request) string {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

func (a *API) limiter(tokenID string) *rate.Limiter {
	if l, ok := a.limiters.Load(tokenID); ok {
		return l.(*rate.Limiter)
	}
	l, _ := a.limiters.LoadOrStore(tokenID, rate.NewLimiter(a.Rate, a.Burst))
	return l.(*rate.Limiter)
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, code errorCode, cause error) {
	logOf(r).cause = cause
	writeJSON(w, statusOf[code], map[string]string{"error": string(code), "trace_id": TraceFrom(r.Context()).TraceID})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, v, json.Deterministic(true))
}

// statusRecorder captures the status for logs and metrics.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController flush and set deadlines (ADR 0021).
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (a *API) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		trace := traceFrom(r.Header.Get("traceparent"))
		rl := &requestLog{}
		r = r.WithContext(context.WithValue(withTrace(r.Context(), trace), logKey{}, rl))
		w.Header().Set("X-Request-Id", trace.TraceID)
		rec := &statusRecorder{ResponseWriter: w}
		a.Metrics.InFlight.Add(1)
		defer func() {
			if p := recover(); p != nil {
				if p == http.ErrAbortHandler {
					panic(p)
				}
				a.Log.Error("panic", "trace_id", trace.TraceID, "panic", p, "stack", stack())
				if rec.status == 0 {
					a.fail(rec, r, codeInternal, errors.New("panic"))
				}
			}
			a.Metrics.InFlight.Add(-1)
			elapsed := time.Since(start)
			if !rl.stream {
				a.Metrics.observe(rec.status, elapsed)
			}
			a.logRequest(r, rl, trace, rec.status, elapsed)
		}()
		next.ServeHTTP(rec, r)
	})
}

func (a *API) logRequest(r *http.Request, rl *requestLog, trace Trace, status int, elapsed time.Duration) {
	level := slog.LevelInfo
	switch {
	case status >= 500:
		level = slog.LevelError
	case status >= 400 || rl.result.Rejected > 0 || rl.result.Mismatched > 0:
		level = slog.LevelWarn
	}
	attrs := []any{
		"trace_id", trace.TraceID, "span_id", trace.SpanID,
		"method", r.Method, "route", r.Pattern, "tenant", rl.tenant, "source", rl.source,
		"status", status, "duration_ms", elapsed.Milliseconds(),
		"accepted", rl.result.Accepted, "duplicates", rl.result.Duplicates, "rejected", rl.result.Rejected,
	}
	if rl.result.Mismatched > 0 {
		attrs = append(attrs, "mismatched", rl.result.Mismatched)
	}
	for reason, n := range rl.result.Reasons {
		attrs = append(attrs, "rejected_"+string(reason), n)
	}
	if rl.cause != nil {
		attrs = append(attrs, "cause", rl.cause.Error())
	}
	a.Log.Log(r.Context(), level, "request", attrs...)
}
