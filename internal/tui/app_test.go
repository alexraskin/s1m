package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/alexraskin/s1m/internal/store"
)

type fakeStore struct {
	kind   store.Kind
	items  []store.Item
	values map[string]string // lazily returned by Value
	puts   []store.Item
	dels   []string
}

func (f *fakeStore) Kind() store.Kind { return f.kind }
func (f *fakeStore) Label() string    { return string(f.kind) }
func (f *fakeStore) List(context.Context) ([]store.Item, error) {
	return append([]store.Item(nil), f.items...), nil
}

func (f *fakeStore) Value(_ context.Context, it store.Item) (string, error) {
	if v, ok := f.values[it.Name]; ok {
		return v, nil
	}
	if it.Value != nil {
		return *it.Value, nil
	}
	return "", errors.New("no value")
}

type fakeWriter struct{ *fakeStore }

func (f fakeWriter) Put(_ context.Context, it store.Item) error {
	f.puts = append(f.puts, it)
	return nil
}

func (f fakeWriter) Delete(_ context.Context, name string) error {
	f.dels = append(f.dels, name)
	return nil
}
func (f fakeWriter) Types() []string { return []string{"String", "SecureString"} }

func strp(s string) *string { return &s }

func newFakes() (fakeWriter, *fakeStore) {
	ssm := fakeWriter{&fakeStore{kind: store.KindSSM, items: []store.Item{
		{Kind: store.KindSSM, Name: "/app/db/host", Value: strp("db.local"), Type: "String"},
		{Kind: store.KindSSM, Name: "/app/db/password", Value: strp("hunter2"), Type: "SecureString", Sensitive: true},
	}}}
	sm := &fakeStore{
		kind: store.KindSecretsManager,
		items: []store.Item{
			{Kind: store.KindSecretsManager, Name: "prod/api", Sensitive: true},
		},
		values: map[string]string{"prod/api": `{"token":"abc"}`},
	}
	return ssm, sm
}

// drive runs a command and feeds every resulting message back into the model,
// like the Bubble Tea runtime would (minus terminal-only commands).
func drive(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := runQuick(c).(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case itemsLoadedMsg, valueLoadedMsg, opDoneMsg, copiedMsg:
			_, next := m.Update(msg)
			queue = append(queue, next)
		}
	}
}

// runQuick runs a command, giving up on slow ones (cursor blink timers).
func runQuick(c tea.Cmd) tea.Msg {
	ch := make(chan tea.Msg, 1)
	go func() { ch <- c() }()
	select {
	case msg := <-ch:
		return msg
	case <-time.After(50 * time.Millisecond):
		return nil
	}
}

func press(t *testing.T, m *Model, keys ...string) {
	t.Helper()
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		default:
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		_, cmd := m.Update(msg)
		drive(t, m, cmd)
	}
}

func setup(t *testing.T) (*Model, fakeWriter, *fakeStore, *[]string) {
	t.Helper()
	ssm, sm := newFakes()
	m := New(context.Background(), []store.Store{ssm, sm}, 0)
	var clip []string
	m.writeClipboard = func(s string) error { clip = append(clip, s); return nil }
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	drive(t, m, m.Init())
	return m, ssm, sm, &clip
}

func TestBrowseMasksAndReveals(t *testing.T) {
	m, _, _, _ := setup(t)
	press(t, m, "G") // /app/db/password
	if m.selectedKey() != "/app/db/password" {
		t.Fatalf("selected %q", m.selectedKey())
	}
	if !strings.Contains(m.value.GetContent(), mask) {
		t.Fatalf("secure value not masked: %q", m.value.GetContent())
	}
	press(t, m, "v")
	if m.value.GetContent() != "hunter2" {
		t.Fatalf("reveal failed: %q", m.value.GetContent())
	}
	press(t, m, "k")
	press(t, m, "j")
	if !strings.Contains(m.value.GetContent(), mask) {
		t.Fatal("reveal should reset when selection changes")
	}
}

func TestCopy(t *testing.T) {
	m, _, _, clip := setup(t)
	press(t, m, "G", "c", "y")
	if want := []string{"hunter2", "/app/db/password"}; strings.Join(*clip, ",") != strings.Join(want, ",") {
		t.Fatalf("clipboard = %v", *clip)
	}
}

func TestEditFlow(t *testing.T) {
	m, ssm, _, _ := setup(t)
	press(t, m, "G", "i")
	if m.mode != modeEditValue {
		t.Fatalf("mode = %v", m.mode)
	}
	m.editor.SetValue("new-pass")
	press(t, m, "esc")
	if m.mode != modeConfirm {
		t.Fatalf("expected confirm, got %v", m.mode)
	}
	press(t, m, "y")
	if len(ssm.puts) != 1 || *ssm.puts[0].Value != "new-pass" || ssm.puts[0].Type != "SecureString" {
		t.Fatalf("puts = %+v", ssm.puts)
	}
	if m.mode != modeBrowse || m.statusKind != statusOK {
		t.Fatalf("mode=%v status=%q", m.mode, m.status)
	}
}

func TestEditUnchangedSkipsConfirm(t *testing.T) {
	m, ssm, _, _ := setup(t)
	press(t, m, "G", "i", "esc")
	if m.mode != modeBrowse || len(ssm.puts) != 0 {
		t.Fatalf("mode=%v puts=%v", m.mode, ssm.puts)
	}
}

