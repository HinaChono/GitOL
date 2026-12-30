// Package version holds build-time version metadata injected via -ldflags.
package version

var (
	// Version is the semantic version (set at build time).
	Version = "0.0.1"
	// Commit is the short git commit hash (set at build time).
	Commit = "none"
	// Date is the build timestamp in RFC3339 (set at build time).
	Date = "unknown"
)
