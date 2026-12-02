package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		env        map[string]string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"given --version when running then it prints the version and exits 0", []string{"--version"}, nil, 0, "dev", ""},
		{"given no arguments when running then it prints usage and exits 2", nil, nil, 2, "", "usage:"},
		{"given an unknown command when running then it prints usage and exits 2", []string{"start"}, nil, 2, "", "usage:"},
		{"given serve without configuration when running then it names the missing variables and exits 1", []string{"serve"},
			map[string]string{"COLLECTOR_DB_DSN": "", "COLLECTOR_KEYS_DIR": ""}, 1, "", "COLLECTOR_DB_DSN: required"},
		{"given migrate without its DSN when running then it names the variable and exits 1", []string{"migrate"},
			map[string]string{"COLLECTOR_DB_MIGRATE_DSN": ""}, 1, "", "COLLECTOR_DB_MIGRATE_DSN: required"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			var stdout, stderr bytes.Buffer
			if got := run(context.Background(), c.args, &stdout, &stderr); got != c.wantCode {
				t.Errorf("exit code = %d, want %d (stderr %s)", got, c.wantCode, stderr.String())
			}
			if !strings.Contains(stdout.String(), c.wantStdout) {
				t.Errorf("stdout = %q, want %q", stdout.String(), c.wantStdout)
			}
			if !strings.Contains(stderr.String(), c.wantStderr) {
				t.Errorf("stderr = %q, want %q", stderr.String(), c.wantStderr)
			}
		})
	}
}
