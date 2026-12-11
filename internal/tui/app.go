// Package tui is the Bubble Tea interface for s1m.
package tui

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/atotto/clipboard"

	"github.com/alexraskin/s1m/internal/store"
	"github.com/alexraskin/s1m/internal/tui/searchview"
	"github.com/alexraskin/s1m/internal/tui/tree"
)

type mode int

const (
	modeBrowse mode = iota
	modeEditValue
	modeCreateName
	modeCreateType
	modeCreateValue
	modeConfirm
	modeSearchInput // typing a query
	modeSearchNav   // moving through results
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
	store    store.Store
	items    []store.Item
	index    map[string]int
	tree     tree.Model
	loaded   bool
	loading  bool
	fetching map[string]bool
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

type confirmation struct {
	prompt string
	action tea.Cmd
	color  colorRole
}

type colorRole int

const (
	roleNone colorRole = iota
	roleEdit
	roleCreate
	roleDelete
)

type Model struct {
	ctx      context.Context
	backends []*backend
	active   int

	mode     mode
	draft    store.Item
	typeIdx  int
	confirm  confirmation
	role     colorRole
	revealed bool
	shownKey string

	// pendingSelect is applied once the active backend finishes reloading.
	pendingSelect string

	search searchview.Model
	value  viewport.Model
	editor textarea.Model
	name   textinput.Model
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
		editor:         textarea.New(),
		name:           textinput.New(),
		search:         searchview.New(),
		help:           help.New(),
		keys:           defaultKeys(),
		writeClipboard: clipboard.WriteAll,
	}
	for _, s := range stores {
		m.backends = append(m.backends, &backend{
			store:    s,
			index:    map[string]int{},
			tree:     tree.New(),
			fetching: map[string]bool{},
		})
	}
	m.value.SoftWrap = true
	m.editor.ShowLineNumbers = false
	m.editor.Prompt = ""
	m.editor.CharLimit = 0
	m.name.Prompt = ""
	return m
}

func (m *Model) cur() *backend { return m.backends[m.active] }

func (m *Model) writer() (store.Writer, bool) {
	w, ok := m.cur().store.(store.Writer)
	return w, ok
}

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
	b.loading = true
	return loadCmd(m.ctx, idx, b.store)
}

