package theme

import (
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/mrecachinas/tango/internal/mjson"
)

// Row adds the cursor fill to a style used on the cursor row.
func (t *Theme) Row(style lipgloss.Style, cursor bool) lipgloss.Style {
	if cursor {
		return style.Inherit(t.CursorRow)
	}
	return style
}

// Token is the style for a printed JSON or report token.
func (t *Theme) Token(kind mjson.Kind) lipgloss.Style {
	switch kind {
	case mjson.Punct:
		return t.JSONPunct
	case mjson.Key:
		return t.JSONKey
	case mjson.String:
		return t.JSONString
	case mjson.Number:
		return t.JSONNumber
	case mjson.Bool:
		return t.JSONBool
	case mjson.Null:
		return t.JSONNull
	case mjson.Helper:
		return t.JSONHelper
	case mjson.Error:
		return t.JSONError
	case mjson.Heading:
		return t.AccentBold
	case mjson.Muted:
		return t.Muted
	case mjson.Good:
		return t.OK
	case mjson.Warn:
		return t.Warn
	case mjson.Bad:
		return t.Err
	case mjson.Accent:
		return t.Accent
	}
	return t.Text
}

// Input styles a text input.
func (t *Theme) Input() textinput.Styles {
	state := textinput.StyleState{Text: t.Text, Prompt: t.PromptPrefix, Placeholder: t.Faint, Suggestion: t.Suggestion}
	return textinput.Styles{
		Focused: state, Blurred: state,
		Cursor: textinput.CursorStyle{Color: t.P.Accent, Shape: tea.CursorBar, Blink: true},
	}
}
