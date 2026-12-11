// Package tree renders slash-separated names as a collapsible tree.
package tree

import (
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type node struct {
	name     string
	path     string // dir path with trailing slash, e.g. "/a/b/"
	key      string // full item name, "" for a pure directory
	children []*node
}

func (n *node) isDir() bool { return len(n.children) > 0 }

// Row is one visible line of the tree.
type Row struct {
	Name     string
	Key      string // item name, "" for a pure directory
	Path     string // dir path for directories
	Depth    int
	Dir      bool
	Expanded bool
}

type Model struct {
	root      *node
	rows      []Row
	collapsed map[string]bool
	cursor    int
	offset    int
	height    int
}

var (
	dirStyle    = lipgloss.NewStyle().Foreground(lipgloss.BrightBlue).Bold(true)
	cursorStyle = lipgloss.NewStyle().Reverse(true)
	dimCursor   = lipgloss.NewStyle().Underline(true)
)

func New() Model {
	return Model{root: &node{}, collapsed: map[string]bool{}, height: 1}
}

func build(names []string) *node {
	root := &node{}
	byPath := map[string]*node{} // dir path -> node, so wide levels stay O(1)
	for _, name := range names {
		prefix := ""
		if strings.HasPrefix(name, "/") {
			prefix = "/"
		}
		var parts []string
		for _, p := range strings.Split(name, "/") {
			if p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) == 0 { // e.g. "/": nothing to nest under
			root.children = append(root.children, &node{name: name, key: name})
			continue
		}
		cur := root
		for i, part := range parts {
			path := prefix + strings.Join(parts[:i+1], "/") + "/"
			child := byPath[path]
			if child == nil {
				child = &node{name: part, path: path}
				byPath[path] = child
				cur.children = append(cur.children, child)
			}
			if i == len(parts)-1 {
				claimLeaf(cur, child, name, name == prefix+strings.Join(parts, "/"))
			}
			cur = child
		}
	}
	sortTree(root)
	return root
}

// claimLeaf makes child, under parent, the entry for name. Names that differ
// only in empty segments ("a/b", "a//b", "a/b/") share a path, so one keeps
// the short label (the one with no empty segments, when there is one) and
// each other gets its own leaf labelled with its full name.
func claimLeaf(parent, child *node, name string, canonical bool) {
	switch {
	case child.key == "" || child.key == name:
		child.key = name
	case canonical:
		parent.children = append(parent.children, &node{name: child.key, key: child.key})
		child.key = name
	default:
		parent.children = append(parent.children, &node{name: name, key: name})
	}
}

func sortTree(n *node) {
	sort.Slice(n.children, func(i, j int) bool { return n.children[i].name < n.children[j].name })
	for _, c := range n.children {
		sortTree(c)
	}
}

func (m *Model) flatten() {
	m.rows = m.rows[:0]
	var walk func(n *node, depth int)
	walk = func(n *node, depth int) {
		for _, c := range n.children {
			expanded := c.isDir() && !m.collapsed[c.path]
			m.rows = append(m.rows, Row{
				Name: c.name, Key: c.key, Path: c.path,
				Depth: depth, Dir: c.isDir(), Expanded: expanded,
			})
			if expanded {
				walk(c, depth+1)
			}
		}
	}
	walk(m.root, 0)
}

// SetItems rebuilds the tree, keeping the cursor on the same entry if it still exists.
func (m *Model) SetItems(names []string) {
	prev, hadPrev := m.Selected()
	m.root = build(names)
	m.flatten()
	m.cursor = 0
	if hadPrev {
		for i, r := range m.rows {
			if (prev.Key != "" && r.Key == prev.Key) || (prev.Key == "" && r.Path == prev.Path) {
				m.cursor = i
				break
			}
		}
	}
	m.clamp()
}

func (m *Model) SetHeight(h int) {
	m.height = max(h, 1)
	m.clamp()
}

func (m Model) Len() int { return len(m.rows) }

func (m Model) Rows() []Row { return m.rows }

func (m Model) Selected() (Row, bool) {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return Row{}, false
	}
	return m.rows[m.cursor], true
}

// SelectedKey returns the item name under the cursor, or "".
func (m Model) SelectedKey() string {
	r, _ := m.Selected()
	return r.Key
}

func (m *Model) Move(delta int) {
	m.cursor += delta
	m.clamp()
}

func (m *Model) Top()             { m.cursor = 0; m.clamp() }
func (m *Model) Bottom()          { m.cursor = len(m.rows) - 1; m.clamp() }
func (m *Model) HalfPage(dir int) { m.Move(dir * max(m.height/2, 1)) }

// Toggle expands or collapses the directory under the cursor.
func (m *Model) Toggle() {
	r, ok := m.Selected()
	if !ok || !r.Dir {
		return
	}
	m.collapsed[r.Path] = r.Expanded
	m.flatten()
	m.clamp()
}

func (m *Model) Expand() {
	if r, ok := m.Selected(); ok && r.Dir && !r.Expanded {
		m.Toggle()
	}
}

// Collapse collapses the directory under the cursor, or jumps to the parent directory.
func (m *Model) Collapse() {
	r, ok := m.Selected()
	if !ok {
		return
	}
	if r.Dir && r.Expanded {
		m.Toggle()
		return
	}
	for i := m.cursor - 1; i >= 0; i-- {
		if m.rows[i].Depth < r.Depth {
			m.cursor = i
			m.clamp()
			return
		}
	}
}

// Select moves the cursor to the item with the given name, expanding its parents.
func (m *Model) Select(key string) bool {
	var path []*node
	var find func(n *node) bool
	find = func(n *node) bool {
		for _, c := range n.children {
			path = append(path, c)
			if c.key == key || find(c) {
				return true
			}
			path = path[:len(path)-1]
		}
		return false
	}
	if !find(m.root) {
		return false
	}
	for _, n := range path[:len(path)-1] {
		delete(m.collapsed, n.path)
	}
	m.flatten()
	for i, r := range m.rows {
		if r.Key == key {
			m.cursor = i
			m.clamp()
			return true
		}
	}
	return false
}

func (m *Model) clamp() {
	m.cursor = min(max(m.cursor, 0), max(len(m.rows)-1, 0))
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+m.height {
		m.offset = m.cursor - m.height + 1
	}
	m.offset = min(m.offset, max(len(m.rows)-m.height, 0))
	m.offset = max(m.offset, 0)
}

// View renders the visible rows, each truncated to width.
func (m Model) View(width int, focused bool) string {
	end := min(m.offset+m.height, len(m.rows))
	lines := make([]string, 0, end-m.offset)
	for i := m.offset; i < end; i++ {
		r := m.rows[i]
		indent := strings.Repeat("  ", r.Depth)
		var label string
		switch {
		case r.Dir && r.Expanded:
			label = dirStyle.Render("▾ " + r.Name)
		case r.Dir:
			label = dirStyle.Render("▸ " + r.Name)
		default:
			label = "  " + r.Name
		}
		line := ansi.Truncate(indent+label, width, "…")
		if i == m.cursor {
			plain := ansi.Strip(line)
			plain += strings.Repeat(" ", max(width-ansi.StringWidth(plain), 0))
			if focused {
				line = cursorStyle.Render(plain)
			} else {
				line = dimCursor.Render(plain)
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
