package render

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

func TestParseFormat(t *testing.T) {
	tests := []struct {
		in      string
		want    Format
		wantSet bool
		wantErr bool
	}{
		{in: "json", want: FormatJSON, wantSet: true},
		{in: "JSON", want: FormatJSON, wantSet: true},
		{in: "markdown", want: FormatMarkdown, wantSet: true},
		{in: "Markdown", want: FormatMarkdown, wantSet: true},
		{in: "md", want: FormatMarkdown, wantSet: true},
		{in: "MD", want: FormatMarkdown, wantSet: true},
		{in: "", want: FormatJSON, wantSet: false},
		{in: "yaml", wantErr: true},
		{in: "text", wantErr: true},
		{in: "jsonl", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(strconv.Quote(tt.in), func(t *testing.T) {
			got, set, err := ParseFormat(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseFormat(%q) = %v, %v, nil; want an error", tt.in, got, set)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseFormat(%q) error = %v", tt.in, err)
			}
			if got != tt.want || set != tt.wantSet {
				t.Errorf("ParseFormat(%q) = %v, %v; want %v, %v", tt.in, got, set, tt.want, tt.wantSet)
			}
		})
	}
}

func TestFormatZeroValueIsJSON(t *testing.T) {
	var f Format
	if f != FormatJSON {
		t.Errorf("zero Format = %v, want FormatJSON", f)
	}
	if FormatJSON == FormatMarkdown {
		t.Error("FormatJSON == FormatMarkdown")
	}
}

