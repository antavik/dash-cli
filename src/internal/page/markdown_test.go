package page

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/net/html"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// pageFixtureDir holds the pages captured from Dash 8.2.0 (plan T0.3). Each file
// starts with a "<status> <content-type>" line, then the body.
const pageFixtureDir = "../dashapi/dashapitest/testdata"

func TestToMarkdown(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		want    []string         // substrings of the Markdown
		wantRe  []*regexp.Regexp // patterns the Markdown must match
		notWant []string         // must not appear in the Markdown
	}{
		{
			name: "table is kept as a markdown table",
			src: `<table>
<thead><tr><th>Name</th><th>Type</th></tr></thead>
<tbody><tr><td>size</td><td>int</td></tr><tr><td>name</td><td>string</td></tr></tbody>
</table>`,
			wantRe: []*regexp.Regexp{
				regexp.MustCompile(`(?m)^\|\s*Name\s*\|\s*Type\s*\|$`),
				regexp.MustCompile(`(?m)^\|\s*:?-+:?\s*\|\s*:?-+:?\s*\|$`),
				regexp.MustCompile(`(?m)^\|\s*size\s*\|\s*int\s*\|$`),
				regexp.MustCompile(`(?m)^\|\s*name\s*\|\s*string\s*\|$`),
			},
			notWant: []string{"<table", "<td"},
		},
		{
			name:    "href-less dashAnchor before a heading renders as nothing",
			src:     `<a name="//dash_ref/Function/X/0" class="dashAnchor"></a><h2>X</h2>`,
			want:    []string{"## X"},
			notWant: []string{"[]()", "[]"},
		},
		{
			name:    "a name with text renders as its text only",
			src:     `<p><a name="n">Named text</a></p>`,
			want:    []string{"Named text"},
			notWant: []string{"[Named text]", "]("},
		},
		{
			name:    "link left empty by a dropped image disappears",
			src:     `<p>Before <a href="big.png"><img src="big.png"></a> after.</p>`,
			want:    []string{"Before", "after."},
			notWant: []string{"[](", "big.png"},
		},
		{
			name:    "inline image is dropped",
			src:     `<p>Before <img src="images/diagram.png" alt="diagram"> after.</p>`,
			want:    []string{"Before", "after."},
			notWant: []string{"![", "diagram.png"},
		},
		{
			name:    "figure image is dropped, caption kept",
			src:     `<figure><img src="images/figure.png" alt="figure"><figcaption>Figure caption.</figcaption></figure>`,
			want:    []string{"Figure caption."},
			notWant: []string{"![", "figure.png"},
		},
		{
			name: "absolute and relative links are kept",
			src:  `<p>See <a href="https://example.com/docs/overview">overview docs</a> and <a href="next.html#usage">next page</a>.</p>`,
			want: []string{"[overview docs](https://example.com/docs/overview)", "[next page](next.html#usage)"},
		},
		{
			name: "code block stays fenced and verbatim",
			src:  "<pre><code class=\"language-go\">func less(a, b int) bool {\n\treturn a &lt; b &amp;&amp; b &gt; 0\n}\n</code></pre>",
			wantRe: []*regexp.Regexp{
				regexp.MustCompile("(?s)```[a-z]*\nfunc less\\(a, b int\\) bool \\{\n\treturn a < b && b > 0\n\\}\n```"),
			},
			notWant: []string{"&lt;", "&amp;", `\<`},
		},
		{
			name:    "pre without code stays fenced",
			src:     "<pre>$ ls -la\ntotal 0\n</pre>",
			wantRe:  []*regexp.Regexp{regexp.MustCompile("(?s)```[a-z]*\n\\$ ls -la\ntotal 0\n```")},
			notWant: []string{"<pre"},
		},
		{
			name:    "heading becomes an ATX heading",
			src:     `<h2>Overview</h2><p>Body text.</p>`,
			wantRe:  []*regexp.Regexp{regexp.MustCompile(`(?m)^## Overview$`)},
			want:    []string{"Body text."},
			notWant: []string{"<h2"},
		},
		{
			name:    "script and style in the body are dropped",
			src:     `<p>Kept text.</p><script>var leakedScript = 1;</script><style>.leaked-style { color: red; }</style>`,
			want:    []string{"Kept text."},
			notWant: []string{"leakedScript", "leaked-style", "<script", "<style"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := testBody(t, "<html><body>"+tt.src+"</body></html>")
			md, err := ToMarkdown(body)
			if err != nil {
				t.Fatalf("ToMarkdown() error = %v", err)
			}
			checkMarkdown(t, md, tt.want, tt.wantRe, tt.notWant)
		})
	}
}

