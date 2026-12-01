package page

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// Audit A-102 (N1, N6): ToMarkdown must refuse pages that would make the
// html-to-markdown converter run in quadratic time or allocate without bound.
// The guard checkComplexity walks the DOM once, before the converter runs.
//
// Safety rule for these tests: an attack input is only ever given to
// ToMarkdown after checkComplexity, on a separate parse, has rejected it
// (requireTooComplex), or after the guard has clamped it to a size the
// converter handles quickly. Nothing here asserts wall-clock time.
//
// Cost thresholds used in the comments: bracket cost > 1<<30 (1,073,741,824),
// table cells > 1<<20 (1,048,576), table span work > 1<<26 (67,108,864).

func brackets(n int) string { return strings.Repeat("[", n) }

// guardBody runs checkComplexity on the <body> of src.
func guardBody(t *testing.T, src string) error {
	t.Helper()
	return checkComplexity(testBody(t, src))
}

// requireTooComplex stops the test unless the guard rejects src, so the
// converter is never run on an attack the guard lets through.
func requireTooComplex(t *testing.T, src string) {
	t.Helper()
	if err := guardBody(t, src); !errors.Is(err, ErrTooComplex) {
		t.Fatalf("checkComplexity() = %v, want ErrTooComplex; not running the converter on this input", err)
	}
}

