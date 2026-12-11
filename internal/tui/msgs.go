package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/alexraskin/s1m/internal/store"
)

type itemsLoadedMsg struct {
	backend int
	items   []store.Item
	err     error
}

type valueLoadedMsg struct {
	backend   int
	name      string
	value     string
	err       error
	copyAfter bool
}

type opDoneMsg struct {
	text       string
	err        error
	selectName string
}

type copiedMsg struct {
	label string
	text  string
	err   error
}

func loadCmd(ctx context.Context, idx int, s store.Store) tea.Cmd {
	return func() tea.Msg {
		items, err := s.List(ctx)
		return itemsLoadedMsg{backend: idx, items: items, err: err}
	}
}

func fetchCmd(ctx context.Context, idx int, s store.Store, it store.Item, copyAfter bool) tea.Cmd {
	return func() tea.Msg {
		v, err := s.Value(ctx, it)
		return valueLoadedMsg{backend: idx, name: it.Name, value: v, err: err, copyAfter: copyAfter}
	}
}

func copyCmd(write func(string) error, label, text string) tea.Cmd {
	return func() tea.Msg {
		return copiedMsg{label: label, text: text, err: write(text)}
	}
}
