package page

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// pythonThinAnchor and pythonOrphanAnchor are the inline pages of the Python
// tests test_walks_up_from_thin_anchor_element and
// test_walks_up_falls_back_when_no_block_parent.
const (
	pythonThinAnchor = `
<html><body>
  <div id="method-wrapper">
    <a id="method-i-foo"></a>
    <h2>foo</h2>
    <p>Foo description.</p>
  </div>
</body></html>`

	pythonOrphanAnchor = `
<html><body>
  <nav><a href="/">Home</a></nav>
  <a id="orphan-anchor"></a>
  <p>Content with no block wrapper.</p>
</body></html>`
)

func TestExtractSection(t *testing.T) {
	tests := []struct {
		name   string
		file   string // under testdata; used when src is ""
		src    string
		anchor string
		// root is the element name the returned node must have; "" leaves it unchecked
		// (a heading section may come back in any container).
		root    string
		wantID  string   // an element with this id must be in the result (root included)
		want    []string // substrings of the text content
		notWant []string // must not appear in the text content
		noElems []string // element names that must not appear in the result
	}{
		// The six Python TestExtractSection cases.
		{
			name: "python: extracts anchor section", file: "python_full_page.html", anchor: "method-i-sort_by",
			root: "div", wantID: "method-i-sort_by",
			want:    []string{"sort_by", "Sorts by the block return value."},
			notWant: []string{"Maps elements."},
		},
		{
			name: "python: strips nav when no anchor", file: "python_full_page.html", anchor: "",
			root:    "body",
			want:    []string{"sort_by", "Maps elements."},
			notWant: []string{"Home"},
			noElems: []string{"nav"},
		},
		{
			name: "python: strips sidebar when no anchor", file: "python_full_page.html", anchor: "",
			root:    "body",
			notWant: []string{"Item"},
			noElems: []string{"aside"},
		},
		{
			name: "python: falls back to nav strip when anchor not found", file: "python_full_page.html", anchor: "nonexistent-anchor",
			root:    "body",
			want:    []string{"sort_by"},
			noElems: []string{"nav"},
		},
		{
			// Python walks up to the wrapper div; the Go rules take the heading
			// that follows the thin anchor. Either way the description is in.
			name: "python: walks up from thin anchor element", src: pythonThinAnchor, anchor: "method-i-foo",
			want: []string{"foo", "Foo description."},
		},
		{
			name: "python: walks up falls back when no block parent", src: pythonOrphanAnchor, anchor: "orphan-anchor",
			root:    "body",
			want:    []string{"Content with no block wrapper."},
			notWant: []string{"Home"},
			noElems: []string{"nav"},
		},

		// Heading → the heading plus following siblings up to the next heading
		// of the same or a higher level.
		{
			name: "h1 runs to the next h1", file: "headings.html", anchor: "title",
			wantID:  "title",
			want:    []string{"Title", "Intro text.", "Alpha body.", "Alpha one deep body.", "Beta body."},
			notWant: []string{"Site header text.", "Second title", "Second title body."},
		},
		{
			name: "h2 keeps its lower-level subsections", file: "headings.html", anchor: "alpha",
			wantID:  "alpha",
			want:    []string{"Alpha", "Alpha body.", "Alpha one body.", "Alpha one deep body.", "Alpha two body."},
			notWant: []string{"Intro text.", "Beta", "Beta body."},
		},
		{
			name: "h3 stops at the next h3", file: "headings.html", anchor: "alpha-one",
			wantID:  "alpha-one",
			want:    []string{"Alpha one", "Alpha one body.", "Alpha one deep body."},
			notWant: []string{"Alpha body.", "Alpha two", "Alpha two body."},
		},
		{
			name: "h3 stops at a higher h2", file: "headings.html", anchor: "alpha-two",
			wantID:  "alpha-two",
			want:    []string{"Alpha two", "Alpha two body."},
			notWant: []string{"Alpha one body.", "Beta", "Beta body."},
		},
		{
			name: "h2 stops at a higher h1", file: "headings.html", anchor: "beta",
			wantID:  "beta",
			want:    []string{"Beta", "Beta body."},
			notWant: []string{"Alpha two body.", "Second title", "Second title body."},
		},

		// Thin element (a, span) just before a heading → that heading's section.
		{
			name: "thin a before a heading takes only that heading's section",
			src: `<html><body><div>
				<a id="x"></a>
				<h2 id="x-head">X</h2><p>X body.</p>
				<a id="y"></a>
				<h2 id="y-head">Y</h2><p>Y body.</p>
			</div></body></html>`,
			anchor:  "x",
			wantID:  "x-head",
			want:    []string{"X", "X body."},
			notWant: []string{"Y", "Y body."},
		},
		{
			name: "thin span before a heading",
			src: `<html><body><section>
				<p>Before.</p>
				<span id="s"></span><h3 id="s-head">S</h3><p>S body.</p>
				<h3>T</h3><p>T body.</p>
			</section></body></html>`,
			anchor:  "s",
			wantID:  "s-head",
			want:    []string{"S", "S body."},
			notWant: []string{"Before.", "T body."},
		},

		// Thin element with no following heading → nearest div, section, article or li.
		{
			name: "thin a in li",
			src: `<html><body><ul>
				<li>Other item.</li>
				<li><a id="x"></a><p>Item x body.</p></li>
			</ul><p>After list.</p></body></html>`,
			anchor: "x", root: "li",
			want:    []string{"Item x body."},
			notWant: []string{"Other item.", "After list."},
		},
		{
			name: "thin span in section",
			src: `<html><body><section><span id="x"></span><p>In section.</p></section>
				<p>After section.</p></body></html>`,
			anchor: "x", root: "section",
			want:    []string{"In section."},
			notWant: []string{"After section."},
		},
		{
			name: "thin span in article",
			src: `<html><body><article><p><span id="x">Lead.</span> In article.</p></article>
				<p>After article.</p></body></html>`,
			anchor: "x", root: "article",
			want:    []string{"Lead.", "In article."},
			notWant: []string{"After article."},
		},
		{
			// "A heading follows" means the next element sibling: a later,
			// non-adjacent heading does not count.
			name: "thin a with a non-adjacent later heading walks up",
			src: `<html><body><div><a id="x"></a><p>Intro.</p><h2>Later</h2><p>Later body.</p></div>
				<p>After.</p></body></html>`,
			anchor: "x", root: "div",
			want:    []string{"Intro.", "Later body."},
			notWant: []string{"After."},
		},
		{
			name: "thin a takes the nearest block ancestor",
			src: `<html><body><li><div><a id="x"></a><p>Inner div.</p></div><p>Outer li.</p></li>
				</body></html>`,
			anchor: "x", root: "div",
			want:    []string{"Inner div."},
			notWant: []string{"Outer li."},
		},

		// <a name="x"> is found like an id.
		{
			name: "a name before a heading",
			src: `<html><body>
				<a name="named"></a><h2 id="named-head">Named</h2><p>Named body.</p>
				<h2>Other</h2><p>Other body.</p>
			</body></html>`,
			anchor:  "named",
			wantID:  "named-head",
			want:    []string{"Named", "Named body."},
			notWant: []string{"Other body."},
		},
		{
			name: "a name in a div",
			src: `<html><body><div id="box"><a name="//apple_ref/Function/os.path.join"></a>
				<p>Join one or more path segments.</p></div><p>Outside box.</p></body></html>`,
			anchor: "//apple_ref/Function/os.path.join", root: "div", wantID: "box",
			want:    []string{"Join one or more path segments."},
			notWant: []string{"Outside box."},
		},
		{
			// A wrong match would return the div, not body.
			name:   "name on a div is not an anchor",
			src:    `<html><body><div name="q"><p>Form text.</p></div><p>Body text.</p></body></html>`,
			anchor: "q", root: "body",
			want: []string{"Form text.", "Body text."},
		},
		{
			name: "name on a meta is not an anchor",
			src: `<html><head><meta name="description" content="Meta text."></head><body>
				<p>Body text.</p></body></html>`,
			anchor: "description", root: "body",
			want: []string{"Body text."},
		},

		// An id on a block element → that element itself.
		{
			name:   "id on p",
			src:    `<html><body><div><p id="para">Para text.</p><p>Other para.</p></div></body></html>`,
			anchor: "para", root: "p", wantID: "para",
			want:    []string{"Para text."},
			notWant: []string{"Other para."},
		},
		{
			name: "id on section",
			src: `<html><body><section id="sec"><h2>Sec heading</h2><p>In sec.</p></section>
				<p>After sec.</p></body></html>`,
			anchor: "sec", root: "section", wantID: "sec",
			want:    []string{"Sec heading", "In sec."},
			notWant: []string{"After sec."},
		},
		{
			name: "id on dl",
			src: `<html><body><dl id="defs"><dt>Term</dt><dd>Definition.</dd></dl>
				<p>After defs.</p></body></html>`,
			anchor: "defs", root: "dl", wantID: "defs",
			want:    []string{"Term", "Definition."},
			notWant: []string{"After defs."},
		},

		// No anchor, or anchor not found → body without nav, aside, header, footer.
		{
			name: "fallback strips header, footer and nested aside",
			src: `<html><body><header>Header text.</header><nav>Nav text.</nav>
				<div><aside>Nested aside.</aside><p>Keep me.</p></div>
				<footer>Footer text.</footer></body></html>`,
			anchor: "", root: "body",
			want:    []string{"Keep me."},
			notWant: []string{"Header text.", "Nav text.", "Nested aside.", "Footer text."},
			noElems: []string{"header", "nav", "aside", "footer"},
		},

		// Excerpt of a real pkg.go.dev page served by Dash 8.2.0.
		{
			name: "dash: id on a function heading", file: "pkg_go_dev_context.html", anchor: "WithTimeout",
			wantID: "WithTimeout",
			want: []string{
				"WithTimeout returns WithDeadline(parent, time.Now().Add(timeout)).",
				"func slowOperationWithTimeout(ctx context.Context)",
				"context deadline exceeded",
			},
			notWant: []string{"WithDeadlineCause behaves like", "WithTimeoutCause behaves like", "Types body.", "Outline nav link"},
		},
		{
			// dash_ref load_urls resolve by id (the case above); in real data <a name>
			// matching happens only for //apple_ref/... anchors.
			name: "dash: a name on real dashAnchor markup", file: "pkg_go_dev_context.html",
			anchor:  "//dash_ref_WithTimeout/Function/WithTimeout/0",
			wantID:  "WithTimeout",
			want:    []string{"WithTimeout returns WithDeadline(parent, time.Now().Add(timeout))."},
			notWant: []string{"WithDeadlineCause behaves like", "WithTimeoutCause behaves like"},
		},
		{
			name: "dash: section heading runs to the next h3", file: "pkg_go_dev_context.html", anchor: "pkg-functions",
			wantID: "pkg-functions",
			want: []string{
				"Functions",
				"WithDeadlineCause behaves like",
				"WithTimeout returns WithDeadline",
				"WithTimeoutCause behaves like",
			},
			notWant: []string{"Canceled is the error", "var DeadlineExceeded", "Types body.", "Outline nav link", "Go header link", "Go footer link"},
		},
		{
			// A Go Sample entry: the id is on a details element, which is
			// neither a heading nor thin, so it is returned as is.
			name: "dash: id on an example details", file: "pkg_go_dev_context.html", anchor: "example-WithTimeout",
			root: "details", wantID: "example-WithTimeout",
			want:    []string{"This example passes a context with a timeout", "context deadline exceeded"},
			notWant: []string{"WithTimeout returns WithDeadline", "WithTimeoutCause behaves like"},
		},
		{
			// A Go Variable entry: a span with no sibling after it inside a pre.
			// The result is the enclosing declaration div, not the next heading's
			// section (h3#pkg-functions).
			name: "dash: id on a variable span", file: "pkg_go_dev_context.html", anchor: "DeadlineExceeded",
			root: "div", wantID: "DeadlineExceeded",
			want:    []string{"var DeadlineExceeded"},
			notWant: []string{"Canceled is the error", "var Canceled", "WithTimeout returns WithDeadline", "Functions"},
		},
		{
			name: "dash: no anchor", file: "pkg_go_dev_context.html", anchor: "",
			root:    "body",
			want:    []string{"var DeadlineExceeded", "WithTimeout returns WithDeadline", "Types body."},
			notWant: []string{"Go header link", "Outline nav link", "Go footer link"},
			noElems: []string{"header", "nav", "footer"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := tt.src
			if src == "" {
				src = readTestdata(t, tt.file)
			}
			doc, err := html.Parse(strings.NewReader(src))
			if err != nil {
				t.Fatalf("html.Parse: %v", err)
			}

			got := ExtractSection(doc, tt.anchor)
			if got == nil {
				t.Fatalf("ExtractSection(%q) = nil", tt.anchor)
			}
			if tt.root != "" && (got.Type != html.ElementNode || got.Data != tt.root) {
				t.Errorf("ExtractSection(%q) returned <%s> (node type %d), want <%s>", tt.anchor, got.Data, got.Type, tt.root)
			}
			if tt.wantID != "" && findElement(got, func(n *html.Node) bool { return attr(n, "id") == tt.wantID }) == nil {
				t.Errorf("ExtractSection(%q) has no element with id %q", tt.anchor, tt.wantID)
			}
			text := testText(got)
			for _, s := range tt.want {
				if !strings.Contains(text, s) {
					t.Errorf("ExtractSection(%q) text is missing %q; text:\n%s", tt.anchor, s, text)
				}
			}
			for _, s := range tt.notWant {
				if strings.Contains(text, s) {
					t.Errorf("ExtractSection(%q) text contains %q; text:\n%s", tt.anchor, s, text)
				}
			}
			for _, name := range tt.noElems {
				if findElement(got, func(n *html.Node) bool { return n.Data == name }) != nil {
					t.Errorf("ExtractSection(%q) still contains a <%s> element", tt.anchor, name)
				}
			}
		})
	}
}

