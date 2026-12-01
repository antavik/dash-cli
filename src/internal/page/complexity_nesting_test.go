package page

import (
	"errors"
	"strings"
	"testing"
)

// Audit A-102 follow-up (nesting amplification): every <blockquote> level
// prefixes each output line with "> " and every list level indents each line
// by its marker width, re-copying the nested content at each level. A page
// with no '[' and no table therefore cost the guard nothing while 23 KB of
// nested <ol start=1000000000000000000> rendered as 8.4 MB.
//
// The guard models it per line: 3 lines per element (linesPerElement), one
// per '\n' of rendered pre/code text and one per table row:
//
//	indent = sum of the per-line prefix widths of the ancestor containers
//	         (blockquote 2; li in ul 2; li in ol digits(last number) + 2, at
//	         most 22; b, strong, em, i and h1–h6 4)
//	levels = number of those ancestors
//	output += 2 * indent    (limit 1<<25 = 33,554,432)
//	work   += indent * levels (limit 1<<30 = 1,073,741,824)
//
// plus 2 * levels of work per text byte (4 for '<' and '>'), and container
// depth (each of those containers, and li, counts one) is at most 64. The
// per-case figures below predate the 3-lines-per-element charge, which
// triples their element terms without changing any outcome; see
// complexity_prerender_test.go.
//
// For <ol start=1000000000000000000> with one item the marker is
// "1000000000000000000. ": 19 digits + 2 = 21 columns.
//
// The same safety rule as complexity_test.go applies: attack inputs only go
// to checkComplexity; ToMarkdown sees them only after requireTooComplex.

// nest wraps inner in depth copies of open and close.
func nest(open, close string, depth int, inner string) string {
	return strings.Repeat(open, depth) + inner + strings.Repeat(close, depth)
}

const bigStart = `<ol start=1000000000000000000><li>`

