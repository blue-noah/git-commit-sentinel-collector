package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

type fakeAuth struct{}

func (fakeAuth) Verify(raw string) (usecase.Principal, error) {
	switch raw {
	case "good":
		return usecase.Principal{Tenant: "div-a", Source: "git-commit-sentinel", Scope: usecase.ScopeEventsWrite, TokenID: "t1"}, nil
	case "other":
		return usecase.Principal{Tenant: "div-a", Source: "git-commit-sentinel", Scope: usecase.ScopeEventsWrite, TokenID: "t2"}, nil
	case "reader":
		return usecase.Principal{Tenant: "div-a", Scope: usecase.ScopeReportsRead, TokenID: "t3", ExpiresAt: testNow.Add(365 * 24 * time.Hour)}, nil
	case "reader-expiring":
		return usecase.Principal{Tenant: "div-a", Scope: usecase.ScopeReportsRead, TokenID: "t4", ExpiresAt: testNow.Add(time.Hour)}, nil
	case "reader-noexp":
		return usecase.Principal{Tenant: "div-a", Scope: usecase.ScopeReportsRead, TokenID: "t6"}, nil
	case "reader-b":
		return usecase.Principal{Tenant: "div-b", Scope: usecase.ScopeReportsRead, TokenID: "t5"}, nil
	default:
		return usecase.Principal{}, errors.New("bad token")
	}
}

type fakeIngest struct {
	mu     sync.Mutex
	got    []usecase.IngestRequest
	result usecase.IngestResult
	err    error
	block  chan struct{}
	panics bool
	// left is the time each call had before its deadline.
	left []time.Duration
}

func (f *fakeIngest) Execute(ctx context.Context, req usecase.IngestRequest) (usecase.IngestResult, error) {
	f.mu.Lock()
	f.got = append(f.got, req)
	if d, ok := ctx.Deadline(); ok {
		f.left = append(f.left, time.Until(d))
	}
	f.mu.Unlock()
	if f.panics {
		panic("boom")
	}
	if f.block != nil {
		<-f.block
	}
	return f.result, f.err
}

func newTestAPI(ingest *fakeIngest, burst, slots int) (*API, *bytes.Buffer) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	return NewAPI(ingest, fakeAuth{}, log, NewMetrics(), rate.Limit(1), burst, slots), &logs
}

func post(t *testing.T, h http.Handler, path, token, body string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return m
}

const eventsPath = "/v1/tenants/div-a/events"

