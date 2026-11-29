package fts

import (
	"bytes"
	"flag"
	"io"
	"net/url"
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
// so no test starts discovery or reaches the real Runner.

// runCommand parses args with the registered fts command, as main does
// after the command name, and runs the action against apiURL in format.
func runCommand(t *testing.T, args []string, format, apiURL string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	c, ok := cmd.Lookup("fts")
	if !ok {
		t.Fatal(`cmd.Lookup("fts") found nothing; the package must register it in init`)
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

// TestFTSEnable checks "fts enable ID" emits EnableFTS(ID) in the chosen
// format, after asking Dash to enable that identifier.
func TestFTSEnable(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		format string
	}{
		{"json", []string{"enable", "sowobjyd"}, "json"},
		{"markdown", []string{"enable", "sowobjyd"}, "markdown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
			got, err := runCommand(t, tt.args, tt.format, srv.URL)
			if err != nil {
				t.Fatalf("fts %q action error = %v", tt.args, err)
			}
			var ids []string
			for _, r := range srv.Requests() {
				if r.Path != "/docsets/enable_fts" {
					continue
				}
				q, err := url.ParseQuery(r.RawQuery)
				if err != nil {
					t.Fatalf("fake got an unparsable enable_fts query %q: %v", r.RawQuery, err)
				}
				ids = append(ids, q.Get("identifier"))
			}
			if len(ids) != 1 || ids[0] != "sowobjyd" {
				t.Errorf("fake got enable_fts for identifiers %q, want [sowobjyd]", ids)
			}

			out, werr := newService(t, srv.URL).EnableFTS(t.Context(), "sowobjyd")
			if !out.Result {
				t.Fatalf("EnableFTS on the fake = %+v, %v; want Result true", out, werr)
			}
			if want := emitted(t, tt.format, out, werr); got != want {
				t.Errorf("stdout = %q, want cmd.Emit of EnableFTS: %q", got, want)
			}
		})
	}
}
