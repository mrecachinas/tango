// Package prompt provides the transient query, command, and document-search input.
package prompt

import (
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrecachinas/tango/internal/theme"
)

type Kind string

const (
	Query   Kind = "query"
	Command Kind = "command"
	Search  Kind = "search"
)

type SubmitMsg struct {
	Kind Kind
	Text string
}

type CancelMsg struct{ Kind Kind }

type ChangedMsg struct {
	Kind Kind
	Text string
}

type Model struct {
	kind         Kind
	input        textinput.Model
	width        int
	active       bool
	complete     func(string) []string
	candidates   []string
	selected     int
	cycling      bool
	history      []string
	historyIndex int
	draft        string
}

// New leaves the prompt inactive. Prefix is presentation only, not part of Text.
// Completion callbacks receive raw Text; adapt command prefixes in the caller.
func New(kind Kind, prefix, placeholder string) *Model {
	m := &Model{
		kind: kind, input: textinput.New(), selected: -1, historyIndex: -1,
	}
	m.input.Prompt = theme.PlainLine(prefix)
	m.input.Placeholder = theme.PlainLine(placeholder)
	m.input.ShowSuggestions = true
	m.input.KeyMap.NextSuggestion.SetEnabled(false)
	m.input.KeyMap.PrevSuggestion.SetEnabled(false)
	m.input.KeyMap.AcceptSuggestion.SetEnabled(false)
	m.input.SetStyles(theme.Current().Input())
	return m
}

func (m *Model) SetWidth(w int) {
	m.width = max(0, w)
	m.input.SetWidth(max(1, m.width-ansi.StringWidth(m.input.Prompt)-1))
}

func (m *Model) Focus() tea.Cmd {
	m.active = true
	m.input.SetStyles(theme.Current().Input())
	return m.input.Focus()
}

func (m *Model) Blur() {
	m.active = false
	m.input.Blur()
}

func (m *Model) Active() bool                   { return m.active }
func (m *Model) Kind() Kind                     { return m.kind }
func (m *Model) Text() string                   { return m.input.Value() }
func (m *Model) Handles(_ tea.KeyPressMsg) bool { return m.active }

func (m *Model) SetKind(kind Kind) { m.kind = kind }

func (m *Model) SetPrefix(prefix string) {
	m.input.Prompt = theme.PlainLine(prefix)
	m.SetWidth(m.width)
}

func (m *Model) SetPlaceholder(placeholder string) {
	m.input.Placeholder = theme.PlainLine(placeholder)
}

// SetCompletion sets the function that lists completions of the text.
func (m *Model) SetCompletion(fn func(string) []string) {
	m.complete = fn
	m.refresh()
}

// SetHistory accepts oldest-to-newest entries; browsing restores the draft.
func (m *Model) SetHistory(history []string) {
	m.history = append([]string(nil), history...)
	m.historyIndex = -1
}

// SetText updates programmatically without emitting ChangedMsg.
func (m *Model) SetText(text string) {
	m.input.SetValue(theme.PlainLine(text))
	m.input.CursorEnd()
	m.historyIndex = -1
	m.refresh()
}

// Height is one line while active, otherwise zero.
func (m *Model) Height() int {
	if m.active {
		return 1
	}
	return 0
}

func (m *Model) refresh() {
	m.selected, m.cycling = -1, false
	m.candidates = nil
	if m.complete != nil {
		seen := make(map[string]bool)
		for _, candidate := range m.complete(m.Text()) {
			candidate = theme.PlainLine(candidate)
			if candidate != "" && !seen[candidate] {
				m.candidates = append(m.candidates, candidate)
				seen[candidate] = true
			}
		}
	}
	m.ghost()
}

func (m *Model) ghost() {
	if len(m.candidates) == 0 {
		m.input.SetSuggestions(nil)
		return
	}
	m.input.SetSuggestions([]string{m.candidates[max(0, m.selected)]})
}

func (m *Model) cycle(backward bool) {
	if len(m.candidates) == 0 {
		return
	}
	if !m.cycling {
		m.selected = 0
		if backward {
			m.selected = len(m.candidates) - 1
		}
	} else if backward {
		m.selected = (m.selected + len(m.candidates) - 1) % len(m.candidates)
	} else {
		m.selected = (m.selected + 1) % len(m.candidates)
	}
	m.cycling = true
	m.historyIndex = -1
	m.input.SetValue(m.candidates[m.selected])
	m.input.CursorEnd()
	m.ghost()
}

func (m *Model) browse(backward bool) {
	if len(m.history) == 0 {
		return
	}
	if backward {
		if m.historyIndex < 0 {
			m.draft = m.Text()
			m.historyIndex = len(m.history) - 1
		} else {
			m.historyIndex = max(0, m.historyIndex-1)
		}
	} else {
		if m.historyIndex < 0 {
			return
		}
		m.historyIndex++
		if m.historyIndex == len(m.history) {
			m.historyIndex = -1
		}
	}
	value := m.draft
	if m.historyIndex >= 0 {
		value = m.history[m.historyIndex]
	}
	m.input.SetValue(theme.PlainLine(value))
	m.input.CursorEnd()
	m.refresh()
}

func (m *Model) Update(msg tea.Msg) tea.Cmd {
	if !m.active {
		return nil
	}
	before := m.Text()
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "enter":
			event := SubmitMsg{Kind: m.kind, Text: m.Text()}
			m.Blur()
			return func() tea.Msg { return event }
		case "esc":
			event := CancelMsg{Kind: m.kind}
			m.Blur()
			return func() tea.Msg { return event }
		case "tab", "shift+tab":
			m.cycle(key.String() == "shift+tab")
			return m.changed(before, nil)
		case "up", "down":
			m.browse(key.String() == "up")
			return m.changed(before, nil)
		}
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	if m.Text() != before {
		m.historyIndex = -1
		m.refresh()
	}
	return m.changed(before, cmd)
}

func (m *Model) changed(before string, cmd tea.Cmd) tea.Cmd {
	if before == m.Text() {
		return cmd
	}
	event := ChangedMsg{Kind: m.kind, Text: m.Text()}
	return tea.Batch(cmd, func() tea.Msg { return event })
}

// View is one line of width cells while active, otherwise empty.
func (m *Model) View() string {
	if !m.active {
		return ""
	}
	m.input.SetStyles(theme.Current().Input())
	view := m.input.View()
	if m.Text() == "" && len(m.candidates) > 0 {
		// Bubbles intentionally does not suggest for an empty value. Render a
		// copy as ghost text without committing anything to the editable input.
		ghost := m.input
		ghost.Placeholder = ""
		ghost.SetValue(m.candidates[max(0, m.selected)])
		ghost.SetCursor(0)
		ghost.SetSuggestions(nil)
		styles := ghost.Styles()
		styles.Focused.Text = theme.Current().Suggestion
		styles.Blurred.Text = theme.Current().Suggestion
		ghost.SetStyles(styles)
		view = ghost.View()
	}
	return theme.FitWidth(view, m.width)
}
