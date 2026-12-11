// Package tui is the Bubble Tea interface for s1m.
package tui

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/atotto/clipboard"
	"github.com/aws/smithy-go"

	"github.com/alexraskin/s1m/internal/store"
	"github.com/alexraskin/s1m/internal/tui/searchview"
	"github.com/alexraskin/s1m/internal/tui/tree"
)

type mode int

const (
	modeBrowse      mode = iota
	modeSearchInput      // typing a query
	modeSearchNav        // moving through results
)

func (m mode) searching() bool { return m == modeSearchInput || m == modeSearchNav }

type statusKind int

const (
	statusInfo statusKind = iota
	statusOK
	statusWarn
	statusErr
)

type backend struct {
	store store.Store
	items []store.Item
	index map[string]int
	tree  tree.Model
	// loaded is set once a listing has completed.
	loaded  bool
	loading bool
	// gen identifies the current load; cancel stops it.
	gen    int
	cancel context.CancelFunc
	// incoming collects a reload's pages off-screen until the listing completes.
	// First loads stream straight into items instead.
	incoming []store.Item
	fetching map[string]bool
	// Tag lookups for backends that implement store.Tagger, by item name.
	fetchingTags map[string]bool
	tagErr       map[string]string
}

// resetFetches forgets in-flight and failed lookups, e.g. after the items are replaced.
func (b *backend) resetFetches() {
	b.fetching = map[string]bool{}
	b.fetchingTags = map[string]bool{}
	b.tagErr = map[string]string{}
}

func (b *backend) setItems(items []store.Item) {
	b.items = items
	b.index = make(map[string]int, len(items))
	for i, it := range items {
		b.index[it.Name] = i
	}
	b.tree.SetItems(b.names())
}

// streaming reports whether pages go straight to the screen.
func (b *backend) streaming() bool { return !b.loaded }

// pending is how many items the current load has received.
func (b *backend) pending() int {
	if b.streaming() {
		return len(b.items)
	}
	return len(b.incoming)
}

func (b *backend) item(name string) *store.Item {
	if i, ok := b.index[name]; ok {
		return &b.items[i]
	}
	return nil
}

func (b *backend) names() []string {
	out := make([]string, len(b.items))
	for i, it := range b.items {
		out[i] = it.Name
	}
	return out
}

type Model struct {
	ctx      context.Context
	backends []*backend
	active   int

	mode     mode
	revealed bool
	shownKey string

	search searchview.Model
	value  viewport.Model
	help   help.Model
	keys   keyMap

	status     string
	statusKind statusKind

	width, height int

	writeClipboard func(string) error
}

// New builds the model. active selects the backend shown first.
func New(ctx context.Context, stores []store.Store, active int) *Model {
	m := &Model{
		ctx:            ctx,
		active:         min(max(active, 0), len(stores)-1),
		value:          viewport.New(),
		search:         searchview.New(),
		help:           help.New(),
		keys:           defaultKeys(),
		writeClipboard: clipboard.WriteAll,
	}
	for _, s := range stores {
		m.backends = append(m.backends, &backend{
			store: s,
			index: map[string]int{},
			tree:  tree.New(),
		})
		m.backends[len(m.backends)-1].resetFetches()
	}
	m.value.SoftWrap = true
	return m
}

func (m *Model) cur() *backend { return m.backends[m.active] }

func (m *Model) selectedKey() string {
	if m.mode.searching() {
		return m.search.Selected()
	}
	return m.cur().tree.SelectedKey()
}

func (m *Model) selected() *store.Item { return m.cur().item(m.selectedKey()) }

func (m *Model) setStatus(k statusKind, format string, args ...any) {
	m.statusKind = k
	m.status = fmt.Sprintf(format, args...)
}

func (m *Model) Init() tea.Cmd { return m.reload(m.active) }

