// Package version holds the version of this build. The values are set at
// link time with -ldflags -X (see the Makefile); versioning.md §10 lists
// where they are shown.
package version

import (
	"fmt"
	"runtime"
	"strings"
)

// Version is the SemVer of this build without the "v" prefix, for example
// "1.4.0" or "1.5.0-rc.2". A build without a release tag is "0.0.0-dev".
var Version = "0.0.0-dev"

// Commit is the short git commit hash the build was made from.
var Commit = "unknown"

// String returns the version shown by /health and the UI. Development builds
// carry their commit as build metadata: "0.0.0-dev+a1b2c3d" (versioning.md §9).
func String() string {
	if strings.HasSuffix(Version, "-dev") && Commit != "unknown" && Commit != "" {
		return Version + "+" + Commit
	}
	return Version
}

// Long returns the line printed by `thin-ha version`.
func Long() string {
	return fmt.Sprintf("thin-ha %s (commit %s, %s)", String(), Commit, runtime.Version())
}
