package docsets

import (
	"bytes"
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
// so no test starts discovery or reaches the real Runner.

// runCommand parses args with the registered docsets command, as main does
// after the command name, and runs the action against apiURL in format.
func runCommand(t *testing.T, args []string, format, apiURL string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	c, ok := cmd.Lookup("docsets")
	if !ok {
		t.Fatal(`cmd.Lookup("docsets") found nothing; the package must register it in init`)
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

// countPath counts the requests srv received for path.
func countPath(srv *dashapitest.Server, path string) int {
	n := 0
	for _, r := range srv.Requests() {
		if r.Path == path {
			n++
		}
	}
	return n
}

// TestDocsets checks docsets emits the result of ListDocsets in the chosen
// format.
func TestDocsets(t *testing.T) {
	for _, format := range []string{"json", "markdown"} {
		t.Run(format, func(t *testing.T) {
			srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
			got, err := runCommand(t, nil, format, srv.URL)
			if err != nil {
				t.Fatalf("docsets action error = %v", err)
			}
			if n := countPath(srv, "/docsets/list"); n != 1 {
				t.Errorf("fake got %d GET /docsets/list requests, want 1", n)
			}
			// An identifier from the docsets_list_200 fixture.
			if !strings.Contains(got, "sowobjyd") {
				t.Errorf("stdout = %q, want the docsets from the fake", got)
			}

			out, werr := newService(t, srv.URL).ListDocsets(t.Context())
			if want := emitted(t, format, out, werr); got != want {
				t.Errorf("stdout =\n%s\nwant cmd.Emit of ListDocsets:\n%s", got, want)
			}
		})
	}
}
