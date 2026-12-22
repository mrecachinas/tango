package theme_test

import (
	"testing"

	"github.com/mrecachinas/tango/internal/theme"
)

func TestClip(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"abc", 3, "abc"}, {"abcd", 3, "abc…"}, {"", 0, ""}, {"a", 0, "…"},
		{"👩‍💻界e\u0301", 3, "👩‍💻界e\u0301"}, {"👩‍💻界e\u0301", 1, "👩‍💻…"},
	} {
		if got := theme.Clip(tc.in, tc.n); got != tc.want {
			t.Errorf("Clip(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}
