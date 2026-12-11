package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/alexraskin/s1m/internal/store"
)

const (
	mask       = "***************"
	infoHeight = 7

	// Below these the panes cannot be drawn and a notice is shown instead.
	minWidth  = 16 // two 8-cell panes
	minHeight = 5  // header + 3-row body + status
	// minValueH is the smallest value pane shown below the info pane.
	minValueH = 3
)

type dims struct {
	leftW, rightW, bodyH int
	// infoH and helpH are 0 when the terminal is too short to show them.
	infoH, valueH, helpH int
}

// dims fits the panes to the terminal. As it shrinks, the info pane goes
// first, then the help line; tooSmall reports when even that is not enough.
func (m *Model) dims() dims {
	d := dims{helpH: lipgloss.Height(m.helpView())}
	d.bodyH = m.height - 2 - d.helpH // header + status
	if d.bodyH < minHeight-2 {
		d.helpH = 0
		d.bodyH = m.height - 2
	}
	d.leftW = max(m.width/3, min(20, m.width/2))
	d.rightW = m.width - d.leftW
	if d.bodyH >= infoHeight+minValueH {
		d.infoH = infoHeight
	}
	d.valueH = d.bodyH - d.infoH
	return d
}

func (m *Model) tooSmall() bool { return m.width < minWidth || m.height < minHeight }

func (m *Model) layout() {
	if m.width == 0 || m.tooSmall() {
		return
	}
	d := m.dims()
	m.help.SetWidth(m.width)
	for _, b := range m.backends {
		b.tree.SetHeight(d.bodyH - 2)
	}
	m.search.SetSize(d.leftW-2, d.bodyH-2)
	m.regionP.SetSize(d.leftW-2, d.bodyH-2)
	innerW, innerH := d.rightW-2, d.valueH-2
	m.value.SetWidth(innerW)
	m.value.SetHeight(innerH)
	m.refreshPreview()
}

func (m *Model) refreshPreview() {
	b := m.cur()
	it := b.item(m.shownKey)
	switch {
	case it == nil:
		m.value.SetContent("")
	case it.Sensitive && !m.revealed:
		m.value.SetContent(mask + "\n\n" + dimStyle.Render("press v to reveal"))
	case it.Value == nil && b.valueErr[it.Name] != "":
		m.value.SetContent(errStyle.Render("unavailable: "+b.valueErr[it.Name]) + "\n\n" + dimStyle.Render("press v to retry"))
	case it.Value == nil:
		m.value.SetContent(dimStyle.Render("loading…"))
	default:
		m.value.SetContent(displayValue(*it))
	}
}

// displayValue pretty-prints JSON secrets; other values are shown verbatim.
func displayValue(it store.Item) string {
	v := *it.Value
	if it.Kind == store.KindSecretsManager && json.Valid([]byte(v)) {
		var buf bytes.Buffer
		if json.Indent(&buf, []byte(v), "", "  ") == nil {
			return buf.String()
		}
	}
	return v
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04:05 MST")
}

func infoLines(it *store.Item, tags string) string {
	if it == nil {
		return ""
	}
	row := func(k, v string) string { return labelStyle.Render(fmt.Sprintf("%-13s", k)) + v }
	if it.Kind == store.KindSecretsManager {
		return strings.Join([]string{
			row("Name", it.Name),
			row("ARN", it.ARN),
			row("Description", it.Description),
			row("LastChanged", fmtTime(it.LastModified)),
			row("Tags", tags),
		}, "\n")
	}
	return strings.Join([]string{
		row("Name", it.Name),
		row("Type", it.Type),
		row("Version", it.Version),
		row("LastModified", fmtTime(it.LastModified)),
		row("Tags", tags),
	}, "\n")
}

// tagsText renders tags as sorted key=value pairs on one line.
func (m *Model) tagsText(it *store.Item) string {
	b := m.cur()
	switch {
	case it == nil:
		return ""
	case it.Tags != nil && len(it.Tags) == 0:
		return dimStyle.Render("none")
	case it.Tags != nil:
		keys := make([]string, 0, len(it.Tags))
		for k := range it.Tags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pairs := make([]string, len(keys))
		for i, k := range keys {
			pairs[i] = k + "=" + it.Tags[k]
		}
		return strings.Join(pairs, ", ")
	case b.tagErr[it.Name] != "":
		return errStyle.Render("unavailable: " + b.tagErr[it.Name])
	}
	return dimStyle.Render("loading…")
}

func (m *Model) helpView() string { return m.fitLines(m.helpText()) }

