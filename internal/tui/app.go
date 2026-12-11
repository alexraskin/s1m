// Package tui is the Bubble Tea interface for s1m.
package tui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/atotto/clipboard"
	"github.com/aws/smithy-go"

	awsx "github.com/alexraskin/s1m/internal/aws"
	"github.com/alexraskin/s1m/internal/store"
	"github.com/alexraskin/s1m/internal/tui/searchview"
	"github.com/alexraskin/s1m/internal/tui/tree"
)

type mode int

const (
	modeBrowse      mode = iota
	modeSearchInput      // typing a query
	modeSearchNav        // moving through results
	modeRegion           // picking a region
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
	// valueErr holds failed value reads by item name, shown in the value pane.
	valueErr map[string]string
	// epoch identifies the current item snapshot. Value and tag reads carry
	// the epoch they started in, so replies about replaced items are dropped.
	epoch int
}

// resetFetches starts a new item snapshot, forgetting in-flight and failed
// lookups. Call it whenever the items are replaced.
func (b *backend) resetFetches() {
	b.epoch++
	b.fetching = map[string]bool{}
	b.fetchingTags = map[string]bool{}
	b.tagErr = map[string]string{}
	b.valueErr = map[string]string{}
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

// StoresFunc builds the backends for a region.
type StoresFunc func(region string) []store.Store

// Options configures New.
type Options struct {
	// Region is the region shown first. If empty, the region picker opens on start.
	Region string
	// Profile is shown next to the region. It is for display only.
	Profile string
	Stores  StoresFunc
	// Active selects the backend shown first.
	Active int
}

type Model struct {
	ctx      context.Context
	backends []*backend // the current region's, i.e. regions[region]
	active   int

	region  string
	profile string
	// regions keeps every region visited this session, so switching back is instant.
	regions   map[string][]*backend
	newStores StoresFunc

	mode     mode
	revealed bool
	shownKey string

	search  searchview.Model
	regionP searchview.Model
	value   viewport.Model
	help    help.Model
	keys    keyMap

	status     string
	statusKind statusKind

	width, height int

	writeClipboard func(string) error
}

// New builds the model.
func New(ctx context.Context, opts Options) *Model {
	m := &Model{
		ctx:            ctx,
		region:         opts.Region,
		profile:        opts.Profile,
		regions:        map[string][]*backend{},
		newStores:      opts.Stores,
		value:          viewport.New(),
		search:         searchview.New(),
		regionP:        searchview.New(),
		help:           help.New(),
		keys:           defaultKeys(),
		writeClipboard: clipboard.WriteAll,
	}
	m.regionP.Input.Placeholder = "region, e.g. eu-west-1"
	m.backends = m.backendsFor(opts.Region)
	m.active = min(max(opts.Active, 0), len(m.backends)-1)
	m.value.SoftWrap = true
	return m
}

// backendsFor returns region's backends, building them on first use.
func (m *Model) backendsFor(region string) []*backend {
	if bs, ok := m.regions[region]; ok {
		return bs
	}
	var bs []*backend
	for _, s := range m.newStores(region) {
		b := &backend{store: s, index: map[string]int{}, tree: tree.New()}
		b.resetFetches()
		bs = append(bs, b)
	}
	m.regions[region] = bs
	return bs
}

// backendOf finds the backend a message is for. It is nil for unknown ones.
func (m *Model) backendOf(region string, idx int) *backend {
	bs := m.regions[region]
	if idx < 0 || idx >= len(bs) {
		return nil
	}
	return bs[idx]
}

// isActive reports whether a message is for the backend on screen.
func (m *Model) isActive(region string, idx int) bool {
	return region == m.region && idx == m.active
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

func (m *Model) Init() tea.Cmd {
	if m.region == "" {
		m.setStatus(statusWarn, "No AWS region configured. Pick one to start.")
		return m.openRegionPicker()
	}
	return m.reload(m.active)
}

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
	if idx == m.active {
		m.hide()
	}
	if b.streaming() {
		b.setItems(nil)
		b.resetFetches()
	}
	return nextPageCmd(m.region, idx, b.gen, startList(ctx, b.store))
}

// onSelect refreshes the preview and fetches the selected item's tags and, for
// non-sensitive items, its value. Sensitive values wait for reveal or copy.
func (m *Model) onSelect() tea.Cmd {
	key := m.selectedKey()
	if key != m.shownKey {
		m.hide()
		m.shownKey = key
		m.value.GotoTop()
	}
	m.refreshPreview()

	it := m.selected()
	if it == nil {
		return nil
	}
	b := m.cur()
	var cmds []tea.Cmd
	if !it.Sensitive && it.Value == nil && !b.fetching[it.Name] && b.valueErr[it.Name] == "" {
		b.fetching[it.Name] = true
		cmds = append(cmds, m.fetch(*it, false))
	}
	if t, ok := b.store.(store.Tagger); ok && it.Tags == nil && !b.fetchingTags[it.Name] && b.tagErr[it.Name] == "" {
		b.fetchingTags[it.Name] = true
		cmds = append(cmds, tagsCmd(m.ctx, m.readOf(*it), t, *it))
	}
	return tea.Batch(cmds...)
}

// hide masks the shown item and drops its sensitive value, so plaintext is
// held only while revealed. Call it before leaving the item, backend or region.
func (m *Model) hide() {
	m.revealed = false
	if it := m.cur().item(m.shownKey); it != nil && it.Sensitive {
		it.Value = nil
	}
	m.refreshPreview()
}

// toggleReveal shows or hides the selected value, fetching a sensitive one on reveal.
// After a failed read it retries instead.
func (m *Model) toggleReveal() tea.Cmd {
	b := m.cur()
	it := b.item(m.shownKey)
	failed := it != nil && b.valueErr[it.Name] != ""
	if m.revealed && !failed {
		m.hide()
		return nil
	}
	m.revealed = true
	if failed {
		delete(b.valueErr, it.Name)
	}
	m.refreshPreview()
	if it == nil || it.Value != nil || b.fetching[it.Name] {
		return nil
	}
	b.fetching[it.Name] = true
	return m.fetch(*it, false)
}

// readOf identifies a read of it in the active backend's current snapshot.
func (m *Model) readOf(it store.Item) readRef {
	return readRef{region: m.region, backend: m.active, epoch: m.cur().epoch, name: it.Name}
}

// fetch reads it's value from the active backend.
func (m *Model) fetch(it store.Item, copyAfter bool) tea.Cmd {
	return fetchCmd(m.ctx, m.readOf(it), m.cur().store, it, copyAfter)
}

// readFor finds the backend a value or tag reply is for. It is nil when the
// backend is unknown or its items were replaced since the read started.
func (m *Model) readFor(r readRef) *backend {
	b := m.backendOf(r.region, r.backend)
	if b == nil || b.epoch != r.epoch {
		return nil
	}
	return b
}

func (m *Model) handleTags(msg tagsLoadedMsg) {
	b := m.readFor(msg.readRef)
	if b == nil {
		return
	}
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

	// Forward everything else (cursor blink, paste etc.) to the active input.
	cmd := m.updateInputs(msg)
	if m.mode == modeSearchInput && m.selectedKey() != m.shownKey {
		// A paste refilters the results; keep the preview on the new match.
		return m, tea.Batch(cmd, m.onSelect())
	}
	return m, cmd
}

func (m *Model) handlePage(msg itemsPageMsg) tea.Cmd {
	b := m.backendOf(msg.region, msg.backend)
	if b == nil || msg.gen != b.gen {
		return nil // from a load that a reload replaced
	}
	active := m.isActive(msg.region, msg.backend)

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
			label := b.store.Label()
			if msg.region != m.region {
				label += " (" + msg.region + ")"
			}
			m.setStatus(statusErr, "%s: %v", label, msg.err)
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
		next = nextPageCmd(msg.region, msg.backend, msg.gen, msg.stream)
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
	b := m.readFor(msg.readRef)
	if b == nil {
		// The items were reloaded, so this value may predate a rotation.
		if msg.copyAfter {
			m.setStatus(statusWarn, "%s was reloaded before the copy finished; copy again", msg.name)
		}
		return nil
	}
	delete(b.fetching, msg.name)
	shown := m.isActive(msg.region, msg.backend) && msg.name == m.shownKey
	if msg.err != nil {
		m.setStatus(statusErr, "%s: %v", msg.name, msg.err)
		// Also kept per item, so the value pane shows it after the status changes.
		b.valueErr[msg.name] = errCode(msg.err)
		if shown {
			m.refreshPreview()
		}
		return nil
	}
	delete(b.valueErr, msg.name)
	it := b.item(msg.name)
	if it == nil {
		return nil
	}
	v := msg.value
	// A sensitive value is kept only while it is revealed on screen. Replies for
	// copies, or ones arriving after the user hid or left the item, are not cached.
	if !it.Sensitive || (shown && m.revealed) {
		it.Value = &v
		if shown {
			m.refreshPreview()
		}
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

	case modeRegion:
		return m.handleRegionKey(msg)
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
	case key.Matches(msg, k.SwitchRegion):
		return m.openRegionPicker()
	case key.Matches(msg, k.Reload):
		m.setStatus(statusInfo, "Reloading %s…", b.store.Label())
		return m.reload(m.active)
	case key.Matches(msg, k.Reveal):
		return m.toggleReveal()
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
	m.hide()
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
	m.cur().fetching[it.Name] = true
	return m.fetch(*it, true)
}

func (m *Model) updateInputs(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch m.mode {
	case modeSearchInput:
		cmd = m.search.Update(msg)
	case modeRegion:
		cmd = m.regionP.Update(msg)
	}
	return cmd
}

// regionChoices lists regions visited this session first, then the rest.
func (m *Model) regionChoices() []string {
	var visited []string
	for r := range m.regions {
		if r != "" {
			visited = append(visited, r)
		}
	}
	sort.Strings(visited)
	out := visited
	for _, r := range awsx.Regions {
		if _, ok := m.regions[r]; !ok {
			out = append(out, r)
		}
	}
	return out
}

func (m *Model) openRegionPicker() tea.Cmd {
	if m.mode.searching() {
		m.search.Clear()
		m.search.Input.Blur()
	}
	m.mode = modeRegion
	m.regionP.Clear()
	m.regionP.SetNames(m.regionChoices())
	m.regionP.Select(m.region)
	m.layout()
	return m.regionP.Input.Focus()
}

func (m *Model) closeRegionPicker() {
	m.regionP.Input.Blur()
	m.mode = modeBrowse
	m.layout()
}

func (m *Model) handleRegionKey(msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case msg.String() == "esc":
		m.closeRegionPicker()
		return m.onSelect()
	case msg.String() == "enter":
		// A full region name wins over the fuzzy match, so regions missing
		// from the list (us-gov-west-1, new launches) can be typed out.
		r := m.regionP.Selected()
		if typed := strings.TrimSpace(m.regionP.Input.Value()); awsx.ValidRegion(typed) {
			r = typed
		}
		if r == "" {
			m.setStatus(statusWarn, "Not a region name: %q", m.regionP.Input.Value())
			return nil
		}
		m.closeRegionPicker()
		return m.switchRegion(r)
	case moveList(&m.regionP, msg, m.keys, false):
		return nil
	}
	return m.regionP.Update(msg)
}

// switchRegion shows region's backends, keeping the same backend tab active.
func (m *Model) switchRegion(region string) tea.Cmd {
	if region == m.region {
		return m.onSelect()
	}
	m.hide()
	m.region = region
	m.backends = m.backendsFor(region)
	m.active = min(m.active, len(m.backends)-1)
	m.shownKey = "\x00"
	m.layout()
	b := m.cur()
	if !b.loaded && !b.loading {
		m.setStatus(statusInfo, "Loading %s in %s…", b.store.Label(), region)
		return m.reload(m.active)
	}
	m.setStatus(statusInfo, "")
	return m.onSelect()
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
	return moveList(&m.search, msg, m.keys, vim)
}

// moveList moves a result list's cursor. vim enables the letter keys.
func moveList(l *searchview.Model, msg tea.KeyPressMsg, k keyMap, vim bool) bool {
	switch s := msg.String(); {
	case s == "down" || s == "ctrl+n" || (vim && key.Matches(msg, k.Down)):
		l.Move(1)
	case s == "up" || s == "ctrl+p" || (vim && key.Matches(msg, k.Up)):
		l.Move(-1)
	case s == "pgdown" || (vim && key.Matches(msg, k.HalfDown)):
		l.HalfPage(1)
	case s == "pgup" || (vim && key.Matches(msg, k.HalfUp)):
		l.HalfPage(-1)
	case vim && key.Matches(msg, k.Top):
		l.Top()
	case vim && key.Matches(msg, k.Bottom):
		l.Bottom()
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
	case key.Matches(msg, k.SwitchRegion):
		return m.openRegionPicker()
	case key.Matches(msg, k.Reveal):
		return m.toggleReveal()
	case key.Matches(msg, k.CopyName):
		if it := m.selected(); it != nil {
			return copyCmd(m.writeClipboard, "name "+it.Name, it.Name)
		}
	case key.Matches(msg, k.CopyValue):
		return m.copyValue()
	}
	return nil
}
