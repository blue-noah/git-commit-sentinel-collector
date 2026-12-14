package postgres

import (
	"errors"
	"net/url"
)

// Schema holds every table of the collector, migrations included (ADR 0025).
const Schema = "git_commit_sentinel_collector"

// withSchema returns dsn with search_path set to Schema, replacing any
// search_path it already has: every connection works in Schema only.
func withSchema(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", errors.New("not a postgres:// URL")
	}
	q := u.Query()
	q.Set("search_path", Schema)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
