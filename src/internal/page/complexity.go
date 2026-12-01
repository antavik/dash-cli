package page

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// ErrTooComplex is returned by ToMarkdown for a page whose conversion would
// cost the html-to-markdown converter too much time or memory. It bounds the
// converter's worst case: without it a page of a few hundred kilobytes can
// keep a request busy for minutes, and a 60-byte table can render as megabytes
// of Markdown.
var ErrTooComplex = errors.New("page is too complex to convert to Markdown")

// Limits of the complexity guard (security audit A-102, findings N1 and N6).
//
// N1, quadratic bracket scan: the commonmark unescaper (converter/escape.go,
// via internal/escape.IsImageOrLink, isImageOrLinkStartBracket) scans from
// every escaped '[' in prose to the next ']' or newline of the whole rendered
// output. A page of unmatched '[' costs O(n^2). The guard models that scan as
// a cost: every rendered byte after k unmatched prose '[' costs k times its
// weight in output bytes (4 for '<' and '>', which render as "&lt;" and
// "&gt;"; 2 for any other byte, which may gain a backslash), and every element
// costs 4k for the Markdown syntax it may add. A ']' anywhere in the rendered
// text, code included, closes every open '['. Unlike the library the model
// does not reset at newlines, which whitespace collapsing may remove.
//
// N6, table blow-up: the table plugin (plugin/table collectRows,
// calculateModifications, applyModifications, fillUpRows) materialises every
// cell a colspan or rowspan covers, inserts each one with slices.Insert (cost
// proportional to the row length) and pads every row to the widest one. A
// single <td colspan=2000 rowspan=2000> renders as megabytes. The guard
// clamps each span to maxSpan in the DOM, estimates each table's rendered
// cells (estimateTableCells) and insertion work, and limits the page totals.
//
// Every estimate over-counts what the converter does (no newline reset, no
// whitespace collapsing, rows counted with their largest rowspan and columns
// with every rowspan), so the guard fails safe: it may reject a page the
// converter could have handled, never the reverse. The limits sit far above
// real documentation pages.
const (
	// maxBracketScan bounds the modelled cost of the bracket scan, in bytes
	// scanned (about one second of converter time).
	maxBracketScan = 1 << 30
	// maxTableCells bounds the rendered table cells of a page.
	maxTableCells = 1 << 20
	// maxSpanWork bounds the work of inserting the cells spans cover: span
	// cells times the table's column count, summed over the page.
	maxSpanWork = 1 << 26
	// maxSpan is the largest colspan or rowspan the converter sees; larger
	// values are rewritten to it in the DOM.
	maxSpan = 1000
)

// complexityElementCost is the bracket cost weight of an element: the
// Markdown syntax it may add to the output.
const complexityElementCost = 4

// skippedByConverter reports whether the converter removes n and its subtree
// before it renders: the base plugin's removal set plus the img and template
// elements ToMarkdown registers.
func skippedByConverter(n *html.Node) bool {
	switch n.Data {
	case "head", "script", "style", "link", "meta", "iframe", "noscript",
		"input", "textarea", "img", "template":
		return true
	}
	return false
}

// isTableTag reports whether the table plugin treats an element named name
// as part of a table.
func isTableTag(name string) bool {
	switch name {
	case "table", "caption", "thead", "tbody", "tfoot", "tr", "td", "th":
		return true
	}
	return false
}

// checkComplexity walks n once and returns an error wrapping ErrTooComplex if
// converting n to Markdown would exceed the guard's limits (see maxBracketScan).
// It rewrites colspan and rowspan values above maxSpan to maxSpan, so the
// converter run afterwards sees the clamped values.
func checkComplexity(n *html.Node) error {
	var g complexityGuard
	return g.walk(n, false)
}

// complexityGuard holds the running totals of one checkComplexity walk.
type complexityGuard struct {
	open     uint64 // unmatched '[' in prose since the last ']'
	scan     uint64 // modelled bracket scan cost
	cells    uint64 // estimated rendered table cells
	spanWork uint64 // estimated span insertion work
}

var (
	errBracketScan = fmt.Errorf("%w: too many unmatched '[' before the rest of the page", ErrTooComplex)
	errTableCells  = fmt.Errorf("%w: tables have too many cells", ErrTooComplex)
	errSpanWork    = fmt.Errorf("%w: table cells span too many rows or columns", ErrTooComplex)
)

func (g *complexityGuard) walk(n *html.Node, code bool) error {
	switch n.Type {
	case html.DocumentNode:
	case html.TextNode:
		return g.text(n.Data, code)
	case html.ElementNode:
		if skippedByConverter(n) {
			return nil
		}
		if n.Namespace != "" && isTableTag(n.Data) {
			// The table plugin matches on the name alone, and the parser keeps
			// a <td> inside <svg> where no table structure bounds it.
			return fmt.Errorf("%w: <%s> in %s content", ErrTooComplex, n.Data, n.Namespace)
		}
		g.scan = satAdd(g.scan, satMul(complexityElementCost, g.open))
		if g.scan > maxBracketScan {
			return errBracketScan
		}
		if n.Data == "table" {
			cells, work := tableCost(n)
			g.cells = satAdd(g.cells, cells)
			g.spanWork = satAdd(g.spanWork, work)
			if g.cells > maxTableCells {
				return errTableCells
			}
			if g.spanWork > maxSpanWork {
				return errSpanWork
			}
		}
		code = code || n.Data == "pre" || n.Data == "code"
	default:
		// Comments are removed by the converter; doctypes are not rendered.
		return nil
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if err := g.walk(c, code); err != nil {
			return err
		}
	}
	return nil
}

