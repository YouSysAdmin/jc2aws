// Package pkg holds build-time metadata.
package pkg

import (
	"cmp"
	"runtime/debug"
	"strings"
)

// Version is the release version, set through ldflags at build time. It is
// empty in other builds, which the updater treats as a development build.
var Version string

// DisplayVersion returns the version to show to the user. Without ldflags, as
// with "go install", it comes from the module information in the binary.
func DisplayVersion() string {
	if Version != "" {
		return Version
	}

	var module string
	if info, ok := debug.ReadBuildInfo(); ok {
		module = strings.TrimPrefix(info.Main.Version, "v")
	}

	return cmp.Or(module, "dev")
}
