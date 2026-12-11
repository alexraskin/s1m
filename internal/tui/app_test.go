package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/aws/smithy-go"
	"github.com/charmbracelet/x/ansi"

	"github.com/alexraskin/s1m/internal/store"
)

type fakeStore struct {
	kind   store.Kind
	items  []store.Item
	values map[string]string // lazily returned by Value
	errs   map[string]error  // returned by Value instead of a value

	mu    sync.Mutex
	reads map[string]int // Value calls by item name
}

func (f *fakeStore) Kind() store.Kind { return f.kind }
func (f *fakeStore) Label() string    { return string(f.kind) }
func (f *fakeStore) List(_ context.Context, page func([]store.Item) error) error {
	return page(append([]store.Item(nil), f.items...))
}

func (f *fakeStore) readsOf(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads[name]
}

func (f *fakeStore) Value(_ context.Context, it store.Item) (string, error) {
	f.mu.Lock()
	if f.reads == nil {
		f.reads = map[string]int{}
	}
	f.reads[it.Name]++
	f.mu.Unlock()
	if err, ok := f.errs[it.Name]; ok {
		return "", err
	}
	if v, ok := f.values[it.Name]; ok {
		return v, nil
	}
	if it.Value != nil {
		return *it.Value, nil
	}
	return "", errors.New("no value")
}

func strp(s string) *string { return &s }

