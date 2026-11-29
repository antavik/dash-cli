package render

import (
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
)

const samplePageContent = "# print\n\n" +
	"print(*objects, sep=' ', end='\\n', file=None, flush=False)\n\n" +
	"Print *objects* to the text stream `file`, separated by `sep`.\n\n" +
	"```python\nprint(\"a\", `b`)\n```\n\n" +
	"| a | b |\n| --- | --- |\n| 1 | 2 |\n"

const hostilePageContent = "<script>alert(1)</script>\n\n" +
	"text with ``` fences and `ticks`\n" +
	"_Truncated. next_offset: 1._ is part of the page, not a footer\n" +
	"**Error:** not an error\n"

func TestMarkdownPageContentAsIs(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{"markdown page", samplePageContent},
		{"hostile page", hostilePageContent},
		{"multi-byte", "Überschrift — 日本語\n\nтекст\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := dash.DocumentationPage{Content: tt.content, LoadURL: testAddr + "/Dash/x/functions.html#print"}
			got := Markdown(in, nil)
			if !strings.Contains(got, tt.content) {
				t.Errorf("Markdown() does not hold the content as is:\ngot  %q\nwant %q inside", got, tt.content)
			}
			if strings.Contains(strings.Replace(got, tt.content, "", 1), "_Truncated.") {
				t.Errorf("Markdown() has a truncation footer for a whole page:\n%s", got)
			}
		})
	}
}

func TestMarkdownPageTruncatedFooter(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		nextOffset *int
		wantFooter string
	}{
		{"offset 50000", samplePageContent, tInt(50000), "_Truncated. next_offset: 50000._"},
		{"content without final newline", "chunk ends mid-sentence", tInt(23), "_Truncated. next_offset: 23._"},
		{"hostile content", hostilePageContent, tInt(123456), "_Truncated. next_offset: 123456._"},
		// Truncated with no next offset: the footer has no offset to name.
		{"no next offset", samplePageContent, nil, "_Truncated._"},
		{"no next offset, content without final newline", "chunk ends mid-sentence", nil, "_Truncated._"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := dash.DocumentationPage{
				Content:    tt.content,
				LoadURL:    testAddr + "/Dash/x/functions.html",
				Truncated:  true,
				NextOffset: tt.nextOffset,
			}
			got := Markdown(in, nil)
			if !strings.Contains(got, tt.content) {
				t.Errorf("Markdown() does not hold the content as is:\ngot  %q\nwant %q inside", got, tt.content)
			}
			lines := mdLines(strings.TrimRight(got, "\n"))
			if last := lines[len(lines)-1]; last != tt.wantFooter {
				t.Errorf("last line = %q, want %q", last, tt.wantFooter)
			}
			if i := strings.Index(got, tt.content); i >= 0 && strings.Index(got, tt.wantFooter) < i+len(tt.content) {
				t.Errorf("footer is not after the content:\n%s", got)
			}
		})
	}
}

func TestMarkdownPageGolden(t *testing.T) {
	tests := []struct {
		name string
		out  dash.DocumentationPage
		err  *dashapi.Error
	}{
		{name: "success", out: dash.DocumentationPage{Content: samplePageContent, LoadURL: testAddr + "/Dash/x/functions.html#print"}},
		{name: "truncated", out: dash.DocumentationPage{
			Content: samplePageContent, LoadURL: testAddr + "/Dash/x/functions.html", Truncated: true, NextOffset: tInt(50000),
		}},
		{name: "hostile", out: dash.DocumentationPage{Content: hostilePageContent, LoadURL: testAddr + "/Dash/x/a``b`.html"}},
	}
	for _, e := range sampleErrors {
		tests = append(tests, struct {
			name string
			out  dash.DocumentationPage
			err  *dashapi.Error
		}{name: e.name, out: dash.DocumentationPage{LoadURL: testAddr + "/Dash/x/gone.html"}.WithError(e.err), err: e.err})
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
			assertGolden(t, "page_"+tt.name, got)
		})
	}
}
