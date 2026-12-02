package page

import (
	"errors"
	"strings"
	"testing"
)

// Audit A-102 nesting amplification: each blockquote or list level prefixes
// every output line and re-copies the nested content, so with no '[' and no
// table, 23 KB of nested <ol start=1000000000000000000> rendered as 8.4 MB.
//
// The figures below use the model in complexity.go: per line, output +=
// 2 * indent (limit 1<<25) and work += indent * levels (limit 1<<30), where
// indent sums the ancestor prefix widths (blockquote and ul 2, ol digits + 2,
// emphasis and headings 4) and levels counts them. They count one line per
// element; the real 3 changes no outcome. <ol start=1000000000000000000> has
// a 21-column marker.
//
// Safety rule as in complexity_test.go.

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
			// The audit repro, scaled up: depth 500 > 64; work 1e10.
			name: "500 nested blockquotes around 20000 paragraphs",
			src:  nest("<blockquote>", "</blockquote>", 500, strings.Repeat("<p>x</p>", 20000)),
			want: ErrTooComplex,
		},
		{
			// The audit repro, scaled up: depth 400 > 64; work 1.7e10.
			name: "200 nested ol start=1e18 around 20000 br",
			src:  nest(bigStart, "</li></ol>", 200, strings.Repeat("x<br>", 20000)),
			want: ErrTooComplex,
		},
		{
			// Depth 60 is allowed; work 200000 * 120 * 60 = 1.44e9 is not.
			name: "60 nested blockquotes around 200000 br",
			src:  nest("<blockquote>", "</blockquote>", 60, strings.Repeat("<br>", 200000)),
			want: ErrTooComplex,
		},
		{
			// Every pre line gets the 120-column prefix: work 1.44e9.
			name: "60 nested blockquotes around a pre of 200000 lines",
			src:  nest("<blockquote>", "</blockquote>", 60, "<pre>"+strings.Repeat("y\n", 200000)+"</pre>"),
			want: ErrTooComplex,
		},
		{
			// Depth 60 is allowed; work 80000 * 630 * 30 = 1.5e9 is not.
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
			// indent <= 9, levels 3, ~1000 elements: work ~27,000.
			name: "3-level nested list with 300 items",
			src:  threeLevelList(300),
			want: nil,
		},
		{
			// indent 6, levels 3, ~2200 lines: work ~2200 * 18.
			name: "3 nested blockquotes with 200 paragraphs and a long pre",
			src: nest("<blockquote>", "</blockquote>", 3,
				strings.Repeat("<p>Some <em>quoted</em> prose with <code>code</code>.</p>", 200)+
					"<pre><code>"+strings.Repeat("line\n", 2000)+"</code></pre>"),
			want: nil,
		},
		{
			// ~15,000 elements at indent 7, levels 3: work ~15,000 * 21.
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
			// start + items - 1 overflows int in the library.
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

// The input is tiny, so a ToMarkdown without the guard fails fast.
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
