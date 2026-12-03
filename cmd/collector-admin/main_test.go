package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	unset := map[string]string{"COLLECTOR_DB_DSN": "", "COLLECTOR_KEYS_DIR": "", "COLLECTOR_JWT_ISSUER": "", "COLLECTOR_JWT_AUDIENCE": ""}
	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"given --version when running then it prints the version", []string{"--version"}, 0, "dev", ""},
		{"given no arguments when running then it prints usage", nil, 2, "", "usage:"},
		{"given an unknown command when running then it prints usage", []string{"token", "burn"}, 2, "", `unknown command "token burn"`},
		{"given an unknown flag when running then it prints usage", []string{"token", "list", "--all"}, 2, "", "usage:"},
		{"given a stray argument when running then it prints usage", []string{"tenant", "list", "x"}, 2, "", `unexpected argument "x"`},
		{"given a bad slug when adding a tenant then it prints usage", []string{"tenant", "add", "--slug", "A B", "--name", "x"}, 2, "", "--slug"},
		{"given a bad identity mode when adding a tenant then it prints usage", []string{"tenant", "add", "--slug", "a", "--name", "x", "--identity-mode", "md5"}, 2, "", "--identity-mode"},
		{"given a bad jti when revoking then it prints usage", []string{"token", "revoke", "--jti", "nope"}, 2, "", "--jti"},
		{"given no configuration when listing tokens then it names the variables", []string{"token", "list"}, 1, "", "COLLECTOR_DB_DSN: required"},
		{"given no configuration when listing tenants then it names the variables", []string{"tenant", "list"}, 1, "", "COLLECTOR_KEYS_DIR: required"},
		{"given no configuration when adding a tenant then it names the variables", []string{"tenant", "add", "--slug", "a", "--name", "A"}, 1, "", "COLLECTOR_DB_DSN"},
		{"given no configuration when issuing then it names the variables", []string{"token", "issue", "--tenant", "a"}, 1, "", "COLLECTOR_JWT_ISSUER"},
		{"given no configuration when revoking then it names the variables", []string{"token", "revoke", "--jti", "0193a5b0-7c1e-7d2a-9f3b-000000000001"}, 1, "", "COLLECTOR_DB_DSN"},
		{"given no configuration when initializing keys then it names the variables", []string{"keys", "init"}, 1, "", "COLLECTOR_DB_DSN"},
		{"given no configuration when running retention then it names the variables", []string{"retention", "run"}, 1, "", "COLLECTOR_DB_DSN"},
		{"given no email when exporting then it prints usage", []string{"person", "export"}, 2, "", "--email"},
		{"given no --yes when deleting then it refuses", []string{"person", "delete", "--email", "a@b"}, 2, "", "--yes"},
		{"given a bad kind when rotating then it prints usage", []string{"keys", "rotate", "--kind", "aes"}, 2, "", "--kind"},
		{"given no configuration when exporting then it names the variables", []string{"person", "export", "--email", "a@b"}, 1, "", "COLLECTOR_DB_DSN"},
		{"given no configuration when deleting then it names the variables", []string{"person", "delete", "--email", "a@b", "--yes"}, 1, "", "COLLECTOR_DB_DSN"},
		{"given no configuration when rotating then it names the variables", []string{"keys", "rotate", "--kind", "signing"}, 1, "", "COLLECTOR_DB_DSN"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for k, v := range unset {
				t.Setenv(k, v)
			}
			var stdout, stderr bytes.Buffer
			if got := run(context.Background(), c.args, &stdout, &stderr); got != c.wantCode {
				t.Errorf("exit code = %d, want %d (stderr %s)", got, c.wantCode, stderr.String())
			}
			if !strings.Contains(stdout.String(), c.wantStdout) || !strings.Contains(stderr.String(), c.wantStderr) {
				t.Errorf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
		})
	}
}

func TestActor(t *testing.T) {
	t.Setenv("COLLECTOR_ADMIN_ACTOR", "alice (ticket-7)")
	if got := actor(); got != "alice (ticket-7)" {
		t.Errorf("actor() = %q, want the COLLECTOR_ADMIN_ACTOR value", got)
	}
	t.Setenv("COLLECTOR_ADMIN_ACTOR", "")
	if got := actor(); got == "" || !strings.Contains(got, "@") {
		t.Errorf("actor() = %q, want user@host", got)
	}
}

func TestAuditListUsage(t *testing.T) {
	t.Setenv("COLLECTOR_DB_DSN", "")
	var stdout, stderr bytes.Buffer
	if got := run(context.Background(), []string{"audit", "list", "--days", "0"}, &stdout, &stderr); got != 2 || !strings.Contains(stderr.String(), "--days") {
		t.Errorf("audit list --days 0 = %d, stderr %q", got, stderr.String())
	}
	stderr.Reset()
	if got := run(context.Background(), []string{"audit", "list"}, &stdout, &stderr); got != 1 || !strings.Contains(stderr.String(), "COLLECTOR_DB_DSN") {
		t.Errorf("audit list without configuration = %d, stderr %q", got, stderr.String())
	}
}
