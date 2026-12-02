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
// cost the converter too much time or memory. Unguarded, a few hundred
// kilobytes can take minutes and a 60-byte table can render megabytes.
var ErrTooComplex = errors.New("page is too complex to convert to Markdown")

// Limits of the complexity guard, which models the
// ways the converter's cost grows faster than the page.
//
// N1, quadratic bracket scan: the commonmark unescaper (converter/escape.go,
// via internal/escape.IsImageOrLink, isImageOrLinkStartBracket) scans from
// every escaped prose '[' to the next ']' or newline of the whole output, so
// unmatched '[' cost O(n^2). In the model, every rendered byte after k open
// prose '[' costs k times its output weight (4 for '<' and '>', rendered as
// "&lt;" and "&gt;"; 2 for other bytes, which may gain a backslash), and
// every element costs elementCost*k for the syntax it may add. A ']' anywhere
// in rendered text, code included, closes every open '['. Unlike the library,
// the model does not reset at newlines, which whitespace collapsing may remove.
//
// N6, table blow-up: the table plugin materialises every cell a span covers,
// inserting each with slices.Insert, and pads every row to the widest, so one
// <td colspan=2000 rowspan=2000> renders megabytes. The guard clamps spans to
// maxSpan in the DOM and limits the page totals of tableCost's estimates.
//
// Nesting: a blockquote prefixes every line of its content with "> ", a list
// indents its items' lines by the marker width, and b, strong, em and i wrap
// every line in delimiters (a heading in inline content becomes a <strong>).
// Each level re-copies its content, so nesting multiplies the output without
// any '[' or table. The guard charges each element (as linesPerElement
// lines), table row and pre/code newline with the prefix width of its
// ancestor containers, and each text byte with one copy per container level
// (see nesting). It also limits container and element depth, because the
// pre-render passes walk every node's ancestors.
//
// Pre-render: the converter rewrites the DOM before rendering (merging
// adjacent bold and italic, turning inline headings into <strong>, moving
// list items), which can move shallow content deep into containers.
// ToMarkdown therefore detaches the root, so no pass reaches the rest of the
// document, and re-runs the guard after every pass (see recheckPriority).
//
// Every estimate over-counts, so the guard fails safe: it may reject a page
// the converter could handle, never the reverse. The limits sit far above
// real documentation pages.
const (
	// maxBracketScan bounds the modelled bracket scan in bytes scanned
	// (about one second of converter time).
	maxBracketScan = 1 << 30
	elementCost    = 4
	maxTableCells  = 1 << 20
	// maxSpanWork bounds span insertion work: cells spans cover times the
	// table's column count, summed over the page.
	maxSpanWork      = 1 << 26
	maxSpan          = 1000
	maxNestingOutput = 1 << 25 // modelled line prefix bytes
	maxNestingWork   = 1 << 30 // modelled copy work: prefixed lines, text bytes
	// maxNestingDepth bounds a node's container ancestors: blockquote, ul,
	// ol, li, b, strong, em, i and h1–h6.
	maxNestingDepth = 64
	// maxElementDepth bounds element depth, root included; pre-render pass
	// work is quadratic in it.
	maxElementDepth = 256
	// linesPerElement is the output lines charged per element: "t<pre></pre>"
	// renders 6 newlines, which 2 bytes per prefix column of 3 lines cover.
	linesPerElement = 3
	// tableExtraLines covers what a table renders besides its rows: the
	// header separator, a caption and the blank line around it.
	tableExtraLines = 3
	// delimiterWidth is "**" before and after each line of a bold or italic.
	delimiterWidth = 4
	// maxListMarker is the widest ordered list marker: a 20-character int64
	// ("-9223372036854775808") plus ". ".
	maxListMarker = 22
)

// skippedByConverter reports whether the converter removes n and its subtree
// before rendering: the base plugin's removal set (comments and the elements
// below) plus img and template, which ToMarkdown registers. ToMarkdown, the
// guard and ExtractSection share it to agree on what is never rendered.
func skippedByConverter(n *html.Node) bool {
	switch n.Type {
	case html.CommentNode:
		return true
	case html.ElementNode:
		switch n.Data {
		case "head", "script", "style", "link", "meta", "iframe", "noscript",
			"input", "textarea", "img", "template":
			return true
		}
	}
	return false
}

// isTableTag reports whether the table plugin treats elements named name as
// part of a table.
func isTableTag(name string) bool {
	switch name {
	case "table", "caption", "thead", "tbody", "tfoot", "tr", "td", "th":
		return true
	}
	return false
}

