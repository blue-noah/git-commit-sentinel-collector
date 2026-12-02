package buildinfo

import (
	"runtime/debug"
	"testing"
)

func TestVersion(t *testing.T) {
	cases := []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{"given no build info when reading the version then it is dev", nil, "dev"},
		{"given an empty main version when reading the version then it is dev", buildInfo(""), "dev"},
		{"given a devel build when reading the version then it is dev", buildInfo("(devel)"), "dev"},
		{"given a tagged build when reading the version then the leading v is dropped", buildInfo("v1.2.3"), "1.2.3"},
		{"given a pseudo-version when reading the version then it is kept", buildInfo("v0.0.0-20261202120000-abcdef123456"), "0.0.0-20261202120000-abcdef123456"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Version(c.info); got != c.want {
				t.Errorf("Version() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestCurrent(t *testing.T) {
	t.Run("given a test binary when reading the current version then it is not empty", func(t *testing.T) {
		if got := Current(); got == "" {
			t.Error("Current() is empty")
		}
	})
}

func buildInfo(version string) *debug.BuildInfo {
	return &debug.BuildInfo{Main: debug.Module{Version: version}}
}
