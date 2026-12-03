// Package config reads the environment variables of ADR 0013.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"
)

// Config is the validated configuration of the server.
type Config struct {
	DBDSN           string
	ReportsDSN      string
	KeysDir         string
	ListenAddr      string
	InternalAddr    string
	JWTIssuer       string
	JWTAudience     string
	DBMaxConns      int
	ReportsMaxConns int
	RateLimit       rate.Limit
	RateBurst       int
	TSFutureTol     time.Duration
	TSMaxAge        time.Duration
	LogLevel        slog.Level
	TokenPollPeriod time.Duration
}

// Getenv reads one variable; os.Getenv in production.
type Getenv func(string) string

// ReadFile reads a _FILE variable target; os.ReadFile in production.
type ReadFile func(string) ([]byte, error)

type loader struct {
	getenv   Getenv
	readFile ReadFile
	errs     []error
}

// Load validates every variable and reports all problems at once, each naming
// its variable. Values of DSNs never appear in errors.
func Load(getenv Getenv, readFile ReadFile) (Config, error) {
	l := &loader{getenv: getenv, readFile: readFile}
	c := Config{
		DBDSN:           l.dsn("COLLECTOR_DB_DSN", true),
		ReportsDSN:      l.dsn("COLLECTOR_DB_REPORTS_DSN", true),
		KeysDir:         l.required("COLLECTOR_KEYS_DIR"),
		ListenAddr:      l.addr("COLLECTOR_LISTEN_ADDR", "127.0.0.1:18473"),
		InternalAddr:    l.addr("COLLECTOR_INTERNAL_ADDR", "127.0.0.1:18474"),
		JWTIssuer:       l.required("COLLECTOR_JWT_ISSUER"),
		JWTAudience:     l.required("COLLECTOR_JWT_AUDIENCE"),
		DBMaxConns:      l.positiveInt("COLLECTOR_DB_MAX_CONNS", 10),
		ReportsMaxConns: l.positiveInt("COLLECTOR_DB_REPORTS_MAX_CONNS", 5),
		TSFutureTol:     l.duration("COLLECTOR_TS_FUTURE_TOLERANCE", 5*time.Minute),
		TSMaxAge:        l.duration("COLLECTOR_TS_MAX_AGE", 2160*time.Hour),
		LogLevel:        l.level("COLLECTOR_LOG_LEVEL"),
		TokenPollPeriod: 5 * time.Second,
	}
	c.RateLimit, c.RateBurst = l.rateLimit("COLLECTOR_RATE_LIMIT", 100, 500)
	return c, errors.Join(l.errs...)
}

// LoadMigrateDSN reads the DSN used only by `collector migrate`.
func LoadMigrateDSN(getenv Getenv, readFile ReadFile) (string, error) {
	l := &loader{getenv: getenv, readFile: readFile}
	dsn := l.dsn("COLLECTOR_DB_MIGRATE_DSN", true)
	return dsn, errors.Join(l.errs...)
}

func (l *loader) fail(name, format string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf("%s: %s", name, fmt.Sprintf(format, args...)))
}

func (l *loader) required(name string) string {
	v := strings.TrimSpace(l.getenv(name))
	if v == "" {
		l.fail(name, "required")
	}
	return v
}

// dsn reads NAME or the file named by NAME_FILE, never both.
func (l *loader) dsn(name string, required bool) string {
	value, file := l.getenv(name), l.getenv(name+"_FILE")
	switch {
	case value != "" && file != "":
		l.fail(name, "set either %s or %s_FILE, not both", name, name)
		return ""
	case file != "":
		b, err := l.readFile(file)
		if err != nil {
			l.fail(name+"_FILE", "cannot read %s", file)
			return ""
		}
		value = strings.TrimSpace(string(b))
	}
	if value == "" {
		if required {
			l.fail(name, "required")
		}
		return ""
	}
	if u, err := url.Parse(value); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		l.fail(name, "must be a postgres:// URL")
		return ""
	}
	return value
}

func (l *loader) addr(name, def string) string {
	v := l.getenv(name)
	if v == "" {
		return def
	}
	if _, _, err := net.SplitHostPort(v); err != nil {
		l.fail(name, "must be host:port, got %q", v)
	}
	return v
}

func (l *loader) positiveInt(name string, def int) int {
	v := l.getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		l.fail(name, "must be a positive integer, got %q", v)
	}
	return n
}

func (l *loader) duration(name string, def time.Duration) time.Duration {
	v := l.getenv(name)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		l.fail(name, "must be a positive Go duration such as 5m, got %q", v)
	}
	return d
}

func (l *loader) level(name string) slog.Level {
	var lvl slog.Level
	v := l.getenv(name)
	if v == "" {
		return slog.LevelInfo
	}
	if err := lvl.UnmarshalText([]byte(v)); err != nil {
		l.fail(name, "must be debug, info, warn or error, got %q", v)
	}
	return lvl
}

// rateLimit parses "100/s" or "100/s,500" (rate per second, optional burst).
func (l *loader) rateLimit(name string, defRate float64, defBurst int) (rate.Limit, int) {
	v := l.getenv(name)
	if v == "" {
		return rate.Limit(defRate), defBurst
	}
	perSecond, burstText, hasBurst := strings.Cut(v, ",")
	n, ok := strings.CutSuffix(perSecond, "/s")
	r, err := strconv.ParseFloat(n, 64)
	if !ok || err != nil || r <= 0 {
		l.fail(name, "must look like 100/s or 100/s,500, got %q", v)
		return 0, 0
	}
	burst := defBurst
	if hasBurst {
		if burst, err = strconv.Atoi(burstText); err != nil || burst <= 0 {
			l.fail(name, "burst must be a positive integer, got %q", burstText)
		}
	}
	return rate.Limit(r), burst
}

// LogValue masks secrets: the configuration is logged at startup (ADR 0013).
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("db_dsn", "<set>"),
		slog.String("db_reports_dsn", "<set>"),
		slog.String("keys_dir", c.KeysDir),
		slog.String("listen_addr", c.ListenAddr),
		slog.String("internal_addr", c.InternalAddr),
		slog.String("jwt_issuer", c.JWTIssuer),
		slog.String("jwt_audience", c.JWTAudience),
		slog.Int("db_max_conns", c.DBMaxConns),
		slog.Int("db_reports_max_conns", c.ReportsMaxConns),
		slog.Float64("rate_limit_per_s", float64(c.RateLimit)),
		slog.Int("rate_burst", c.RateBurst),
		slog.Duration("ts_future_tolerance", c.TSFutureTol),
		slog.Duration("ts_max_age", c.TSMaxAge),
		slog.String("log_level", c.LogLevel.String()),
	)
}

// FromOS loads the configuration from the process environment.
func FromOS() (Config, error) { return Load(os.Getenv, os.ReadFile) }
