package render

import (
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
)

const testAddr = "http://127.0.0.1:50810"

func sampleSearchResults() []dashapi.SearchResult {
	return []dashapi.SearchResult{
		{
			Name:        "print",
			Type:        "Function",
			Platform:    tStr("python"),
			LoadURL:     testAddr + "/Dash/bpvgjhhr/library/functions.html#print",
			Docset:      tStr("Python 3"),
			Description: tStr("Built-in Functions"),
			Language:    tStr("python"),
			Tags:        tStr("io"),
		},
		{
			Name:    "fmt.Println",
			Type:    "Function",
			LoadURL: testAddr + "/Dash/xyzzy/fmt/index.html#Println",
			Docset:  tStr("Go"),
		},
	}
}

func TestMarkdownSearchHeader(t *testing.T) {
	tests := []struct {
		name      string
		in        dash.SearchResults
		want      string
		truncated bool
	}{
		{name: "two results", in: dash.SearchResults{Results: sampleSearchResults()}, want: "2 results"},
		{name: "no results", in: dash.SearchResults{Results: []dashapi.SearchResult{}}, want: "0 results"},
		{
			name:      "truncated",
			in:        dash.SearchResults{Results: sampleSearchResults(), Truncated: true},
			want:      "2 results",
			truncated: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Markdown(tt.in, nil)
			header := firstLine(got)
			if !strings.Contains(header, tt.want) {
				t.Errorf("header = %q, want it to contain %q", header, tt.want)
			}
			if tt.truncated != strings.Contains(header, "(truncated)") {
				t.Errorf("header = %q, want (truncated) = %v", header, tt.truncated)
			}
			if !tt.truncated && strings.Contains(got, "(truncated)") {
				t.Errorf("Markdown() mentions (truncated) for a full list:\n%s", got)
			}
			if strings.HasSuffix(got, "\n") {
				t.Errorf("Markdown() ends with a newline; the CLI adds the only one")
			}
		})
	}
}

func TestMarkdownSearchListItems(t *testing.T) {
	in := dash.SearchResults{Results: sampleSearchResults()}
	got := Markdown(in, nil)

	assertNoTable(t, got)
	if n := listItemCount(got); n != len(in.Results) {
		t.Errorf("Markdown() has %d top-level list items, want %d:\n%s", n, len(in.Results), got)
	}
	for _, v := range []string{"print", "Function", "python", "Python 3", "Built-in Functions", "io", "fmt.Println", "Go"} {
		if !strings.Contains(got, v) {
			t.Errorf("Markdown() lacks %q:\n%s", v, got)
		}
	}
	for _, r := range in.Results {
		assertLoadURLLine(t, got, r.LoadURL)
	}
}

// A nil and an empty optional field render the same way: not at all.
func TestMarkdownSearchOmitsNullAndEmpty(t *testing.T) {
	base := dashapi.SearchResult{Name: "Println", Type: "Function", LoadURL: testAddr + "/Dash/x/fmt.html"}
	empty := base
	empty.Platform, empty.Docset, empty.Description, empty.Language, empty.Tags =
		tStr(""), tStr(""), tStr(""), tStr(""), tStr("")

	gotNil := Markdown(dash.SearchResults{Results: []dashapi.SearchResult{base}}, nil)
	gotEmpty := Markdown(dash.SearchResults{Results: []dashapi.SearchResult{empty}}, nil)
	if gotNil != gotEmpty {
		t.Errorf("nil and empty fields render differently:\nnil:   %q\nempty: %q", gotNil, gotEmpty)
	}
	assertNoEmptyFieldMarks(t, gotNil)
	assertLoadURLLine(t, gotNil, base.LoadURL)

	// Empty Type is omitted too.
	noType := base
	noType.Type = ""
	assertNoEmptyFieldMarks(t, Markdown(dash.SearchResults{Results: []dashapi.SearchResult{noType}}, nil))
}

