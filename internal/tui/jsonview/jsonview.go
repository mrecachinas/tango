// Package jsonview renders tokenized documents in a scrollable, soft-wrapped body.
package jsonview

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/mrecachinas/tango/internal/mjson"
	"github.com/mrecachinas/tango/internal/theme"
)

// match is a byte range of the joined token text; end is exclusive.
type match struct{ start, end int }

// line is one screen row: a byte range of the text, without its newline.
type line struct{ start, end int }

// Model keeps the text and where its rows begin. Rows are styled when drawn,
// so a document costs little more memory than its text.
type Model struct {
	tokens        []mjson.Token
	text          string
	tokenEnds     []int // byte offset in text where each token ends
	width, height int
	offset        int
	lines         []line
	term          string
	matches       []match
	current       int
}

// New optionally accepts an initial token stream. View renders a body, not a pane.
func New(tokens ...[]mjson.Token) *Model {
	m := &Model{current: -1}
	if len(tokens) > 0 {
		m.SetTokens(tokens[0])
	}
	return m
}

func (m *Model) SetSize(w, h int) {
	w, h = max(0, w), max(0, h)
	rewrap := m.width != w
	m.width, m.height = w, h
	if rewrap {
		m.wrap()
	}
	m.clamp()
}

// SetTokens replaces the content. The slice must not be modified afterwards.
func (m *Model) SetTokens(tokens []mjson.Token) {
	if slices.Equal(tokens, m.tokens) {
		return
	}
	m.tokens = tokens
	m.tokenEnds = make([]int, len(tokens))
	var text strings.Builder
	for i, tok := range tokens {
		text.WriteString(displayText(tok.Text))
		m.tokenEnds[i] = text.Len()
	}
	m.text = text.String()
	m.offset = 0
	m.wrap()
	m.find()
}

func (m *Model) SetText(text string) {
	m.SetTokens([]mjson.Token{{Kind: mjson.Text, Text: text}})
}

func (m *Model) SetSearch(term string) {
	if term == m.term {
		return
	}
	m.term = term
	m.find()
}

func (m *Model) find() {
	m.matches = findMatches(m.text, m.term)
	m.current = -1
	if len(m.matches) > 0 {
		m.current = 0
		m.reveal()
	}
}

// findMatches finds non-overlapping, case-insensitive matches, which may span
// tokens.
func findMatches(text, term string) []match {
	needle := []rune(term)
	if len(needle) == 0 {
		return nil
	}
	for i, r := range needle {
		needle[i] = unicode.ToLower(r)
	}
	// KMP keeps incremental searches linear even for long repeated strings.
	failure := make([]int, len(needle))
	for i, j := 1, 0; i < len(needle); i++ {
		for j > 0 && needle[i] != needle[j] {
			j = failure[j-1]
		}
		if needle[i] == needle[j] {
			j++
		}
		failure[i] = j
	}
	var matches []match
	j := 0
	for i, r := range text {
		r = unicode.ToLower(r)
		for j > 0 && r != needle[j] {
			j = failure[j-1]
		}
		if r == needle[j] {
			j++
		}
		if j < len(needle) {
			continue
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		found := match{start: i + size, end: i + size}
		for range needle {
			_, size := utf8.DecodeLastRuneInString(text[:found.start])
			found.start -= size
		}
		matches = append(matches, found)
		j = 0
	}
	return matches
}

func (m *Model) NextMatch() {
	if len(m.matches) > 0 {
		m.current = (m.current + 1) % len(m.matches)
		m.reveal()
	}
}

func (m *Model) PrevMatch() {
	if len(m.matches) > 0 {
		m.current = (m.current + len(m.matches) - 1) % len(m.matches)
		m.reveal()
	}
}

func (m *Model) MatchInfo() string {
	if len(m.matches) == 0 {
		return "no matches"
	}
	return fmt.Sprintf("%d/%d", m.current+1, len(m.matches))
}

// ScrollPercent is in [0, 1]. A document that fits reports 0.
func (m *Model) ScrollPercent() float64 {
	bottom := len(m.lines) - m.height
	if bottom <= 0 {
		return 0
	}
	return float64(m.offset) / float64(bottom)
}

func (m *Model) LineCount() int { return len(m.lines) }
func (m *Model) Offset() int    { return m.offset }

// Handles distinguishes a consumed navigation key from an unhandled nil command.
func (m *Model) Handles(key tea.KeyPressMsg) bool {
	switch key.String() {
	case "j", "k", "up", "down", "g", "G", "home", "end",
		"ctrl+d", "ctrl+u", "pgdown", "pgup", "n", "N":
		return true
	default:
		return false
	}
}

func (m *Model) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	switch key.String() {
	case "j", "down":
		m.offset++
	case "k", "up":
		m.offset--
	case "g", "home":
		m.offset = 0
	case "G", "end":
		m.offset = len(m.lines)
	case "ctrl+d":
		m.offset += max(1, m.height/2)
	case "ctrl+u":
		m.offset -= max(1, m.height/2)
	case "pgdown":
		m.offset += max(1, m.height)
	case "pgup":
		m.offset -= max(1, m.height)
	case "n":
		m.NextMatch()
	case "N":
		m.PrevMatch()
	}
	m.clamp()
	return nil
}

