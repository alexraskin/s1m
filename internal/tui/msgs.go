package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/alexraskin/s1m/internal/store"
)

// itemsPageMsg carries one or more pages of a listing. gen ties it to the
// load that produced it so pages from a superseded load are dropped.
// region and backend together identify the backend that asked for it.
type itemsPageMsg struct {
	region  string
	backend int
	gen     int
	items   []store.Item
	stream  *listStream
	done    bool
	err     error
}

// readRef identifies a value or tag read: which item it is for, and which
// snapshot of the backend's items that item came from.
type readRef struct {
	region  string
	backend int
	epoch   int
	name    string
}

type valueLoadedMsg struct {
	readRef
	value     string
	err       error
	copyAfter bool
}

type tagsLoadedMsg struct {
	readRef
	tags map[string]string
	err  error
}

type copiedMsg struct {
	label string
	text  string
	err   error
}

// listStream is a listing running in its own goroutine. err is set before
// pages is closed.
type listStream struct {
	pages chan []store.Item
	err   error
}

func startList(ctx context.Context, s store.Store) *listStream {
	ls := &listStream{pages: make(chan []store.Item, 16)}
	go func() {
		defer close(ls.pages)
		ls.err = s.List(ctx, func(p []store.Item) error {
			select {
			case ls.pages <- p:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	return ls
}

// nextPageCmd waits for the next page, then merges any others already queued
// so a slow redraw handles a backlog in one pass instead of one per page.
func nextPageCmd(region string, idx, gen int, ls *listStream) tea.Cmd {
	return func() tea.Msg {
		msg := itemsPageMsg{region: region, backend: idx, gen: gen, stream: ls}
		p, ok := <-ls.pages
		for ok {
			msg.items = append(msg.items, p...)
			select {
			case p, ok = <-ls.pages:
			default:
				return msg
			}
		}
		msg.done, msg.err = true, ls.err
		return msg
	}
}

func fetchCmd(ctx context.Context, ref readRef, s store.Store, it store.Item, copyAfter bool) tea.Cmd {
	return func() tea.Msg {
		v, err := s.Value(ctx, it)
		return valueLoadedMsg{readRef: ref, value: v, err: err, copyAfter: copyAfter}
	}
}

func tagsCmd(ctx context.Context, ref readRef, t store.Tagger, it store.Item) tea.Cmd {
	return func() tea.Msg {
		tags, err := t.Tags(ctx, it)
		return tagsLoadedMsg{readRef: ref, tags: tags, err: err}
	}
}

func copyCmd(write func(string) error, label, text string) tea.Cmd {
	return func() tea.Msg {
		return copiedMsg{label: label, text: text, err: write(text)}
	}
}