func TestCheckComplexityNesting(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want error // nil or ErrTooComplex
	}{
		{
			// The audit repro, scaled up. Depth 500 > 64. Also indent 1000,
			// levels 500: work 20000 * 1000 * 500 = 1e10 > 1<<30.
			name: "500 nested blockquotes around 20000 paragraphs",
			src:  nest("<blockquote>", "</blockquote>", 500, strings.Repeat("<p>x</p>", 20000)),
			want: ErrTooComplex,
		},
		{
			// The audit repro, scaled up. Depth 400 > 64. Also indent
			// 200 * 21 = 4200, levels 200: work 20000 * 4200 * 200 = 1.7e10.
			name: "200 nested ol start=1e18 around 20000 br",
			src:  nest(bigStart, "</li></ol>", 200, strings.Repeat("x<br>", 20000)),
			want: ErrTooComplex,
		},
		{
			// Depth 60 is allowed. indent 60 * 2 = 120, levels 60:
			// work 200000 * 120 * 60 = 1.44e9 > 1<<30 (output
			// 200000 * 2 * 120 = 4.8e7 is over 1<<25 as well).
			name: "60 nested blockquotes around 200000 br",
			src:  nest("<blockquote>", "</blockquote>", 60, strings.Repeat("<br>", 200000)),
			want: ErrTooComplex,
		},
		{
			// Every pre line gets the 120-column prefix too (24 MB of output).
			// Each '\n' costs like an element: work 200000 * 120 * 60 = 1.44e9.
			name: "60 nested blockquotes around a pre of 200000 lines",
			src:  nest("<blockquote>", "</blockquote>", 60, "<pre>"+strings.Repeat("y\n", 200000)+"</pre>"),
			want: ErrTooComplex,
		},
		{
			// Depth 30 * 2 = 60 is allowed. indent 30 * 21 = 630, levels 30:
			// work 80000 * 630 * 30 = 1.5e9 > 1<<30;
			// output 80000 * 2 * 630 = 1.0e8 > 1<<25.
			name: "30 nested ol start=1e18 around 80000 br",
			src:  nest(bigStart, "</li></ol>", 30, strings.Repeat("x<br>", 80000)),
			want: ErrTooComplex,
		},
		{
			name: "65 nested blockquotes, tiny content",
			src:  nest("<blockquote>", "</blockquote>", 65, "<p>x</p>"),
			want: ErrTooComplex,
		},
		{
			// Depth exactly 64: indent 128, levels 64, one element: trivial cost.
			name: "64 nested blockquotes, tiny content",
			src:  nest("<blockquote>", "</blockquote>", 64, "<p>x</p>"),
			want: nil,
		},
		{
			// 33 levels of ul+li: depth 66 > 64.
			name: "33 nested ul li, tiny content",
			src:  nest("<ul><li>", "</li></ul>", 33, "x"),
			want: ErrTooComplex,
		},
		{
			// 32 levels of ul+li: depth 64.
			name: "32 nested ul li, tiny content",
			src:  nest("<ul><li>", "</li></ul>", 32, "x"),
			want: nil,
		},
		{
			// indent <= 2 + 2 + (3 + 2) = 9, levels 3; ~1000 elements:
			// work ~ 27,000, output ~ 18,000.
			name: "3-level nested list with 300 items",
			src:  threeLevelList(300),
			want: nil,
		},
		{
			// indent 6, levels 3; 200 paragraphs plus a 2000-line pre:
			// work ~ 2200 * 18, output ~ 2200 * 12.
			name: "3 nested blockquotes with 200 paragraphs and a long pre",
			src: nest("<blockquote>", "</blockquote>", 3,
				strings.Repeat("<p>Some <em>quoted</em> prose with <code>code</code>.</p>", 200)+
					"<pre><code>"+strings.Repeat("line\n", 2000)+"</code></pre>"),
			want: nil,
		},
		{
			// legitPage has ~15,000 elements; inside a blockquote, a ul li and
			// an ol li (indent 2 + 2 + 3 = 7, levels 3): work ~ 15,000 * 21.
			// Its bracket cost is unchanged (~6.6e8).
			name: "legit page inside a blockquote and nested list items",
			src:  "<blockquote><ul><li><ol><li>" + legitPage() + "</li></ol></li></ul></blockquote>",
			want: nil,
		},
		{
			// The library reads start with strconv.Atoi and uses 1 on error.
			name: "ol start beyond int64",
			src:  `<ol start=99999999999999999999999><li>a</li><li>b</li><li>c</li></ol>`,
			want: nil,
		},
		{
			// start + items - 1 overflows int in the library; the marker is
			// at most 20 digits.
			name: "ol start max int64",
			src:  `<ol start=9223372036854775807><li>a</li><li>b</li><li>c</li></ol>`,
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

// threeLevelList returns an ol of n/100 items, each holding a ul of 10 items,
// each holding an ol of 10 items: n leaf items in three levels.
func threeLevelList(n int) string {
	var b strings.Builder
	b.WriteString("<ol>")
	for range n / 100 {
		b.WriteString("<li><p>outer</p><ul>")
		for range 10 {
			b.WriteString("<li>middle<ol>")
			for range 10 {
				b.WriteString("<li><p>leaf <code>x()</code> text</p></li>")
			}
			b.WriteString("</ol></li>")
		}
		b.WriteString("</ul></li>")
	}
	b.WriteString("</ol>")
	return b.String()
}

// ToMarkdown refuses a page the nesting model rejects. The input is tiny, so a
// ToMarkdown that skipped the guard would fail fast here.
func TestToMarkdownRejectsDeepNesting(t *testing.T) {
	src := nest("<blockquote>", "</blockquote>", 65, "<p>x</p>")
	requireTooComplex(t, src)
	md, err := ToMarkdown(testBody(t, src))
	if !errors.Is(err, ErrTooComplex) {
		t.Fatalf("ToMarkdown() error = %v, want ErrTooComplex", err)
	}
	if md != "" {
		t.Errorf("ToMarkdown() = %d bytes, want empty on error", len(md))
	}
}

// Ordinary nesting (four levels of quotes and lists) still converts.
func TestToMarkdownConvertsShallowNesting(t *testing.T) {
	src := `<blockquote><p>quote</p><ul><li>outer<ol start=3><li>inner<blockquote><p>deep</p></blockquote></li></ol></li></ul></blockquote>`
	if err := guardBody(t, src); err != nil {
		t.Fatalf("checkComplexity() = %v, want nil", err)
	}
	md, err := ToMarkdown(testBody(t, src))
	if err != nil {
		t.Fatalf("ToMarkdown() error = %v, want nil", err)
	}
	checkMarkdown(t, md, []string{"> quote", "> - outer", "3. inner", "> deep"}, nil, nil)
}