func (m *Model) reload(idx int) tea.Cmd {
	b := m.backends[idx]
	if b.cancel != nil {
		b.cancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	b.cancel = cancel
	b.gen++
	b.loading = true
	b.incoming = nil
	if b.streaming() {
		b.setItems(nil)
		b.resetFetches()
	}
	return nextPageCmd(idx, b.gen, startList(ctx, b.store))
}

// onSelect refreshes the preview and fetches the selected value and tags if needed.
func (m *Model) onSelect() tea.Cmd {
	key := m.selectedKey()
	if key != m.shownKey {
		m.shownKey = key
		m.revealed = false
		m.value.GotoTop()
	}
	m.refreshPreview()

	it := m.selected()
	if it == nil {
		return nil
	}
	b := m.cur()
	var cmds []tea.Cmd
	if it.Value == nil && !b.fetching[it.Name] {
		b.fetching[it.Name] = true
		cmds = append(cmds, fetchCmd(m.ctx, m.active, b.store, *it, false))
	}
	if t, ok := b.store.(store.Tagger); ok && it.Tags == nil && !b.fetchingTags[it.Name] && b.tagErr[it.Name] == "" {
		b.fetchingTags[it.Name] = true
		cmds = append(cmds, tagsCmd(m.ctx, m.active, t, *it))
	}
	return tea.Batch(cmds...)
}

func (m *Model) handleTags(msg tagsLoadedMsg) {
	b := m.backends[msg.backend]
	delete(b.fetchingTags, msg.name)
	if msg.err != nil {
		// Shown in the info box rather than the status line, so a missing
		// permission doesn't flash an error on every selection.
		b.tagErr[msg.name] = errCode(msg.err)
		return
	}
	if it := b.item(msg.name); it != nil {
		it.Tags = msg.tags
	}
}

// errCode shortens AWS errors to their code, e.g. "AccessDeniedException".
func errCode(err error) string {
	var api smithy.APIError
	if errors.As(err, &api) {
		return api.ErrorCode()
	}
	return err.Error()
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		return m, nil

	case itemsPageMsg:
		return m, m.handlePage(msg)

	case valueLoadedMsg:
		return m, m.handleValue(msg)

	case tagsLoadedMsg:
		m.handleTags(msg)
		return m, nil

	case copiedMsg:
		if msg.err != nil {
			m.setStatus(statusOK, "Copied %s (via terminal OSC 52)", msg.label)
			return m, tea.SetClipboard(msg.text)
		}
		m.setStatus(statusOK, "Copied %s", msg.label)
		return m, nil

	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m, m.handleKey(msg)
	}

	// Forward everything else (cursor blink etc.) to the active input.
	return m, m.updateInputs(msg)
}

func (m *Model) handlePage(msg itemsPageMsg) tea.Cmd {
	b := m.backends[msg.backend]
	if msg.gen != b.gen {
		return nil // from a load that a reload replaced
	}
	active := msg.backend == m.active

	if b.streaming() {
		if len(msg.items) > 0 {
			b.setItems(append(b.items, msg.items...))
		}
	} else {
		b.incoming = append(b.incoming, msg.items...)
	}

	if msg.done {
		b.loading = false
		b.cancel()
		b.cancel = nil
		if msg.err != nil {
			m.setStatus(statusErr, "%s: %v", b.store.Label(), msg.err)
			b.incoming = nil // keep what is on screen
		} else {
			items := b.items
			if !b.streaming() {
				items = b.incoming
				b.resetFetches()
			}
			b.incoming = nil
			sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
			b.setItems(items)
			b.loaded = true
			if m.statusKind == statusInfo {
				m.status = "" // drop "Loading…"
			}
		}
	}

	var next tea.Cmd
	if !msg.done {
		next = nextPageCmd(msg.backend, msg.gen, msg.stream)
	}
	if !active || (len(msg.items) == 0 && !msg.done) || (!b.streaming() && !msg.done) {
		return next
	}
	if m.mode.searching() {
		m.search.SetNames(b.names())
	}
	if msg.done {
		m.shownKey = "\x00" // values may have changed; force a preview refresh
	}
	return tea.Batch(next, m.onSelect())
}

func (m *Model) handleValue(msg valueLoadedMsg) tea.Cmd {
	b := m.backends[msg.backend]
	delete(b.fetching, msg.name)
	if msg.err != nil {
		m.setStatus(statusErr, "%s: %v", msg.name, msg.err)
		return nil
	}
	it := b.item(msg.name)
	if it == nil {
		return nil
	}
	v := msg.value
	it.Value = &v
	if msg.backend == m.active && msg.name == m.shownKey {
		m.refreshPreview()
	}
	if msg.copyAfter {
		return copyCmd(m.writeClipboard, "value of "+msg.name, v)
	}
	return nil
}

func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	switch m.mode {
	case modeSearchInput:
		return m.handleSearchInputKey(msg)

	case modeSearchNav:
		return m.handleSearchNavKey(msg)

	}

	return m.handleBrowseKey(msg)
}

func (m *Model) handleBrowseKey(msg tea.KeyPressMsg) tea.Cmd {
	b := m.cur()
	t := &b.tree
	k := m.keys

	switch {
	case key.Matches(msg, k.Quit):
		return tea.Quit
	case key.Matches(msg, k.Help):
		m.help.ShowAll = !m.help.ShowAll
		m.layout()
		return nil
	case m.scrollValue(msg):
		return nil
	case key.Matches(msg, k.Down):
		t.Move(1)
	case key.Matches(msg, k.Up):
		t.Move(-1)
	case key.Matches(msg, k.Top):
		t.Top()
	case key.Matches(msg, k.Bottom):
		t.Bottom()
	case key.Matches(msg, k.HalfDown):
		t.HalfPage(1)
	case key.Matches(msg, k.HalfUp):
		t.HalfPage(-1)
	case key.Matches(msg, k.Toggle):
		t.Toggle()
	case key.Matches(msg, k.Expand):
		t.Expand()
	case key.Matches(msg, k.Collapse):
		t.Collapse()
	case key.Matches(msg, k.SwitchBackend):
		return m.switchBackend()
	case key.Matches(msg, k.Search):
		return m.startSearch()
	case key.Matches(msg, k.Reload):
		m.setStatus(statusInfo, "Reloading %s…", b.store.Label())
		return m.reload(m.active)
	case key.Matches(msg, k.Reveal):
		m.revealed = !m.revealed
		m.refreshPreview()
		return nil
	case key.Matches(msg, k.CopyName):
		if it := m.selected(); it != nil {
			return copyCmd(m.writeClipboard, "name "+it.Name, it.Name)
		}
		return nil
	case key.Matches(msg, k.CopyValue):
		return m.copyValue()
	default:
		return nil
	}
	return m.onSelect()
}

