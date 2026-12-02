package main

import (
	"bytes"
	"testing"
)

func TestRun(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout bool
		wantStderr bool
	}{
		{"given --version when running then it prints the version and exits 0", []string{"--version"}, 0, true, false},
		{"given no arguments when running then it prints usage and exits 2", nil, 2, false, true},
		{"given an unknown argument when running then it prints usage and exits 2", []string{"serve"}, 2, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(c.args, &stdout, &stderr); got != c.wantCode {
				t.Errorf("exit code = %d, want %d", got, c.wantCode)
			}
			if (stdout.Len() > 0) != c.wantStdout {
				t.Errorf("stdout = %q, want output: %v", stdout.String(), c.wantStdout)
			}
			if (stderr.Len() > 0) != c.wantStderr {
				t.Errorf("stderr = %q, want output: %v", stderr.String(), c.wantStderr)
			}
		})
	}
}
