package tree

import (
	"reflect"
	"testing"
)

func rowNames(m Model) []string {
	var out []string
	for _, r := range m.Rows() {
		out = append(out, r.Name)
	}
	return out
}

func TestBuildAndFlatten(t *testing.T) {
	m := New()
	m.SetHeight(20)
	m.SetItems([]string{"/path2/key1", "/path1/key2", "/path1/key1", "plain", "app/db/pass"})

	want := []string{"app", "db", "pass", "path1", "key1", "key2", "path2", "key1", "plain"}
	if got := rowNames(m); !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	r := m.Rows()[4]
	if r.Key != "/path1/key1" || r.Depth != 1 || r.Dir {
		t.Errorf("bad leaf row: %+v", r)
	}
	if p := m.Rows()[3].Path; p != "/path1/" {
		t.Errorf("dir path = %q", p)
	}
	if p := m.Rows()[1].Path; p != "app/db/" {
		t.Errorf("dir path without leading slash = %q", p)
	}
}

func TestLeafThatIsAlsoDir(t *testing.T) {
	m := New()
	m.SetHeight(20)
	m.SetItems([]string{"/a", "/a/b"})
	rows := m.Rows()
	if len(rows) != 2 || !rows[0].Dir || rows[0].Key != "/a" || rows[1].Key != "/a/b" {
		t.Fatalf("unexpected rows: %+v", rows)
	}
}

func TestCollapseExpand(t *testing.T) {
	m := New()
	m.SetHeight(20)
	m.SetItems([]string{"/a/x", "/a/y", "/b/z"})

	m.Toggle() // cursor on "a"
	if got := rowNames(m); !reflect.DeepEqual(got, []string{"a", "b", "z"}) {
		t.Fatalf("after collapse: %v", got)
	}
	m.Expand()
	if m.Len() != 5 {
		t.Fatalf("after expand: %v", rowNames(m))
	}

	m.Move(2) // "/a/y"
	m.Collapse()
	if r, _ := m.Selected(); r.Name != "a" {
		t.Fatalf("collapse on leaf should jump to parent, got %q", r.Name)
	}
}

func TestSetItemsKeepsSelection(t *testing.T) {
	m := New()
	m.SetHeight(20)
	m.SetItems([]string{"/a/x", "/a/y"})
	m.Move(2)
	m.SetItems([]string{"/0", "/a/x", "/a/y"})
	if m.SelectedKey() != "/a/y" {
		t.Fatalf("selection lost: %q", m.SelectedKey())
	}
}

func TestSelectExpandsParents(t *testing.T) {
	m := New()
	m.SetHeight(20)
	m.SetItems([]string{"/a/b/c", "/z"})
	m.Toggle() // collapse "a"
	if !m.Select("/a/b/c") || m.SelectedKey() != "/a/b/c" {
		t.Fatalf("select failed, at %q", m.SelectedKey())
	}
}

func TestCurrentDir(t *testing.T) {
	m := New()
	m.SetHeight(20)
	m.SetItems([]string{"/a/b"})
	if d := m.CurrentDir(); d != "/a/" {
		t.Errorf("on dir: %q", d)
	}
	m.Move(1)
	if d := m.CurrentDir(); d != "/a/" {
		t.Errorf("on leaf: %q", d)
	}
}

func TestScrollKeepsCursorVisible(t *testing.T) {
	m := New()
	m.SetHeight(2)
	m.SetItems([]string{"/1", "/2", "/3", "/4"})
	m.Bottom()
	if m.offset != 2 {
		t.Fatalf("offset = %d, want 2", m.offset)
	}
	m.Top()
	if m.offset != 0 {
		t.Fatalf("offset = %d, want 0", m.offset)
	}
}
