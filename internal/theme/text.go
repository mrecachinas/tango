package theme

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/uax29/v2/graphemes"
)

// Clip cuts s to n user-perceived characters plus "…". Unlike FitWidth it
// stops reading at the cut, so it is cheap for values that are megabytes long.
func Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	it := graphemes.FromString(s)
	for range n {
		if !it.Next() {
			return s
		}
	}
	if it.End() == len(s) {
		return s
	}
	return s[:it.End()] + "…"
}

// PlainLine makes text from the server or user safe to draw on one line: it
// removes escape sequences and turns other control characters into spaces.
func PlainLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, ansi.Strip(s))
}

// FitBox fits text to exactly h lines of w cells.
func FitBox(text string, w, h int) string {
	if h <= 0 {
		return ""
	}
	lines := strings.Split(text, "\n")
	out := make([]string, h)
	for i := range out {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out[i] = FitWidth(line, w)
	}
	return strings.Join(out, "\n")
}
