package page

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// Audit A-102, final review: the converter's pre-render passes rewrite the DOM
// before it renders, so a guard that only looks at the DOM it is handed can be
// fooled.
//
//   - F1: MergeAdjacent and RemoveRedundant walk past the conversion root into
//     the rest of the document (dom.GetNextNeighborNode climbs with
//     goUpForever; hasSameTypeAncestor follows Parent to the top). ToMarkdown
//     detaches the root first.
//   - F2: the rows a rowspan adds were not charged to the nesting model.
//   - F3: headings inside inline content become <strong> after RemoveRedundant
//     has run, and every <strong> wraps each line of its content in "**".
//   - F4: the pre-render passes are quadratic in the element depth.
//   - F5: MergeAdjacent moves shallow content into deep nesting. ToMarkdown
//     re-runs the guard on the rewritten DOM, after every pre-render pass.
//   - F6: an element renders up to 6 newlines, not 1.
//   - F7: every container level re-copies the text bytes, not just prefixes.
//
// The same safety rule as complexity_test.go applies: an attack input reaches
// ToMarkdown only after a guard has rejected it, or at a size the unguarded
// converter handles quickly. Nothing here asserts wall-clock time.

// minInt64Start is the widest ordered list marker: "-9223372036854775808. "
// (22 columns).
const minInt64Start = `<ol start=-9223372036854775808><li>`

// F1: the section is <div id=x>; the <b> after it is not part of it. The
// converter's MergeAdjacent used to climb out of the div and merge the
// trailing <b> (and its 8 KiB of '[') into the section's <b>.
func TestToMarkdownSectionStaysInsideRoot(t *testing.T) {
	src := `<html><body><div id="x"><b>a</b><span></span></div><b>` + brackets(8<<10) + `</b></body></html>`
	section := ExtractSection(testParse(t, src), "x")
	if section == nil || section.Data != "div" {
		t.Fatal("precondition: ExtractSection should return <div id=x>")
	}
	md, err := ToMarkdown(section)
	if err != nil {
		t.Fatalf("ToMarkdown() error = %v, want nil", err)
	}
	if len(md) >= 1<<10 {
		t.Errorf("ToMarkdown() = %d bytes, want < 1 KiB: content after the section was merged in", len(md))
	}
	if strings.Contains(md, "[") {
		t.Errorf("ToMarkdown() contains '[' from after the section; got %d bytes", len(md))
	}
	if !strings.Contains(md, "a") {
		t.Errorf("ToMarkdown() = %q, want the section text %q", md, "a")
	}
	if section.Parent != nil {
		t.Error("ToMarkdown() left the root attached; it must detach it before converting")
	}
}

// F1, ancestor walk: RemoveRedundant unwraps a <b> that has a <b> ancestor.
// The section root's ancestors are not part of the section, so the root must
// keep its content.
func TestToMarkdownRootIgnoresOuterAncestors(t *testing.T) {
	doc := testParse(t, `<p><b>outer <b id=x>inner text</b></b></p>`)
	md, err := ToMarkdown(ExtractSection(doc, "x"))
	if err != nil {
		t.Fatalf("ToMarkdown() error = %v, want nil", err)
	}
	if !strings.Contains(md, "inner text") {
		t.Errorf("ToMarkdown() = %q, want it to contain %q", md, "inner text")
	}
	if strings.Contains(md, "outer") {
		t.Errorf("ToMarkdown() = %q, contains text from outside the section", md)
	}
}

// F2: 20 nested lists with 22-column markers (indent 440, levels 20) around
// 100 tables whose one cell has rowspan=1000. Each table renders 1001 rows,
// every one prefixed by the 440-column indent: ~44 MB of prefixes from 6 KB.
//
// Model: lines per table >= 1001 rows + 3; output >= 100 * 1004 * 2 * 440 =
// 8.8e7 > 1<<26.
//
// Only the guard runs on this input.
func TestCheckComplexityChargesTableRows(t *testing.T) {
	table := `<table><tr><td rowspan=1000>a</td></tr></table>`
	// The audit's payload: 3 KB of HTML that renders 22 MB of line prefixes.
	src := nest(minInt64Start, "</li></ol>", 20, strings.Repeat(table, 50))
	if err := guardBody(t, src); !errors.Is(err, ErrTooComplex) {
		t.Fatalf("checkComplexity() = %v, want ErrTooComplex", err)
	}
	// The same tables without nesting cost the nesting model nothing.
	if err := guardBody(t, strings.Repeat(table, 50)); err != nil {
		t.Fatalf("checkComplexity(unnested tables) = %v, want nil", err)
	}
}