// TestParseFragmentThenExtractSection runs the real flow on the load_urls captured
// from Dash 8.2.0 (src/internal/dash/testdata/load_urls.txt, lines 1 and 2).
func TestParseFragmentThenExtractSection(t *testing.T) {
	tests := []struct {
		name    string
		loadURL string
		root    string // "" leaves it unchecked
		wantID  string
		want    []string
		notWant []string
	}{
		{
			name:    "function",
			loadURL: "http://127.0.0.1:50810/Dash/qrwirqkv/pkg.go.dev/context@go1.27.html#//dash_ref_WithTimeout/Function/WithTimeout/0",
			wantID:  "WithTimeout",
			want:    []string{"WithTimeout returns WithDeadline(parent, time.Now().Add(timeout))."},
			notWant: []string{"WithDeadlineCause behaves like", "WithTimeoutCause behaves like", "Types body."},
		},
		{
			name:    "sample",
			loadURL: "http://127.0.0.1:50810/Dash/qrwirqkv/pkg.go.dev/context@go1.27.html#//dash_ref_example%2DWithTimeout/Sample/WithTimeout/0",
			root:    "details", wantID: "example-WithTimeout",
			want:    []string{"This example passes a context with a timeout"},
			notWant: []string{"WithTimeout returns WithDeadline", "WithTimeoutCause behaves like"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := html.Parse(strings.NewReader(readTestdata(t, "pkg_go_dev_context.html")))
			if err != nil {
				t.Fatalf("html.Parse: %v", err)
			}
			anchor, ok := ParseFragment(tt.loadURL)
			if !ok {
				t.Fatalf("ParseFragment(%q) found no anchor", tt.loadURL)
			}
			got := ExtractSection(doc, anchor)
			if got == nil {
				t.Fatalf("ExtractSection(%q) = nil", anchor)
			}
			if tt.root != "" && (got.Type != html.ElementNode || got.Data != tt.root) {
				t.Errorf("ExtractSection(%q) returned <%s>, want <%s>", anchor, got.Data, tt.root)
			}
			if findElement(got, func(n *html.Node) bool { return attr(n, "id") == tt.wantID }) == nil {
				t.Errorf("ExtractSection(%q) has no element with id %q", anchor, tt.wantID)
			}
			text := testText(got)
			for _, s := range tt.want {
				if !strings.Contains(text, s) {
					t.Errorf("ExtractSection(%q) text is missing %q", anchor, s)
				}
			}
			for _, s := range tt.notWant {
				if strings.Contains(text, s) {
					t.Errorf("ExtractSection(%q) text contains %q", anchor, s)
				}
			}
		})
	}
}

func readTestdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name)) //nolint:gosec // G304: names are fixture names chosen by the test
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// testText joins the text nodes under n, in document order.
func testText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// skippedRootPages has one page per element the converter removes, each with
// that element carrying id "x" and content that must never be rendered.
// Spans and bracket runs are kept small: these pages may reach the converter.
var skippedRootPages = []struct {
	tag  string
	page string
}{
	{"script", `<html><body><p>before</p><script id=x>SKIPPED` + "[[[[" + `</script><p>after</p></body></html>`},
	{"style", `<html><body><p>before</p><style id=x>SKIPPED` + "[[[[" + `</style><p>after</p></body></html>`},
	{"template", `<html><body><p>before</p><template id=x><p>SKIPPED</p><table><tr><td colspan=3 rowspan=3>SKIPPED</td></tr></table></template><p>after</p></body></html>`},
	{"noscript", `<html><body><p>before</p><noscript id=x>SKIPPED` + "[[[[" + `</noscript><p>after</p></body></html>`},
	{"textarea", `<html><body><p>before</p><textarea id=x>SKIPPED` + "[[[[" + `</textarea><p>after</p></body></html>`},
	{"iframe", `<html><body><p>before</p><iframe id=x>SKIPPED` + "[[[[" + `</iframe><p>after</p></body></html>`},
	{"head", `<html><head id=x><title>SKIPPED</title></head><body><p>before</p><p>after</p></body></html>`},
	{"img", `<html><body><p>before</p><img id=x alt=SKIPPED src=a.png><p>after</p></body></html>`},
	{"input", `<html><body><p>before</p><input id=x value=SKIPPED><p>after</p></body></html>`},
	{"link", `<html><body><p>before</p><link id=x href=SKIPPED><p>after</p></body></html>`},
	{"meta", `<html><body><p>before</p><meta id=x content=SKIPPED><p>after</p></body></html>`},
}