// checkComplexity walks n once and returns an error wrapping ErrTooComplex if
// converting n would exceed the guard's limits. It clamps colspan and rowspan
// values above maxSpan in the DOM, so the converter sees the clamped values.
func checkComplexity(n *html.Node) error {
	var g complexityGuard
	return g.walk(n, nesting{})
}

// complexityGuard holds the running totals of one checkComplexity walk.
type complexityGuard struct {
	open     uint64 // unmatched '[' in prose since the last ']'
	scan     uint64 // modelled bracket scan cost
	cells    uint64 // estimated rendered table cells
	spanWork uint64 // estimated span insertion work
	output   uint64 // modelled line prefix bytes
	work     uint64 // modelled line prefix copy work
	spans    spanRing
}

// nesting is a node's context in the walk.
type nesting struct {
	code   bool
	indent uint64 // sum of the per-line prefix widths of the ancestor containers
	levels uint64 // number of ancestor containers that add a prefix
	depth  uint64 // number of container ancestors (see maxNestingDepth)
	elems  uint64 // element depth: 1 for the root once walk has entered it
}

// inner returns the context of the children of element n in context s.
// Per-line prefix widths: blockquote "> " (2), ul "- " (2), ol the widest of
// its first and last number plus ". ", and delimiterWidth for bold, italic and
// headings (which become bold inside inline content). A list's width is
// charged to the list, not its li: the converter renders every child of a
// list as an item, moving stray content into the previous li or a new one.
func (s nesting) inner(n *html.Node) nesting {
	var width uint64
	switch n.Data {
	case "pre", "code":
		s.code = true
		return s
	case "blockquote", "ul":
		width = 2
	case "ol":
		width = olMarkerWidth(n)
	case "b", "strong", "em", "i", "h1", "h2", "h3", "h4", "h5", "h6":
		width = delimiterWidth
	case "li":
	default:
		return s
	}
	s.depth++
	if width > 0 {
		s.indent += width
		s.levels++
	}
	return s
}

// olMarkerWidth returns the marker width of ol: commonmark pads every number
// to the width of the last (start + items - 1) and indents by the width of
// the first. start is read as the plugin does (first start attribute,
// strconv.Atoi, 1 on error); items counts every child node, at least the
// items the plugin renders.
func olMarkerWidth(ol *html.Node) uint64 {
	start := 1
	for _, a := range ol.Attr {
		if a.Key == "start" {
			if v, err := strconv.Atoi(a.Val); err == nil {
				start = v
			}
			break
		}
	}
	items := 0
	for c := ol.FirstChild; c != nil; c = c.NextSibling {
		items++
	}
	if items > 0 && start > 0 && items-1 > math.MaxInt-start {
		// The library's start + items - 1 overflows to a negative number.
		return maxListMarker
	}
	last := start + max(items-1, 0)
	digits := max(len(strconv.Itoa(start)), len(strconv.Itoa(last)))
	return uint64(min(digits+2, maxListMarker))
}

var (
	errBracketScan  = fmt.Errorf("%w: too many unmatched '[' before the rest of the page", ErrTooComplex)
	errTableCells   = fmt.Errorf("%w: tables have too many cells", ErrTooComplex)
	errSpanWork     = fmt.Errorf("%w: table cells span too many rows or columns", ErrTooComplex)
	errNesting      = fmt.Errorf("%w: nested quotes, lists and emphasis multiply the output", ErrTooComplex)
	errNestingDepth = fmt.Errorf("%w: quotes, lists and emphasis are nested more than %d deep", ErrTooComplex, maxNestingDepth)
	errElementDepth = fmt.Errorf("%w: elements are nested more than %d deep", ErrTooComplex, maxElementDepth)
)

func (g *complexityGuard) walk(n *html.Node, s nesting) error {
	switch n.Type {
	case html.DocumentNode:
	case html.TextNode:
		if s.code && s.indent > 0 {
			// Each line of code gets the prefix; prose newlines collapse.
			if err := g.lines(uint64(strings.Count(n.Data, "\n")), s); err != nil { //nolint:gosec // G115: a count is >= 0
				return err
			}
		}
		if err := g.copies(n.Data, s); err != nil {
			return err
		}
		return g.text(n.Data, s.code)
	case html.ElementNode:
		if skippedByConverter(n) {
			return nil
		}
		if n.Namespace != "" && isTableTag(n.Data) {
			// The table plugin matches on the name alone, and the parser
			// keeps a <td> inside <svg>, where no table structure bounds it.
			return fmt.Errorf("%w: <%s> in %s content", ErrTooComplex, n.Data, n.Namespace)
		}
		s.elems++
		if s.elems > maxElementDepth {
			return errElementDepth
		}
		g.scan = satAdd(g.scan, satMul(elementCost, g.open))
		if g.scan > maxBracketScan {
			return errBracketScan
		}
		if err := g.lines(linesPerElement, s); err != nil {
			return err
		}
		if n.Data == "table" {
			if err := g.table(n, s); err != nil {
				return err
			}
		}
		s = s.inner(n)
		if s.depth > maxNestingDepth {
			return errNestingDepth
		}
	default:
		// Comments are removed by the converter; doctypes are not rendered.
		return nil
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if err := g.walk(c, s); err != nil {
			return err
		}
	}
	return nil
}

