package page

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
	"github.com/antavik/dash-cli/src/internal/render"
)

// Every action here runs with cfg.APIURL pointing at a dashapitest server,
// so no test starts discovery or reaches the real Runner. load_urls are
// built from the fake's own address only.

// runCommand parses args with the registered page command, as main does
// after the command name, and runs the action against apiURL in format.
func runCommand(t *testing.T, args []string, format, apiURL string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	c, ok := cmd.Lookup("page")
	if !ok {
		t.Fatal(`cmd.Lookup("page") found nothing; the package must register it in init`)
	}
	fs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	action, err := c.Parse(fs, args)
	if err != nil {
		t.Fatalf("Parse(%q) error = %v", args, err)
	}
	cfg := config.Config{Format: format, Timeout: 5 * time.Second, APIURL: apiURL, NoAutoLaunch: true, NoAutoSetup: true}
	var out, errOut bytes.Buffer
	err = action(t.Context(), cfg, cmd.IO{In: strings.NewReader(""), Out: &out, Err: &errOut})
	return out.String(), err
}

// emitted is what cmd.Emit writes for out and err in format, a -format
// value.
func emitted(t *testing.T, format string, out any, err error) string {
	t.Helper()
	f, _, perr := render.ParseFormat(format)
	if perr != nil {
		t.Fatalf("render.ParseFormat(%q) error = %v", format, perr)
	}
	var b bytes.Buffer
	_ = cmd.Emit(cmd.IO{Out: &b}, f, out, err)
	return b.String()
}

// newService is a Service on the fake at apiURL, built directly, to compute
// what the command should print.
func newService(t *testing.T, apiURL string) *dash.Service {
	t.Helper()
	svc, err := dash.New(dash.Options{BaseURL: apiURL, OpTimeout: 5 * time.Second, Runner: dash.UnsupportedRunner{}})
	if err != nil {
		t.Fatalf("dash.New(%q) error = %v", apiURL, err)
	}
	return svc
}

// bigPath is the fake's generated page of about 120 KB.
const bigPath = "/Dash/big/page.html"

// TestPage checks page emits LoadPage(url, offset), with offset 0 when
// -offset is absent, in the chosen format.
func TestPage(t *testing.T) {
	tests := []struct {
		name   string
		args   func(loadURL string) []string
		offset int
		format string
	}{
		{"no offset", func(u string) []string { return []string{u} }, 0, "json"},
		{"offset after url", func(u string) []string { return []string{u, "-offset", "100"} }, 100, "json"},
		{"offset before url", func(u string) []string { return []string{"-offset=2500", u} }, 2500, "json"},
		{"markdown", func(u string) []string { return []string{u, "-offset", "100"} }, 100, "markdown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
			loadURL := srv.URL + bigPath
			got, err := runCommand(t, tt.args(loadURL), tt.format, srv.URL)
			if err != nil {
				t.Fatalf("page action error = %v", err)
			}
			n := 0
			for _, r := range srv.Requests() {
				if r.Path == bigPath {
					n++
				}
			}
			if n != 1 {
				t.Errorf("fake got %d GET %s requests, want 1", n, bigPath)
			}

			svc := newService(t, srv.URL)
			out, werr := svc.LoadPage(t.Context(), loadURL, tt.offset)
			if want := emitted(t, tt.format, out, werr); got != want {
				t.Errorf("stdout =\n%.300s\nwant cmd.Emit of LoadPage(%q, %d):\n%.300s", got, loadURL, tt.offset, want)
			}
			if tt.format != "json" {
				return
			}
			// The JSON is a page of the fake's big page, from offset on.
			var page dash.DocumentationPage
			if err := json.Unmarshal([]byte(got), &page); err != nil {
				t.Fatalf("stdout is not a DocumentationPage: %v", err)
			}
			if page.LoadURL != loadURL || page.Content == "" || page.Error != nil {
				t.Errorf("stdout page = {LoadURL: %q, Content: %d bytes, Error: %v}, want %q, content, no error",
					page.LoadURL, len(page.Content), page.Error, loadURL)
			}
			if tt.offset > 0 {
				first, _ := svc.LoadPage(t.Context(), loadURL, 0)
				if page.Content == first.Content {
					t.Errorf("content at -offset %d equals the content at offset 0", tt.offset)
				}
			}
		})
	}
}