// Audit A-102 follow-up (root bypass): an anchor naming an element the
// converter removes must not select it. The guard skips such an element
// entirely, but the converter only detaches the root and renders its children,
// so returning it let unguarded content through. ExtractSection falls back
// exactly as for an anchor that is not on the page.
func TestExtractSectionIgnoresRemovedElements(t *testing.T) {
	for _, tt := range skippedRootPages {
		t.Run(tt.tag, func(t *testing.T) {
			got := ExtractSection(testParse(t, tt.page), "x")
			if got == nil {
				t.Fatal(`ExtractSection("x") = nil`)
			}
			if got.Data == tt.tag {
				t.Fatalf(`ExtractSection("x") returned the <%s> the converter removes`, tt.tag)
			}
			want := ExtractSection(testParse(t, tt.page), "no-such-anchor")
			if g, w := renderHTML(t, got), renderHTML(t, want); g != w {
				t.Errorf("ExtractSection(\"x\") =\n%s\nwant the not-found fallback\n%s", g, w)
			}
			md, err := ToMarkdown(got)
			if err != nil {
				t.Fatalf("ToMarkdown() error = %v", err)
			}
			checkMarkdown(t, md, []string{"before", "after"}, nil, []string{"SKIPPED"})
		})
	}
}

func renderHTML(t *testing.T, n *html.Node) string {
	t.Helper()
	var b strings.Builder
	if err := html.Render(&b, n); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