func TestIngestEndpoint(t *testing.T) {
	t.Run("given a valid request when posting then 202 reports the counts", func(t *testing.T) {
		ingest := &fakeIngest{result: usecase.IngestResult{Accepted: 2, Duplicates: 1, Rejected: 1,
			Reasons: map[usecase.RejectReason]int{usecase.RejectInvalidEvent: 1}}}
		api, logs := newTestAPI(ingest, 10, 4)
		rec := post(t, api.Handler(), eventsPath, "good", `[{}]`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
		}
		if got := decode(t, rec); got["accepted"] != 2.0 || got["duplicates"] != 1.0 || got["rejected"] != 1.0 {
			t.Errorf("body = %v", got)
		}
		req := ingest.got[0]
		if req.TenantSlug != "div-a" || req.Principal.TokenID != "t1" || string(req.Body) != `[{}]` || req.BodySize != 4 || req.BodyTooLarge {
			t.Errorf("request = %+v", req)
		}
		if api.Metrics.EventsAccepted.Value() != 2 || api.Metrics.EventsRejected.Value() != 1 || api.Metrics.EventsDuplicate.Value() != 1 {
			t.Error("metrics not updated")
		}
		line := logs.String()
		for _, want := range []string{`"tenant":"div-a"`, `"source":"git-commit-sentinel"`, `"status":202`, `"route":"POST /v1/tenants/{tenant}/events"`, `"rejected_invalid_event":1`, `"level":"WARN"`} {
			if !strings.Contains(line, want) {
				t.Errorf("log %s lacks %s", line, want)
			}
		}
		if strings.Contains(line, "good") {
			t.Error("token logged")
		}
	})

	t.Run("given a body over 2 MiB when posting then the use case is told and 202 is returned", func(t *testing.T) {
		ingest := &fakeIngest{result: usecase.IngestResult{Rejected: 1}}
		api, _ := newTestAPI(ingest, 10, 4)
		rec := post(t, api.Handler(), eventsPath, "good", strings.Repeat("x", MaxBodyBytes+10))
		if rec.Code != http.StatusAccepted || !ingest.got[0].BodyTooLarge || ingest.got[0].BodySize != MaxBodyBytes+10 {
			t.Errorf("status = %d, request too large = %v, size = %d", rec.Code, ingest.got[0].BodyTooLarge, ingest.got[0].BodySize)
		}
	})

	t.Run("given a body well over 2 MiB on a real connection when posting then the client gets the 202, not a reset", func(t *testing.T) {
		ingest := &fakeIngest{result: usecase.IngestResult{Rejected: 1}}
		api, _ := newTestAPI(ingest, 100, 4)
		srv := httptest.NewServer(api.Handler())
		defer srv.Close()
		body := bytes.Repeat([]byte("x"), 3*MaxBodyBytes/2)
		head := fmt.Sprintf("POST %s HTTP/1.1\r\nHost: collector\r\nAuthorization: Bearer good\r\nContent-Length: %d\r\n\r\n", eventsPath, len(body))
		for i := range 10 { // the reset is a race: try it often
			// A plain client, like a proxy: it sends the whole body, then reads.
			conn, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := conn.Write(append([]byte(head), body...)); err != nil {
				conn.Close()
				t.Fatalf("attempt %d: sending the body: %v", i, err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				conn.Close()
				t.Fatalf("attempt %d: reading the response: %v", i, err)
			}
			resp.Body.Close()
			conn.Close()
			if resp.StatusCode != http.StatusAccepted {
				t.Fatalf("attempt %d: status = %d", i, resp.StatusCode)
			}
		}
	})

	failures := []struct {
		name   string
		path   string
		token  string
		ingest *fakeIngest
		status int
		code   string
	}{
		{"given an invalid tenant slug when posting then 404", "/v1/tenants/Div_A/events", "good", &fakeIngest{}, 404, "not_found"},
		{"given no token when posting then 401", eventsPath, "", &fakeIngest{}, 401, "unauthenticated"},
		{"given a bad token when posting then 401", eventsPath, "bad", &fakeIngest{}, 401, "unauthenticated"},
		{"given a forbidden tenant when posting then 403", eventsPath, "good", &fakeIngest{err: usecase.ErrForbidden}, 403, "forbidden"},
		{"given the store is unavailable when posting then 503", eventsPath, "good", &fakeIngest{err: usecase.ErrStoreUnavailable}, 503, "store_unavailable"},
		{"given an unexpected error when posting then 500", eventsPath, "good", &fakeIngest{err: errors.New("bug")}, 500, "internal"},
		{"given a panic in the use case when posting then 500 and the server survives", eventsPath, "good", &fakeIngest{panics: true}, 500, "internal"},
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			api, logs := newTestAPI(c.ingest, 10, 4)
			rec := post(t, api.Handler(), c.path, c.token, `[]`)
			if rec.Code != c.status {
				t.Fatalf("status = %d, want %d", rec.Code, c.status)
			}
			body := decode(t, rec)
			if body["error"] != c.code || body["trace_id"] != rec.Header().Get("X-Request-Id") || body["trace_id"] == "" {
				t.Errorf("body = %v", body)
			}
			if c.status == 401 && rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Error("missing WWW-Authenticate")
			}
			if !strings.Contains(logs.String(), `"cause"`) {
				t.Errorf("log lacks cause: %s", logs)
			}
		})
	}

	t.Run("given a token over its burst when posting then 429 while other tokens pass", func(t *testing.T) {
		api, _ := newTestAPI(&fakeIngest{}, 2, 4)
		h := api.Handler()
		for range 2 {
			if rec := post(t, h, eventsPath, "good", `[]`); rec.Code != 202 {
				t.Fatalf("status = %d", rec.Code)
			}
		}
		rec := post(t, h, eventsPath, "good", `[]`)
		if rec.Code != 429 || rec.Header().Get("Retry-After") != "1" {
			t.Errorf("status = %d", rec.Code)
		}
		if rec := post(t, h, eventsPath, "other", `[]`); rec.Code != 202 {
			t.Errorf("other token status = %d", rec.Code)
		}
	})

	t.Run("given all ingest slots busy when posting then 503 busy immediately", func(t *testing.T) {
		ingest := &fakeIngest{block: make(chan struct{})}
		api, _ := newTestAPI(ingest, 100, 1)
		h := api.Handler()
		done := make(chan int)
		go func() { done <- post(t, h, eventsPath, "good", `[]`).Code }()
		for {
			ingest.mu.Lock()
			n := len(ingest.got)
			ingest.mu.Unlock()
			if n == 1 {
				break
			}
		}
		rec := post(t, h, eventsPath, "good", `[]`)
		close(ingest.block)
		if rec.Code != 503 || decode(t, rec)["error"] != "busy" {
			t.Errorf("status = %d", rec.Code)
		}
		if first := <-done; first != 202 {
			t.Errorf("first status = %d", first)
		}
	})

	t.Run("given a slow upload when posting then it holds no slot and its deadline starts after the body", func(t *testing.T) {
		ingest := &fakeIngest{}
		api, _ := newTestAPI(ingest, 100, 1)
		h := api.Handler()
		body := &slowBody{started: make(chan struct{}), release: make(chan struct{}), data: []byte(`[]`)}
		done := make(chan int)
		go func() {
			req := httptest.NewRequest(http.MethodPost, eventsPath, body)
			req.Header.Set("Authorization", "Bearer good")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			done <- rec.Code
		}()
		<-body.started
		if rec := post(t, h, eventsPath, "other", `[]`); rec.Code != 202 {
			t.Errorf("status while another upload is in progress = %d", rec.Code)
		}
		time.Sleep(50 * time.Millisecond)
		close(body.release)
		if code := <-done; code != 202 {
			t.Errorf("slow upload status = %d", code)
		}
		ingest.mu.Lock()
		defer ingest.mu.Unlock()
		if len(ingest.left) != 2 || ingest.left[1] < RequestTimeout-20*time.Millisecond {
			t.Errorf("time left after the upload = %v, want about %v", ingest.left, RequestTimeout)
		}
	})

	t.Run("given a client that disconnects mid-body when posting then 500 without calling the use case", func(t *testing.T) {
		ingest := &fakeIngest{}
		api, _ := newTestAPI(ingest, 10, 4)
		req := httptest.NewRequest(http.MethodPost, eventsPath, io.MultiReader(strings.NewReader("[{"), errReader{}))
		req.Header.Set("Authorization", "Bearer good")
		rec := httptest.NewRecorder()
		api.Handler().ServeHTTP(rec, req)
		if rec.Code != 500 || len(ingest.got) != 0 {
			t.Errorf("status = %d, calls = %d", rec.Code, len(ingest.got))
		}
	})

	t.Run("given a GET when requesting the events route then 405", func(t *testing.T) {
		api, _ := newTestAPI(&fakeIngest{}, 10, 4)
		rec := httptest.NewRecorder()
		api.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, eventsPath, nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("status = %d", rec.Code)
		}
	})
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestTraceContext(t *testing.T) {
	t.Run("given a valid traceparent when posting then its trace-id is reused", func(t *testing.T) {
		api, logs := newTestAPI(&fakeIngest{}, 10, 4)
		rec := post(t, api.Handler(), eventsPath, "good", `[]`, "traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
		if got := rec.Header().Get("X-Request-Id"); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
			t.Errorf("X-Request-Id = %s", got)
		}
		if strings.Contains(logs.String(), "00f067aa0ba902b7") {
			t.Error("parent span reused as own span")
		}
	})
	invalid := []string{"", "garbage", "01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01", "00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01",
		"00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01"}
	for _, tp := range invalid {
		t.Run("given traceparent "+tp+" when posting then a new trace-id is generated", func(t *testing.T) {
			tr := traceFrom(tp)
			if len(tr.TraceID) != 32 || tr.TraceID == "4bf92f3577b34da6a3ce929d0e0e4736" || len(tr.SpanID) != 16 {
				t.Errorf("trace = %+v", tr)
			}
		})
	}
	t.Run("given no trace in the context when reading then it is empty", func(t *testing.T) {
		if TraceFrom(context.Background()) != (Trace{}) {
			t.Error("trace not empty")
		}
	})
}