// TestToMarkdownConvertsOnlyTheNode checks that ToMarkdown renders the node it
// is given, not its siblings or the rest of the document.
func TestToMarkdownConvertsOnlyTheNode(t *testing.T) {
	doc := testParse(t, `<html><body>
<div id="before"><p>Before text.</p></div>
<div id="target"><p>Target text.</p></div>
<div id="after"><p>After text.</p></div>
</body></html>`)
	target := findElement(doc, func(n *html.Node) bool { return attr(n, "id") == "target" })
	if target == nil {
		t.Fatal("no #target in the test page")
	}
	md, err := ToMarkdown(target)
	if err != nil {
		t.Fatalf("ToMarkdown() error = %v", err)
	}
	if !strings.Contains(md, "Target text.") {
		t.Errorf("ToMarkdown() is missing the node's text; got:\n%s", md)
	}
	for _, s := range []string{"Before text.", "After text."} {
		if strings.Contains(md, s) {
			t.Errorf("ToMarkdown() contains sibling text %q; got:\n%s", s, md)
		}
	}
}

// TestToMarkdownAnchoredSection runs the anchored pipeline: ExtractSection on a
// heading anchor returns a new <div> with no parent (rule 2), and ToMarkdown
// must convert that detached root like any other node.
func TestToMarkdownAnchoredSection(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		anchor  string
		want    []string
		wantRe  []*regexp.Regexp
		notWant []string
	}{
		{
			name:   "features overview",
			src:    readTestdata(t, "markdown_features.html"),
			anchor: "overview",
			want:   []string{"[overview docs](https://example.com/docs/overview)", "Figure caption."},
			wantRe: []*regexp.Regexp{
				regexp.MustCompile(`(?m)^## Overview$`),
				regexp.MustCompile(`(?m)^\|\s*size\s*\|\s*int\s*\|\s*0\s*\|$`),
				regexp.MustCompile("(?s)```[a-z]*\nfunc less\\(a, b int\\) bool \\{\n\treturn a < b && b > 0\n\\}\n```"),
			},
			notWant: []string{"![", "featuresScript", "features-style"},
		},
		{
			name:    "pkg.go.dev function",
			src:     readTestdata(t, "pkg_go_dev_context.html"),
			anchor:  "WithTimeout",
			want:    []string{"WithTimeout returns WithDeadline(parent, time.Now().Add(timeout))."},
			notWant: []string{"WithTimeoutCause behaves like", "WithDeadlineCause behaves like"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			section := ExtractSection(testParse(t, tt.src), tt.anchor)
			if section == nil || section.Parent != nil {
				t.Fatalf("precondition: ExtractSection(%q) should return a detached heading section", tt.anchor)
			}
			md, err := ToMarkdown(section)
			if err != nil {
				t.Fatalf("ToMarkdown() error = %v", err)
			}
			checkMarkdown(t, md, tt.want, tt.wantRe, tt.notWant)
		})
	}
}

