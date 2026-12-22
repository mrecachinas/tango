package version

import (
	"runtime/debug"
	"testing"
)

func TestDescribe(t *testing.T) {
	build := func(version, revision string) *debug.BuildInfo {
		info := &debug.BuildInfo{Main: debug.Module{Version: version}}
		if revision != "" {
			info.Settings = []debug.BuildSetting{{Key: "vcs.revision", Value: revision}}
		}
		return info
	}
	const revision = "289043b5f6b9d987655a9844159e29c170a7efc3"
	for _, tc := range []struct {
		name, version, commit string
		info                  *debug.BuildInfo
		want                  string
	}{
		{"go install", "dev", "unknown", build("v0.2.1", ""), "v0.2.1"},
		{"ldflags win", "v1.0.0", "abc1234", build("v0.2.1", revision), "v1.0.0 (abc1234)"},
		{"go build in a checkout", "dev", "unknown", build("(devel)", revision), "dev (289043b)"},
		{"image without build args", "dev", "unknown", build("(devel)", ""), "dev"},
		{"no build info", "dev", "unknown", nil, "dev"},
	} {
		if got := describe(tc.version, tc.commit, tc.info); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