func TestMetricsLatency(t *testing.T) {
	t.Run("given latencies when observing then they land in their buckets", func(t *testing.T) {
		m := NewMetrics()
		m.observe(202, 5_000_000)     // 5 ms
		m.observe(202, 300_000_000)   // 300 ms
		m.observe(503, 9_000_000_000) // 9 s
		if m.LatencyMS.Get("le_10").String() != "1" || m.LatencyMS.Get("le_500").String() != "1" || m.LatencyMS.Get("inf").String() != "1" {
			t.Errorf("latency = %s", m.LatencyMS.String())
		}
		if m.Responses.Get("202").String() != "2" || m.Responses.Get("503").String() != "1" {
			t.Errorf("responses = %s", m.Responses.String())
		}
	})
}

// expvar names are global and Publish panics on reuse: once per process, so
// the test also passes with -count>1.
var publishTestMetrics sync.Once

func TestInternalHandler(t *testing.T) {
	get := func(h http.Handler, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	ok := func(context.Context) error { return nil }
	down := func(context.Context) error { return errors.New("circuit open") }
	t.Run("given a running process when probing liveness then 200", func(t *testing.T) {
		if rec := get(InternalHandler("1.2.3", nil), "/livez"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"version":"1.2.3"`) {
			t.Errorf("status = %d", rec.Code)
		}
	})
	t.Run("given all checks pass when probing readiness then 200", func(t *testing.T) {
		if rec := get(InternalHandler("1.2.3", map[string]ReadinessCheck{"db": ok}), "/readyz"); rec.Code != 200 {
			t.Errorf("status = %d", rec.Code)
		}
	})
	t.Run("given a failing check when probing readiness then 503 names it", func(t *testing.T) {
		rec := get(InternalHandler("1.2.3", map[string]ReadinessCheck{"db": ok, "breaker": down}), "/readyz")
		if rec.Code != 503 || !strings.Contains(rec.Body.String(), `"breaker":"circuit open"`) {
			t.Errorf("status = %d, body %s", rec.Code, rec.Body)
		}
	})
	t.Run("given published metrics when reading debug vars then they are listed", func(t *testing.T) {
		publishTestMetrics.Do(func() { NewMetrics().Publish("test_") })
		rec := get(InternalHandler("1.2.3", nil), "/debug/vars")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"test_latency_ms"`) {
			t.Errorf("status = %d", rec.Code)
		}
	})
}

// slowBody signals its first read and waits for release before answering.
type slowBody struct {
	started, release chan struct{}
	data             []byte
	once             sync.Once
}

func (b *slowBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.started); <-b.release })
	if len(b.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, b.data)
	b.data = b.data[n:]
	return n, nil
}
