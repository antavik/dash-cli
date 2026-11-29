package dash

import (
	"slices"
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// tok returns a string whose compact JSON encoding ("..." with the quotes)
// is exactly 4*n bytes long, so estimate(tok(n)) == n. tok(0) is "", whose
// JSON ("") is 2 bytes and estimates to 0 tokens.
func tok(n int) string {
	if n == 0 {
		return ""
	}
	return strings.Repeat("x", 4*n-2)
}

func TestMaxTokens(t *testing.T) {
	// Python's server uses the same 25,000-token limit (design §11).
	if maxTokens != 25000 {
		t.Errorf("maxTokens = %d, want 25000", maxTokens)
	}
	// An MCP result carries the payload twice, so each copy gets half.
	if perCopyBudget != 12500 {
		t.Errorf("perCopyBudget = %d, want 12500", perCopyBudget)
	}
}

func TestEstimate(t *testing.T) {
	docsetJSON := `{"name":"Go","identifier":"go","platform":"go","full_text_search":"enabled","notice":null}`

	tests := []struct {
		name string
		v    any
		want int
	}{
		// "ab" is 4 bytes.
		{name: "length of JSON divided by 4", v: "ab", want: 1},
		// "abcd" is 6 bytes.
		{name: "integer division rounds down", v: "abcd", want: 1},
		// "a" is 3 bytes; 4 with a trailing newline.
		{name: "no trailing newline counted", v: "a", want: 0},
		{name: "empty string", v: "", want: 0},
		// "<>" is 4 bytes; escaped as "\u003c\u003e" it would be 14.
		{name: "html escaping off", v: "<>", want: 1},
		// 8 bytes; escaped it would be 38.
		{name: "ampersand kept literal", v: "&&&&&&", want: 2},
		{name: "compact struct with null", v: dashapi.Docset{
			Name: "Go", Identifier: "go", Platform: "go", FullTextSearch: "enabled",
		}, want: len(docsetJSON) / 4},
		// [1,2,3] is 7 bytes; with spaces it would be 9.
		{name: "compact slice", v: []int{1, 2, 3}, want: 1},
		{name: "known-length item", v: tok(7), want: 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := estimate(tt.v); got != tt.want {
				t.Errorf("estimate(%#v) = %d, want %d", tt.v, got, tt.want)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		name          string
		items         []string
		budget        int
		wantKept      []string
		wantTruncated bool
	}{
		{
			name:     "nil items",
			items:    nil,
			budget:   100,
			wantKept: nil,
		},
		{
			name:     "zero items",
			items:    []string{},
			budget:   100,
			wantKept: nil,
		},
		{
			// The per-item sum is 6. The JSON of the whole list would be 28
			// bytes (7 tokens) because of the brackets and commas; Python sums
			// per item, so all three fit.
			name:     "exact fit counts per item",
			items:    []string{tok(2), tok(2), tok(2)},
			budget:   6,
			wantKept: []string{tok(2), tok(2), tok(2)},
		},
		{
			name:     "budget above the total",
			items:    []string{tok(1), tok(2)},
			budget:   1000,
			wantKept: []string{tok(1), tok(2)},
		},
		{
			name:          "one item over",
			items:         []string{tok(2), tok(2), tok(2)},
			budget:        5,
			wantKept:      []string{tok(2), tok(2)},
			wantTruncated: true,
		},
		{
			name:          "budget smaller than the first item",
			items:         []string{tok(3), tok(1)},
			budget:        2,
			wantKept:      nil,
			wantTruncated: true,
		},
		{
			// Python breaks at the first item that does not fit; a later,
			// smaller item is not kept.
			name:          "stops at the first item that does not fit",
			items:         []string{tok(2), tok(5), tok(1)},
			budget:        4,
			wantKept:      []string{tok(2)},
			wantTruncated: true,
		},
		{
			name:          "zero budget",
			items:         []string{tok(1), tok(1)},
			budget:        0,
			wantKept:      nil,
			wantTruncated: true,
		},
		{
			name:          "negative budget",
			items:         []string{tok(1)},
			budget:        -1,
			wantKept:      nil,
			wantTruncated: true,
		},
		{
			// estimate is 0 for these items, but a budget of zero or less
			// keeps nothing (as in Python, where every item costs at least 1).
			name:          "zero budget with zero-cost items",
			items:         []string{tok(0), tok(0)},
			budget:        0,
			wantKept:      nil,
			wantTruncated: true,
		},
		{
			name:     "zero-cost items fit a positive budget",
			items:    []string{tok(0), tok(0), tok(1)},
			budget:   1,
			wantKept: []string{tok(0), tok(0), tok(1)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kept, truncated := Truncate(tt.items, tt.budget)
			if !slices.Equal(kept, tt.wantKept) {
				t.Errorf("Truncate kept %d items %q, want %d items %q", len(kept), kept, len(tt.wantKept), tt.wantKept)
			}
			if truncated != tt.wantTruncated {
				t.Errorf("Truncate truncated = %v, want %v", truncated, tt.wantTruncated)
			}
			// A list field built from kept must encode as [], not null.
			if tt.items != nil && kept == nil {
				t.Errorf("Truncate kept nil for a non-nil input; want a non-nil (possibly empty) slice")
			}
		})
	}
}

func TestTruncateDocsets(t *testing.T) {
	// The generic works on the real list type: each docset is costed by its
	// own compact JSON, as Service does for the list budget.
	d := dashapi.Docset{Name: "Go", Identifier: "go", Platform: "go", FullTextSearch: "enabled"}
	per := estimate(d)
	if per <= 0 {
		t.Fatalf("estimate(docset) = %d, want > 0", per)
	}
	items := []dashapi.Docset{d, d, d, d}

	kept, truncated := Truncate(items, 3*per)
	if len(kept) != 3 || !truncated {
		t.Errorf("Truncate(4 docsets, 3*%d) = %d kept, truncated %v; want 3 kept, truncated true", per, len(kept), truncated)
	}
	if !slices.Equal(kept, items[:len(kept)]) {
		t.Errorf("Truncate kept %v, want a prefix of the input", kept)
	}
}