// lines charges k output lines in context s: each gets an s.indent-wide
// prefix (counted twice, for the newline and the markup an element may add)
// that each of the s.levels containers copies.
func (g *complexityGuard) lines(k uint64, s nesting) error {
	if k == 0 || s.indent == 0 {
		return nil
	}
	g.output = satAdd(g.output, satMul(k, 2*s.indent))
	g.work = satAdd(g.work, satMul(k, satMul(s.indent, s.levels)))
	if g.output > maxNestingOutput || g.work > maxNestingWork {
		return errNesting
	}
	return nil
}

// copies charges copying text t once per container level of s. A byte renders
// as at most 2 (with a backslash), '<' and '>' as 4 ("&lt;", "&gt;").
func (g *complexityGuard) copies(t string, s nesting) error {
	if s.levels == 0 {
		return nil
	}
	rendered := satMul(2, satAdd(uint64(len(t)), uint64(strings.Count(t, "<")+strings.Count(t, ">")))) //nolint:gosec // G115: lengths are >= 0
	g.work = satAdd(g.work, satMul(rendered, s.levels))
	if g.work > maxNestingWork {
		return errNesting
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

// table adds the cost of table n in context s. Every row it renders,
// including rows rowspans add, is a line with s's prefix.
func (g *complexityGuard) table(n *html.Node, s nesting) error {
	e := tableEstimate{spans: &g.spans}
	cells, work, rows := e.cost(n)
	if err := g.lines(satAdd(rows, tableExtraLines), s); err != nil {
		return err
	}
	g.cells = satAdd(g.cells, cells)
	g.spanWork = satAdd(g.spanWork, work)
	if g.cells > maxTableCells {
		return errTableCells
	}
	if g.spanWork > maxSpanWork {
		return errSpanWork
	}
	return nil
}

// estimateTableCells returns an upper bound on the cells the table plugin
// renders for table, header row included, after clamping spans in the DOM.
func estimateTableCells(table *html.Node) int {
	cells, _, _ := tableCost(table)
	if cells > math.MaxInt {
		return math.MaxInt
	}
	return int(cells)
}

// tableCost estimates the cells the table plugin renders for table, the work
// of inserting span-covered cells, and the rows rendered, clamping spans in
// the DOM. Nested tables get their own estimate: a table holding another
// table is not rendered as a table.
func tableCost(table *html.Node) (cells, spanWork, rows uint64) {
	var spans spanRing
	e := tableEstimate{spans: &spans}
	return e.cost(table)
}

// spanRing holds, for the next maxSpan rows, the change in the colspans that
// rowspans from earlier rows add to each row, indexed by row mod len.
type spanRing [maxSpan + 1]uint64

// tableEstimate follows the table plugin (plugin/table collectRows,
// calculateModifications, applyModifications, fillUpRows) over one table.
//
// The plugin numbers rows: 0 is the header row (the first <tr> of the first
// <thead>, else the parent of the first <th>, else an empty row), then every
// other <tr> in document order. A cell at column x of row y (its index among
// the row's cells) with colspan c and rowspan r inserts c-1 cells into row y
// and c into each of rows y+1..y+r-1, growing the table to y+r rows.
// Insertions are applied from the last row to the first, so a row gets its
// own colspan cells before earlier rows' rowspan cells; an insertion at
// column x first pads the row to x, and x < the sum of its row's colspans. So
// row y is at most
//
//	width(y) = maxCols + cover(y)
//
// cells wide, where maxCols is the largest colspan sum of a row and cover(y)
// the colspan sum of earlier rows' rowspan > 1 cells that reach y. Every row
// is padded to the widest, so:
//
//	rows     = max(number of rows, largest y + r), the header row included
//	cols     = maxCols + max over y of cover(y)
//	cells    = rows * cols
//	spanWork = cols * sum of (c*r - 1) over all cells
//
// spanWork is proportional to the insertion work: each inserted cell costs a
// slices.Insert and a pad of at most the row width, which never exceeds cols.
//
// cover is a running sum: a cell of row y adds c at row y+1 and removes it at
// row y+r <= y+maxSpan, so a ring of maxSpan+1 differences holds every
// pending change.
type tableEstimate struct {
	header   *html.Node // the header row node, or nil
	row      uint64     // index of the current row
	rowCols  uint64     // sum of the colspans of the current row
	maxCols  uint64
	maxEnd   uint64 // largest y + r of a cell
	mods     uint64 // sum of c*r - 1: the cells spans insert
	cover    uint64 // cover(row); wraps like the ring, but its value is a true sum
	maxCover uint64
	spans    *spanRing // zero outside cost
	used     bool      // a cell has rowspan > 1: spans holds changes
}

func (e *tableEstimate) cost(table *html.Node) (cells, spanWork, rows uint64) {
	e.header = headerRow(table)
	// Row 0: the header row, or the empty row the plugin adds.
	if e.header != nil {
		e.cells(e.header)
	}
	e.endRow()
	e.cells(table)
	e.endRow()
	// Past the last row only removals are pending, so the next row has the
	// largest cover left.
	e.startRow()
	if e.used {
		// Clear pending removals so the next table finds the ring zero.
		for y := e.row + 1; y <= e.maxEnd; y++ {
			e.spans[y%uint64(len(e.spans))] = 0
		}
	}
	rows = max(e.row, e.maxEnd)
	cols := satAdd(e.maxCols, e.maxCover)
	return satMul(rows, cols), satMul(e.mods, cols), rows
}

func (e *tableEstimate) startRow() {
	e.row++
	if e.used {
		slot := &e.spans[e.row%uint64(len(e.spans))]
		e.cover += *slot
		*slot = 0
		e.maxCover = max(e.maxCover, e.cover)
	}
}

func (e *tableEstimate) endRow() {
	e.maxCols = max(e.maxCols, e.rowCols)
	e.rowCols = 0
}

// cells adds the cells under n to the current row, starting a row at every
// <tr>. It skips nested tables, what the converter removes and the header
// row, which cost counts first as row 0. The parser puts every cell in a
// <tr>, and never nests a <tr> in a header row outside a nested table.
func (e *tableEstimate) cells(n *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || skippedByConverter(c) || c.Data == "table" || c == e.header {
			continue
		}
		switch c.Data {
		case "tr":
			e.startRow()
			e.cells(c)
			e.endRow()
			continue
		case "td", "th":
			e.cell(c)
		}
		e.cells(c)
	}
}

func (e *tableEstimate) cell(n *html.Node) {
	colspan := uint64(clampSpan(n, "colspan")) //nolint:gosec // G115: clampSpan returns 1..maxSpan
	rowspan := uint64(clampSpan(n, "rowspan")) //nolint:gosec // G115: clampSpan returns 1..maxSpan
	e.rowCols = satAdd(e.rowCols, colspan)
	e.mods = satAdd(e.mods, colspan*rowspan-1)
	e.maxEnd = max(e.maxEnd, satAdd(e.row, rowspan))
	if rowspan == 1 {
		return
	}
	e.used = true
	// Modular arithmetic: the ring may hold "negative" removals, and cover,
	// at most maxSpan times the cells of the page, never wraps.
	size := uint64(len(e.spans))
	e.spans[(e.row+1)%size] += colspan
	e.spans[(e.row+rowspan)%size] -= colspan
}

// headerRow returns the plugin's header row of table (see tableEstimate), or
// nil. Like cells, it skips nested tables and removed elements.
func headerRow(table *html.Node) *html.Node {
	if thead := findInTable(table, "thead"); thead != nil {
		if tr := findInTable(thead, "tr"); tr != nil {
			return tr
		}
	}
	if th := findInTable(table, "th"); th != nil {
		return th.Parent
	}
	return nil
}

// findInTable returns the first element named name under n in document
// order, skipping nested tables and what the converter removes, or nil.
func findInTable(n *html.Node, name string) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || skippedByConverter(c) || c.Data == "table" {
			continue
		}
		if c.Data == name {
			return c
		}
		if found := findInTable(c, name); found != nil {
			return found
		}
	}
	return nil
}

// clampSpan reads span attribute key of a cell as the table plugin does
// (first such attribute, strconv.Atoi, 1 on error or below 1) and rewrites a
// value above maxSpan to maxSpan in the DOM.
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
