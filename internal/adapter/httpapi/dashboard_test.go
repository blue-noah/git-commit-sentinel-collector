package httpapi

import (
	"bufio"
	"context"
	"errors"
	"expvar"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

var testNow = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

var dashTenant = entity.Tenant{ID: uuid.MustParse("0193a5b0-0000-7000-8000-0000000000a1"), Slug: "div-a"}

type fakeSummary struct {
	got usecase.SummaryRequest
	err error
}

func (f *fakeSummary) Execute(_ context.Context, req usecase.SummaryRequest) (usecase.Summary, error) {
	f.got = req
	if f.err != nil {
		return usecase.Summary{}, f.err
	}
	if err := usecase.AuthorizeReports(req.Principal, req.TenantSlug); err != nil {
		return usecase.Summary{}, err
	}
	return usecase.Summary{
		Tenant: "div-a", Days: req.Days, Sources: []string{"git-commit-sentinel"},
		Outcomes: map[entity.Outcome]int{entity.OutcomeWarned: 2},
		Rules:    []usecase.RuleCount{{Rule: "type", Warn: 1, Error: 3}},
		Repos: []usecase.RepoCount{
			{Repo: entity.Repo{Kind: entity.RepoRemote, Host: "github.com", Path: "blue-noah/demo"}, Commits: 4, Warned: 2},
			{Repo: entity.Repo{Kind: entity.RepoPersonal}, Commits: 1},
		},
		Recent: []usecase.Commit{{ID: dashTenant.ID, TS: testNow, Source: "git-commit-sentinel", ToolVersion: "0.1.0",
			Repo: entity.Repo{Kind: entity.RepoLocal}, Outcome: entity.OutcomeRejected,
			Findings: []entity.Finding{{Rule: "type", Level: entity.LevelError}}}},
	}, nil
}

type dashTenants struct{ err error }

func (d dashTenants) FindTenant(_ context.Context, slug string) (entity.Tenant, error) {
	if d.err != nil {
		return entity.Tenant{}, d.err
	}
	if slug != dashTenant.Slug {
		return entity.Tenant{}, usecase.ErrUnknownTenant
	}
	return dashTenant, nil
}

var dashAssets = fstest.MapFS{
	"index.html":           {Data: []byte("<!doctype html><title>dashboard</title>")},
	"assets/dashboard.css": {Data: []byte("body{}")},
}

type dashFixture struct {
	api     *API
	summary *fakeSummary
	feed    *usecase.Feed
	handler http.Handler
}

func newDashboard(t *testing.T, tenants dashTenants) dashFixture {
	t.Helper()
	api, _ := newTestAPI(&fakeIngest{}, 10, 4)
	f := dashFixture{api: api, summary: &fakeSummary{}, feed: &usecase.Feed{}}
	api.Dashboard = &Dashboard{
		Summary: f.summary, Tenants: tenants, Feed: f.feed, Assets: dashAssets,
		Heartbeat: 20 * time.Millisecond, Now: func() time.Time { return testNow },
	}
	f.handler = api.Handler()
	return f
}

const dashPath = "/v1/tenants/div-a/dashboard"

func get(h http.Handler, path string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestDashboardPages(t *testing.T) {
	d := newDashboard(t, dashTenants{})
	t.Run("given the dashboard URL without a slash when opening it then it redirects relatively", func(t *testing.T) {
		rec := get(d.handler, dashPath)
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "dashboard/" {
			t.Errorf("status %d, location %q", rec.Code, rec.Header().Get("Location"))
		}
	})
	t.Run("given the page when opening it then it is served with the security headers and no session", func(t *testing.T) {
		rec := get(d.handler, dashPath+"/")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>dashboard") {
			t.Fatalf("status %d, body %q", rec.Code, rec.Body.String())
		}
		h := rec.Header()
		if !strings.Contains(h.Get("Content-Security-Policy"), "default-src 'self'") || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("headers %v", h)
		}
	})
	t.Run("given an invalid tenant slug when opening the page then it is not found", func(t *testing.T) {
		if rec := get(d.handler, "/v1/tenants/Div_A/dashboard/"); rec.Code != http.StatusNotFound {
			t.Errorf("status %d", rec.Code)
		}
	})
	t.Run("given an asset when requesting it then it is served", func(t *testing.T) {
		rec := get(d.handler, dashPath+"/assets/dashboard.css")
		if rec.Code != http.StatusOK || rec.Body.String() != "body{}" || rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("status %d, body %q", rec.Code, rec.Body.String())
		}
	})
	t.Run("given a missing asset when requesting it then it is not found", func(t *testing.T) {
		if rec := get(d.handler, dashPath+"/assets/missing.js"); rec.Code != http.StatusNotFound {
			t.Errorf("status %d", rec.Code)
		}
	})
}