// onSelect refreshes the preview and fetches the selected value if needed.
func (m *Model) onSelect() tea.Cmd {
	key := m.selectedKey()
	if key != m.shownKey {
		m.shownKey = key
		m.revealed = false
		m.value.GotoTop()
	}
	m.refreshPreview()

	it := m.selected()
	b := m.cur()
	if it == nil || it.Value != nil || b.fetching[it.Name] {
		return nil
	}
	b.fetching[it.Name] = true
	return fetchCmd(m.ctx, m.active, b.store, *it, false)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		return m, nil

	case itemsLoadedMsg:
		return m, m.handleItems(msg)

	case valueLoadedMsg:
		return m, m.handleValue(msg)

	case opDoneMsg:
		if msg.err != nil {
			m.setStatus(statusErr, "%v", msg.err)
		} else {
			m.setStatus(statusOK, "%s", msg.text)
		}
		m.pendingSelect = msg.selectName
		return m, m.reload(m.active)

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

func (m *Model) handleItems(msg itemsLoadedMsg) tea.Cmd {
	b := m.backends[msg.backend]
	b.loading = false
	if msg.err != nil {
		m.setStatus(statusErr, "%s: %v", b.store.Label(), msg.err)
		return nil
	}
	b.items = msg.items
	b.index = make(map[string]int, len(msg.items))
	for i, it := range msg.items {
		b.index[it.Name] = i
	}
	b.fetching = map[string]bool{}
	b.loaded = true
	if m.statusKind == statusInfo {
		m.status = "" // drop "Loading…"
	}
	b.tree.SetItems(b.names())
	if msg.backend == m.active && m.mode.searching() {
		m.search.SetNames(b.names())
	}
	if msg.backend == m.active && m.pendingSelect != "" {
		b.tree.Select(m.pendingSelect)
		m.pendingSelect = ""
	}
	if msg.backend != m.active {
		return nil
	}
	m.shownKey = "\x00" // force a preview refresh
	return m.onSelect()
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
	case modeEditValue, modeCreateValue:
		if msg.String() == "esc" {
			return m.finishValueEdit()
		}
		var cmd tea.Cmd
		m.editor, cmd = m.editor.Update(msg)
		return cmd

	case modeCreateName:
		switch msg.String() {
		case "esc":
			return m.cancel()
		case "enter":
			name := strings.TrimSpace(m.name.Value())
			if name == "" || strings.HasSuffix(name, "/") {
				m.setStatus(statusWarn, "Enter a parameter name")
				return nil
			}
			m.name.Blur()
			m.draft = store.Item{Kind: m.cur().store.Kind(), Name: name}
			m.typeIdx = 0
			m.mode = modeCreateType
			return nil
		}
		var cmd tea.Cmd
		m.name, cmd = m.name.Update(msg)
		return cmd

	case modeCreateType:
		w, _ := m.writer()
		types := w.Types()
		switch s := msg.String(); {
		case s == "esc":
			return m.cancel()
		case key.Matches(msg, m.keys.Down):
			m.typeIdx = min(m.typeIdx+1, len(types)-1)
		case key.Matches(msg, m.keys.Up):
			m.typeIdx = max(m.typeIdx-1, 0)
		case len(s) == 1 && s[0] >= '1' && int(s[0]-'1') < len(types):
			m.typeIdx = int(s[0] - '1')
			fallthrough
		case s == "enter":
			m.draft.Type = types[m.typeIdx]
			m.editor.Reset()
			m.mode = modeCreateValue
			return m.editor.Focus()
		}
		return nil

	case modeSearchInput:
		return m.handleSearchInputKey(msg)

	case modeSearchNav:
		return m.handleSearchNavKey(msg)

	case modeConfirm:
		m.mode = modeBrowse
		m.role = roleNone
		if s := msg.String(); s == "y" || s == "Y" {
			m.setStatus(statusInfo, "Working…")
			return m.confirm.action
		}
		m.setStatus(statusWarn, "Cancelled")
		return m.onSelect()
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
	case key.Matches(msg, k.Edit):
		return m.startEdit()
	case key.Matches(msg, k.Create):
		return m.startCreate()
	case key.Matches(msg, k.Delete):
		return m.startDelete()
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

func (m *Model) readOnly() bool {
	if _, ok := m.writer(); ok {
		return false
	}
	m.setStatus(statusWarn, "%s is read-only", m.cur().store.Label())
	return true
}

func (m *Model) startEdit() tea.Cmd {
	if m.readOnly() {
		return nil
	}
	it := m.selected()
	if it == nil || it.Value == nil {
		return nil
	}
	m.draft = *it
	m.editor.SetValue(*it.Value)
	m.mode = modeEditValue
	m.role = roleEdit
	m.setStatus(statusInfo, "Editing %s — esc to finish", it.Name)
	return m.editor.Focus()
}

func (m *Model) startCreate() tea.Cmd {
	if m.readOnly() {
		return nil
	}
	m.name.SetValue(m.cur().tree.CurrentDir())
	m.name.CursorEnd()
	m.mode = modeCreateName
	m.role = roleCreate
	m.setStatus(statusInfo, "New parameter — enter to continue, esc to cancel")
	return m.name.Focus()
}

func (m *Model) startDelete() tea.Cmd {
	if m.readOnly() {
		return nil
	}
	it := m.selected()
	if it == nil {
		return nil
	}
	w, _ := m.writer()
	name := it.Name
	m.askConfirm(fmt.Sprintf("Delete %s?", name), roleDelete, func() tea.Msg {
		if err := w.Delete(m.ctx, name); err != nil {
			return opDoneMsg{err: err}
		}
		return opDoneMsg{text: "Deleted " + name}
	})
	return nil
}

func (m *Model) finishValueEdit() tea.Cmd {
	v := m.editor.Value()
	m.editor.Blur()
	w, _ := m.writer()
	draft := m.draft
	draft.Value = &v

	if m.mode == modeEditValue {
		if m.draft.Value != nil && *m.draft.Value == v {
			return m.cancel()
		}
		m.askConfirm(fmt.Sprintf("Update %s?", draft.Name), roleEdit, func() tea.Msg {
			if err := w.Put(m.ctx, draft); err != nil {
				return opDoneMsg{err: err}
			}
			return opDoneMsg{text: fmt.Sprintf("Updated %s (%s)", draft.Name, draft.Type), selectName: draft.Name}
		})
		return nil
	}

	m.askConfirm(fmt.Sprintf("Create %s (%s)?", draft.Name, draft.Type), roleCreate, func() tea.Msg {
		if err := w.Put(m.ctx, draft); err != nil {
			return opDoneMsg{err: err}
		}
		return opDoneMsg{text: fmt.Sprintf("Created %s (%s)", draft.Name, draft.Type), selectName: draft.Name}
	})
	return nil
}

func (m *Model) askConfirm(prompt string, role colorRole, action tea.Cmd) {
	m.confirm = confirmation{prompt: prompt, action: action, color: role}
	m.mode = modeConfirm
	m.role = role
	m.setStatus(statusWarn, "%s (y/n)", prompt)
}

func (m *Model) cancel() tea.Cmd {
	m.mode = modeBrowse
	m.role = roleNone
	m.name.Blur()
	m.editor.Blur()
	m.setStatus(statusInfo, "")
	return m.onSelect()
}

func (m *Model) updateInputs(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch m.mode {
	case modeEditValue, modeCreateValue:
		m.editor, cmd = m.editor.Update(msg)
	case modeCreateName:
		m.name, cmd = m.name.Update(msg)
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
