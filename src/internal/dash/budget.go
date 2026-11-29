package dash

import (
	"bytes"
	"encoding/json"
	"math"
)

// maxTokens is the response budget, the same 25,000-token limit the Python
// server uses (design §11).
const maxTokens = 25000

// perCopyBudget is the budget of one copy of a result. An MCP result carries
// the payload twice (text block and structuredContent), so each copy gets
// half of maxTokens; the CLI uses the same limit (design §11).
const perCopyBudget = maxTokens / 2

// estimate is the token estimate of v: the length of its compact JSON, with
// HTML escaping off and no trailing newline, divided by 4. It is an
// estimate, not a guarantee. budget.go keeps its own encoder because render
// imports dash. A value that cannot be marshaled costs math.MaxInt, so it
// never fits a budget.
func estimate(v any) int {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return math.MaxInt
	}
	return len(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))) / 4
}

// Truncate returns the longest prefix of items whose sum of per-item
// estimates is within budget, counted the way the Python server does: it
// stops at the first item that does not fit. truncated reports whether any
// item was dropped. A budget of zero or less keeps nothing. kept is a
// sub-slice of items, so it is non-nil whenever items is, and a list
// field built from it encodes as [] rather than null.
func Truncate[T any](items []T, budget int) (kept []T, truncated bool) {
	used := 0
	for i, item := range items {
		// Compared against the remainder so a huge cost cannot overflow.
		cost := estimate(item)
		if budget <= 0 || cost > budget-used {
			return items[:i], true
		}
		used += cost
	}
	return items, false
}