func (m *Model) helpText() string {
	switch m.mode {
	case modeSearchInput:
		return dimStyle.Render("type to filter • ↑/↓ ctrl+n/p move • ctrl+u clear • ctrl+w delete word • enter/esc results • tab switch backend")
	case modeSearchNav:
		return dimStyle.Render("j/k move • J/K ctrl+f/b scroll value • v reveal • c copy value • y copy name • / or i edit query • enter/esc go to item in tree • R region • q quit")
	case modeRegion:
		return dimStyle.Render("type to filter or a full region name • ↑/↓ ctrl+n/p move • enter switch • esc cancel")
	}
	return m.help.View(m.keys)
}

func (m *Model) header() string {
	parts := []string{appNameStyle.Render("s1m")}
	for i, b := range m.backends {
		label := b.store.Label()
		switch {
		case b.loading && b.pending() > 0:
			label += fmt.Sprintf(" (%d…)", b.pending())
		case b.loaded:
			label += fmt.Sprintf(" (%d)", len(b.items))
		}
		if i == m.active {
			parts = append(parts, tabActive.Render(label))
		} else {
			parts = append(parts, tabInactive.Render(label))
		}
	}
	left := strings.Join(parts, " ")
	badge := m.regionBadge()
	gap := max(m.width-lipgloss.Width(left)-lipgloss.Width(badge), 1)
	line := left + strings.Repeat(" ", gap) + badge
	if m.width > 0 {
		line = ansi.Truncate(line, m.width, "…")
	}
	return line
}

// regionBadge shows where s1m is looking, e.g. "us-east-1 · prod".
func (m *Model) regionBadge() string {
	if m.region == "" {
		return warnStyle.Padding(0, 1).Render("no region")
	}
	text := m.region
	if m.profile != "" {
		text += dimStyle.Render(" · " + m.profile)
	}
	return regionStyle.Render(text)
}

// statusLine is the status, cut to one line of the terminal's width.
func (m *Model) statusLine() string {
	line, _, _ := strings.Cut(m.styledStatus(), "\n")
	return m.fitLines(line)
}

func (m *Model) styledStatus() string {
	switch m.statusKind {
	case statusOK:
		return okStyle.Render(m.status)
	case statusWarn:
		return warnStyle.Render(m.status)
	case statusErr:
		return errStyle.Render(m.status)
	}
	return m.status
}

func (m *Model) leftPane(d dims) string {
	b := m.cur()
	title := b.store.Label()
	var body string
	switch {
	case m.mode == modeRegion:
		title = fmt.Sprintf("Region %d/%d", m.regionP.Shown(), m.regionP.Total())
		body = m.regionP.View(d.leftW-2, true)
	case m.mode.searching():
		title = fmt.Sprintf("%s %d/%d", title, m.search.Shown(), m.search.Total())
		if b.loading {
			title += " (loading…)"
		}
		body = m.search.View(d.leftW-2, m.mode == modeSearchNav)
	case b.loading && len(b.items) == 0:
		body = dimStyle.Render("loading…")
	case len(b.items) == 0:
		body = dimStyle.Render("nothing here")
	default:
		body = b.tree.View(d.leftW-2, m.mode == modeBrowse)
	}
	border := colorBorder
	if m.mode == modeBrowse || m.mode.searching() || m.mode == modeRegion {
		border = colorFocus
	}
	return panel(title, body, d.leftW, d.bodyH, border)
}

func (m *Model) valuePane(d dims) string {
	title := "Value"
	if m.value.TotalLineCount() > m.value.VisibleLineCount() {
		title += fmt.Sprintf(" %d%% (J/K)", int(m.value.ScrollPercent()*100))
	}
	return panel(title, m.value.View(), d.rightW, d.valueH, colorBorder)
}

func (m *Model) infoPane(d dims) string {
	it := m.cur().item(m.shownKey)
	return panel("Info", infoLines(it, m.tagsText(it)), d.rightW, d.infoH, colorBorder)
}

func (m *Model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.WindowTitle = "s1m"
	if m.region != "" {
		v.WindowTitle += " · " + m.region
	}
	if m.width == 0 {
		return v
	}
	if m.tooSmall() {
		msg := fmt.Sprintf("s1m needs at least %d×%d; this terminal is %d×%d", minWidth, minHeight, m.width, m.height)
		v.Content = m.fitLines(lipgloss.NewStyle().Width(m.width).MaxHeight(m.height).Render(msg))
		return v
	}
	d := m.dims()
	right := m.valuePane(d)
	if d.infoH > 0 {
		right = lipgloss.JoinVertical(lipgloss.Left, m.infoPane(d), right)
	}
	rows := []string{m.header(), lipgloss.JoinHorizontal(lipgloss.Top, m.leftPane(d), right), m.statusLine()}
	if d.helpH > 0 {
		rows = append(rows, m.helpView())
	}
	v.Content = lipgloss.JoinVertical(lipgloss.Left, rows...)
	return v
}

// fitLines cuts each line of s to the terminal's width.
func (m *Model) fitLines(s string) string {
	if m.width <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.width, "…")
	}
	return strings.Join(lines, "\n")
}
