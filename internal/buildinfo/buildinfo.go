// Package buildinfo reports the version Go stamps into the binary (ADR 0018).
package buildinfo

import (
	"runtime/debug"
	"strings"
)

// Current returns the version of the running binary.
func Current() string {
	info, _ := debug.ReadBuildInfo()
	return Version(info)
}

// Version returns the main module version without the leading "v", or "dev"
// for builds that carry no tagged version.
func Version(info *debug.BuildInfo) string {
	if info == nil {
		return "dev"
	}
	switch v := info.Main.Version; v {
	case "", "(devel)":
		return "dev"
	default:
		return strings.TrimPrefix(v, "v")
	}
}
