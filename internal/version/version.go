// Package version describes the running build.
package version

import "runtime/debug"

// Set at build time via -ldflags. `go install` can't do that, so String falls
// back to what the Go toolchain records in the binary.
var (
	Version = "dev"
	Commit  = "unknown"
)

// String is the version, with the commit when it is known: "v0.2.1 (289043b)".
func String() string {
	info, _ := debug.ReadBuildInfo()
	return describe(Version, Commit, info)
}

func describe(version, commit string, info *debug.BuildInfo) string {
	if info != nil {
		if v := info.Main.Version; version == "dev" && v != "" && v != "(devel)" {
			version = v
		}
		for _, s := range info.Settings {
			if commit == "unknown" && s.Key == "vcs.revision" && len(s.Value) >= 7 {
				commit = s.Value[:7]
			}
		}
	}
	if commit == "unknown" {
		return version
	}
	return version + " (" + commit + ")"
}