func TestCreateFlow(t *testing.T) {
	m, ssm, _, _ := setup(t)
	press(t, m, "G", "o")
	if m.name.Value() != "/app/db/" {
		t.Fatalf("prefilled name = %q", m.name.Value())
	}
	m.name.SetValue("/app/db/user")
	press(t, m, "enter", "2") // SecureString
	if m.mode != modeCreateValue {
		t.Fatalf("mode = %v", m.mode)
	}
	m.editor.SetValue("admin")
	press(t, m, "esc", "y")
	if len(ssm.puts) != 1 || ssm.puts[0].Name != "/app/db/user" || ssm.puts[0].Type != "SecureString" {
		t.Fatalf("puts = %+v", ssm.puts)
	}
}

func TestDeleteCancel(t *testing.T) {
	m, ssm, _, _ := setup(t)
	press(t, m, "G", "d", "n")
	if len(ssm.dels) != 0 || m.mode != modeBrowse {
		t.Fatalf("dels=%v mode=%v", ssm.dels, m.mode)
	}
	press(t, m, "d", "y")
	if len(ssm.dels) != 1 || ssm.dels[0] != "/app/db/password" {
		t.Fatalf("dels=%v", ssm.dels)
	}
}

func TestSwitchBackendLazyAndReadOnly(t *testing.T) {
	m, _, _, clip := setup(t)
	if m.backends[1].loaded {
		t.Fatal("second backend should load lazily")
	}
	press(t, m, "tab")
	if !m.backends[1].loaded || m.selectedKey() != "" {
		t.Fatalf("loaded=%v selected=%q", m.backends[1].loaded, m.selectedKey())
	}
	press(t, m, "G")
	it := m.selected()
	if it == nil || it.Value == nil || *it.Value != `{"token":"abc"}` {
		t.Fatalf("value not fetched on select: %+v", it)
	}
	press(t, m, "v")
	if !strings.Contains(m.value.GetContent(), "\n  \"token\"") {
		t.Fatalf("JSON not pretty-printed: %q", m.value.GetContent())
	}
	for _, k := range []string{"i", "o", "d"} {
		press(t, m, k)
		if m.mode != modeBrowse || !strings.Contains(m.status, "read-only") {
			t.Fatalf("%s: mode=%v status=%q", k, m.mode, m.status)
		}
	}
	press(t, m, "c")
	if (*clip)[len(*clip)-1] != `{"token":"abc"}` {
		t.Fatalf("copy should use raw value, got %v", *clip)
	}
}

func TestStaleValueDoesNotClobberPreview(t *testing.T) {
	m, _, _, _ := setup(t)
	press(t, m, "tab")
	// Value arrives for a secret that is no longer shown.
	m.shownKey = "other"
	m.Update(valueLoadedMsg{backend: 1, name: "prod/api", value: "late"})
	if got := m.value.GetContent(); strings.Contains(got, "late") {
		t.Fatalf("stale value rendered: %q", got)
	}
	if v := m.backends[1].item("prod/api").Value; v == nil || *v != "late" {
		t.Fatal("value should still be cached")
	}
}

func TestViewFitsWindow(t *testing.T) {
	m, _, _, _ := setup(t)
	for _, size := range [][2]int{{120, 30}, {80, 24}, {60, 15}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		content := m.View().Content
		lines := strings.Split(content, "\n")
		if len(lines) > size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
	}
}

func typeText(t *testing.T, m *Model, s string) {
	t.Helper()
	for _, r := range s {
		_, cmd := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		drive(t, m, cmd)
	}
}

func TestSearchFlow(t *testing.T) {
	m, ssm, _, clip := setup(t)
	press(t, m, "/")
	if m.mode != modeSearchInput || m.search.Shown() != 2 {
		t.Fatalf("mode=%v shown=%d", m.mode, m.search.Shown())
	}

	// Letters go to the query, never to commands (d would delete, q would quit).
	typeText(t, m, "dpass")
	if m.mode != modeSearchInput || len(ssm.dels) != 0 {
		t.Fatalf("command fired while typing: mode=%v dels=%v", m.mode, ssm.dels)
	}
	if m.search.Shown() != 1 || m.selectedKey() != "/app/db/password" {
		t.Fatalf("shown=%d selected=%q", m.search.Shown(), m.selectedKey())
	}
	if !strings.Contains(m.leftPane(m.dims()), "ssm 1/2") {
		t.Error("title should show match counts")
	}

	press(t, m, "esc")
	if m.mode != modeSearchNav {
		t.Fatalf("esc should switch to results, mode=%v", m.mode)
	}
	press(t, m, "c")
	if (*clip)[len(*clip)-1] != "hunter2" {
		t.Fatalf("copy from results: %v", *clip)
	}

	press(t, m, "esc")
	if m.mode != modeBrowse || m.search.Input.Value() != "" {
		t.Fatalf("mode=%v query=%q", m.mode, m.search.Input.Value())
	}
	if m.selectedKey() != "/app/db/password" {
		t.Fatalf("tree should land on the match, got %q", m.selectedKey())
	}
}

func TestSearchSwitchBackendRequeries(t *testing.T) {
	m, _, _, _ := setup(t)
	press(t, m, "/")
	typeText(t, m, "api")
	if m.search.Shown() != 0 {
		t.Fatalf("SSM should have no match, shown=%d", m.search.Shown())
	}
	press(t, m, "tab")
	if m.mode != modeSearchInput || m.search.Shown() != 1 || m.selectedKey() != "prod/api" {
		t.Fatalf("mode=%v shown=%d selected=%q", m.mode, m.search.Shown(), m.selectedKey())
	}
	if it := m.selected(); it.Value == nil {
		t.Fatal("selected secret should be fetched")
	}
}
