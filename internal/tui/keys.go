package tui

import "charm.land/bubbles/v2/key"

type keyMap struct {
	Up, Down, Top, Bottom, HalfDown, HalfUp  key.Binding
	Toggle, Expand, Collapse                 key.Binding
	ValueDown, ValueUp, ValuePgDn, ValuePgUp key.Binding
	CopyValue, CopyName, Reveal              key.Binding
	Reload, SwitchBackend, SwitchRegion      key.Binding
	Search                                   key.Binding
	Help, Quit                               key.Binding
}

func defaultKeys() keyMap {
	b := func(help, desc string, keys ...string) key.Binding {
		return key.NewBinding(key.WithKeys(keys...), key.WithHelp(help, desc))
	}
	return keyMap{
		Up:            b("k/↑", "up", "k", "up"),
		Down:          b("j/↓", "down", "j", "down"),
		Top:           b("g", "top", "g", "home"),
		Bottom:        b("G", "bottom", "G", "end"),
		HalfDown:      b("ctrl+d", "half page down", "ctrl+d", "pgdown"),
		HalfUp:        b("ctrl+u", "half page up", "ctrl+u", "pgup"),
		Toggle:        b("enter", "fold", "enter", "space"),
		Expand:        b("l/→", "expand", "l", "right"),
		Collapse:      b("h/←", "collapse", "h", "left"),
		ValueDown:     b("J", "scroll value down", "J"),
		ValueUp:       b("K", "scroll value up", "K"),
		ValuePgDn:     b("ctrl+f", "value page down", "ctrl+f"),
		ValuePgUp:     b("ctrl+b", "value page up", "ctrl+b"),
		CopyValue:     b("c", "copy value", "c"),
		CopyName:      b("y", "copy name", "y"),
		Reveal:        b("v", "reveal", "v"),
		Reload:        b("r", "reload", "r"),
		SwitchBackend: b("tab", "switch backend", "tab"),
		SwitchRegion:  b("R", "region", "R"),
		Search:        b("/", "search", "/"),
		Help:          b("?", "help", "?"),
		Quit:          b("q", "quit", "q", "ctrl+c"),
	}
}

func (k keyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.Search, k.SwitchBackend, k.SwitchRegion, k.Reveal, k.CopyValue, k.CopyName, k.scrollHint(), k.Help, k.Quit}
}

func (k keyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Up, k.Down, k.Top, k.Bottom, k.HalfDown, k.HalfUp},
		{k.Toggle, k.Expand, k.Collapse, k.Search, k.SwitchBackend, k.SwitchRegion, k.Reload},
		{k.Reveal, k.CopyValue, k.CopyName},
		{k.ValueDown, k.ValueUp, k.ValuePgDn, k.ValuePgUp},
		{k.Help, k.Quit},
	}
}

// scrollHint is the short-help entry for the value-scroll keys.
func (k keyMap) scrollHint() key.Binding {
	return key.NewBinding(key.WithKeys("J", "K"), key.WithHelp("J/K", "scroll value"))
}