func TestCheckComplexityBrackets(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want error // nil or ErrTooComplex
	}{
		{
			// The audit repro: 128 KiB of '[' in one paragraph. Each escaped
			// '[' scans to the end: cost ~ n^2 = 1.7e10.
			name: "128 KiB of unmatched [ in one paragraph",
			src:  "<p>" + brackets(128<<10) + "</p>",
			want: ErrTooComplex,
		},
		{
			// open = 20000; code bytes still pay: 65536 * 2 * 20000 = 2.6e9.
			name: "inline code after the brackets does not hide its bytes",
			src:  "<p>" + brackets(20000) + "<code>" + strings.Repeat("a", 1<<16) + "</code></p>",
			want: ErrTooComplex,
		},
		{
			// The ']' is in a removed element, so it never reaches the output
			// and does not close anything: 65536 * 2 * 20000 = 2.6e9.
			name: "] inside noscript does not reset",
			src:  "<p>" + brackets(20000) + "<noscript>]</noscript>" + strings.Repeat("a", 1<<16) + "</p>",
			want: ErrTooComplex,
		},
		{
			name: "] inside textarea does not reset",
			src:  "<p>" + brackets(20000) + "<textarea>]</textarea>" + strings.Repeat("a", 1<<16) + "</p>",
			want: ErrTooComplex,
		},
		{
			// No reset at newlines: 20000 open, then 65536 * 2 * 20000 = 2.6e9.
			name: "newline does not reset",
			src:  "<p>" + brackets(20000) + "\n<span>" + strings.Repeat("a", 1<<16) + "</span></p>",
			want: ErrTooComplex,
		},
		{
			// Each element costs 4 * open: 16384 * 4 * 20000 = 1.3e9.
			name: "empty elements after the brackets pay",
			src:  "<p>" + brackets(20000) + strings.Repeat("<span></span>", 16384) + "</p>",
			want: ErrTooComplex,
		},
		{
			// '<' weighs 4: ~1e8 for the brackets + 40000 * 4 * 10000 = 1.6e9.
			name: "escaped < weighs more",
			src:  "<p>" + brackets(10000) + "<span>" + strings.Repeat("&lt;", 40000) + "</span></p>",
			want: ErrTooComplex,
		},
		{
			name: "escaped > weighs more",
			src:  "<p>" + brackets(10000) + "<span>" + strings.Repeat("&gt;", 40000) + "</span></p>",
			want: ErrTooComplex,
		},
		{
			// Same shape with plain bytes (weight 2): ~1e8 + 40000 * 2 * 10000
			// = 9.0e8, under 1<<30.
			name: "plain text of the same length stays under the limit",
			src:  "<p>" + brackets(10000) + "<span>" + strings.Repeat("a", 40000) + "</span></p>",
			want: nil,
		},
		{
			// A ']' in code still resets: ~4e8 for the brackets, then 0.
			name: "] inside code resets",
			src:  "<p>" + brackets(20000) + "<code>]</code>" + strings.Repeat("a", 1<<16) + "</p>",
			want: nil,
		},
		{
			name: "128 KiB of [] pairs",
			src:  "<p>" + strings.Repeat("[]", 64<<10) + "</p>",
			want: nil,
		},
		{
			name: "[ only inside pre and code",
			src:  "<pre>" + brackets(1<<20) + "</pre><p><code>" + brackets(1<<16) + "</code>" + strings.Repeat("a", 1<<16) + "</p>",
			want: nil,
		},
		{
			name: "[ inside script is not rendered",
			src:  "<script>" + brackets(128<<10) + "</script><p>" + strings.Repeat("a", 1<<16) + "</p>",
			want: nil,
		},
		{
			name: "[ inside style is not rendered",
			src:  "<style>" + brackets(128<<10) + "</style><p>" + strings.Repeat("a", 1<<16) + "</p>",
			want: nil,
		},
		{
			name: "[ inside a comment is not rendered",
			src:  "<!--" + brackets(128<<10) + "--><p>" + strings.Repeat("a", 1<<16) + "</p>",
			want: nil,
		},
		{
			name: "[ inside noscript is not rendered",
			src:  "<noscript>" + brackets(128<<10) + "</noscript><p>" + strings.Repeat("a", 1<<16) + "</p>",
			want: nil,
		},
		{
			name: "[ inside template is not rendered",
			src:  "<template><p>" + brackets(128<<10) + "</p></template><p>" + strings.Repeat("a", 1<<16) + "</p>",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := guardBody(t, tt.src)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("checkComplexity() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("checkComplexity() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestCheckComplexitySkipsHead(t *testing.T) {
	doc := testParse(t, "<html><head><title>"+brackets(128<<10)+"</title></head><body><p>"+
		strings.Repeat("a", 1<<16)+"</p></body></html>")
	if err := checkComplexity(doc); err != nil {
		t.Fatalf("checkComplexity(document) = %v, want nil: head is not rendered", err)
	}
}

// legitPage is about 1 MiB of ordinary prose with 500 unmatched '[' (one per
// paragraph, never closed) followed by a 2000-row by 6-column table.
//
// Bracket cost: paragraph k has open = k over ~2 KiB of text, so
// sum(k=1..500) 2 * 2100 * k ~ 5.3e8; the table after it adds ~1e8 of text
// and ~3e7 of elements at open = 500. Total ~6.6e8 < 1<<30.
// Table: rows 2001 * cols 6 = 12,006 cells, span work 0.
func legitPage() string {
	var b strings.Builder
	para := strings.Repeat("lorem ipsum dolor sit amet ", 76) // 2052 bytes
	for i := range 500 {
		fmt.Fprintf(&b, `<p>[note %d %s <a href="page%d.html">see also</a></p>`, i, para, i)
	}
	b.WriteString("<table><thead><tr>")
	for c := range 6 {
		fmt.Fprintf(&b, "<th>h%d</th>", c)
	}
	b.WriteString("</tr></thead><tbody>")
	for r := range 2000 {
		b.WriteString("<tr>")
		for c := range 6 {
			fmt.Fprintf(&b, "<td>r%dc%d</td>", r, c)
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</tbody></table>")
	return b.String()
}

func TestCheckComplexityAllowsLegitPage(t *testing.T) {
	src := legitPage()
	if len(src) < 1<<20 {
		t.Fatalf("legit page is %d bytes, want at least 1 MiB", len(src))
	}
	if err := guardBody(t, src); err != nil {
		t.Fatalf("checkComplexity(legit page) = %v, want nil", err)
	}
}

func TestCheckComplexityForeignTableElements(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want error
	}{
		{
			name: "td inside svg inside a table cell",
			src:  `<table><tr><td><svg><td></td><td></td></svg></td></tr></table>`,
			want: ErrTooComplex,
		},
		{
			name: "tr and td inside svg",
			src:  `<svg><tr><td>x</td></tr></svg>`,
			want: ErrTooComplex,
		},
		{
			name: "tr and td inside math",
			src:  `<math><tr><td>x</td></tr></math>`,
			want: ErrTooComplex,
		},
		{
			name: "caption inside math",
			src:  `<math><caption>x</caption></math>`,
			want: ErrTooComplex,
		},
		{
			name: "th, thead, tbody, tfoot inside svg",
			src:  `<svg><thead><th>x</th></thead><tbody></tbody><tfoot></tfoot></svg>`,
			want: ErrTooComplex,
		},
		{
			name: "plain MathML table elements",
			src:  `<math><mtable><mtr><mtd><mi>x</mi></mtd></mtr></mtable></math>`,
			want: nil,
		},
		{
			name: "plain SVG",
			src:  `<p>before</p><svg><rect width="1" height="1"/><text>t</text></svg><p>after</p>`,
			want: nil,
		},
		{
			// The parser lets <table> break out of <math>: it is an HTML table.
			name: "table after math is an ordinary HTML table",
			src:  `<math><table><tr><td>x</td></tr></table></math>`,
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := guardBody(t, tt.src)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("checkComplexity() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("checkComplexity() = %v, want %v", err, tt.want)
			}
		})
	}
}

// A <table> in the MathML namespace cannot come from the parser (the tag breaks
// out of foreign content), but a DOM handed to ToMarkdown may contain one.
func TestCheckComplexityForeignTableNode(t *testing.T) {
	for _, ns := range []string{"math", "svg"} {
		t.Run(ns, func(t *testing.T) {
			body := testBody(t, "<p>x</p>")
			foreign := &html.Node{Type: html.ElementNode, Data: ns, Namespace: ns}
			table := &html.Node{Type: html.ElementNode, Data: "table", Namespace: ns}
			foreign.AppendChild(table)
			body.AppendChild(foreign)
			if err := checkComplexity(body); !errors.Is(err, ErrTooComplex) {
				t.Fatalf("checkComplexity() = %v, want ErrTooComplex", err)
			}
		})
	}
}

func firstElement(t *testing.T, n *html.Node, tag string) *html.Node {
	t.Helper()
	el := findElement(n, func(n *html.Node) bool { return n.Data == tag })
	if el == nil {
		t.Fatalf("no <%s> in the test page", tag)
	}
	return el
}

func attrValue(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// Spans above 1000 are rewritten to 1000 in the DOM, so the converter that
// runs afterwards sees the clamped value; values the library would ignore
// (Atoi error, < 1) are harmless.
func TestCheckComplexityClampsSpans(t *testing.T) {
	tests := []struct {
		name string
		src  string
		attr string // attribute expected to be rewritten to "1000"; "" for none
	}{
		{
			// cells: rows (1 + 1) * cols 1000 = 2000.
			name: "colspan 2^62",
			src:  `<table><tr><td colspan=4611686018427387904>x</td></tr></table>`,
			attr: "colspan",
		},
		{
			// cells: rows (1 + 1000) * cols (1 + 1) = 2002; span work 999 * 2.
			name: "rowspan max int64",
			src:  `<table><tr><td rowspan=9223372036854775807>x</td></tr></table>`,
			attr: "rowspan",
		},
		{
			name: "colspan 1001",
			src:  `<table><tr><td colspan=1001>x</td></tr></table>`,
			attr: "colspan",
		},
		{
			name: "colspan beyond int64 is ignored like the library does",
			src:  `<table><tr><td colspan=99999999999999999999999>x</td></tr></table>`,
		},
		{
			name: "zero, negative and non-numeric spans",
			src:  `<table><tr><td colspan=0 rowspan=-7>a</td><td colspan=abc rowspan=" ">b</td></tr></table>`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := testBody(t, tt.src)
			if err := checkComplexity(body); err != nil {
				t.Fatalf("checkComplexity() = %v, want nil", err)
			}
			if tt.attr == "" {
				return
			}
			td := firstElement(t, body, "td")
			if got, _ := attrValue(td, tt.attr); got != "1000" {
				// Stop here: the converter must not see the unclamped span.
				t.Fatalf("after checkComplexity, %s = %q, want %q", tt.attr, got, "1000")
			}
			md, err := ToMarkdown(body)
			if err != nil {
				t.Fatalf("ToMarkdown() error = %v, want nil", err)
			}
			if !strings.Contains(md, "x") {
				t.Errorf("ToMarkdown() lost the cell text; got %d bytes", len(md))
			}
			if len(md) > 64<<10 {
				t.Errorf("ToMarkdown() = %d bytes for a clamped single-cell table, want at most 64 KiB", len(md))
			}
		})
	}
}

// tableRepeat returns n copies of a table whose single row holds one cell with
// colspan=1000 and one with rowspan=1000.
//
// Per table: rows 1 + 1000 = 1001; cols (1000 + 1) + 1 = 1002;
// cells 1001 * 1002 = 1,003,002 <= 1<<20; span work (999 + 999) * 1002 =
// 2,001,996 <= 1<<26.
func tableRepeat(n int) string {
	return strings.Repeat(`<table><tr><td colspan=1000>a</td><td rowspan=1000>b</td></tr></table>`, n)
}

// colspanRows returns a table of k rows, each one cell with colspan=1000.
//
// rows k + 1; cols 1000; cells (k + 1) * 1000; span work k * 999 * 1000.
func colspanRows(k int) string {
	return "<table>" + strings.Repeat(`<tr><td colspan=1000>a</td></tr>`, k) + "</table>"
}

// alternatingRowspanTable returns a 6-column table of rows rows (no header)
// whose even rows start with a rowspan=2 cell covering the next row's first
// column.
func alternatingRowspanTable(rows int) string {
	var b strings.Builder
	b.WriteString("<table>")
	for r := range rows {
		if r%2 == 0 {
			fmt.Fprintf(&b, "<tr><td rowspan=2>s%d</td>", r)
		} else {
			b.WriteString("<tr>")
		}
		for c := range 5 {
			fmt.Fprintf(&b, "<td>r%dc%d</td>", r, c)
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</table>")
	return b.String()
}

func TestCheckComplexityTables(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want error
	}{
		{
			// The audit repro (60 bytes, 16 MB of output). Clamped to
			// 1000/1000: rows 1001; cols 1000 + 1000 = 2000; cells 2,002,000
			// > 1<<20 and span work 999,999 * 2000 ~ 2e9 > 1<<26.
			name: "one cell colspan=2000 rowspan=2000",
			src:  `<table><tr><td colspan=2000 rowspan=2000>x</td></tr></table>`,
			want: ErrTooComplex,
		},
		{
			name: "one table near the cell limit",
			src:  tableRepeat(1),
			want: nil,
		},
		{
			// Page total: 2 * 1,003,002 = 2,006,004 cells > 1<<20.
			name: "two tables near the cell limit add up",
			src:  tableRepeat(2),
			want: ErrTooComplex,
		},
		{
			// cells 61,000; span work 60 * 999 * 1000 = 59,940,000 <= 1<<26.
			name: "span work under the limit",
			src:  colspanRows(60),
			want: nil,
		},
		{
			// cells 101,000 <= 1<<20; span work 100 * 999 * 1000 =
			// 99,900,000 > 1<<26.
			name: "span work over the limit with few cells",
			src:  colspanRows(100),
			want: ErrTooComplex,
		},
		{
			// Page total span work 2 * 59,940,000 = 119,880,000 > 1<<26.
			name: "span work adds up across tables",
			src:  colspanRows(60) + colspanRows(60),
			want: ErrTooComplex,
		},
		{
			// A row is at most the widest row plus the colspans of the
			// rowspan cells covering it: cols 6 + 1 = 7, rows 1500 + 1 header
			// + 2 = 1503, cells ~10,521 (the plugin renders ~9,000). Charging
			// every row with all 750 rowspan cells, (1500 + 2) * (6 + 750) =
			// 1,135,512 > 1<<20, was a false positive.
			name: "1500-row table with a rowspan=2 cell every other row",
			src:  alternatingRowspanTable(1500),
			want: nil,
		},
		{
			// Many rowspans covering the same rows still count in full: the
			// plugin renders 1100 * 1000 = 1.1M cells > 1<<20 (and span
			// work 1100 * 999 * 1100 > 1<<26).
			name: "1100 rowspan=1000 cells in one row",
			src:  "<table><tr>" + strings.Repeat("<td rowspan=1000>a</td>", 1100) + "</tr></table>",
			want: ErrTooComplex,
		},
		{
			// The template content is not rendered, so its table is ignored.
			name: "huge table inside template",
			src:  `<template><table><tr><td colspan=2000 rowspan=2000>x</td></tr></table>` + tableRepeat(2) + `</template><p>ok</p>`,
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := guardBody(t, tt.src)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("checkComplexity() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("checkComplexity() = %v, want %v", err, tt.want)
			}
		})
	}
}

// tableUnderline matches the header underline row ("|---|:--:|").
var tableUnderline = regexp.MustCompile(`^\|(:?-+:?\|)+$`)

// renderedTableCells counts the cells of every Markdown table row in md,
// including the (possibly empty) header row. The header underline is not a
// row of cells: it is one short marker per column.
func renderedTableCells(md string) int {
	n := 0
	for line := range strings.SplitSeq(md, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "|") && !tableUnderline.MatchString(line) {
			n += strings.Count(line, "|") - 1
		}
	}
	return n
}

// The guard's per-table estimate must bound what the converter really renders,
// including the rows a rowspan adds and the empty header row the library
// writes for a table without <th>.
func TestEstimateTableCellsBoundsRenderedCells(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{
			name: "rowspan past the last row, no header",
			src:  `<table><tr><td rowspan=3>a</td><td>b</td></tr><tr><td>c</td></tr></table>`,
		},
		{
			name: "rowspan and colspan, ragged rows, no header",
			src:  `<table><tr><td>a</td><td rowspan=2 colspan=2>b</td></tr><tr><td>c</td><td>d</td><td>e</td></tr><tr><td>f</td></tr></table>`,
		},
		{
			name: "several rowspans in one row",
			src:  `<table><tr><td rowspan=4>a</td><td rowspan=2>b</td><td>c</td></tr><tr><td>d</td></tr><tr><td colspan=3>e</td></tr></table>`,
		},
		{
			name: "header row and a body rowspan",
			src:  `<table><thead><tr><th>h1</th><th>h2</th></tr></thead><tbody><tr><td rowspan=5>a</td><td>b</td></tr></tbody></table>`,
		},
		{
			name: "ignored span values",
			src:  `<table><tr><td colspan=0>a</td><td colspan=-3>b</td><td colspan=abc>c</td></tr></table>`,
		},
		{
			name: "rowspan cell in the thead header row",
			src:  `<table><thead><tr><th rowspan=3>h</th><th>h2</th></tr></thead><tbody><tr><td>a</td></tr><tr><td>b</td></tr><tr><td>c</td><td>d</td><td>e</td></tr></tbody></table>`,
		},
		{
			name: "rowspan and colspan cell in a th row without thead",
			src:  `<table><tr><th rowspan=2 colspan=2>h</th><th>h2</th></tr><tr><td>a</td></tr><tr><td>b</td><td>c</td></tr></table>`,
		},
		{
			name: "th row with a rowspan after body rows",
			src:  `<table><tr><td rowspan=2>a</td><td>b</td></tr><tr><td>c</td></tr><tr><th rowspan=2>h</th><th>i</th></tr><tr><td>d</td></tr></table>`,
		},
		{
			name: "staircase: every row's rowspan reaches the last row",
			src:  `<table><tr><td rowspan=4>a</td><td>x</td></tr><tr><td rowspan=3 colspan=2>b</td><td>x</td></tr><tr><td rowspan=2>c</td><td>x</td></tr><tr><td>d</td><td>x</td></tr></table>`,
		},
		{
			name: "rowspan=2 cell every other row",
			src:  alternatingRowspanTable(6),
		},
		{
			name: "1500-row table with a rowspan=2 cell every other row",
			src:  alternatingRowspanTable(1500),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			est := estimateTableCells(firstElement(t, testBody(t, tt.src), "table"))
			md, err := ToMarkdown(testBody(t, tt.src))
			if err != nil {
				t.Fatalf("ToMarkdown() error = %v", err)
			}
			got := renderedTableCells(md)
			if got == 0 {
				t.Fatalf("ToMarkdown() rendered no table; got:\n%s", md)
			}
			if est < got {
				t.Errorf("estimateTableCells() = %d, want >= %d rendered cells; got:\n%s", est, got, md)
			}
		})
	}
}

