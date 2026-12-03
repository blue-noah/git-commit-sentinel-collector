package httpapi

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// Dashboard settings (ADR 0021, ADR 0022).
const (
	// SessionCookie holds the reports token; the browser scopes it to the
	// tenant's dashboard path because no Path is set.
	SessionCookie = "__Secure-collector_dashboard"
	// SessionMaxAge caps the cookie lifetime; an earlier token expiry wins.
	SessionMaxAge = 8 * time.Hour
	// ReportRequestTimeout bounds one summary read.
	ReportRequestTimeout = 10 * time.Second
	// HeartbeatEvery keeps the stream below Apache's proxy timeout (15 s).
	HeartbeatEvery = 10 * time.Second
	// streamWriteTimeout bounds each write of the stream.
	streamWriteTimeout = 10 * time.Second
	// maxLoginBody bounds the sign-in form: a token is well under 4 KiB.
	maxLoginBody = 8 << 10
)

// SummaryReader runs the summary use case.
type SummaryReader interface {
	Execute(ctx context.Context, req usecase.SummaryRequest) (usecase.Summary, error)
}

// Dashboard serves the findings dashboard of each tenant (ADR 0021).
type Dashboard struct {
	Summary SummaryReader
	Tenants usecase.TenantFinder
	Feed    *usecase.Feed
	// Assets holds index.html and assets/ (web/dashboard).
	Assets fs.FS
	// Heartbeat defaults to HeartbeatEvery.
	Heartbeat time.Duration
	Now       func() time.Time
}

const dashboardBase = "/v1/tenants/{tenant}/dashboard"

func (d *Dashboard) register(mux *http.ServeMux, a *API) {
	page := func(h http.HandlerFunc) http.HandlerFunc { return securityHeaders(h) }
	mux.HandleFunc("GET "+dashboardBase, func(w http.ResponseWriter, _ *http.Request) {
		// A relative Location keeps the reverse proxy prefix (ADR 0014);
		// http.Redirect would make it absolute.
		w.Header().Set("Location", "dashboard/")
		w.WriteHeader(http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET "+dashboardBase+"/{$}", page(d.index))
	mux.HandleFunc("GET "+dashboardBase+"/assets/{file}", page(d.asset))
	mux.HandleFunc("POST "+dashboardBase+"/login", page(d.sameSite(a, d.login(a))))
	mux.HandleFunc("POST "+dashboardBase+"/logout", page(d.sameSite(a, d.logout)))
	mux.HandleFunc("GET "+dashboardBase+"/summary", page(d.summary(a)))
	mux.HandleFunc("GET "+dashboardBase+"/stream", page(d.stream(a)))
}

func securityHeaders(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hdr := w.Header()
		hdr.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		hdr.Set("X-Content-Type-Options", "nosniff")
		hdr.Set("Referrer-Policy", "no-referrer")
		h(w, r)
	}
}

// sameSite refuses cross-site POSTs (ADR 0022).
func (d *Dashboard) sameSite(a *API, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			a.fail(w, r, codeForbidden, errors.New("cross-site request"))
			return
		}
		h(w, r)
	}
}

func (d *Dashboard) index(w http.ResponseWriter, r *http.Request) {
	if !entity.ValidTenantSlug(r.PathValue("tenant")) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFileFS(w, r, d.Assets, "index.html")
}

func (d *Dashboard) asset(w http.ResponseWriter, r *http.Request) {
	// {file} is one clean path segment: the mux redirects "." and "..".
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFileFS(w, r, d.Assets, "assets/"+r.PathValue("file"))
}

// authorize reads the token from the header or the cookie and checks it
// against the tenant in the path, on every request (ADR 0022).
func (d *Dashboard) authorize(a *API, w http.ResponseWriter, r *http.Request) (usecase.Principal, bool) {
	raw := bearer(r)
	if raw == "" {
		if c, err := r.Cookie(SessionCookie); err == nil {
			raw = c.Value
		}
	}
	return d.authorizeToken(a, w, r, raw)
}

func (d *Dashboard) authorizeToken(a *API, w http.ResponseWriter, r *http.Request, raw string) (usecase.Principal, bool) {
	tenant := r.PathValue("tenant")
	if !entity.ValidTenantSlug(tenant) {
		a.fail(w, r, codeNotFound, errors.New("invalid tenant slug"))
		return usecase.Principal{}, false
	}
	logOf(r).tenant = tenant
	p, err := a.Auth.Verify(raw)
	if err != nil {
		a.fail(w, r, codeUnauthenticated, err)
		return usecase.Principal{}, false
	}
	logOf(r).source = p.Source
	if err := usecase.AuthorizeReports(p, tenant); err != nil {
		a.fail(w, r, codeForbidden, err)
		return usecase.Principal{}, false
	}
	return p, true
}

func (d *Dashboard) login(a *API) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxLoginBody)
		if err := r.ParseForm(); err != nil {
			a.fail(w, r, codeInvalidRequest, errors.New("unreadable sign-in form"))
			return
		}
		token := strings.TrimSpace(r.PostForm.Get("token"))
		p, ok := d.authorizeToken(a, w, r, token)
		if !ok {
			return
		}
		maxAge := SessionMaxAge
		if !p.ExpiresAt.IsZero() {
			maxAge = min(maxAge, p.ExpiresAt.Sub(d.now()))
		}
		http.SetCookie(w, &http.Cookie{
			Name: SessionCookie, Value: token, MaxAge: int(maxAge.Seconds()),
			HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
		})
		w.WriteHeader(http.StatusNoContent)
	}
}