func TestJSON(t *testing.T) {
	hostile := "<b>a & b</b>"
	errText := "docset `x<y>` not found & gone."
	tests := []struct {
		name string
		in   any
		want string
	}{
		{
			name: "docsets keep < > & literal",
			in: dash.DocsetResults{
				Docsets: []dashapi.Docset{{Name: hostile, Identifier: "a&b", Platform: "p", FullTextSearch: "enabled"}},
				Total:   1,
			},
			want: `{"docsets":[{"name":"<b>a & b</b>","identifier":"a&b","platform":"p","full_text_search":"enabled","notice":null}],"truncated":false,"total":1,"error":null}`,
		},
		{
			name: "search with warning",
			in: dash.SearchResults{
				Results:   []dashapi.SearchResult{{Name: "a<b", Type: "Function", LoadURL: "http://127.0.0.1:1/Dash/x?a=1&b=2"}},
				Truncated: true,
				Warning:   tStr("<warn>"),
			},
			want: `{"results":[{"name":"a<b","type":"Function","platform":null,"load_url":"http://127.0.0.1:1/Dash/x?a=1&b=2","docset":null,"description":null,"language":null,"tags":null}],"truncated":true,"warning":"<warn>","error":null}`,
		},
		{
			name: "page",
			in: dash.DocumentationPage{
				Content:    "<p>a & b</p>\n",
				LoadURL:    "http://127.0.0.1:1/Dash/x?a=1&b=2",
				Truncated:  true,
				NextOffset: tInt(5),
			},
			want: `{"content":"<p>a & b</p>\n","load_url":"http://127.0.0.1:1/Dash/x?a=1&b=2","truncated":true,"next_offset":5,"error":null}`,
		},
		{
			name: "fts with error",
			in:   dash.FTSResult{Identifier: "a&b", Error: tStr(errText)},
			want: `{"result":false,"identifier":"a&b","error":"docset ` + "`x<y>`" + ` not found & gone."}`,
		},
		{
			name: "empty docsets from WithError",
			in:   dash.DocsetResults{}.WithError(&dashapi.Error{Kind: dashapi.Unavailable, Msg: "down.", Hint: "Retry."}),
			want: `{"docsets":[],"truncated":false,"total":0,"error":"down. Retry."}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := JSON(tt.in)
			if got != tt.want {
				t.Errorf("JSON() =\n  %s\nwant\n  %s", got, tt.want)
			}
			if strings.HasSuffix(got, "\n") {
				t.Error("JSON() ends with a newline")
			}
		})
	}
}

// TestPackageIsPure pins "no I/O, no globals": the non-test files declare no
// package-level variables and import nothing that does I/O.
func TestPackageIsPure(t *testing.T) {
	forbidden := map[string]bool{
		"io": true, "io/fs": true, "io/ioutil": true, "bufio": true,
		"os": true, "os/exec": true, "syscall": true,
		"net": true, "net/http": true,
		"log": true, "log/slog": true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		checked++
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if forbidden[p] {
				t.Errorf("%s imports %q; render must not do I/O", path, p)
			}
		}
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			if gd.Tok == token.VAR {
				t.Errorf("%s:%d declares a package-level var; render must have no globals",
					path, fset.Position(gd.Pos()).Line)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no non-test .go files in the package")
	}
}

// assertGolden compares got with testdata/<name>.golden, or rewrites the file
// with -update. Regenerate with: go test ./src/internal/render -update
func assertGolden(t *testing.T, name, got string) {
	t.Helper()
	golden := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden) //nolint:gosec // G304: golden names are chosen by the test
	if err != nil {
		t.Fatalf("%v (generate with: go test ./src/internal/render -update)", err)
	}
	if got != string(want) {
		t.Errorf("Markdown() differs from %s (regenerate with -update and review the diff): %s",
			golden, goldenDiff(got, string(want)))
	}
}

// goldenDiff describes where got and want first differ, line by line.
func goldenDiff(got, want string) string {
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
			return fmt.Sprintf("first difference at line %d:\ngot  %q\nwant %q", i+1, gl, wl)
		}
	}
	return fmt.Sprintf("got %d bytes, want %d bytes", len(got), len(want))
}

func tStr(s string) *string { return &s }
func tInt(n int) *int       { return &n }

// mdLines splits rendered Markdown into lines.
func mdLines(md string) []string { return strings.Split(md, "\n") }

// firstLine returns the first line of md.
func firstLine(md string) string {
	l, _, _ := strings.Cut(md, "\n")
	return l
}

// listItemCount counts top-level list items: unindented lines that start
// with a bullet or an ordered-list marker.
func listItemCount(md string) int {
	n := 0
	for _, l := range mdLines(md) {
		if strings.HasPrefix(l, "- ") || strings.HasPrefix(l, "* ") || strings.HasPrefix(l, "+ ") {
			n++
			continue
		}
		num, rest, ok := strings.Cut(l, ". ")
		if ok && rest != "" {
			if _, err := strconv.Atoi(num); err == nil {
				n++
			}
		}
	}
	return n
}

// assertNoTable fails when md contains a Markdown table row.
func assertNoTable(t *testing.T, md string) {
	t.Helper()
	for i, l := range mdLines(md) {
		if strings.HasPrefix(strings.TrimSpace(l), "|") {
			t.Errorf("line %d looks like a table row: %q", i+1, l)
		}
	}
}

// assertNoEmptyFieldMarks fails on traces of a rendered null or empty field.
func assertNoEmptyFieldMarks(t *testing.T, md string) {
	t.Helper()
	for _, s := range []string{"null", "<nil>", "()", "[]", "****", "__"} {
		if strings.Contains(md, s) {
			t.Errorf("Markdown contains %q, a trace of a null or empty field:\n%s", s, md)
		}
	}
	for i, l := range mdLines(md) {
		if strings.HasSuffix(strings.TrimRight(l, " "), ":") || strings.HasSuffix(strings.TrimRight(l, " "), ":**") {
			t.Errorf("line %d ends with a dangling label: %q", i+1, l)
		}
	}
}

// codeSpanLine parses a line that is exactly one inline code span (leading
// indentation allowed) and returns its content as CommonMark reads it, and
// the fence length.
func codeSpanLine(line string) (content string, fence int, ok bool) {
	s := strings.TrimLeft(line, " \t")
	fence = len(s) - len(strings.TrimLeft(s, "`"))
	if fence == 0 || len(s) < 2*fence+1 {
		return "", 0, false
	}
	open := s[:fence]
	if !strings.HasSuffix(s, open) {
		return "", 0, false
	}
	inner := s[fence : len(s)-fence]
	// A longer closing run would show up as a backtick next to the fence.
	if strings.HasPrefix(inner, "`") || strings.HasSuffix(inner, "`") {
		return "", 0, false
	}
	if longestBacktickRun(inner) == fence {
		return "", 0, false // would close early
	}
	if len(inner) >= 2 && inner[0] == ' ' && inner[len(inner)-1] == ' ' && strings.Trim(inner, " ") != "" {
		inner = inner[1 : len(inner)-1]
	}
	return inner, fence, true
}

func longestBacktickRun(s string) int {
	best, cur := 0, 0
	for _, r := range s {
		if r == '`' {
			cur++
			best = max(best, cur)
		} else {
			cur = 0
		}
	}
	return best
}

// assertLoadURLLine fails unless md has a line that is exactly one code span
// whose content is byte-equal to loadURL and whose fence is one longer than
// the longest backtick run in loadURL.
func assertLoadURLLine(t *testing.T, md, loadURL string) {
	t.Helper()
	for _, l := range mdLines(md) {
		content, fence, ok := codeSpanLine(l)
		if !ok || content != loadURL {
			continue
		}
		if want := longestBacktickRun(loadURL) + 1; fence != want {
			t.Errorf("load_url %q fenced with %d backticks, want %d: %q", loadURL, fence, want, l)
		}
		return
	}
	t.Errorf("no line is the load_url %q as inline code:\n%s", loadURL, md)
}

// hostileSingleLine are single-line values that try to open raw HTML or
// emphasis, each with its escaped form under the design §8.5 escape set.
var hostileSingleLine = []struct {
	name string
	in   string
	want string
}{
	{"script tag", "<script>alert(1)</script>", `\<script\>alert(1)\</script\>`},
	{"dunder", "__init__", `\_\_init\_\_`},
	{"backslash before tag", `\<script>`, `\\\<script\>`},
}

// assertNoRawHTMLOrEmphasis fails when md holds a "<" not escaped by an odd
// run of backslashes, or the raw value "__init__".
func assertNoRawHTMLOrEmphasis(t *testing.T, md string) {
	t.Helper()
	for i := 0; i < len(md); i++ {
		if md[i] != '<' {
			continue
		}
		n := 0
		for j := i - 1; j >= 0 && md[j] == '\\'; j-- {
			n++
		}
		if n%2 == 0 {
			t.Errorf("unescaped < at byte %d: %q", i, md)
		}
	}
	if strings.Contains(md, "__init__") {
		t.Errorf("Markdown contains raw __init__ (emphasis):\n%s", md)
	}
}

// sampleErrors are the error cases every Out type renders.
var sampleErrors = []struct {
	name string
	err  *dashapi.Error
}{
	{name: "error_hint", err: &dashapi.Error{Kind: dashapi.InvalidInput, Msg: "docset `rubyy` not found.", Hint: dashapi.HintListDocsets}},
	{name: "error_nohint", err: &dashapi.Error{Kind: dashapi.Failed, Msg: "internal error"}},
}