// The load_url is a line of its own holding one code span, byte-equal to the
// JSON value; the fence is one longer than the longest backtick run, padded
// with a space when the value starts or ends with a backtick (CommonMark).
func TestMarkdownSearchLoadURLFence(t *testing.T) {
	tests := []struct {
		name     string
		loadURL  string
		wantLine string
	}{
		{"plain", testAddr + "/Dash/a/b.html#x", "`" + testAddr + "/Dash/a/b.html#x`"},
		{"one backtick inside", testAddr + "/Dash/a`b.html", "``" + testAddr + "/Dash/a`b.html``"},
		{"run of two inside", testAddr + "/Dash/a``b`c.html", "```" + testAddr + "/Dash/a``b`c.html```"},
		{"run of three inside", testAddr + "/Dash/a```b", "````" + testAddr + "/Dash/a```b````"},
		{"leading backtick", "`" + testAddr + "/Dash/x", "`` `" + testAddr + "/Dash/x ``"},
		{"trailing backtick", testAddr + "/Dash/x`", "`` " + testAddr + "/Dash/x` ``"},
		{"both ends", "``" + testAddr + "/Dash/x`", "``` ``" + testAddr + "/Dash/x` ```"},
		{"query and fragment", testAddr + "/Dash/x/i.html?a=1&b=<2>#frag", "`" + testAddr + "/Dash/x/i.html?a=1&b=<2>#frag`"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := dash.SearchResults{Results: []dashapi.SearchResult{{Name: "n", Type: "Function", LoadURL: tt.loadURL}}}
			got := Markdown(in, nil)
			found := false
			for _, l := range mdLines(got) {
				if strings.TrimLeft(l, " \t") == tt.wantLine {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("no line is %q:\n%s", tt.wantLine, got)
			}
			assertLoadURLLine(t, got, tt.loadURL)
		})
	}
}

func TestMarkdownSearchSingleLineFields(t *testing.T) {
	type setter func(r *dashapi.SearchResult, v string)
	fields := []struct {
		name string
		set  setter
	}{
		{"name", func(r *dashapi.SearchResult, v string) { r.Name = v }},
		{"type", func(r *dashapi.SearchResult, v string) { r.Type = v }},
		{"platform", func(r *dashapi.SearchResult, v string) { r.Platform = &v }},
		{"docset", func(r *dashapi.SearchResult, v string) { r.Docset = &v }},
		{"description", func(r *dashapi.SearchResult, v string) { r.Description = &v }},
		{"language", func(r *dashapi.SearchResult, v string) { r.Language = &v }},
		{"tags", func(r *dashapi.SearchResult, v string) { r.Tags = &v }},
	}
	values := []struct {
		name    string
		in      string
		want    string
		notWant string
	}{
		{"newline", "first\nsecond", "first second", "first\nsecond"},
		{"newlines collapse", "alpha\n\nbeta", "alpha beta", "alpha\n"},
		{"backtick", "a`b", "a\\`b", "a`b"},
		{"backticks", "``x``", "\\`\\`x\\`\\`", "`x`"},
	}
	for _, f := range fields {
		for _, v := range values {
			t.Run(f.name+"/"+v.name, func(t *testing.T) {
				r := dashapi.SearchResult{Name: "Name", Type: "Type", LoadURL: testAddr + "/Dash/x/i.html"}
				f.set(&r, v.in)
				got := Markdown(dash.SearchResults{Results: []dashapi.SearchResult{r}}, nil)
				if !strings.Contains(got, v.want) {
					t.Errorf("Markdown() lacks %q:\n%s", v.want, got)
				}
				if strings.Contains(got, v.notWant) {
					t.Errorf("Markdown() contains %q:\n%s", v.notWant, got)
				}
				assertLoadURLLine(t, got, r.LoadURL)
			})
		}
	}
}

func TestMarkdownSearchWarning(t *testing.T) {
	tests := []struct {
		name    string
		in      dash.SearchResults
		warning string
		count   string
	}{
		{
			name:    "nothing found",
			in:      dash.SearchResults{Results: []dashapi.SearchResult{}, Warning: tStr("Nothing found. Try to search for fewer terms.")},
			warning: "Nothing found. Try to search for fewer terms.",
			count:   "0 results",
		},
		{
			name:    "dash message with results",
			in:      dash.SearchResults{Results: sampleSearchResults(), Truncated: true, Warning: tStr("Results were truncated.")},
			warning: "Results were truncated.",
			count:   "2 results",
		},
		{
			name:    "multi-line message stays on the first line",
			in:      dash.SearchResults{Results: []dashapi.SearchResult{}, Warning: tStr("Some docsets\nare not installed")},
			warning: "Some docsets are not installed",
			count:   "0 results",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Markdown(tt.in, nil)
			first := firstLine(got)
			if first != "_"+tt.warning+"_" && first != "*"+tt.warning+"*" {
				t.Errorf("first line = %q, want %q in italics", first, tt.warning)
			}
			_, rest, _ := strings.Cut(got, "\n")
			if !strings.Contains(rest, tt.count) {
				t.Errorf("Markdown() lacks the header %q after the warning:\n%s", tt.count, got)
			}
		})
	}

	t.Run("no warning, no italic line", func(t *testing.T) {
		got := Markdown(dash.SearchResults{Results: sampleSearchResults()}, nil)
		first := firstLine(got)
		if strings.HasPrefix(first, "_") || (strings.HasPrefix(first, "*") && !strings.HasPrefix(first, "**")) {
			t.Errorf("first line = %q, want the header", first)
		}
	})
}