// text adds the bracket cost of the rendered text s.
func (g *complexityGuard) text(s string, code bool) error {
	for i := 0; i < len(s); i++ {
		if g.open == 0 {
			// Nothing is open, so bytes cost nothing until the next prose '['.
			if code {
				return nil
			}
			j := strings.IndexByte(s[i:], '[')
			if j < 0 {
				return nil
			}
			i += j
		}
		var weight uint64 = 2
		switch s[i] {
		case '[':
			if !code {
				g.open++
			}
		case '<', '>':
			weight = 4
		}
		g.scan = satAdd(g.scan, satMul(weight, g.open))
		if s[i] == ']' {
			g.open = 0
		}
	}
	if g.scan > maxBracketScan {
		return errBracketScan
	}
	return nil
}

// estimateTableCells returns an upper bound on the number of cells the table
// plugin renders for table, the header row included. Spans above maxSpan are
// clamped in the DOM first.
func estimateTableCells(table *html.Node) int {
	cells, _ := tableCost(table)
	if cells > math.MaxInt {
		return math.MaxInt
	}
	return int(cells)
}

// tableCost estimates the cells the table plugin renders for table and the
// work of inserting the cells its spans cover. It clamps spans above maxSpan
// in the DOM. Nested tables are left to their own estimate: a table holding
// another table is not rendered as a table.
//
// The plugin renders one row per <tr> (the header row is the first <tr> of
// the <thead> or the parent of the first <th>; an empty one is added when
// there is none), each with every <td> and <th> under the row node, then
// inserts the cells each span covers, growing the table to the lowest row a
// rowspan reaches, and pads every row to the widest. So:
//
//	rows     = row nodes + largest rowspan
//	cols     = widest row (sum of its colspans) + sum of the colspans of every
//	           cell with rowspan > 1
//	cells    = rows * cols
//	spanWork = sum of (colspan * rowspan - 1) over the cells of every row, times cols
func tableCost(table *html.Node) (cells, spanWork uint64) {
	e := tableEstimate{maxRowspan: 1}
	root := e.children(table)
	if e.header == table {
		e.addRow(root)
	}
	rows := satAdd(e.rows, e.maxRowspan)
	cols := satAdd(e.maxCols, e.spanCols)
	return satMul(rows, cols), satMul(e.mods, cols)
}

// rowCells sums the cells of a subtree as the table plugin sees them.
type rowCells struct {
	cols     uint64 // sum of colspans
	spanCols uint64 // sum of colspans of cells with rowspan > 1
	mods     uint64 // sum of colspan*rowspan - 1: cells the spans add
}

func (r rowCells) add(o rowCells) rowCells {
	return rowCells{satAdd(r.cols, o.cols), satAdd(r.spanCols, o.spanCols), satAdd(r.mods, o.mods)}
}

// tableEstimate accumulates the rows of one table.
type tableEstimate struct {
	header     *html.Node // parent of the first <th>, a header row candidate
	rows       uint64
	maxRowspan uint64
	maxCols    uint64
	spanCols   uint64
	mods       uint64
}

func (e *tableEstimate) addRow(r rowCells) {
	e.rows = satAdd(e.rows, 1)
	e.maxCols = max(e.maxCols, r.cols)
	e.spanCols = satAdd(e.spanCols, r.spanCols)
	e.mods = satAdd(e.mods, r.mods)
}

// children returns the cells of n's subtree, excluding n itself, nested
// tables and what the converter removes.
func (e *tableEstimate) children(n *html.Node) rowCells {
	var sum rowCells
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || skippedByConverter(c) || c.Data == "table" {
			continue
		}
		sum = sum.add(e.visit(c))
	}
	return sum
}

func (e *tableEstimate) visit(n *html.Node) rowCells {
	isCell := n.Data == "td" || n.Data == "th"
	if n.Data == "th" && e.header == nil {
		e.header = n.Parent
	}
	sum := e.children(n)
	if isCell {
		colspan := uint64(clampSpan(n, "colspan")) //nolint:gosec // G115: clampSpan returns 1..maxSpan
		rowspan := uint64(clampSpan(n, "rowspan")) //nolint:gosec // G115: clampSpan returns 1..maxSpan
		sum.cols = satAdd(sum.cols, colspan)
		if rowspan > 1 {
			sum.spanCols = satAdd(sum.spanCols, colspan)
		}
		sum.mods = satAdd(sum.mods, colspan*rowspan-1)
		e.maxRowspan = max(e.maxRowspan, rowspan)
	}
	// The header candidate is a row even when it is not a <tr>; counting it
	// when the <thead> row wins instead only over-estimates.
	if n.Data == "tr" || n == e.header {
		e.addRow(sum)
	}
	return sum
}

// clampSpan reads the span attribute key of a cell the way the table plugin
// does (first attribute with that key, strconv.Atoi, 1 on error or below 1)
// and rewrites a value above maxSpan to maxSpan in the DOM.
func clampSpan(n *html.Node, key string) int {
	for i := range n.Attr {
		if n.Attr[i].Key != key {
			continue
		}
		v, err := strconv.Atoi(n.Attr[i].Val)
		if err != nil || v < 1 {
			return 1
		}
		if v > maxSpan {
			n.Attr[i].Val = strconv.Itoa(maxSpan)
			return maxSpan
		}
		return v
	}
	return 1
}

// satAdd returns a + b, or math.MaxUint64 on overflow.
func satAdd(a, b uint64) uint64 {
	s, carry := bits.Add64(a, b, 0)
	if carry != 0 {
		return math.MaxUint64
	}
	return s
}

// satMul returns a * b, or math.MaxUint64 on overflow.
func satMul(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	if hi != 0 {
		return math.MaxUint64
	}
	return lo
}
