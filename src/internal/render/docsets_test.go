package render

import (
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
)

func sampleDocsets() []dashapi.Docset {
	return []dashapi.Docset{
		{Name: "Python 3", Identifier: "python3", Platform: "python", FullTextSearch: "enabled"},
		{Name: "Go", Identifier: "go", Platform: "go", FullTextSearch: "not supported", Notice: tStr("Docset is being indexed")},
		{Name: "Git", Identifier: "git", Platform: "git", FullTextSearch: "disabled"},
	}
}

func TestMarkdownDocsetsHeader(t *testing.T) {
	tests := []struct {
		name      string
		in        dash.DocsetResults
		wantCount string
		truncated bool
	}{
		{
			name:      "three results",
			in:        dash.DocsetResults{Docsets: sampleDocsets(), Total: 3},
			wantCount: "3 results",
		},
		{
			name:      "no results",
			in:        dash.DocsetResults{Docsets: []dashapi.Docset{}, Total: 0},
			wantCount: "0 results",
		},
		{
			name:      "truncated",
			in:        dash.DocsetResults{Docsets: sampleDocsets()[:2], Truncated: true, Total: 3},
			wantCount: "results",
			truncated: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Markdown(tt.in, nil)
			header := firstLine(got)
			if !strings.Contains(header, tt.wantCount) {
				t.Errorf("header = %q, want it to contain %q", header, tt.wantCount)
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

func TestMarkdownDocsetsListItems(t *testing.T) {
	in := dash.DocsetResults{Docsets: sampleDocsets(), Total: 3}
	got := Markdown(in, nil)

	assertNoTable(t, got)
	if n := listItemCount(got); n != len(in.Docsets) {
		t.Errorf("Markdown() has %d top-level list items, want %d:\n%s", n, len(in.Docsets), got)
	}
	for _, d := range in.Docsets {
		for _, v := range []string{d.Name, d.Identifier, d.Platform, d.FullTextSearch} {
			if !strings.Contains(got, v) {
				t.Errorf("Markdown() lacks %q:\n%s", v, got)
			}
		}
	}
	if !strings.Contains(got, "Docset is being indexed") {
		t.Errorf("Markdown() lacks the notice:\n%s", got)
	}
}

// A nil and an empty optional field render the same way: not at all.
func TestMarkdownDocsetsOmitsNullAndEmpty(t *testing.T) {
	nilNotice := dash.DocsetResults{
		Docsets: []dashapi.Docset{{Name: "Go", Identifier: "go"}},
		Total:   1,
	}
	emptyNotice := dash.DocsetResults{
		Docsets: []dashapi.Docset{{Name: "Go", Identifier: "go", Notice: tStr("")}},
		Total:   1,
	}
	gotNil := Markdown(nilNotice, nil)
	gotEmpty := Markdown(emptyNotice, nil)
	if gotNil != gotEmpty {
		t.Errorf("nil and empty notice render differently:\nnil:   %q\nempty: %q", gotNil, gotEmpty)
	}
	assertNoEmptyFieldMarks(t, gotNil)
}

func TestMarkdownDocsetsSingleLineFields(t *testing.T) {
	tests := []struct {
		name    string
		set     func(d *dashapi.Docset, v string)
		in      string
		want    string
		notWant string
	}{
		{"name newline", func(d *dashapi.Docset, v string) { d.Name = v }, "Python\n3", "Python 3", "Python\n3"},
		{"name newlines collapse", func(d *dashapi.Docset, v string) { d.Name = v }, "Py\n\nthon", "Py thon", "Py\n"},
		{"identifier newline", func(d *dashapi.Docset, v string) { d.Identifier = v }, "py\nthon", "py thon", "py\nthon"},
		{"platform newline", func(d *dashapi.Docset, v string) { d.Platform = v }, "mac\nos", "mac os", "mac\nos"},
		{"fts newline", func(d *dashapi.Docset, v string) { d.FullTextSearch = v }, "not\nsupported", "not supported", "not\nsupported"},
		{"notice newline", func(d *dashapi.Docset, v string) { d.Notice = &v }, "being\nindexed", "being indexed", "being\nindexed"},
		{"name backtick", func(d *dashapi.Docset, v string) { d.Name = v }, "Py`thon", "Py\\`thon", "Py`thon"},
		{"identifier backtick", func(d *dashapi.Docset, v string) { d.Identifier = v }, "py`thon", "py\\`thon", "py`thon"},
		{"notice backtick", func(d *dashapi.Docset, v string) { d.Notice = &v }, "see `x`", "see \\`x\\`", "see `x`"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := dashapi.Docset{Name: "Name", Identifier: "ident", Platform: "plat", FullTextSearch: "enabled"}
			tt.set(&d, tt.in)
			got := Markdown(dash.DocsetResults{Docsets: []dashapi.Docset{d}, Total: 1}, nil)
			if !strings.Contains(got, tt.want) {
				t.Errorf("Markdown() lacks %q:\n%s", tt.want, got)
			}
			if strings.Contains(got, tt.notWant) {
				t.Errorf("Markdown() contains %q:\n%s", tt.notWant, got)
			}
		})
	}
}

// TestMarkdownDocsetsHostileEscapes: every single-line docset field escapes
// raw HTML and emphasis (design §8.5).
func TestMarkdownDocsetsHostileEscapes(t *testing.T) {
	fields := []struct {
		name string
		set  func(d *dashapi.Docset, v string)
	}{
		{"name", func(d *dashapi.Docset, v string) { d.Name = v }},
		{"identifier", func(d *dashapi.Docset, v string) { d.Identifier = v }},
		{"platform", func(d *dashapi.Docset, v string) { d.Platform = v }},
		{"full-text search", func(d *dashapi.Docset, v string) { d.FullTextSearch = v }},
		{"notice", func(d *dashapi.Docset, v string) { d.Notice = &v }},
	}
	for _, f := range fields {
		for _, v := range hostileSingleLine {
			t.Run(f.name+"/"+v.name, func(t *testing.T) {
				d := dashapi.Docset{Name: "Name", Identifier: "ident", Platform: "plat", FullTextSearch: "enabled"}
				f.set(&d, v.in)
				got := Markdown(dash.DocsetResults{Docsets: []dashapi.Docset{d}, Total: 1}, nil)
				if !strings.Contains(got, v.want) {
					t.Errorf("Markdown() lacks %q:\n%s", v.want, got)
				}
				assertNoRawHTMLOrEmphasis(t, got)
			})
		}
	}
}

func TestMarkdownDocsetsGolden(t *testing.T) {
	tests := []struct {
		name string
		out  dash.DocsetResults
		err  *dashapi.Error
	}{
		{name: "success", out: dash.DocsetResults{Docsets: sampleDocsets(), Total: 3}},
		{name: "truncated", out: dash.DocsetResults{Docsets: sampleDocsets()[:2], Truncated: true, Total: 3}},
		{name: "empty", out: dash.DocsetResults{Docsets: []dashapi.Docset{}}},
		{name: "hostile", out: dash.DocsetResults{
			Docsets: []dashapi.Docset{{
				Name:           "<script>alert(1)</script>",
				Identifier:     "id`with``ticks",
				Platform:       "multi\nline\n\nplatform",
				FullTextSearch: "enabled",
				Notice:         tStr("<img src=x onerror=alert(1)> `rm -rf`\n**bold**"),
			}},
			Total: 1,
		}},
	}
	for _, e := range sampleErrors {
		tests = append(tests, struct {
			name string
			out  dash.DocsetResults
			err  *dashapi.Error
		}{name: e.name, out: dash.DocsetResults{}.WithError(e.err), err: e.err})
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
			assertGolden(t, "docsets_"+tt.name, got)
		})
	}
}