func (m *Model) switchBackend() tea.Cmd {
	if len(m.backends) < 2 {
		return nil
	}
	m.active = (m.active + 1) % len(m.backends)
	m.shownKey = "\x00"
	m.layout()
	b := m.cur()
	if m.mode.searching() {
		m.search.SetNames(b.names())
	}
	if !b.loaded && !b.loading {
		m.setStatus(statusInfo, "Loading %s…", b.store.Label())
		return m.reload(m.active)
	}
	return m.onSelect()
}

func (m *Model) copyValue() tea.Cmd {
	it := m.selected()
	if it == nil {
		return nil
	}
	if it.Value != nil {
		return copyCmd(m.writeClipboard, "value of "+it.Name, *it.Value)
	}
	b := m.cur()
	b.fetching[it.Name] = true
	return fetchCmd(m.ctx, m.active, b.store, *it, true)
}

func (m *Model) updateInputs(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch m.mode {
	case modeSearchInput:
		cmd = m.search.Update(msg)
	}
	return cmd
}

func (m *Model) startSearch() tea.Cmd {
	m.mode = modeSearchInput
	m.search.SetNames(m.cur().names())
	m.layout()
	return tea.Batch(m.search.Input.Focus(), m.onSelect())
}

// scrollValue scrolls the value pane, which otherwise never sees a key.
func (m *Model) scrollValue(msg tea.KeyPressMsg) bool {
	k := m.keys
	switch {
	case key.Matches(msg, k.ValueDown):
		m.value.ScrollDown(1)
	case key.Matches(msg, k.ValueUp):
		m.value.ScrollUp(1)
	case key.Matches(msg, k.ValuePgDn):
		m.value.PageDown()
	case key.Matches(msg, k.ValuePgUp):
		m.value.PageUp()
	default:
		return false
	}
	return true
}

// moveSearch handles result-list motion shared by both search modes.
func (m *Model) moveSearch(msg tea.KeyPressMsg, vim bool) bool {
	k := m.keys
	switch s := msg.String(); {
	case s == "down" || s == "ctrl+n" || (vim && key.Matches(msg, k.Down)):
		m.search.Move(1)
	case s == "up" || s == "ctrl+p" || (vim && key.Matches(msg, k.Up)):
		m.search.Move(-1)
	case s == "pgdown" || (vim && key.Matches(msg, k.HalfDown)):
		m.search.HalfPage(1)
	case s == "pgup" || (vim && key.Matches(msg, k.HalfUp)):
		m.search.HalfPage(-1)
	case vim && key.Matches(msg, k.Top):
		m.search.Top()
	case vim && key.Matches(msg, k.Bottom):
		m.search.Bottom()
	default:
		return false
	}
	return true
}

func (m *Model) handleSearchInputKey(msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case msg.String() == "esc" || msg.String() == "enter":
		m.mode = modeSearchNav
		m.search.Input.Blur()
		return m.onSelect()
	case key.Matches(msg, m.keys.SwitchBackend):
		return m.switchBackend()
	case m.moveSearch(msg, false):
		return m.onSelect()
	}
	cmd := m.search.Update(msg)
	return tea.Batch(cmd, m.onSelect())
}

func (m *Model) handleSearchNavKey(msg tea.KeyPressMsg) tea.Cmd {
	k := m.keys
	switch {
	case m.scrollValue(msg):
		return nil
	case m.moveSearch(msg, true):
		return m.onSelect()
	case key.Matches(msg, k.Search), msg.String() == "i":
		m.mode = modeSearchInput
		return m.search.Input.Focus()
	case msg.String() == "esc", msg.String() == "enter":
		// Leave search and land on the selected item in the tree.
		sel := m.search.Selected()
		m.search.Clear()
		m.mode = modeBrowse
		m.layout()
		if sel != "" {
			m.cur().tree.Select(sel)
		}
		return m.onSelect()
	case key.Matches(msg, k.Quit):
		return tea.Quit
	case key.Matches(msg, k.Help):
		m.help.ShowAll = !m.help.ShowAll
		m.layout()
	case key.Matches(msg, k.SwitchBackend):
		return m.switchBackend()
	case key.Matches(msg, k.Reveal):
		m.revealed = !m.revealed
		m.refreshPreview()
	case key.Matches(msg, k.CopyName):
		if it := m.selected(); it != nil {
			return copyCmd(m.writeClipboard, "name "+it.Name, it.Name)
		}
	case key.Matches(msg, k.CopyValue):
		return m.copyValue()
	}
	return nil
}