// F4: the element depth is capped at 256, the root included.
func TestCheckComplexityElementDepth(t *testing.T) {
	tests := []struct {
		name  string
		depth int // nested divs inside <body>; body is depth 1
		want  error
	}{
		{name: "depth 257", depth: 256, want: ErrTooComplex},
		{name: "depth 256", depth: 255, want: nil},
		{name: "depth 201", depth: 200, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := guardBody(t, nest("<div>", "</div>", tt.depth, "x"))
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

// F5: 31 nested lists with 22-column markers (container depth 62), an
// innermost <b>a</b><span></span>, then a trailing <b> of 20000 lines after
// the lists. The guard sees the lines at the top level and lets the page
// through; MergeAdjacent then moves them into the innermost <b>, under a
// 31 * 22 + 4 = 686-column indent (levels 32): ~14 MB of output from 100 KB.
//
// Re-checked after the pre-render passes, the moved lines cost
// 20000 * 3 * 2 * 686 = 8.2e7 > 1<<26 of output (and
// 20000 * 3 * 686 * 32 = 1.3e9 > 1<<30 of work).
//
// At this size the unguarded converter takes about a second, so a ToMarkdown
// without the re-check fails here rather than hanging.
func TestToMarkdownRechecksAfterPreRender(t *testing.T) {
	src := nest(minInt64Start, "</li></ol>", 31, "<b>a</b><span></span>") +
		"<b>" + strings.Repeat("x<br>", 20000) + "</b>"
	if err := guardBody(t, src); err != nil {
		t.Fatalf("precondition: checkComplexity() = %v, want nil (the page only grows after pre-render)", err)
	}
	md, err := ToMarkdown(testBody(t, src))
	if !errors.Is(err, ErrTooComplex) {
		t.Fatalf("ToMarkdown() = %d bytes, error %v; want ErrTooComplex from the re-check after pre-render", len(md), err)
	}
	if md != "" {
		t.Errorf("ToMarkdown() = %d bytes, want empty on error", len(md))
	}
}

// renderedPrefixBytes returns the bytes of the "> " blockquote prefixes at the
// start of each line of md.
func renderedPrefixBytes(md string) int {
	n := 0
	for line := range strings.SplitSeq(md, "\n") {
		n += len(line) - len(strings.TrimLeft(line, "> "))
	}
	return n
}

// guardTotals runs the guard's walk over the body of src and returns its
// totals. The walk must succeed.
func guardTotals(t *testing.T, src string) complexityGuard {
	t.Helper()
	var g complexityGuard
	if err := g.walk(testBody(t, src), nesting{}); err != nil {
		t.Fatalf("guard walk = %v, want nil", err)
	}
	return g
}

// F6: an element can render several lines ("t<pre></pre>" renders 6
// newlines, "t<div>x</div>" 4), each with the full prefix. The modelled
// prefix bytes must cover the rendered ones.
func TestNestingChargesRenderedLines(t *testing.T) {
	for _, shape := range []string{"t<pre></pre>", "t<div>x</div>", "t<hr>", "t<p>x</p>"} {
		t.Run(shape, func(t *testing.T) {
			src := nest("<blockquote>", "</blockquote>", 64, strings.Repeat(shape, 500))
			g := guardTotals(t, src)
			md, err := ToMarkdown(testBody(t, src))
			if err != nil {
				t.Fatalf("ToMarkdown() error = %v", err)
			}
			if got := renderedPrefixBytes(md); g.output < uint64(got) { //nolint:gosec // G115: a length is >= 0
				t.Errorf("modelled prefix output = %d, want >= %d rendered prefix bytes", g.output, got)
			}
		})
	}
}

// F7: every container level re-copies its content, text included. 64 KiB of
// text inside 64 blockquotes costs at least 64 KiB * 64 of copying.
func TestNestingChargesTextCopies(t *testing.T) {
	const text = 64 << 10
	src := nest("<blockquote>", "</blockquote>", 64, "<p>"+strings.Repeat("a", text)+"</p>")
	g := guardTotals(t, src)
	if want := uint64(text * 64); g.work < want {
		t.Errorf("modelled work = %d, want >= %d (text bytes * levels)", g.work, want)
	}
}

// F3: a heading inside inline content (here a heading in a span in a
// heading) becomes a <strong> after RemoveRedundant has run, so 59 of the 60
// nested headings render as nested "**...**" on every line of their content.
func TestCheckComplexityNestedHeadings(t *testing.T) {
	t.Run("charged at least the rendered delimiters", func(t *testing.T) {
		src := nest("<h1><span>", "</span></h1>", 60, strings.Repeat("x<br>", 200))
		g := guardTotals(t, src)
		md, err := ToMarkdown(testBody(t, src))
		if err != nil {
			t.Fatalf("ToMarkdown() error = %v", err)
		}
		if stars := strings.Count(md, "*"); g.output < uint64(stars) { //nolint:gosec // G115: a count is >= 0
			t.Errorf("modelled prefix output = %d, want >= %d rendered '*'", g.output, stars)
		}
	})
	t.Run("rejected when large", func(t *testing.T) {
		// Indent 60 * 4 = 240, levels 60: work 30000 * 3 * 240 * 60 =
		// 1.3e9 > 1<<30.
		src := nest("<h1><span>", "</span></h1>", 60, strings.Repeat("x<br>", 30000))
		requireTooComplex(t, src)
		md, err := ToMarkdown(testBody(t, src))
		if !errors.Is(err, ErrTooComplex) || md != "" {
			t.Fatalf("ToMarkdown() = %d bytes, error %v; want \"\" and ErrTooComplex", len(md), err)
		}
	})
	t.Run("nested bold and italic count toward the depth", func(t *testing.T) {
		// 32 ul+li levels are depth 64; one more <b> inside is 65.
		src := nest("<ul><li>", "</li></ul>", 32, "<b>x</b>")
		if err := guardBody(t, src); !errors.Is(err, ErrTooComplex) {
			t.Fatalf("checkComplexity() = %v, want ErrTooComplex", err)
		}
	})
}

// The detached root is converted like before: a list item renders its
// content, a cell its text.
func TestToMarkdownDetachedRootRenders(t *testing.T) {
	tests := []struct {
		src  string
		want string
	}{
		{src: `<ol start=3><li>a</li><li id=x>b <b>c</b></li></ol>`, want: "b **c**"},
		{src: `<table><tr><td>a</td><td id=x>b</td></tr></table>`, want: "b"},
	}
	for _, tt := range tests {
		doc := testParse(t, tt.src)
		el := findElement(doc, func(n *html.Node) bool { return attr(n, "id") == "x" })
		md, err := ToMarkdown(el)
		if err != nil {
			t.Fatalf("ToMarkdown() error = %v", err)
		}
		if md != tt.want {
			t.Errorf("ToMarkdown(%s) = %q, want %q", tt.src, md, tt.want)
		}
	}
}

// elementDepth returns the element depth of the tree under n (n at depth d),
// skipping what the converter removes.
func elementDepth(n *html.Node, d int) int {
	deepest := d
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && !skippedByConverter(c) {
			deepest = max(deepest, elementDepth(c, d+1))
		}
	}
	return deepest
}

// Real pages stay far below the nesting and depth caps: at most 1/32 of the
// nesting output, 1/64 of the work, and 1/8 of the element depth. Measured: the
// fixtures reach depth 19, output 2.7e3, work 6.5e3; legitPage inside a
// blockquote and two list items output 6.6e5, work 7.7e6.
func TestCheckComplexityRealPageMargins(t *testing.T) {
	pages := map[string]func(t *testing.T) *html.Node{
		"legit page, nested": func(t *testing.T) *html.Node {
			return testBody(t, "<blockquote><ul><li><ol><li>"+legitPage()+"</li></ol></li></ul></blockquote>")
		},
		"1500-row rowspan table": func(t *testing.T) *html.Node { return testBody(t, alternatingRowspanTable(1500)) },
		"3-level list":           func(t *testing.T) *html.Node { return testBody(t, threeLevelList(300)) },
	}
	for _, name := range []string{"page_apple", "page_cheatsheet", "page_docset", "page_man", "page_snippet", "page_usercontrib"} {
		pages[name] = func(t *testing.T) *html.Node {
			return ExtractSection(testParse(t, readPageInput(t, filepath.Join(pageFixtureDir, name))), "")
		}
	}
	for name, root := range pages {
		t.Run(name, func(t *testing.T) {
			n := root(t)
			var g complexityGuard
			if err := g.walk(n, nesting{}); err != nil {
				t.Fatalf("guard walk = %v, want nil", err)
			}
			if g.output > maxNestingOutput/32 || g.work > maxNestingWork/64 {
				t.Errorf("nesting output %d, work %d: want at most 1/32 and 1/64 of the caps (%d, %d)",
					g.output, g.work, maxNestingOutput/32, maxNestingWork/64)
			}
			if d := elementDepth(n, 1); d > maxElementDepth/8 {
				t.Errorf("element depth %d, want at most %d", d, maxElementDepth/8)
			}
		})
	}
}
