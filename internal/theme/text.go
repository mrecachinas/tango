package theme

import "github.com/clipperhouse/uax29/v2/graphemes"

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
