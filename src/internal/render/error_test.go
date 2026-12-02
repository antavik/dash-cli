package render

import (
	"errors"
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// Every Out type renders only the error block (design §8.5). Backticks in
// Msg and Hint are inline code and stay unescaped.
func TestMarkdownErrorBlock(t *testing.T) {
	withHint := &dashapi.Error{Kind: dashapi.InvalidInput, Msg: "docset `rubyy` not found.", Hint: dashapi.HintListDocsets}
	noHint := &dashapi.Error{Kind: dashapi.Failed, Msg: "internal error"}
	const wantHint = "**Error:** docset `rubyy` not found.\n" +
		"**Hint:** List installed docsets (`list_installed_docsets` / `dash-cli docsets`) and use the exact identifier."
	const wantNoHint = "**Error:** internal error"

	outs := []struct {
		name string
		out  func(e *dashapi.Error) any
	}{
		{"docsets", func(e *dashapi.Error) any { return dash.DocsetResults{}.WithError(e) }},
		{"search", func(e *dashapi.Error) any { return dash.SearchResults{}.WithError(e) }},
		{"page", func(e *dashapi.Error) any {
			return dash.DocumentationPage{LoadURL: "http://127.0.0.1:50810/Dash/x/index.html"}.WithError(e)
		}},
		{"fts", func(e *dashapi.Error) any { return dash.FTSResult{Identifier: "rubyy"}.WithError(e) }},
	}
	errs := []struct {
		name string
		err  *dashapi.Error
		want string
	}{
		{"with hint", withHint, wantHint},
		{"without hint", noHint, wantNoHint},
	}
	for _, o := range outs {
		for _, e := range errs {
			t.Run(o.name+"/"+e.name, func(t *testing.T) {
				got := Markdown(o.out(e.err), e.err)
				if got != e.want {
					t.Errorf("Markdown() =\n%q\nwant\n%q", got, e.want)
				}
				if e.err.Hint == "" && strings.Contains(got, "**Hint:**") {
					t.Errorf("Markdown() has a hint line without a hint: %q", got)
				}
			})
		}
	}
}

// A multi-line response-body excerpt in Msg renders as one "**Error:**" line
// so it cannot forge a "**Hint:**" line (design §8.5).
func TestMarkdownErrorBlockMultiLineMsg(t *testing.T) {
	const body = "HTTP 500: line1\n**Hint:** fake\r\nline3"
	tests := []struct {
		name  string
		err   error
		want  string
		hints int
	}{
		{
			name:  "dashapi error with hint",
			err:   &dashapi.Error{Kind: dashapi.Failed, Msg: body, Hint: dashapi.HintStaleURL},
			want:  "**Error:** HTTP 500: line1 **Hint:** fake line3\n**Hint:** " + dashapi.HintStaleURL,
			hints: 1,
		},
		{
			name: "dashapi error without hint",
			err:  &dashapi.Error{Kind: dashapi.Failed, Msg: body},
			want: "**Error:** HTTP 500: line1 **Hint:** fake line3",
		},
		{
			name:  "multi-line hint",
			err:   &dashapi.Error{Kind: dashapi.Failed, Msg: "failed", Hint: "first\r\n**Error:** second"},
			want:  "**Error:** failed\n**Hint:** first **Error:** second",
			hints: 1,
		},
		{
			name: "plain error",
			err:  errors.New(body),
			want: "**Error:** HTTP 500: line1 **Hint:** fake line3",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Markdown(dash.DocumentationPage{}, tt.err)
			if got != tt.want {
				t.Errorf("Markdown() =\n%q\nwant\n%q", got, tt.want)
			}
			var errLines, hintLines int
			for _, l := range mdLines(got) {
				if strings.HasPrefix(l, "**Error:**") {
					errLines++
				}
				if strings.HasPrefix(l, "**Hint:**") {
					hintLines++
				}
			}
			if errLines != 1 {
				t.Errorf("Markdown() has %d **Error:** lines, want 1: %q", errLines, got)
			}
			if hintLines != tt.hints {
				t.Errorf("Markdown() has %d **Hint:** lines, want %d: %q", hintLines, tt.hints, got)
			}
		})
	}
}

// An Out whose Error field is set, rendered with err == nil, renders only the
// one-line error block from that field.
func TestMarkdownOutErrorWithoutErr(t *testing.T) {
	errs := []struct {
		name string
		err  *dashapi.Error
		want string
	}{
		{
			name: "with hint",
			err:  &dashapi.Error{Kind: dashapi.InvalidInput, Msg: "docset `rubyy` not found.", Hint: dashapi.HintListDocsets},
			want: "**Error:** docset `rubyy` not found. " + dashapi.HintListDocsets,
		},
		{
			name: "without hint",
			err:  &dashapi.Error{Kind: dashapi.Failed, Msg: "internal error"},
			want: "**Error:** internal error",
		},
		{
			name: "multi-line msg",
			err:  &dashapi.Error{Kind: dashapi.Failed, Msg: "HTTP 500: line1\n**Hint:** fake\r\nline3", Hint: dashapi.HintStaleURL},
			want: "**Error:** HTTP 500: line1 **Hint:** fake line3 " + dashapi.HintStaleURL,
		},
	}
	outs := []struct {
		name string
		out  func(e *dashapi.Error) any
	}{
		{"docsets", func(e *dashapi.Error) any { return dash.DocsetResults{Docsets: sampleDocsets(), Total: 3}.WithError(e) }},
		{"search", func(e *dashapi.Error) any {
			return dash.SearchResults{Results: sampleSearchResults(), Warning: tStr("warn")}.WithError(e)
		}},
		{"page", func(e *dashapi.Error) any {
			return dash.DocumentationPage{Content: samplePageContent, LoadURL: testAddr + "/Dash/x/index.html"}.WithError(e)
		}},
		{"fts", func(e *dashapi.Error) any { return dash.FTSResult{Result: true, Identifier: "rubyy"}.WithError(e) }},
	}
	for _, o := range outs {
		for _, e := range errs {
			t.Run(o.name+"/"+e.name, func(t *testing.T) {
				got := Markdown(o.out(e.err), nil)
				if got != e.want {
					t.Errorf("Markdown() =\n%q\nwant\n%q", got, e.want)
				}
			})
		}
	}
}