func TestDashboardSummary(t *testing.T) {
	t.Run("given a reports token in the header when reading 30 days of a source then the summary is returned without identities", func(t *testing.T) {
		d := newDashboard(t, dashTenants{})
		rec := get(d.handler, dashPath+"/summary?days=30&source=git-commit-sentinel", "Authorization", "Bearer reader")
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
		}
		if d.summary.got.Days != 30 || d.summary.got.Source != "git-commit-sentinel" || d.summary.got.TenantSlug != "div-a" {
			t.Errorf("request %+v", d.summary.got)
		}
		body := rec.Body.String()
		for _, want := range []string{
			`"warned":2`, `"passed":0`, `"rejected":0`, `"rule":"type","warn":1,"error":3`,
			`"repo":{"kind":"remote","host":"github.com","path":"blue-noah/demo"}`, `"repo":{"kind":"personal"}`,
			`"findings":[{"rule":"type","level":"error"}]`, `"sources":["git-commit-sentinel"]`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("body lacks %s: %s", want, body)
			}
		}
		if rec.Header().Get("Cache-Control") != "no-store" || strings.Contains(body, "actor") || strings.Contains(body, "tenant_id") {
			t.Errorf("headers %v, body %s", rec.Header(), body)
		}
	})
	t.Run("given a session cookie and no period when reading then 7 days are read", func(t *testing.T) {
		d := newDashboard(t, dashTenants{})
		rec := get(d.handler, dashPath+"/summary?days=x", "Cookie", SessionCookie+"=reader")
		if rec.Code != http.StatusOK || d.summary.got.Days != 7 {
			t.Errorf("status %d, days %d", rec.Code, d.summary.got.Days)
		}
	})
	failures := []struct {
		name   string
		err    error
		path   string
		header []string
		want   int
		code   string
	}{
		{"given no token when reading then it is unauthenticated", nil, dashPath + "/summary", nil, 401, "unauthenticated"},
		{"given an ingest token when reading then it is forbidden", nil, dashPath + "/summary", []string{"Authorization", "Bearer good"}, 403, "forbidden"},
		{"given another tenant's reports token when reading then it is forbidden", nil, dashPath + "/summary", []string{"Authorization", "Bearer reader-b"}, 403, "forbidden"},
		{"given an invalid slug when reading then it is not found", nil, "/v1/tenants/A/dashboard/summary", []string{"Authorization", "Bearer reader"}, 404, "not_found"},
		{"given an invalid period when reading then it is a bad request", usecase.ErrInvalidReportRequest, dashPath + "/summary?days=8", []string{"Authorization", "Bearer reader"}, 400, "invalid_request"},
		{"given the store fails when reading then it is unavailable", usecase.ErrStoreUnavailable, dashPath + "/summary", []string{"Authorization", "Bearer reader"}, 503, "store_unavailable"},
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			d := newDashboard(t, dashTenants{})
			d.summary.err = c.err
			rec := get(d.handler, c.path, c.header...)
			if rec.Code != c.want || decode(t, rec)["error"] != c.code {
				t.Errorf("status %d, body %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func login(h http.Handler, token string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, dashPath+"/login", strings.NewReader(url.Values{"token": {token}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestDashboardSignIn(t *testing.T) {
	d := newDashboard(t, dashTenants{})
	t.Run("given a reports token when signing in then a strict, host-only, path-scoped cookie holds it for 8 hours", func(t *testing.T) {
		rec := login(d.handler, " reader ", "Sec-Fetch-Site", "same-origin")
		cookies := rec.Result().Cookies()
		if rec.Code != http.StatusNoContent || len(cookies) != 1 {
			t.Fatalf("status %d, cookies %v", rec.Code, cookies)
		}
		c := cookies[0]
		if c.Name != SessionCookie || c.Value != "reader" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode ||
			c.Path != "" || c.Domain != "" || c.MaxAge != int(SessionMaxAge.Seconds()) {
			t.Errorf("cookie %+v", c)
		}
	})
	t.Run("given a token expiring within the hour when signing in then the cookie expires with it", func(t *testing.T) {
		if c := login(d.handler, "reader-expiring").Result().Cookies(); len(c) != 1 || c[0].MaxAge != 3600 {
			t.Errorf("cookies %+v", c)
		}
	})
	t.Run("given a token without expiry when signing in then the cookie lasts 8 hours", func(t *testing.T) {
		if c := login(d.handler, "reader-noexp").Result().Cookies(); len(c) != 1 || c[0].MaxAge != int(SessionMaxAge.Seconds()) {
			t.Errorf("cookies %+v", c)
		}
	})
	failures := []struct {
		name   string
		token  string
		header []string
		want   int
	}{
		{"given an invalid token when signing in then it is unauthenticated", "nope", nil, 401},
		{"given an ingest token when signing in then it is forbidden", "good", nil, 403},
		{"given a cross-site request when signing in then it is forbidden", "reader", []string{"Sec-Fetch-Site", "cross-site"}, 403},
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			rec := login(d.handler, c.token, c.header...)
			if rec.Code != c.want || len(rec.Result().Cookies()) != 0 {
				t.Errorf("status %d, cookies %v", rec.Code, rec.Result().Cookies())
			}
		})
	}
	t.Run("given an oversized form when signing in then it is a bad request", func(t *testing.T) {
		if rec := login(d.handler, strings.Repeat("x", maxLoginBody)); rec.Code != http.StatusBadRequest {
			t.Errorf("status %d", rec.Code)
		}
	})
	t.Run("given a session when signing out then the cookie is cleared", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, dashPath+"/logout", nil)
		rec := httptest.NewRecorder()
		d.handler.ServeHTTP(rec, req)
		c := rec.Result().Cookies()
		if rec.Code != http.StatusNoContent || len(c) != 1 || c[0].Name != SessionCookie || c[0].MaxAge >= 0 {
			t.Errorf("status %d, cookies %+v", rec.Code, c)
		}
	})
}

