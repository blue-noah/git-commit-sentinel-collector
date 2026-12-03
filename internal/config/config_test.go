package config

import (
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

const (
	dsn        = "postgres://ingest:s3cret@db:5432/collector?sslmode=disable"
	reportsDSN = "postgres://reports:s3cret@db:5432/collector?sslmode=disable"
)

func env(vars map[string]string) Getenv { return func(k string) string { return vars[k] } }

func minimal() map[string]string {
	return map[string]string{
		"COLLECTOR_DB_DSN":         dsn,
		"COLLECTOR_DB_REPORTS_DSN": reportsDSN,
		"COLLECTOR_KEYS_DIR":       "/home/svc/collector/keys",
		"COLLECTOR_JWT_ISSUER":     "collector",
		"COLLECTOR_JWT_AUDIENCE":   "collector-ingest",
	}
}

func noFiles(string) ([]byte, error) { return nil, os.ErrNotExist }

func TestLoadDefaults(t *testing.T) {
	t.Run("given only the required variables when loading then ADR 0013 defaults apply", func(t *testing.T) {
		c, err := Load(env(minimal()), noFiles)
		if err != nil {
			t.Fatal(err)
		}
		want := Config{
			DBDSN: dsn, ReportsDSN: reportsDSN, KeysDir: "/home/svc/collector/keys", ListenAddr: "127.0.0.1:18473", InternalAddr: "127.0.0.1:18474",
			JWTIssuer: "collector", JWTAudience: "collector-ingest", DBMaxConns: 10, ReportsMaxConns: 5, RateLimit: 100, RateBurst: 500,
			TSFutureTol: 5 * time.Minute, TSMaxAge: 2160 * time.Hour, LogLevel: slog.LevelInfo, TokenPollPeriod: 5 * time.Second,
		}
		if c != want {
			t.Errorf("config = %+v\nwant     %+v", c, want)
		}
	})
}

func TestLoadOverrides(t *testing.T) {
	t.Run("given every optional variable when loading then they are used", func(t *testing.T) {
		vars := minimal()
		vars["COLLECTOR_LISTEN_ADDR"] = "127.0.0.1:9000"
		vars["COLLECTOR_INTERNAL_ADDR"] = "127.0.0.1:9001"
		vars["COLLECTOR_DB_MAX_CONNS"] = "20"
		vars["COLLECTOR_DB_REPORTS_MAX_CONNS"] = "3"
		vars["COLLECTOR_RATE_LIMIT"] = "250.5/s,1000"
		vars["COLLECTOR_TS_FUTURE_TOLERANCE"] = "10m"
		vars["COLLECTOR_TS_MAX_AGE"] = "720h"
		vars["COLLECTOR_LOG_LEVEL"] = "debug"
		c, err := Load(env(vars), noFiles)
		if err != nil {
			t.Fatal(err)
		}
		if c.ListenAddr != "127.0.0.1:9000" || c.InternalAddr != "127.0.0.1:9001" || c.DBMaxConns != 20 || c.ReportsMaxConns != 3 ||
			c.RateLimit != rate.Limit(250.5) || c.RateBurst != 1000 || c.TSFutureTol != 10*time.Minute ||
			c.TSMaxAge != 720*time.Hour || c.LogLevel != slog.LevelDebug {
			t.Errorf("config = %+v", c)
		}
	})
	t.Run("given a rate without burst when loading then the default burst is kept", func(t *testing.T) {
		vars := minimal()
		vars["COLLECTOR_RATE_LIMIT"] = "50/s"
		if c, err := Load(env(vars), noFiles); err != nil || c.RateLimit != 50 || c.RateBurst != 500 {
			t.Errorf("config = %+v, %v", c, err)
		}
	})
	t.Run("given a DSN file when loading then its trimmed content is used", func(t *testing.T) {
		vars := minimal()
		delete(vars, "COLLECTOR_DB_DSN")
		vars["COLLECTOR_DB_DSN_FILE"] = "/run/secrets/dsn"
		read := func(p string) ([]byte, error) {
			if p == "/run/secrets/dsn" {
				return []byte(dsn + "\n"), nil
			}
			return nil, os.ErrNotExist
		}
		if c, err := Load(env(vars), read); err != nil || c.DBDSN != dsn {
			t.Errorf("config = %+v, %v", c, err)
		}
	})
}

func TestLoadErrors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]string)
		want   string
	}{
		{"given no DSN when loading then it names COLLECTOR_DB_DSN", func(v map[string]string) { delete(v, "COLLECTOR_DB_DSN") }, "COLLECTOR_DB_DSN: required"},
		{"given both DSN and DSN file when loading then it is refused", func(v map[string]string) { v["COLLECTOR_DB_DSN_FILE"] = "/x" }, "not both"},
		{"given an unreadable DSN file when loading then it names the _FILE variable", func(v map[string]string) {
			delete(v, "COLLECTOR_DB_DSN")
			v["COLLECTOR_DB_DSN_FILE"] = "/missing"
		}, "COLLECTOR_DB_DSN_FILE: cannot read /missing"},
		{"given a DSN that is not a postgres URL when loading then it is refused", func(v map[string]string) { v["COLLECTOR_DB_DSN"] = "host=db password=s3cret" }, "must be a postgres:// URL"},
		{"given no keys dir when loading then it names it", func(v map[string]string) { delete(v, "COLLECTOR_KEYS_DIR") }, "COLLECTOR_KEYS_DIR: required"},
		{"given no issuer when loading then it names it", func(v map[string]string) { delete(v, "COLLECTOR_JWT_ISSUER") }, "COLLECTOR_JWT_ISSUER: required"},
		{"given a listen address without port when loading then it is refused", func(v map[string]string) { v["COLLECTOR_LISTEN_ADDR"] = "localhost" }, "COLLECTOR_LISTEN_ADDR: must be host:port"},
		{"given zero connections when loading then it is refused", func(v map[string]string) { v["COLLECTOR_DB_MAX_CONNS"] = "0" }, "COLLECTOR_DB_MAX_CONNS: must be a positive integer"},
		{"given a duration without unit when loading then it is refused", func(v map[string]string) { v["COLLECTOR_TS_MAX_AGE"] = "90" }, "COLLECTOR_TS_MAX_AGE: must be a positive Go duration"},
		{"given an unknown log level when loading then it is refused", func(v map[string]string) { v["COLLECTOR_LOG_LEVEL"] = "verbose" }, "COLLECTOR_LOG_LEVEL"},
		{"given a rate without unit when loading then it is refused", func(v map[string]string) { v["COLLECTOR_RATE_LIMIT"] = "100" }, "COLLECTOR_RATE_LIMIT: must look like"},
		{"given a bad burst when loading then it is refused", func(v map[string]string) { v["COLLECTOR_RATE_LIMIT"] = "100/s,-1" }, "COLLECTOR_RATE_LIMIT: burst"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			vars := minimal()
			c.mutate(vars)
			_, err := Load(env(vars), noFiles)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %v, want %q", err, c.want)
			}
			if err != nil && strings.Contains(err.Error(), "s3cret") {
				t.Error("error leaks the DSN")
			}
		})
	}
	t.Run("given several problems when loading then all are reported", func(t *testing.T) {
		_, err := Load(env(map[string]string{}), noFiles)
		for _, name := range []string{"COLLECTOR_DB_DSN", "COLLECTOR_DB_REPORTS_DSN", "COLLECTOR_KEYS_DIR", "COLLECTOR_JWT_ISSUER", "COLLECTOR_JWT_AUDIENCE"} {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("error lacks %s: %v", name, err)
			}
		}
	})
}