func (m *Model) clamp() { m.offset = min(max(0, m.offset), max(0, len(m.lines)-m.height)) }

func (m *Model) reveal() {
	if m.current < 0 || len(m.lines) == 0 {
		return
	}
	start := m.matches[m.current].start
	row := sort.Search(len(m.lines), func(i int) bool { return m.lines[i].start > start }) - 1
	if row < m.offset {
		m.offset = row
	} else if row >= m.offset+m.height {
		m.offset = row - max(1, m.height) + 1
	}
	m.clamp()
}

// nextGlyph reads the character at pos: its size in bytes, what to draw for it
// at the given column, and how many cells that takes.
func (m *Model) nextGlyph(pos, column int) (size int, shown string, cells int) {
	shown = m.text[pos : pos+1]
	if shown[0] >= utf8.RuneSelf || pos+1 < len(m.text) && m.text[pos+1] >= utf8.RuneSelf {
		// Only non-ASCII text can combine several runes into one character.
		shown, _, _, _ = uniseg.FirstGraphemeClusterInString(m.text[pos:], -1)
	}
	size = len(shown)
	switch {
	case shown == "\t":
		cells = min(4-column%4, m.width)
		shown = strings.Repeat(" ", cells)
	case size == 1:
		cells = 1
	default:
		cells = ansi.StringWidth(shown)
		if cells > m.width {
			shown, cells = "…", 1
		}
	}
	return size, shown, cells
}

func (m *Model) wrap() {
	m.lines = nil
	if m.width <= 0 {
		return
	}
	start, column := 0, 0
	for pos := 0; pos < len(m.text); {
		if m.text[pos] == '\n' {
			m.lines = append(m.lines, line{start, pos})
			pos++
			start, column = pos, 0
			continue
		}
		size, _, cells := m.nextGlyph(pos, column)
		if column+cells > m.width {
			m.lines = append(m.lines, line{start, pos})
			start, column = pos, 0
			continue // a tab's width depends on its column
		}
		pos += size
		column += cells
	}
	m.lines = append(m.lines, line{start, len(m.text)})
}

func (m *Model) View() string {
	if m.height <= 0 {
		return ""
	}
	rows := make([]string, m.height)
	t := theme.Current()
	for i := range rows {
		if row := m.offset + i; row < len(m.lines) {
			rows[i] = m.renderLine(m.lines[row], t)
		}
		rows[i] = theme.FitWidth(rows[i], m.width)
	}
	return strings.Join(rows, "\n")
}

func (m *Model) renderLine(l line, t *theme.Theme) string {
	var out, run strings.Builder
	token := sort.SearchInts(m.tokenEnds, l.start+1)
	next := sort.Search(len(m.matches), func(i int) bool { return m.matches[i].end > l.start })
	// Group runs before styling instead of emitting an ANSI reset per character.
	kind, id := mjson.Kind(255), -1
	flush := func() {
		if run.Len() == 0 {
			return
		}
		style := tokenStyle(t, kind)
		if id >= 0 {
			style = t.MatchHL
			if id == m.current {
				style = style.Bold(true).Underline(true)
			}
		}
		out.WriteString(style.Render(run.String()))
		run.Reset()
	}
	column := 0
	for pos := l.start; pos < l.end; {
		size, shown, cells := m.nextGlyph(pos, column)
		for m.tokenEnds[token] <= pos {
			token++
		}
		for next < len(m.matches) && m.matches[next].end <= pos {
			next++
		}
		hit := -1
		if next < len(m.matches) && m.matches[next].start < pos+size {
			hit = next
		}
		if k := m.tokens[token].Kind; k != kind || hit != id {
			flush()
			kind, id = k, hit
		}
		run.WriteString(shown)
		pos += size
		column += cells
	}
	flush()
	return out.String()
}

func tokenStyle(t *theme.Theme, kind mjson.Kind) lipgloss.Style {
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
	default:
		return t.Text
	}
}

// displayText prevents plain message/error text from injecting terminal controls.
func displayText(text string) string {
	unsafe := func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }
	if !strings.ContainsFunc(text, unsafe) {
		return text
	}
	var b strings.Builder
	for _, r := range text {
		if unsafe(r) {
			fmt.Fprintf(&b, "\\x%02x", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
