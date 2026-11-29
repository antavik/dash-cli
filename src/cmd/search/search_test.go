package search

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
	"github.com/antavik/dash-cli/src/internal/render"
)

// Every action here runs with cfg.APIURL pointing at a dashapitest server,
// so no test starts discovery or reaches the real Runner.

// runCommand parses args with the registered search command, as main does
// after the command name, and runs the action against apiURL in format.
func runCommand(t *testing.T, args []string, format, apiURL string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	c, ok := cmd.Lookup("search")
	if !ok {
		t.Fatal(`cmd.Lookup("search") found nothing; the package must register it in init`)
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

// searchQueries returns the query strings of the GET /search requests srv
// received, in order.
func searchQueries(t *testing.T, srv *dashapitest.Server) []url.Values {
	t.Helper()
	var qs []url.Values
	for _, r := range srv.Requests() {
		if r.Method != "GET" || r.Path != "/search" {
			continue
		}
		q, err := url.ParseQuery(r.RawQuery)
		if err != nil {
			t.Fatalf("fake got an unparsable /search query %q: %v", r.RawQuery, err)
		}
		qs = append(qs, q)
	}
	return qs
}

// TestSearch checks the flags reach Search: the -d values joined with
// commas, -limit as MaxResults (nil, so 100, when absent) and -no-snippets
// as SearchSnippets=false (nil, so true, when absent), and that the result
// is emitted in the chosen format.
func TestSearch(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		format    string
		in        dash.SearchInput
		wantQuery url.Values // what Dash's /search receives
	}{
		{
			name:   "one docset, defaults",
			args:   []string{"WithTimeout", "-d", "go"},
			format: "json",
			in:     dash.SearchInput{Query: "WithTimeout", DocsetIdentifiers: "go"},
			wantQuery: url.Values{
				"query": {"WithTimeout"}, "docset_identifiers": {"go"},
				"search_snippets": {"true"}, "max_results": {"100"},
			},
		},
		{
			name:   "comma list first, limit and no snippets after",
			args:   []string{"-d", "a,b", "WithTimeout", "-limit", "5", "-no-snippets"},
			format: "json",
			in:     dash.SearchInput{Query: "WithTimeout", DocsetIdentifiers: "a,b", SearchSnippets: new(false), MaxResults: new(5)},
			wantQuery: url.Values{
				"query": {"WithTimeout"}, "docset_identifiers": {"a,b"},
				"search_snippets": {"false"}, "max_results": {"5"},
			},
		},
		{
			name:   "repeated -d",
			args:   []string{"WithTimeout", "-d", "a", "-d", "b"},
			format: "json",
			in:     dash.SearchInput{Query: "WithTimeout", DocsetIdentifiers: "a,b"},
			wantQuery: url.Values{
				"query": {"WithTimeout"}, "docset_identifiers": {"a,b"},
				"search_snippets": {"true"}, "max_results": {"100"},
			},
		},
		{
			name:   "comma list and repeat mixed, quoted query with a space",
			args:   []string{"-d", "a,b", "-limit=1000", "context with", "-d", "c"},
			format: "json",
			in:     dash.SearchInput{Query: "context with", DocsetIdentifiers: "a,b,c", MaxResults: new(1000)},
			wantQuery: url.Values{
				"query": {"context with"}, "docset_identifiers": {"a,b,c"},
				"search_snippets": {"true"}, "max_results": {"1000"},
			},
		},
		{
			name:   "markdown",
			args:   []string{"WithTimeout", "-d", "go", "-limit", "3"},
			format: "markdown",
			in:     dash.SearchInput{Query: "WithTimeout", DocsetIdentifiers: "go", MaxResults: new(3)},
			wantQuery: url.Values{
				"query": {"WithTimeout"}, "docset_identifiers": {"go"},
				"search_snippets": {"true"}, "max_results": {"3"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
			got, err := runCommand(t, tt.args, tt.format, srv.URL)
			if err != nil {
				t.Fatalf("search %q action error = %v", tt.args, err)
			}
			qs := searchQueries(t, srv)
			if len(qs) != 1 {
				t.Fatalf("fake got %d GET /search requests, want 1", len(qs))
			}
			for key, want := range tt.wantQuery {
				if g := qs[0][key]; len(g) != 1 || g[0] != want[0] {
					t.Errorf("/search %s = %q, want %q", key, g, want)
				}
			}
			// A name from the search_200 fixture.
			if !strings.Contains(got, "WithTimeout") {
				t.Errorf("stdout = %q, want the results from the fake", got)
			}

			out, werr := newService(t, srv.URL).Search(t.Context(), tt.in)
			if want := emitted(t, tt.format, out, werr); got != want {
				t.Errorf("stdout =\n%s\nwant cmd.Emit of Search(%+v):\n%s", got, tt.in, want)
			}
		})
	}
}

// TestSearchLimitOutOfRange checks a given -limit reaches the Service even
// when it is out of range, rather than being read as "not given": the
// Service rejects it with an InvalidInput result and sends nothing.
func TestSearchLimitOutOfRange(t *testing.T) {
	for _, n := range []int{0, 1001} {
		limit := strconv.Itoa(n)
		t.Run(limit, func(t *testing.T) {
			srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
			got, err := runCommand(t, []string{"WithTimeout", "-d", "go", "-limit", limit}, "json", srv.URL)
			de, ok := errors.AsType[*dashapi.Error](err)
			if !ok || de.Kind != dashapi.InvalidInput {
				t.Fatalf("search -limit %s action error = %v, want a *dashapi.Error with Kind InvalidInput", limit, err)
			}
			if qs := searchQueries(t, srv); len(qs) != 0 {
				t.Errorf("fake got %d GET /search requests, want none", len(qs))
			}

			out, werr := newService(t, srv.URL).Search(t.Context(), dash.SearchInput{Query: "WithTimeout", DocsetIdentifiers: "go", MaxResults: &n})
			if want := emitted(t, "json", out, werr); got != want {
				t.Errorf("stdout = %q, want the error result %q", got, want)
			}
		})
	}
}