// TestMarkdownSearchHostile renders values that try to break out of their
// Markdown context.
func TestMarkdownSearchHostile(t *testing.T) {
	results := hostileSearchResults()
	got := Markdown(dash.SearchResults{Results: results}, nil)
	for _, r := range results {
		assertLoadURLLine(t, got, r.LoadURL)
	}
	for _, s := range []string{"Func\\`tion", "line1 line2 line3", "Doc set"} {
		if !strings.Contains(got, s) {
			t.Errorf("Markdown() lacks %q:\n%s", s, got)
		}
	}
	for _, s := range []string{"line1\n", "Doc\nset", "Func`tion"} {
		if strings.Contains(got, s) {
			t.Errorf("Markdown() contains %q:\n%s", s, got)
		}
	}
	if n := listItemCount(got); n != len(results) {
		t.Errorf("Markdown() has %d top-level list items, want %d:\n%s", n, len(results), got)
	}
}

// TestMarkdownSearchHostileEscapes: every single-line search field, and the
// warning, escapes raw HTML and emphasis (design §8.5).
func TestMarkdownSearchHostileEscapes(t *testing.T) {
	fields := []struct {
		name string
		set  func(o *dash.SearchResults, v string)
	}{
		{"name", func(o *dash.SearchResults, v string) { o.Results[0].Name = v }},
		{"type", func(o *dash.SearchResults, v string) { o.Results[0].Type = v }},
		{"description", func(o *dash.SearchResults, v string) { o.Results[0].Description = &v }},
		{"docset", func(o *dash.SearchResults, v string) { o.Results[0].Docset = &v }},
		{"platform", func(o *dash.SearchResults, v string) { o.Results[0].Platform = &v }},
		{"language", func(o *dash.SearchResults, v string) { o.Results[0].Language = &v }},
		{"tags", func(o *dash.SearchResults, v string) { o.Results[0].Tags = &v }},
		{"warning", func(o *dash.SearchResults, v string) { o.Warning = &v }},
	}
	for _, f := range fields {
		for _, v := range hostileSingleLine {
			t.Run(f.name+"/"+v.name, func(t *testing.T) {
				o := dash.SearchResults{Results: []dashapi.SearchResult{
					{Name: "Name", Type: "Type", LoadURL: testAddr + "/Dash/x/i.html"},
				}}
				f.set(&o, v.in)
				got := Markdown(o, nil)
				if !strings.Contains(got, v.want) {
					t.Errorf("Markdown() lacks %q:\n%s", v.want, got)
				}
				assertNoRawHTMLOrEmphasis(t, got)
				assertLoadURLLine(t, got, o.Results[0].LoadURL)
			})
		}
	}
}

func hostileSearchResults() []dashapi.SearchResult {
	return []dashapi.SearchResult{
		{
			Name:        "<script>alert(1)</script>",
			Type:        "Func`tion",
			Platform:    tStr("[link](javascript:alert(1))"),
			LoadURL:     testAddr + "/Dash/x/a``b`.html?q=<script>#`frag",
			Docset:      tStr("Doc\nset"),
			Description: tStr("line1\nline2\n\nline3"),
			Tags:        tStr("- not a list item"),
		},
		{
			Name:    "# not a heading",
			Type:    "Method",
			LoadURL: testAddr + "/Dash/x/end.html`",
		},
	}
}

func TestMarkdownSearchGolden(t *testing.T) {
	tests := []struct {
		name string
		out  dash.SearchResults
		err  *dashapi.Error
	}{
		{name: "success", out: dash.SearchResults{Results: sampleSearchResults()}},
		{name: "truncated", out: dash.SearchResults{Results: sampleSearchResults()[:1], Truncated: true}},
		{name: "warning", out: dash.SearchResults{
			Results: []dashapi.SearchResult{},
			Warning: tStr("Nothing found. Try to search for fewer terms."),
		}},
		{name: "hostile", out: dash.SearchResults{Results: hostileSearchResults()}},
	}
	for _, e := range sampleErrors {
		tests = append(tests, struct {
			name string
			out  dash.SearchResults
			err  *dashapi.Error
		}{name: e.name, out: dash.SearchResults{}.WithError(e.err), err: e.err})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			if tt.err != nil {
				err = tt.err
			}
			got := Markdown(tt.out, err)
			if got == "" {
				t.Fatal("Markdown() returned nothing")
			}
			assertGolden(t, "search_"+tt.name, got)
		})
	}
}