func (d *Dashboard) logout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (d *Dashboard) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *Dashboard) summary(a *API) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := d.authorize(a, w, r)
		if !ok {
			return
		}
		days, err := strconv.Atoi(r.URL.Query().Get("days"))
		if err != nil {
			days = 7
		}
		ctx, cancel := context.WithTimeout(r.Context(), ReportRequestTimeout)
		defer cancel()
		s, err := d.Summary.Execute(ctx, usecase.SummaryRequest{
			Principal: p, TenantSlug: r.PathValue("tenant"), Days: days, Source: r.URL.Query().Get("source"),
		})
		if err != nil {
			a.fail(w, r, codeOf(err), err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, summaryJSON(s))
	}
}

func (d *Dashboard) stream(a *API) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rl := logOf(r)
		rl.stream = true
		if _, ok := d.authorize(a, w, r); !ok {
			return
		}
		tenant, err := usecase.ResolveTenant(r.Context(), d.Tenants, r.PathValue("tenant"))
		if err != nil {
			a.fail(w, r, codeOf(err), err)
			return
		}
		sub, err := d.Feed.Subscribe(tenant.ID, r.URL.Query().Get("source"))
		if err != nil {
			w.Header().Set("Retry-After", "5")
			a.fail(w, r, codeOf(err), err)
			return
		}
		defer d.Feed.Unsubscribe(sub)
		a.Metrics.InFlight.Add(-1)
		a.Metrics.DashboardStreams.Add(1)
		defer func() { a.Metrics.DashboardStreams.Add(-1); a.Metrics.InFlight.Add(1) }()

		hdr := w.Header()
		hdr.Set("Content-Type", "text/event-stream")
		hdr.Set("Cache-Control", "no-store")
		hdr.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		rc := http.NewResponseController(w)
		send := func(format string, args ...any) bool {
			_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
			if _, err := fmt.Fprintf(w, format, args...); err != nil {
				return false
			}
			return rc.Flush() == nil
		}
		if !send("retry: 5000\n\n") {
			return
		}
		every := d.Heartbeat
		if every <= 0 {
			every = HeartbeatEvery
		}
		heartbeat := time.NewTicker(every)
		defer heartbeat.Stop()
		for {
			var ok bool
			select {
			case <-r.Context().Done():
				return
			case <-heartbeat.C:
				ok = send(": ping\n\n")
			case m, open := <-sub.C:
				switch {
				case !open:
					return // dropped or shutting down: the browser reconnects
				case m.Resync:
					ok = send("event: resync\ndata: {}\n\n")
				default:
					data, _ := json.Marshal(commitJSON(m.Commit)) // plain data: cannot fail
					ok = send("event: commit\ndata: %s\n\n", data)
				}
			}
			if !ok {
				return
			}
		}
	}
}

// JSON shapes of the dashboard API: never an identity (ADR 0021).

type repoOut struct {
	Kind string `json:"kind"`
	Host string `json:"host,omitzero"`
	Path string `json:"path,omitzero"`
}

type findingOut struct {
	Rule  string `json:"rule"`
	Level string `json:"level"`
}

type commitOut struct {
	ID          uuid.UUID    `json:"id"`
	TS          time.Time    `json:"ts"`
	Source      string       `json:"source"`
	ToolVersion string       `json:"tool_version"`
	Repo        repoOut      `json:"repo"`
	Outcome     string       `json:"outcome"`
	Findings    []findingOut `json:"findings"`
}

type ruleOut struct {
	Rule  string `json:"rule"`
	Warn  int    `json:"warn"`
	Error int    `json:"error"`
}

type repoCountOut struct {
	Repo     repoOut `json:"repo"`
	Commits  int     `json:"commits"`
	Warned   int     `json:"warned"`
	Rejected int     `json:"rejected"`
}

type summaryOut struct {
	Tenant   string         `json:"tenant"`
	Days     int            `json:"days"`
	Source   string         `json:"source"`
	Sources  []string       `json:"sources"`
	Outcomes map[string]int `json:"outcomes"`
	Rules    []ruleOut      `json:"rules"`
	Repos    []repoCountOut `json:"repos"`
	Recent   []commitOut    `json:"recent"`
}

func toRepo(r entity.Repo) repoOut { return repoOut{Kind: string(r.Kind), Host: r.Host, Path: r.Path} }

func commitJSON(c usecase.Commit) commitOut {
	out := commitOut{
		ID: c.ID, TS: c.TS.UTC(), Source: c.Source, ToolVersion: c.ToolVersion,
		Repo: toRepo(c.Repo), Outcome: string(c.Outcome), Findings: []findingOut{},
	}
	for _, f := range c.Findings {
		out.Findings = append(out.Findings, findingOut{Rule: f.Rule, Level: string(f.Level)})
	}
	return out
}

func summaryJSON(s usecase.Summary) summaryOut {
	out := summaryOut{
		Tenant: s.Tenant, Days: s.Days, Source: s.Source, Sources: append([]string{}, s.Sources...),
		Outcomes: map[string]int{}, Rules: []ruleOut{}, Repos: []repoCountOut{}, Recent: []commitOut{},
	}
	for _, o := range []entity.Outcome{entity.OutcomePassed, entity.OutcomeWarned, entity.OutcomeRejected} {
		out.Outcomes[string(o)] = s.Outcomes[o]
	}
	for _, r := range s.Rules {
		out.Rules = append(out.Rules, ruleOut(r))
	}
	for _, r := range s.Repos {
		out.Repos = append(out.Repos, repoCountOut{Repo: toRepo(r.Repo), Commits: r.Commits, Warned: r.Warned, Rejected: r.Rejected})
	}
	for _, c := range s.Recent {
		out.Recent = append(out.Recent, commitJSON(c))
	}
	return out
}
