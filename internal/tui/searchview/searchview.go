// Package searchview is a query box above a ranked, highlighted result list.
package searchview

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/alexraskin/s1m/internal/search"
)

var (
	matchStyle  = lipgloss.NewStyle().Foreground(lipgloss.BrightYellow).Bold(true)
	cursorStyle = lipgloss.NewStyle().Reverse(true)
	dimCursor   = lipgloss.NewStyle().Underline(true)
	promptStyle = lipgloss.NewStyle().Foreground(lipgloss.BrightBlue).Bold(true)
	ruleStyle   = lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)
)

type Model struct {
	Input   textinput.Model
	names   []string
	matches []search.Match
	cursor  int
	offset  int
	height  int // rows available for results
}

func New() Model {
	in := textinput.New()
	in.Prompt = promptStyle.Render("> ")
	in.Placeholder = "fuzzy  'exact  ^prefix  suffix$  !exclude"
	return Model{Input: in, height: 1}
}

// SetNames replaces the candidates and re-runs the current query.
func (m *Model) SetNames(names []string) {
	prev := m.Selected()
	m.names = names
	m.refilter()
	for i, mt := range m.matches {
		if names[mt.Index] == prev {
			m.cursor = i
			break
		}
	}
	m.clamp()
}

func (m *Model) refilter() {
	m.matches = search.Filter(m.Input.Value(), m.names)
	m.cursor, m.offset = 0, 0
}

// Update forwards a message to the query input and re-filters if the query changed.
func (m *Model) Update(msg tea.Msg) tea.Cmd {
	before := m.Input.Value()
	var cmd tea.Cmd
	m.Input, cmd = m.Input.Update(msg)
	if m.Input.Value() != before {
		m.refilter()
	}
	return cmd
}

func (m *Model) Clear() {
	m.Input.SetValue("")
	m.refilter()
}

func (m *Model) SetSize(width, height int) {
	m.Input.SetWidth(max(width-3, 1))
	m.height = max(height-2, 1) // query line + rule
	m.clamp()
}

func (m Model) Total() int { return len(m.names) }
func (m Model) Shown() int { return len(m.matches) }

func (m Model) Selected() string {
	if m.cursor < 0 || m.cursor >= len(m.matches) {
		return ""
	}
	return m.names[m.matches[m.cursor].Index]
}

// Select moves the cursor to name if it is among the current matches.
func (m *Model) Select(name string) {
	for i, mt := range m.matches {
		if m.names[mt.Index] == name {
			m.cursor = i
			m.clamp()
			return
		}
	}
}

func (m *Model) Move(delta int) {
	m.cursor += delta
	m.clamp()
}

func (m *Model) Top()             { m.cursor = 0; m.clamp() }
func (m *Model) Bottom()          { m.cursor = len(m.matches) - 1; m.clamp() }
func (m *Model) HalfPage(dir int) { m.Move(dir * max(m.height/2, 1)) }

func (m *Model) clamp() {
	m.cursor = min(max(m.cursor, 0), max(len(m.matches)-1, 0))
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+m.height {
		m.offset = m.cursor - m.height + 1
	}
	m.offset = max(min(m.offset, len(m.matches)-m.height), 0)
}

func highlight(name string, positions []int) string {
	if len(positions) == 0 {
		return name
	}
	var b strings.Builder
	p := 0
	for i, r := range []rune(name) {
		if p < len(positions) && positions[p] == i {
			b.WriteString(matchStyle.Render(string(r)))
			p++
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// View renders the query line, a rule, and the visible results.
func (m Model) View(width int, listFocused bool) string {
	lines := []string{m.Input.View(), ruleStyle.Render(strings.Repeat("─", width))}
	end := min(m.offset+m.height, len(m.matches))
	for i := m.offset; i < end; i++ {
		mt := m.matches[i]
		name := m.names[mt.Index]
		if i == m.cursor {
			plain := ansi.Truncate(name, width, "…")
			plain += strings.Repeat(" ", max(width-ansi.StringWidth(plain), 0))
			if listFocused {
				lines = append(lines, cursorStyle.Render(plain))
			} else {
				lines = append(lines, dimCursor.Render(plain))
			}
			continue
		}
		lines = append(lines, ansi.Truncate(highlight(name, mt.Positions), width, "…"))
	}
	return strings.Join(lines, "\n")
}