// ToMarkdown runs the guard before the converter. The inputs are ones the
// guard rejects but the unguarded converter handles quickly, so a ToMarkdown
// that forgot the guard fails fast here instead of spinning: the guard does
// not reset at newlines, the library's bracket scan does; the svg cells are
// tiny. The 128 KiB "[" repro (minutes in the unguarded converter) and the
// colspan/rowspan=2000 repro are covered by the guard-level tests.
func TestToMarkdownRejectsTooComplex(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{
			// open 2000 from the first paragraph; the second costs
			// 512 KiB * 2 * 2000 = 2.1e9 > 1<<30.
			name: "unmatched [ before a long paragraph",
			src:  "<p>" + brackets(2000) + "</p><p>" + strings.Repeat("a", 512<<10) + "</p>",
		},
		{name: "td inside svg", src: `<table><tr><td><svg><td></td><td></td></svg></td></tr></table>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireTooComplex(t, tt.src)
			md, err := ToMarkdown(testBody(t, tt.src))
			if !errors.Is(err, ErrTooComplex) {
				t.Fatalf("ToMarkdown() error = %v, want ErrTooComplex", err)
			}
			if md != "" {
				t.Errorf("ToMarkdown() = %d bytes, want empty on error", len(md))
			}
		})
	}
}

func TestToMarkdownAllowsBalancedAndCodeBrackets(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		minSize int
	}{
		{
			name:    "128 KiB of [] pairs",
			src:     "<p>" + strings.Repeat("[]", 64<<10) + "</p>",
			minSize: 128 << 10,
		},
		{
			name:    "1 MiB of [ in pre",
			src:     "<pre>" + brackets(1<<20) + "</pre><p><code>" + brackets(1<<10) + "</code></p>",
			minSize: 1 << 20,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := guardBody(t, tt.src); err != nil {
				t.Fatalf("checkComplexity() = %v, want nil", err)
			}
			md, err := ToMarkdown(testBody(t, tt.src))
			if err != nil {
				t.Fatalf("ToMarkdown() error = %v, want nil", err)
			}
			if len(md) < tt.minSize {
				t.Errorf("ToMarkdown() = %d bytes, want at least %d", len(md), tt.minSize)
			}
		})
	}
}

func TestToMarkdownDropsTemplate(t *testing.T) {
	src := `<p>before</p><template><p>TEMPLATESECRET</p><table><tr><td>TEMPLATECELL</td></tr></table></template><p>after</p>`
	md, err := ToMarkdown(testBody(t, src))
	if err != nil {
		t.Fatalf("ToMarkdown() error = %v", err)
	}
	checkMarkdown(t, md, []string{"before", "after"}, nil, []string{"TEMPLATESECRET", "TEMPLATECELL"})
}

// With minimal cell padding a short cell is not padded to its column's widest
// cell, so output grows with the input, not with rows times the widest cell.
func TestToMarkdownTableMinimalPadding(t *testing.T) {
	wide := strings.Repeat("x", 50)
	src := `<table><tr><th>` + wide + `</th><th>B</th></tr><tr><td>s</td><td>t</td></tr></table>`
	md, err := ToMarkdown(testBody(t, src))
	if err != nil {
		t.Fatalf("ToMarkdown() error = %v", err)
	}
	checkMarkdown(t, md, []string{"| " + wide + " | B |", "| s | t |"}, nil, []string{"s     "})
}

// A root the converter removes renders nothing. The guard skips it, so the
// converter must not render its children either (root bypass).
func TestToMarkdownSkippedRootRendersNothing(t *testing.T) {
	for _, tt := range skippedRootPages {
		t.Run(tt.tag, func(t *testing.T) {
			el := findElement(testParse(t, tt.page), func(n *html.Node) bool { return attr(n, "id") == "x" })
			if el == nil || el.Data != tt.tag {
				t.Fatalf("test page has no <%s id=x>", tt.tag)
			}
			md, err := ToMarkdown(el)
			if err != nil {
				t.Fatalf("ToMarkdown(<%s>) error = %v, want nil", tt.tag, err)
			}
			if md != "" {
				t.Errorf("ToMarkdown(<%s>) = %q, want empty", tt.tag, md)
			}
		})
	}
}
