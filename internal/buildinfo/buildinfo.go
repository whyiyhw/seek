// Package buildinfo is the build-identity accessor shared by every surface, so
// non-TUI code need not import internal/tui.
package buildinfo

import (
	"fmt"
	"runtime/debug"
	"strings"
)

// Version returns the build identity for the running binary as a single
// human-readable string, from runtime/debug.BuildInfo (module version, short
// git hash, `+` dirty marker).
func Version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	return Format(info)
}

// Format is the pure-function core of Version. Split out so callers
// (and tests) can construct synthetic BuildInfo without depending on
// the real build environment.
func Format(info *debug.BuildInfo) string {
	version := info.Main.Version
	// "(devel)" and v0.0.0-… pseudo-versions both mean an untagged build.
	switch {
	case version == "" || version == "(devel)":
		version = "dev"
	case strings.HasPrefix(version, "v0.0.0-"):
		version = "dev"
	}

	var (
		rev      string
		modified bool
	)
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			if len(s.Value) >= 7 {
				rev = s.Value[:7]
			}
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}

	if rev == "" {
		return version
	}
	suffix := ""
	if modified {
		suffix = "+"
	}
	return fmt.Sprintf("%s · %s%s", version, rev, suffix)
}
