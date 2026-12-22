package chrome

import (
	"strings"

	"charm.land/bubbles/v2/spinner"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrecachinas/tango/internal/theme"
)

// Hints are ordered highest priority first; the footer drops from the end.
type Hint struct {
	Key, Desc string
}

type FooterState struct {
	Mode             string
	Hints            []Hint
	Flash, FlashKind string
	Loading, Spinner string
}

// NewSpinner is ready for the root to embed, Tick and Update normally.
func NewSpinner() spinner.Model {
	return spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(theme.Current().Muted))
}

// Footer returns one line of exactly width cells. A flash takes precedence
// over loading, and both take precedence over hints.
func Footer(f FooterState, width int) string {
	if width <= 0 {
		return ""
	}
	t := theme.Current()
	mode := strings.ToUpper(strings.TrimSpace(theme.PlainLine(f.Mode)))
	if mode == "" {
		mode = "NORMAL"
	}
	pillStyle := t.ModePill
	switch mode {
	case "READ-ONLY":
		if !t.Mono {
			pillStyle = pillStyle.Background(t.P.Warn).Foreground(t.P.OnAcc)
		}
	case "LIVE":
		if !t.Mono {
			pillStyle = pillStyle.Background(t.P.Err).Foreground(t.P.OnAcc)
		}
	}
	pill := pillStyle.Render(mode)
	if ansi.StringWidth(pill) >= width {
		return theme.FitWidth(pill, width)
	}
	right := ""
	switch {
	case f.Flash != "":
		glyph := "✓ "
		if strings.EqualFold(f.FlashKind, Err) {
			glyph = "✗ "
		}
		kind := f.FlashKind
		if kind == "" {
			kind = Info
		}
		right = kindStyle(kind).Render(glyph + theme.PlainLine(f.Flash))
	case f.Loading != "":
		frame := theme.PlainLine(f.Spinner)
		if frame == "" {
			frame = spinner.MiniDot.Frames[0]
		}
		right = t.Muted.Render(frame + " " + theme.PlainLine(f.Loading))
	}
	right = ansi.Truncate(right, width-ansi.StringWidth(pill)-1, "…")
	left := pill
	for _, hint := range f.Hints {
		part := t.Key.Render(theme.PlainLine(hint.Key)) + " " + t.KeyDesc.Render(theme.PlainLine(hint.Desc))
		sep := " "
		if left != pill {
			sep = t.Faint.Render(" · ")
		}
		candidate := left + sep + part
		need := ansi.StringWidth(candidate + right)
		if right != "" {
			need++
		}
		if need > width {
			break
		}
		left = candidate
	}
	return sides(left, right, width)
}