func newFakes() (*fakeStore, *fakeStore) {
	ssm := &fakeStore{
		kind: store.KindSSM,
		items: []store.Item{
			{Kind: store.KindSSM, Name: "/app/db/host", Type: "String"},
			{Kind: store.KindSSM, Name: "/app/db/password", Type: "SecureString", Sensitive: true},
		},
		values: map[string]string{"/app/db/host": "db.local", "/app/db/password": "hunter2"},
	}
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
		case itemsPageMsg, valueLoadedMsg, tagsLoadedMsg, copiedMsg:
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

const testRegion = "us-east-1"

// newModel starts in testRegion with stores. Any other region gets no-op stores.
func newModel(stores ...store.Store) *Model {
	return New(context.Background(), Options{
		Region: testRegion,
		Stores: func(region string) []store.Store {
			if region == testRegion {
				return stores
			}
			out := make([]store.Store, len(stores))
			for i, s := range stores {
				out[i] = &fakeStore{kind: s.Kind()}
			}
			return out
		},
	})
}

func setup(t *testing.T) (*Model, *fakeStore, *fakeStore, *[]string) {
	t.Helper()
	ssm, sm := newFakes()
	m := newModel(ssm, sm)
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

func TestSwitchBackendLazy(t *testing.T) {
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
	if it == nil || it.Value != nil {
		t.Fatalf("secret should not be fetched on select: %+v", it)
	}
	press(t, m, "v")
	if it.Value == nil || *it.Value != `{"token":"abc"}` {
		t.Fatalf("value not fetched on reveal: %+v", it)
	}
	if !strings.Contains(m.value.GetContent(), "\n  \"token\"") {
		t.Fatalf("JSON not pretty-printed: %q", m.value.GetContent())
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
	m.Update(valueLoadedMsg{readRef: m.readOf(*m.cur().item("prod/api")), value: "late"})
	if got := m.value.GetContent(); strings.Contains(got, "late") {
		t.Fatalf("stale value rendered: %q", got)
	}
	if v := m.backends[1].item("prod/api").Value; v != nil {
		t.Fatalf("a secret that is not revealed should not be cached, got %q", *v)
	}
}

func TestViewFitsWindow(t *testing.T) {
	sizes := [][2]int{
		{120, 30}, {80, 24}, {60, 15},
		{60, infoHeight + minValueH + 3}, {60, infoHeight + minValueH + 2}, // info pane boundary
		{32, 10},
		{minWidth, minHeight}, {minWidth - 1, minHeight}, {minWidth, minHeight - 1}, {3, 1},
	}
	modes := map[string]func(m *Model){
		"browse":    func(*Model) {},
		"full help": func(m *Model) { press(t, m, "?") },
		"search":    func(m *Model) { press(t, m, "/") },
		"results":   func(m *Model) { press(t, m, "/", "enter") },
		"region":    func(m *Model) { press(t, m, "R") },
	}
	for name, enter := range modes {
		m, _, _, _ := setup(t)
		enter(m)
		m.setStatus(statusErr, "%s", strings.Repeat("a long error message ", 10))
		for _, size := range sizes {
			w, h := size[0], size[1]
			m.Update(tea.WindowSizeMsg{Width: w, Height: h})
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) > h {
				t.Errorf("%s %dx%d: %d lines", name, w, h, len(lines))
			}
			for i, l := range lines {
				if lw := ansi.StringWidth(l); lw > w {
					t.Errorf("%s %dx%d: line %d is %d wide: %q", name, w, h, i, lw, ansi.Strip(l))
				}
			}
		}
	}
}

func TestSmallTerminalLayout(t *testing.T) {
	m, _, _, _ := setup(t)
	view := func(w, h int) string {
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		return ansi.Strip(m.View().Content)
	}
	if v := view(60, infoHeight+minValueH+3); !strings.Contains(v, "Info") {
		t.Fatalf("info pane should show at the boundary:\n%s", v)
	}
	if v := view(60, infoHeight+minValueH+2); strings.Contains(v, "Info") || !strings.Contains(v, "Value") {
		t.Fatalf("below the boundary only the value pane should show:\n%s", v)
	}
	if v := view(32, 10); !strings.Contains(v, "Value") || !strings.Contains(v, "s1m") {
		t.Fatalf("32x10 should still show the panes:\n%s", v)
	}
	if v := view(minWidth-1, minHeight); !strings.Contains(v, "s1m needs") {
		t.Fatalf("too-small notice missing:\n%s", v)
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
	m, _, _, clip := setup(t)
	press(t, m, "/")
	if m.mode != modeSearchInput || m.search.Shown() != 2 {
		t.Fatalf("mode=%v shown=%d", m.mode, m.search.Shown())
	}

	// Letters go to the query, never to commands (r would reload).
	typeText(t, m, "dpassr")
	if m.mode != modeSearchInput || m.cur().loading {
		t.Fatalf("command fired while typing: mode=%v loading=%v", m.mode, m.cur().loading)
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
	if it := m.selected(); it.Value != nil {
		t.Fatal("selected secret should not be fetched before reveal")
	}
}

func TestBrowsingDoesNotReadSecrets(t *testing.T) {
	m, ssm, sm, _ := setup(t)
	press(t, m, "G", "k", "j", "g", "G")
	press(t, m, "tab", "G", "g", "tab")
	press(t, m, "/")
	typeText(t, m, "pass")
	press(t, m, "enter", "esc")
	pickRegion(t, m, "eu-west-1")
	pickRegion(t, m, testRegion)

	if n := ssm.readsOf("/app/db/password") + sm.readsOf("prod/api"); n != 0 {
		t.Fatalf("browsing read %d sensitive values", n)
	}
	if ssm.readsOf("/app/db/host") == 0 {
		t.Fatal("plain values should still load on select")
	}
	for _, b := range m.regions[testRegion] {
		for _, it := range b.items {
			if it.Sensitive && it.Value != nil {
				t.Fatalf("%s holds a value after browsing", it.Name)
			}
		}
	}
}

func TestRevealFetchesHideReleases(t *testing.T) {
	m, ssm, _, _ := setup(t)
	press(t, m, "G", "v")
	it := m.cur().item("/app/db/password")
	if ssm.readsOf(it.Name) != 1 || m.value.GetContent() != "hunter2" {
		t.Fatalf("reads=%d content=%q", ssm.readsOf(it.Name), m.value.GetContent())
	}
	press(t, m, "v")
	if it.Value != nil || !strings.Contains(m.value.GetContent(), mask) {
		t.Fatalf("hide should mask and release: value=%v content=%q", it.Value, m.value.GetContent())
	}
	press(t, m, "v")
	if ssm.readsOf(it.Name) != 2 || m.value.GetContent() != "hunter2" {
		t.Fatalf("second reveal: reads=%d content=%q", ssm.readsOf(it.Name), m.value.GetContent())
	}
	press(t, m, "k")
	if it.Value != nil {
		t.Fatal("leaving a revealed item should release its value")
	}
}

func TestCopySensitiveWithoutReveal(t *testing.T) {
	m, ssm, _, clip := setup(t)
	press(t, m, "G", "c")
	it := m.cur().item("/app/db/password")
	if strings.Join(*clip, ",") != "hunter2" || ssm.readsOf(it.Name) != 1 {
		t.Fatalf("clip=%v reads=%d", *clip, ssm.readsOf(it.Name))
	}
	if it.Value != nil || !strings.Contains(m.value.GetContent(), mask) {
		t.Fatalf("copy should not cache or reveal: value=%v content=%q", it.Value, m.value.GetContent())
	}
}

func TestRegionSwitchReleasesRevealed(t *testing.T) {
	m, ssm, _, _ := setup(t)
	press(t, m, "G", "v")
	it := m.cur().item("/app/db/password")
	if it.Value == nil {
		t.Fatal("reveal should fetch")
	}
	pickRegion(t, m, "eu-west-1")
	if it.Value != nil {
		t.Fatal("switching region should release the revealed value")
	}
	pickRegion(t, m, testRegion)
	if m.revealed || !strings.Contains(m.value.GetContent(), mask) || ssm.readsOf(it.Name) != 1 {
		t.Fatalf("revealed=%v reads=%d content=%q", m.revealed, ssm.readsOf(it.Name), m.value.GetContent())
	}
}

func TestLateRevealReplyDropped(t *testing.T) {
	m, _, _, _ := setup(t)
	press(t, m, "G")
	// Reveal, then hide before the reply lands.
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	press(t, m, "v")
	drive(t, m, cmd)
	if v := m.cur().item("/app/db/password").Value; v != nil {
		t.Fatalf("reply after hide was cached: %q", *v)
	}
	if !strings.Contains(m.value.GetContent(), mask) {
		t.Fatalf("content = %q", m.value.GetContent())
	}
}

func valueText(m *Model) string { return ansi.Strip(m.value.GetContent()) }

func TestRevealErrorShownInPane(t *testing.T) {
	m, ssm, _, _ := setup(t)
	ssm.errs = map[string]error{"/app/db/password": &smithy.GenericAPIError{Code: "AccessDeniedException"}}
	press(t, m, "G", "v")
	m.setStatus(statusInfo, "something else")
	if got := valueText(m); !strings.Contains(got, "unavailable: AccessDeniedException") || strings.Contains(got, "loading") {
		t.Fatalf("value pane = %q", got)
	}

	// v retries rather than hiding.
	delete(ssm.errs, "/app/db/password")
	press(t, m, "v")
	if m.value.GetContent() != "hunter2" || ssm.readsOf("/app/db/password") != 2 {
		t.Fatalf("retry: content=%q reads=%d", m.value.GetContent(), ssm.readsOf("/app/db/password"))
	}
}

func TestPlainValueErrorShownInPane(t *testing.T) {
	m, ssm, _, _ := setup(t)
	ssm.errs = map[string]error{"/app/db/host": &smithy.GenericAPIError{Code: "AccessDeniedException"}}
	press(t, m, "G", "k") // /app/db/host
	if got := valueText(m); !strings.Contains(got, "unavailable: AccessDeniedException") {
		t.Fatalf("value pane = %q", got)
	}
	press(t, m, "j", "k")
	if n := ssm.readsOf("/app/db/host"); n != 1 {
		t.Fatalf("reselecting should not refetch a failed value, reads=%d", n)
	}
	delete(ssm.errs, "/app/db/host")
	press(t, m, "v")
	if m.value.GetContent() != "db.local" {
		t.Fatalf("retry: %q", m.value.GetContent())
	}
}

func TestBinarySecretShownInPane(t *testing.T) {
	m, _, sm, _ := setup(t)
	sm.errs = map[string]error{"prod/api": store.ErrBinarySecret}
	press(t, m, "tab", "G", "v")
	m.setStatus(statusOK, "Copied something")
	if got := valueText(m); !strings.Contains(got, "binary secret") || strings.Contains(got, "loading") {
		t.Fatalf("value pane = %q", got)
	}
}

// gatedStore lists one page per item. After the first page, each page waits
// for a value on release, so tests can observe a load part-way through.
type gatedStore struct {
	names   []string
	release chan struct{}
}

func (g *gatedStore) Kind() store.Kind { return store.KindSecretsManager }
func (g *gatedStore) Label() string    { return "gated" }
func (g *gatedStore) Value(context.Context, store.Item) (string, error) {
	return "v", nil
}

func (g *gatedStore) List(ctx context.Context, page func([]store.Item) error) error {
	for i, n := range g.names {
		if i > 0 {
			select {
			case <-g.release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := page([]store.Item{{Name: n, Sensitive: true}}); err != nil {
			return err
		}
	}
	return nil
}

func nextPage(t *testing.T, c tea.Cmd) itemsPageMsg {
	t.Helper()
	msg, ok := runQuick(c).(itemsPageMsg)
	if !ok {
		t.Fatal("expected a page")
	}
	return msg
}

func TestFirstLoadStreams(t *testing.T) {
	g := &gatedStore{names: []string{"b/two", "a/one"}, release: make(chan struct{})}
	m := newModel(g)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	_, next := m.Update(nextPage(t, m.Init()))
	b := m.cur()
	if b.loaded || !b.loading || len(b.items) != 1 || b.item("b/two") == nil {
		t.Fatalf("first page not shown: loaded=%v loading=%v items=%+v", b.loaded, b.loading, b.items)
	}
	if !strings.Contains(m.header(), "(1…)") {
		t.Fatalf("header should show progress: %q", m.header())
	}

	close(g.release)
	drive(t, m, next)
	if !b.loaded || b.loading || len(b.items) != 2 || b.items[0].Name != "a/one" {
		t.Fatalf("final listing wrong: loaded=%v items=%+v", b.loaded, b.items)
	}
}

func TestReloadSwapsWhenComplete(t *testing.T) {
	g := &gatedStore{names: []string{"x"}, release: make(chan struct{})}
	m := newModel(g)
	drive(t, m, m.Init())

	g.names = []string{"y", "z"}
	_, next := m.Update(nextPage(t, m.reload(0)))
	b := m.cur()
	if len(b.items) != 1 || b.item("x") == nil || len(b.incoming) != 1 {
		t.Fatalf("reload should build off-screen: items=%+v incoming=%+v", b.items, b.incoming)
	}

	close(g.release)
	drive(t, m, next)
	if len(b.items) != 2 || b.item("x") != nil || b.incoming != nil {
		t.Fatalf("reload not swapped in: %+v", b.items)
	}
}

func TestSupersededLoadIsDropped(t *testing.T) {
	m, _, _, _ := setup(t)
	stale := m.reload(0)
	fresh := m.reload(0) // cancels the first load
	for {
		msg := nextPage(t, stale)
		m.Update(msg)
		if msg.done {
			break
		}
		stale = nextPageCmd(msg.region, msg.backend, msg.gen, msg.stream)
	}
	if m.statusKind == statusErr || !m.cur().loading {
		t.Fatalf("stale load leaked into state: status=%q loading=%v", m.status, m.cur().loading)
	}
	drive(t, m, fresh)
	if b := m.cur(); b.loading || len(b.items) != 2 {
		t.Fatalf("fresh load did not finish: %+v", b.items)
	}
}

func TestValueScrolls(t *testing.T) {
	m, _, sm, _ := setup(t)
	var long []string
	for i := range 100 {
		long = append(long, fmt.Sprintf("line %d", i))
	}
	sm.values["prod/api"] = strings.Join(long, "\n")
	sm.items[0].Sensitive = false
	press(t, m, "tab", "G")
	if m.value.YOffset() != 0 || !strings.Contains(m.valuePane(m.dims()), "0% (J/K)") {
		t.Fatalf("long value should start at top with a scroll hint: offset=%d", m.value.YOffset())
	}
	press(t, m, "J", "J")
	if m.value.YOffset() != 2 || m.selectedKey() != "prod/api" {
		t.Fatalf("J should scroll the value, not the tree: offset=%d selected=%q", m.value.YOffset(), m.selectedKey())
	}
	press(t, m, "K")
	if m.value.YOffset() != 1 {
		t.Fatalf("K: offset=%d", m.value.YOffset())
	}

	// Also while moving through search results.
	press(t, m, "/", "enter")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	drive(t, m, cmd)
	if m.mode != modeSearchNav || m.value.YOffset() <= 1 {
		t.Fatalf("ctrl+f in search: mode=%v offset=%d", m.mode, m.value.YOffset())
	}
}

// reloadWith selects name and captures a read of it from the current listing, then reloads
// after applying change to the fake store. It returns the pre-reload read.
func reloadWith(t *testing.T, m *Model, name string, change func()) readRef {
	t.Helper()
	m.cur().tree.Select(name)
	drive(t, m, m.onSelect())
	old := m.readOf(*m.cur().item(name))
	change()
	press(t, m, "r")
	if m.cur().epoch == old.epoch {
		t.Fatal("reload should start a new snapshot")
	}
	return old
}

func TestOldValueReplyAfterReloadDropped(t *testing.T) {
	m, ssm, _, _ := setup(t)
	old := reloadWith(t, m, "/app/db/host", func() { ssm.values["/app/db/host"] = "db2.local" })
	it := m.cur().item("/app/db/host")
	if it.Value == nil || *it.Value != "db2.local" {
		t.Fatalf("reload should fetch the new value: %+v", it)
	}

	m.cur().fetching[it.Name] = true // a newer read is in flight
	m.Update(valueLoadedMsg{readRef: old, value: "db.local"})
	if *it.Value != "db2.local" || m.value.GetContent() != "db2.local" {
		t.Fatalf("old reply overwrote the new value: %q / %q", *it.Value, m.value.GetContent())
	}
	if !m.cur().fetching[it.Name] {
		t.Fatal("old reply cleared the newer in-flight flag")
	}
}

func TestOldCopyReplyAfterReloadNotCopied(t *testing.T) {
	m, ssm, _, clip := setup(t)
	press(t, m, "G")
	old := reloadWith(t, m, "/app/db/password", func() { ssm.values["/app/db/password"] = "rotated" })
	_, cmd := m.Update(valueLoadedMsg{readRef: old, value: "hunter2", copyAfter: true})
	drive(t, m, cmd)
	if len(*clip) != 0 {
		t.Fatalf("pre-reload value copied: %v", *clip)
	}
	if m.statusKind != statusWarn || !strings.Contains(m.status, "copy again") {
		t.Fatalf("status = %q", m.status)
	}
	press(t, m, "c")
	if strings.Join(*clip, ",") != "rotated" {
		t.Fatalf("clipboard = %v", *clip)
	}
}

func TestOldTagsReplyAfterReloadDropped(t *testing.T) {
	ssm, sm := newFakes()
	ts := &taggedStore{fakeStore: ssm, tags: map[string]map[string]string{
		"/app/db/host": {"env": "old"},
	}}
	m := newModel(ts, sm)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	drive(t, m, m.Init())

	old := reloadWith(t, m, "/app/db/host", func() { ts.tags["/app/db/host"] = map[string]string{"env": "new"} })
	it := m.cur().item("/app/db/host")
	if it.Tags["env"] != "new" {
		t.Fatalf("reload should fetch new tags: %v", it.Tags)
	}
	m.cur().fetchingTags[it.Name] = true
	m.Update(tagsLoadedMsg{readRef: old, tags: map[string]string{"env": "old"}})
	if it.Tags["env"] != "new" || !m.cur().fetchingTags[it.Name] {
		t.Fatalf("old tags reply leaked: tags=%v inflight=%v", it.Tags, m.cur().fetchingTags[it.Name])
	}
}

type taggedStore struct {
	*fakeStore
	tags  map[string]map[string]string
	err   error
	calls int
}

func (s *taggedStore) Tags(_ context.Context, it store.Item) (map[string]string, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	if t, ok := s.tags[it.Name]; ok {
		return t, nil
	}
	return map[string]string{}, nil
}

func infoText(m *Model) string { return ansi.Strip(m.infoPane(m.dims())) }

func TestTagsShownInInfo(t *testing.T) {
	ssm, sm := newFakes()
	ts := &taggedStore{fakeStore: ssm, tags: map[string]map[string]string{
		"/app/db/password": {"team": "core", "env": "prod"},
	}}
	sm.items[0].Tags = map[string]string{"owner": "api"} // from the listing
	m := newModel(ts, sm)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	drive(t, m, m.Init())

	press(t, m, "G") // /app/db/password
	if got := infoText(m); !strings.Contains(got, "env=prod, team=core") {
		t.Fatalf("lazy tags not shown sorted:\n%s", got)
	}
	press(t, m, "k") // /app/db/host has no tags
	if got := infoText(m); !strings.Contains(got, "none") {
		t.Fatalf("untagged item should say none:\n%s", got)
	}
	press(t, m, "j")
	if ts.calls != 2 {
		t.Fatalf("tags should be fetched once per item, got %d calls", ts.calls)
	}

	press(t, m, "tab", "G")
	if got := infoText(m); !strings.Contains(got, "owner=api") {
		t.Fatalf("listed tags not shown:\n%s", got)
	}
}

func TestTagsErrorStaysInInfo(t *testing.T) {
	ssm, sm := newFakes()
	ts := &taggedStore{fakeStore: ssm, err: &smithy.GenericAPIError{Code: "AccessDeniedException"}}
	m := newModel(ts, sm)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	drive(t, m, m.Init())

	press(t, m, "G")
	if got := infoText(m); !strings.Contains(got, "unavailable: AccessDeniedException") {
		t.Fatalf("tag error not shown:\n%s", got)
	}
	if m.statusKind == statusErr {
		t.Fatalf("tag errors should not take over the status line: %q", m.status)
	}
	press(t, m, "k", "j")
	if ts.calls != 2 {
		t.Fatalf("failed lookups should not retry on every selection, got %d calls", ts.calls)
	}
}

// regional returns a model whose stores come from byRegion, recording each
// region the factory is asked for.
func regional(t *testing.T, start string, byRegion map[string][]store.Store) (*Model, *[]string) {
	t.Helper()
	var calls []string
	m := New(context.Background(), Options{
		Region: start,
		Stores: func(region string) []store.Store {
			calls = append(calls, region)
			if s, ok := byRegion[region]; ok {
				return s
			}
			return []store.Store{&fakeStore{kind: store.KindSSM}}
		},
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return m, &calls
}

func oneItem(name string) *fakeStore {
	return &fakeStore{kind: store.KindSSM, items: []store.Item{{Kind: store.KindSSM, Name: name, Value: strp("v")}}}
}

func pickRegion(t *testing.T, m *Model, region string) {
	t.Helper()
	press(t, m, "R")
	if m.mode != modeRegion {
		t.Fatalf("R should open the region picker, mode=%v", m.mode)
	}
	typeText(t, m, region)
	press(t, m, "enter")
}

func TestRegionShownInHeader(t *testing.T) {
	m, _, _, _ := setup(t)
	if h := ansi.Strip(m.header()); !strings.Contains(h, testRegion) {
		t.Fatalf("header should show the region: %q", h)
	}
	if v := m.View(); !strings.Contains(v.WindowTitle, testRegion) {
		t.Fatalf("window title should show the region: %q", v.WindowTitle)
	}
	m.profile = "prod"
	for _, w := range []int{120, 60, 30} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		if got := ansi.StringWidth(m.header()); got > w {
			t.Errorf("width %d: header is %d wide", w, got)
		}
	}
}

func TestSwitchRegion(t *testing.T) {
	m, calls := regional(t, "us-east-1", map[string][]store.Store{
		"us-east-1": {oneItem("/east")},
		"eu-west-1": {oneItem("/west")},
	})
	drive(t, m, m.Init())

	pickRegion(t, m, "eu-west-1")
	if m.mode != modeBrowse || m.region != "eu-west-1" {
		t.Fatalf("mode=%v region=%q", m.mode, m.region)
	}
	if !m.cur().loaded || m.cur().item("/west") == nil {
		t.Fatalf("new region not loaded: %+v", m.cur().items)
	}
	if h := ansi.Strip(m.header()); !strings.Contains(h, "eu-west-1") {
		t.Fatalf("header not updated: %q", h)
	}

	pickRegion(t, m, "us-east-1")
	if m.cur().item("/east") == nil || m.cur().loading {
		t.Fatalf("cached region should show at once: loading=%v items=%+v", m.cur().loading, m.cur().items)
	}
	if strings.Join(*calls, ",") != "us-east-1,eu-west-1" {
		t.Fatalf("stores should be built once per region, got %v", *calls)
	}
}

func TestRegionPickerFuzzyAndCancel(t *testing.T) {
	m, _, _, _ := setup(t)
	press(t, m, "R")
	typeText(t, m, "southeast7")
	if m.regionP.Selected() != "ap-southeast-7" {
		t.Fatalf("fuzzy match = %q", m.regionP.Selected())
	}
	press(t, m, "esc")
	if m.mode != modeBrowse || m.region != testRegion {
		t.Fatalf("esc should cancel: mode=%v region=%q", m.mode, m.region)
	}

	pickRegion(t, m, "nope")
	if m.mode != modeRegion || m.statusKind != statusWarn {
		t.Fatalf("invalid region should keep the picker open: mode=%v status=%q", m.mode, m.status)
	}
}

func TestOldRegionPageDoesNotLeak(t *testing.T) {
	g := &gatedStore{names: []string{"/old"}, release: make(chan struct{})}
	m, _ := regional(t, "us-east-1", map[string][]store.Store{
		"us-east-1": {g},
		"eu-west-1": {oneItem("/west")},
	})
	late := nextPage(t, m.Init())

	pickRegion(t, m, "eu-west-1")
	m.Update(late)
	if b := m.cur(); len(b.items) != 1 || b.item("/west") == nil {
		t.Fatalf("old region's page leaked into the new one: %+v", b.items)
	}
	if b := m.regions["us-east-1"][0]; b.item("/old") == nil {
		t.Fatalf("old region should still get its own page: %+v", b.items)
	}
}

func TestNoRegionOpensPicker(t *testing.T) {
	m, _ := regional(t, "", nil)
	drive(t, m, m.Init())
	if m.mode != modeRegion {
		t.Fatalf("picker should open without a region, mode=%v", m.mode)
	}
	if h := ansi.Strip(m.header()); !strings.Contains(h, "no region") {
		t.Fatalf("header = %q", h)
	}
}

func TestPasteIntoSearchUpdatesPreview(t *testing.T) {
	m, _, _, _ := setup(t)
	press(t, m, "/")
	if m.shownKey != "/app/db/host" {
		t.Fatalf("search should start on the first match, shown=%q", m.shownKey)
	}
	_, cmd := m.Update(tea.PasteMsg{Content: "pass"})
	drive(t, m, cmd)
	if m.search.Selected() != "/app/db/password" {
		t.Fatalf("paste should refilter, selected=%q", m.search.Selected())
	}
	if m.shownKey != "/app/db/password" {
		t.Fatalf("preview still on %q", m.shownKey)
	}
	if info := infoText(m); !strings.Contains(info, "/app/db/password") {
		t.Fatalf("info pane not updated: %q", info)
	}
	if !strings.Contains(m.value.GetContent(), mask) {
		t.Fatalf("value pane not updated: %q", m.value.GetContent())
	}
}
