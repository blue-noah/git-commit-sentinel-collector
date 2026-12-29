package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/httpapi"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/jwtauth"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/keyfiles"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/postgres"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/system"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/buildinfo"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/config"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
	"github.com/blue-noah/git-commit-sentinel-collector/web"
)

// Server timeouts (ADR 0010).
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 15 * time.Second
	idleTimeout       = 60 * time.Second
	shutdownTimeout   = 20 * time.Second
	// inFlightHeadroom lets a few requests queue on the pool beyond its size.
	inFlightHeadroom = 2
)

func serve(ctx context.Context, logOut io.Writer) error {
	cfg, err := config.FromOS()
	if err != nil {
		return fmt.Errorf("configuration:\n%w", err)
	}
	log := slog.New(slog.NewJSONHandler(logOut, &slog.HandlerOptions{Level: cfg.LogLevel}))
	log.Info("starting", "version", buildinfo.Current(), "config", cfg)

	if err := postgres.CheckMigrations(cfg.DBDSN); err != nil {
		return err
	}
	db, err := postgres.Open(cfg.DBDSN, cfg.DBMaxConns)
	if err != nil {
		return err
	}
	defer db.Close()
	reportsDB, err := postgres.OpenReports(cfg.ReportsDSN, cfg.ReportsMaxConns)
	if err != nil {
		return err
	}
	defer reportsDB.Close()

	keys := keyfiles.Dir(cfg.KeysDir)
	bootstrap := usecase.BootstrapKeys{Files: keys, Registry: postgres.KeyRegistry{DB: db}}
	pseudonymKid, err := bootstrapKeys(ctx, log, bootstrap)
	if err != nil {
		return err
	}
	pseudonymizer, err := keys.Pseudonymizer(pseudonymKid)
	if err != nil {
		return fmt.Errorf("loading pseudonym key %s: %w", pseudonymKid, err)
	}

	trust := &postgres.TrustCache{DB: db, PollEvery: cfg.TokenPollPeriod}
	if err := trust.Reload(ctx); err != nil {
		return err
	}

	breaker := postgres.NewBreaker()
	breaker.OnChange = breakerLog(log.With("pool", "ingest"))
	store := postgres.Store{DB: db, Breaker: breaker}
	ingest := usecase.IngestEvents{
		Tenants: store, Store: store, Pseudonymizer: pseudonymizer,
		Clock: system.Clock{}, IDs: system.IDs{},
		Window: usecase.TimeWindow{FutureTolerance: cfg.TSFutureTol, MaxAge: cfg.TSMaxAge},
	}
	metrics := httpapi.NewMetrics()
	metrics.Publish("collector_")
	publishBreaker(breaker)
	verifier := jwtauth.Verifier{Issuer: cfg.JWTIssuer, Audience: cfg.JWTAudience, Trust: trust, Now: time.Now}
	api := httpapi.NewAPI(ingest, verifier, log, metrics, cfg.RateLimit, cfg.RateBurst, cfg.DBMaxConns+inFlightHeadroom)
	// The dashboard reads with its own pool and role (ADR 0021).
	reports := postgres.Reports{DB: reportsDB}
	reportsBreaker := postgres.NewBreaker()
	reportsBreaker.OnChange = breakerLog(log.With("pool", "reports"))
	reportTenants := postgres.Store{DB: reportsDB, Breaker: reportsBreaker}
	feed := &usecase.Feed{}
	api.Dashboard = &httpapi.Dashboard{
		Summary: usecase.ReadSummary{Tenants: reportTenants, Store: reports, Clock: system.Clock{}},
		Tenants: reportTenants, Feed: feed, Assets: web.Dashboard(),
	}

	ready := map[string]httpapi.ReadinessCheck{
		"database": db.PingContext,
		"breaker": func(context.Context) error {
			if s := breaker.State(); s != postgres.BreakerClosed {
				return fmt.Errorf("circuit %s", s)
			}
			return nil
		},
		"tokens": func(context.Context) error {
			if age := time.Since(trust.LoadedAt()); age > 10*cfg.TokenPollPeriod {
				return fmt.Errorf("token registry not refreshed for %s", age.Round(time.Second))
			}
			return nil
		},
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var background sync.WaitGroup
	retention := usecase.ApplyRetention{Store: postgres.Retention{DB: db}, Clock: system.Clock{}}
	retentionStats := &retentionMetrics{}
	retentionStats.publish()
	background.Go(func() { runRetention(runCtx, retention, log, retentionStats) })
	background.Go(func() { trust.Run(runCtx, cfg.DBDSN, log) })
	background.Go(func() { postgres.EventFeed{Reports: reports, Feed: feed}.Run(runCtx, cfg.ReportsDSN, log) })

	public := newServer(cfg.ListenAddr, api.Handler(), log)
	// Open streams never end on their own: close them when shutdown starts.
	public.RegisterOnShutdown(feed.Close)
	internal := newServer(cfg.InternalAddr, httpapi.InternalHandler(buildinfo.Current(), ready), log)
	errs := make(chan error, 2)
	for _, s := range []*http.Server{public, internal} {
		ln, err := net.Listen("tcp", s.Addr)
		if err != nil {
			return fmt.Errorf("listening on %s: %w", s.Addr, err)
		}
		log.Info("listening", "addr", ln.Addr().String())
		go func() { errs <- s.Serve(ln) }()
	}

	var serveErr error
	select {
	case <-ctx.Done():
		log.Info("shutting down", "reason", context.Cause(ctx).Error())
	case serveErr = <-errs:
		log.Error("server stopped", "cause", serveErr.Error())
	}
	shutdownCtx, cancelShutdown := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancelShutdown()
	shutdownErr := errors.Join(public.Shutdown(shutdownCtx), internal.Shutdown(shutdownCtx))
	cancel()
	background.Wait()
	log.Info("stopped")
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(serveErr, shutdownErr)
}

// breakerLog reports the circuit of a pool: opening is a warning (the
// database is unreachable), closing again is info, probes are debug.
func breakerLog(log *slog.Logger) func(from, to postgres.BreakerState) {
	return func(from, to postgres.BreakerState) {
		switch {
		case from == postgres.BreakerClosed && to == postgres.BreakerOpen:
			log.Warn("database unreachable: circuit opened, calls fail fast")
		case to == postgres.BreakerClosed:
			log.Info("database reachable again: circuit closed")
		default:
			log.Debug("circuit breaker", "from", string(from), "to", string(to))
		}
	}
}

func bootstrapKeys(ctx context.Context, log *slog.Logger, b usecase.BootstrapKeys) (string, error) {
	var pseudonymKid string
	for _, kind := range []usecase.KeyKind{usecase.PseudonymKey, usecase.SigningKey} {
		kid, event, err := b.Execute(ctx, kind)
		if err != nil {
			return "", fmt.Errorf("%s keys: %w", kind, err)
		}
		if event == usecase.KeyGenerated {
			log.Warn("generated a new key: back up the keys directory now, it is not in database backups", "kind", kind, "kid", kid)
		} else {
			log.Info("keys ready", "kind", kind, "kid", kid, "event", event)
		}
		if kind == usecase.PseudonymKey {
			pseudonymKid = kid
		}
	}
	return pseudonymKid, nil
}

func newServer(addr string, h http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}
