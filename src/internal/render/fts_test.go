package render

import (
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
)

func TestMarkdownFTS(t *testing.T) {
	tests := []struct {
		name    string
		in      dash.FTSResult
		want    string
		notWant string
	}{
		{name: "enabled", in: dash.FTSResult{Result: true, Identifier: "python3"}, want: "Full-text search enabled for **python3**."},
		{name: "not enabled", in: dash.FTSResult{Result: false, Identifier: "python3"}, want: "Full-text search not enabled for **python3**."},
		{name: "not enabled without identifier", in: dash.FTSResult{Result: false}, want: "Full-text search not enabled."},
		{name: "identifier newline", in: dash.FTSResult{Result: true, Identifier: "py\nthon"}, want: "py thon", notWant: "py\nthon"},
		{name: "identifier backtick", in: dash.FTSResult{Result: true, Identifier: "py`thon"}, want: "py\\`thon", notWant: "py`thon"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Markdown(tt.in, nil)
			if !strings.Contains(got, tt.want) {
				t.Errorf("Markdown() lacks %q:\n%s", tt.want, got)
			}
			if tt.notWant != "" && strings.Contains(got, tt.notWant) {
				t.Errorf("Markdown() contains %q:\n%s", tt.notWant, got)
			}
			if strings.Contains(got, "**Error:**") {
				t.Errorf("Markdown() renders an error block on success:\n%s", got)
			}
			if strings.HasSuffix(got, "\n") {
				t.Errorf("Markdown() ends with a newline; the CLI adds the only one")
			}
		})
	}
}

func TestMarkdownFTSGolden(t *testing.T) {
	tests := []struct {
		name string
		out  dash.FTSResult
		err  *dashapi.Error
	}{
		{name: "success", out: dash.FTSResult{Result: true, Identifier: "python3"}},
		{name: "hostile", out: dash.FTSResult{Result: true, Identifier: "<script>`x`\nid"}},
	}
	for _, e := range sampleErrors {
		tests = append(tests, struct {
			name string
			out  dash.FTSResult
			err  *dashapi.Error
		}{name: e.name, out: dash.FTSResult{Identifier: "rubyy"}.WithError(e.err), err: e.err})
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
			assertGolden(t, "fts_"+tt.name, got)
		})
	}
}
