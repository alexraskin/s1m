// Package search filters names with fzf's matcher and extended syntax:
//
//	foo bar   all terms must match (fuzzy)
//	'exact    substring match
//	^prefix   prefix match
//	suffix$   suffix match
//	!term     exclude names containing term
//
// A term containing an uppercase letter is case-sensitive (smart-case).
package search

import (
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/junegunn/fzf/src/algo"
	"github.com/junegunn/fzf/src/util"
)

func init() {
	// The "path" scheme gives extra weight to matches right after "/".
	algo.Init("path")
}

type Match struct {
	Index     int   // index into the names passed to Filter
	Score     int   // higher is better
	Positions []int // matched rune offsets, ascending, for highlighting
}

type term struct {
	text          []rune
	fn            algo.Algo
	negate        bool
	caseSensitive bool
}

func parse(query string) []term {
	var terms []term
	for _, f := range strings.Fields(query) {
		t := term{fn: algo.FuzzyMatchV2}
		if strings.HasPrefix(f, "!") {
			t.negate = true
			t.fn = algo.ExactMatchNaive
			f = f[1:]
		}
		switch {
		case strings.HasPrefix(f, "'"):
			t.fn = algo.ExactMatchNaive
			f = f[1:]
		case strings.HasPrefix(f, "^") && strings.HasSuffix(f, "$") && len(f) > 1:
			t.fn = algo.EqualMatch
			f = f[1 : len(f)-1]
		case strings.HasPrefix(f, "^"):
			t.fn = algo.PrefixMatch
			f = f[1:]
		case strings.HasSuffix(f, "$"):
			t.fn = algo.SuffixMatch
			f = f[:len(f)-1]
		}
		if f == "" {
			continue
		}
		t.caseSensitive = strings.IndexFunc(f, unicode.IsUpper) >= 0
		if !t.caseSensitive {
			f = strings.ToLower(f)
		}
		t.text = algo.NormalizeRunes([]rune(f))
		terms = append(terms, t)
	}
	return terms
}

// Sizes match fzf's own per-matcher slab.
var slabs = sync.Pool{New: func() any { return util.MakeSlab(100*1024, 2048) }}

// Filter returns the names matching query, best first. Ties keep input order.
func Filter(query string, names []string) []Match {
	terms := parse(query)
	slab := slabs.Get().(*util.Slab)
	defer slabs.Put(slab)

	out := make([]Match, 0, len(names))
	for i, name := range names {
		if m, ok := matchAll(terms, name, slab); ok {
			m.Index = i
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Score > out[b].Score })
	return out
}

func matchAll(terms []term, name string, slab *util.Slab) (Match, bool) {
	var m Match
	chars := util.ToChars([]byte(name))
	for _, t := range terms {
		res, pos := t.fn(t.caseSensitive, true, true, &chars, t.text, !t.negate, slab)
		if t.negate {
			if res.Start >= 0 {
				return Match{}, false
			}
			continue
		}
		if res.Start < 0 {
			return Match{}, false
		}
		m.Score += res.Score
		if pos != nil {
			m.Positions = append(m.Positions, *pos...)
		} else {
			for p := res.Start; p < res.End; p++ {
				m.Positions = append(m.Positions, p)
			}
		}
	}
	slices.Sort(m.Positions)
	m.Positions = slices.Compact(m.Positions)
	return m, true
}
