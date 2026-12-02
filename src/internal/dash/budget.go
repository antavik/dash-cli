package dash

import (
	"bytes"
	"encoding/json"
	"math"
)

const maxTokens = 25000

// perCopyBudget is half of maxTokens because an MCP result carries the
// payload twice (text and structuredContent). The CLI uses it too.
const perCopyBudget = maxTokens / 2

// estimate approximates v's tokens as its compact JSON length / 4. It has its
// own encoder because render imports dash. A value that cannot be marshaled
// costs math.MaxInt, so it never fits.
func estimate(v any) int {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return math.MaxInt
	}
	return len(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))) / 4
}

// Truncate returns the longest prefix of items that fits in budget, stopping
// at the first item that does not fit, as the Python server does. kept is a
// sub-slice of items, so it encodes as [] rather than null when items does.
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