func TestLoadMigrateDSN(t *testing.T) {
	t.Run("given the migrate DSN when loading then it is returned", func(t *testing.T) {
		got, err := LoadMigrateDSN(env(map[string]string{"COLLECTOR_DB_MIGRATE_DSN": dsn}), noFiles)
		if err != nil || got != dsn {
			t.Errorf("LoadMigrateDSN() = %q, %v", got, err)
		}
	})
	t.Run("given no migrate DSN when loading then it names the variable", func(t *testing.T) {
		if _, err := LoadMigrateDSN(env(nil), noFiles); err == nil || !strings.Contains(err.Error(), "COLLECTOR_DB_MIGRATE_DSN") {
			t.Errorf("error = %v", err)
		}
	})
}

func TestLogValue(t *testing.T) {
	t.Run("given a config when logging then the DSN is masked", func(t *testing.T) {
		c, _ := Load(env(minimal()), noFiles)
		var b strings.Builder
		slog.New(slog.NewJSONHandler(&b, nil)).Info("config", "config", c)
		if strings.Contains(b.String(), "s3cret") || !strings.Contains(b.String(), `"db_dsn":"<set>"`) || !strings.Contains(b.String(), `"listen_addr":"127.0.0.1:18473"`) {
			t.Errorf("log = %s", b.String())
		}
	})
	t.Run("given the process environment when loading then it does not panic", func(t *testing.T) {
		_, err := FromOS()
		if err == nil && os.Getenv("COLLECTOR_DB_DSN") == "" {
			t.Error("FromOS() accepted an empty environment")
		}
		_ = errors.Unwrap(err)
	})
}