func TestDashboardNow(t *testing.T) {
	t.Run("given no clock when reading the time then the system clock is used", func(t *testing.T) {
		if got := (&Dashboard{}).now(); time.Since(got) > time.Minute {
			t.Errorf("now() = %v", got)
		}
	})
}

// openStream connects to the stream on a real server: the recorder cannot stream.
func openStream(t *testing.T, srv *httptest.Server, token string) (*http.Response, *bufio.Reader) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+dashPath+"/stream", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp, bufio.NewReader(resp.Body)
}

// nextEvent reads up to the next blank line.
func nextEvent(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	var b strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("reading the stream: %v (so far %q)", err, b.String())
		}
		if line == "\n" {
			return b.String()
		}
		b.WriteString(line)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met within 2s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDashboardStream(t *testing.T) {
	t.Run("given an open stream when commits and a resync arrive then they are sent as events, with heartbeats", func(t *testing.T) {
		d := newDashboard(t, dashTenants{})
		srv := httptest.NewServer(d.handler)
		defer srv.Close()
		resp, r := openStream(t, srv, "reader")
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("status %d, headers %v", resp.StatusCode, resp.Header)
		}
		if got := nextEvent(t, r); got != "retry: 5000\n" {
			t.Errorf("first event %q", got)
		}
		waitFor(t, func() bool { return d.feed.Len() == 1 })
		if d.api.Metrics.DashboardStreams.Value() != 1 || d.api.Metrics.InFlight.Value() != 0 {
			t.Errorf("streams %d, in flight %d", d.api.Metrics.DashboardStreams.Value(), d.api.Metrics.InFlight.Value())
		}
		d.feed.Publish([]usecase.Commit{{TenantID: dashTenant.ID, Source: "git-commit-sentinel", Outcome: entity.OutcomeWarned,
			Repo: entity.Repo{Kind: entity.RepoRemote, Host: "github.com", Path: "a/b"}}})
		d.feed.Resync()
		var got []string
		for len(got) < 2 {
			if e := nextEvent(t, r); e != ": ping\n" {
				got = append(got, e)
			}
		}
		if !strings.HasPrefix(got[0], "event: commit\ndata: {") || !strings.Contains(got[0], `"outcome":"warned"`) || !strings.Contains(got[0], `"findings":[]`) {
			t.Errorf("commit event %q", got[0])
		}
		if got[1] != "event: resync\ndata: {}\n" {
			t.Errorf("resync event %q", got[1])
		}
		for nextEvent(t, r) != ": ping\n" {
		}
		d.feed.Close()
		if _, err := r.ReadString('\n'); err == nil {
			t.Error("stream still open after the feed closed")
		}
		waitFor(t, func() bool { return d.api.Metrics.DashboardStreams.Value() == 0 })
		waitFor(t, func() bool { return d.api.Metrics.InFlight.Value() == 0 })
		var observed int64
		d.api.Metrics.LatencyMS.Do(func(kv expvar.KeyValue) { observed += kv.Value.(*expvar.Int).Value() })
		if observed != 0 {
			t.Errorf("the stream was counted in the latency histogram %d times", observed)
		}
	})
	t.Run("given the client goes away when streaming then the subscription is closed", func(t *testing.T) {
		d := newDashboard(t, dashTenants{})
		srv := httptest.NewServer(d.handler)
		defer srv.Close()
		resp, r := openStream(t, srv, "reader")
		nextEvent(t, r)
		waitFor(t, func() bool { return d.feed.Len() == 1 })
		resp.Body.Close()
		waitFor(t, func() bool { return d.feed.Len() == 0 })
	})
	failures := []struct {
		name    string
		tenants dashTenants
		prepare func(*usecase.Feed)
		token   string
		want    int
	}{
		{"given an ingest token when streaming then it is forbidden", dashTenants{}, nil, "good", 403},
		{"given an unknown tenant when streaming then it is forbidden", dashTenants{err: usecase.ErrUnknownTenant}, nil, "reader", 403},
		{"given the tenant lookup fails when streaming then it is unavailable", dashTenants{err: errors.New("down")}, nil, "reader", 503},
		{"given a closed feed when streaming then it is busy", dashTenants{}, func(f *usecase.Feed) { f.Close() }, "reader", 503},
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			d := newDashboard(t, c.tenants)
			if c.prepare != nil {
				c.prepare(d.feed)
			}
			rec := get(d.handler, dashPath+"/stream", "Authorization", "Bearer "+c.token)
			if rec.Code != c.want {
				t.Errorf("status %d, body %s", rec.Code, rec.Body.String())
			}
		})
	}
}
