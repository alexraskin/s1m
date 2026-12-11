package search

import (
	"fmt"
	"reflect"
	"testing"
)

var names = []string{
	"/app/prod/db/password",
	"/app/prod/db/host",
	"/app/staging/db/password",
	"/app/prod/api/key",
	"prod/payments/stripe",
	"github-token",
	"/shared/DbConfig",
}

func filtered(q string) []string {
	var out []string
	for _, m := range Filter(q, names) {
		out = append(out, names[m.Index])
	}
	return out
}

func TestOperators(t *testing.T) {
	tests := []struct {
		query string
		want  []string
	}{
		{"'stripe", []string{"prod/payments/stripe"}},
		{"^github", []string{"github-token"}},
		{"host$", []string{"/app/prod/db/host"}},
		{"^github-token$", []string{"github-token"}},
		{"^github-tok$", nil},
		{"'db !staging !prod", []string{"/shared/DbConfig"}},
		{"password !staging", []string{"/app/prod/db/password"}},
		{"'prod ^/app key$", []string{"/app/prod/api/key"}},
		{"nomatch", nil},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			if got := filtered(tt.query); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Filter(%q) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}

func TestEmptyQueryReturnsAllInOrder(t *testing.T) {
	for _, q := range []string{"", "   ", "! ' ^ $"} {
		if got := filtered(q); !reflect.DeepEqual(got, names) {
			t.Errorf("Filter(%q) = %v", q, got)
		}
	}
}

func TestSmartCase(t *testing.T) {
	if got := filtered("'dbconfig"); !reflect.DeepEqual(got, []string{"/shared/DbConfig"}) {
		t.Errorf("lowercase should be insensitive: %v", got)
	}
	if got := filtered("'dbConfig"); got != nil {
		t.Errorf("mixed case should be sensitive: %v", got)
	}
	if got := filtered("DbC"); !reflect.DeepEqual(got, []string{"/shared/DbConfig"}) {
		t.Errorf("fuzzy case-sensitive: %v", got)
	}
}

func TestFuzzyAndRanking(t *testing.T) {
	got := filtered("dbpass")
	want := []string{"/app/prod/db/password", "/app/staging/db/password"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Filter(dbpass) = %v", got)
	}

	// A contiguous, boundary-aligned match outranks a scattered one.
	ms := Filter("key", []string{"k-e-y-scattered", "/app/key"})
	if len(ms) != 2 || ms[0].Index != 1 {
		t.Fatalf("ranking: %+v", ms)
	}

	// Multiple terms: AND, any order.
	if got := filtered("'pass prod"); !reflect.DeepEqual(got, []string{"/app/prod/db/password"}) {
		t.Errorf("AND terms: %v", got)
	}
}

func TestPositions(t *testing.T) {
	ms := Filter("db pw", []string{"/x/db/pw"})
	if len(ms) != 1 {
		t.Fatal("no match")
	}
	if want := []int{3, 4, 6, 7}; !reflect.DeepEqual(ms[0].Positions, want) {
		t.Errorf("positions = %v, want %v", ms[0].Positions, want)
	}
	ms = Filter("^/x", []string{"/x/y"})
	if want := []int{0, 1}; !reflect.DeepEqual(ms[0].Positions, want) {
		t.Errorf("prefix positions = %v", ms[0].Positions)
	}
}

func BenchmarkFilter(b *testing.B) {
	big := make([]string, 5000)
	for i := range big {
		big[i] = fmt.Sprintf("/service-%d/env-%d/component/secret-key-%d", i%50, i%3, i)
	}
	b.ResetTimer()
	for range b.N {
		Filter("svc comp key", big)
	}
}
