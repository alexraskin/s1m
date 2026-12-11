package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	colorBorder = lipgloss.BrightBlack
	colorFocus  = lipgloss.BrightWhite
	colorEdit   = lipgloss.BrightBlue
	colorCreate = lipgloss.BrightGreen
	colorDelete = lipgloss.BrightRed

	dimStyle     = lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)
	labelStyle   = lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)
	okStyle      = lipgloss.NewStyle().Foreground(lipgloss.BrightGreen)
	errStyle     = lipgloss.NewStyle().Foreground(lipgloss.BrightRed)
	warnStyle    = lipgloss.NewStyle().Foreground(lipgloss.BrightYellow)
	editStyle    = lipgloss.NewStyle().Foreground(lipgloss.BrightBlue)
	tabActive    = lipgloss.NewStyle().Bold(true).Reverse(true).Padding(0, 1)
	tabInactive  = lipgloss.NewStyle().Foreground(lipgloss.BrightBlack).Padding(0, 1)
	appNameStyle = lipgloss.NewStyle().Bold(true).Padding(0, 1)
)

// panel draws body inside a rounded border of exactly w×h cells with a title
// in the top edge. Body lines are clipped and padded to fit.
func panel(title, body string, w, h int, border color.Color) string {
	if w < 4 || h < 2 {
		return ""
	}
	bs := lipgloss.NewStyle().Foreground(border)
	inner := w - 2

	t := ""
	if title != "" {
		t = " " + ansi.Truncate(title, max(inner-3, 0), "…") + " "
	}
	top := bs.Render("╭─") + t + bs.Render(strings.Repeat("─", max(inner-1-ansi.StringWidth(t), 0))+"╮")

	lines := strings.Split(body, "\n")
	out := make([]string, 0, h)
	out = append(out, top)
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(lines) {
			l = ansi.Truncate(lines[i], inner, "…")
		}
		l += strings.Repeat(" ", max(inner-ansi.StringWidth(l), 0))
		out = append(out, bs.Render("│")+l+bs.Render("│"))
	}
	out = append(out, bs.Render("╰"+strings.Repeat("─", inner)+"╯"))
	return strings.Join(out, "\n")
}