// TestToMarkdownGolden converts real pages through the page pipeline
// (ExtractSection fallback, then ToMarkdown) and compares with
// testdata/markdown_<name>.golden. Regenerate with: go test ./src/internal/page -update
func TestToMarkdownGolden(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		want    []string // content anchors that must survive conversion
		notWant []string // on top of the checks every page gets
	}{
		{
			name: "page_apple", path: filepath.Join(pageFixtureDir, "page_apple"),
			want:    []string{"typedef double CGFloat;", "The basic type for all floating-point values."},
			notWant: []string{"Prism"},
		},
		{
			// Its tables hold <pre> blocks inside <td>; their text must survive.
			name: "page_cheatsheet", path: filepath.Join(pageFixtureDir, "page_cheatsheet"),
			want: []string{"git clone ssh://user@domain.tld/repo.git", "Clone an existing repository"},
		},
		{
			name: "page_docset", path: filepath.Join(pageFixtureDir, "page_docset"),
			want:    []string{"WithTimeout returns WithDeadline(parent, time.Now().Add(timeout))."},
			notWant: []string{"gtmId", "loadScript("},
		},
		{
			name: "page_man", path: filepath.Join(pageFixtureDir, "page_man"),
			want: []string{"list directory contents"},
		},
		{
			name: "page_snippet", path: filepath.Join(pageFixtureDir, "page_snippet"),
			want: []string{"def foo():", `print('Hello world!")`},
		},
		{
			name: "page_usercontrib", path: filepath.Join(pageFixtureDir, "page_usercontrib"),
			want:    []string{"Constructs a tensor with no autograd history"},
			notWant: []string{"history.pushState", `"articleBody"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := testParse(t, readPageInput(t, tt.path))
			md, err := ToMarkdown(ExtractSection(doc, ""))
			if err != nil {
				t.Fatalf("ToMarkdown() error = %v", err)
			}
			// Behavioural checks first, so a bad golden can't hide them.
			if strings.TrimSpace(md) == "" {
				t.Fatal("ToMarkdown() returned no content")
			}
			if !utf8.ValidString(md) {
				t.Errorf("ToMarkdown() returned invalid UTF-8")
			}
			checkMarkdown(t, md, tt.want, nil, append([]string{"![", "[]()", "<script", "<style"}, tt.notWant...))

			golden := filepath.Join("testdata", "markdown_"+tt.name+".golden")
			if *update {
				if err := os.WriteFile(golden, []byte(md), 0o600); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden) //nolint:gosec // G304: golden names are chosen by the test
			if err != nil {
				t.Fatalf("%v (generate with: go test ./src/internal/page -update)", err)
			}
			if md != string(want) {
				t.Errorf("ToMarkdown() differs from %s (regenerate with -update and review the diff): %s",
					golden, firstDiff(md, string(want)))
			}
		})
	}
}

// firstDiff describes where got and want first differ, line by line, so a
// golden mismatch on a large page stays readable.
func firstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range max(len(g), len(w)) {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if i >= len(g) || i >= len(w) || gl != wl {
			return fmt.Sprintf("got %d bytes, want %d bytes; first difference at line %d:\ngot  %q\nwant %q",
				len(got), len(want), i+1, gl, wl)
		}
	}
	return fmt.Sprintf("got %d bytes, want %d bytes", len(got), len(want))
}

// readPageInput returns the HTML body of a captured Dash fixture, without its
// "<status> <content-type>" first line.
func readPageInput(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: paths are fixture paths chosen by the test
	if err != nil {
		t.Fatal(err)
	}
	status, body, ok := strings.Cut(string(b), "\n")
	if !ok || !strings.HasPrefix(status, "200 ") {
		t.Fatalf("%s: want a 200 fixture, first line is %q", path, status)
	}
	return body
}

// checkMarkdown reports every substring in want missing from md, every
// pattern in wantRe md does not match, and every substring in notWant found in md.
func checkMarkdown(t *testing.T, md string, want []string, wantRe []*regexp.Regexp, notWant []string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(md, s) {
			t.Errorf("ToMarkdown() is missing %q; got:\n%s", s, md)
		}
	}
	for _, re := range wantRe {
		if !re.MatchString(md) {
			t.Errorf("ToMarkdown() does not match %s; got:\n%s", re, md)
		}
	}
	for _, s := range notWant {
		if strings.Contains(md, s) {
			t.Errorf("ToMarkdown() contains %q; got:\n%s", s, md)
		}
	}
}

func testParse(t *testing.T, src string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func testBody(t *testing.T, src string) *html.Node {
	t.Helper()
	body := findElement(testParse(t, src), func(n *html.Node) bool { return n.Data == "body" })
	if body == nil {
		t.Fatal("no body in the test page")
	}
	return body
}
