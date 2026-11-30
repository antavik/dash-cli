//go:build integration

// The integration suite runs against the Dash on this Mac, only on request:
//
//	DASH_IT_QUERY=<symbol> DASH_IT_DOCSET=<identifier> go test -tags integration ./src -run Integration -count=1 -v
//
// -count=1 matters: the test cache does not know whether Dash is running.
// It never launches Dash or writes its preferences: the Service has
// AutoLaunch and AutoSetup off, and every dash-cli it starts gets
// -no-auto-launch -no-auto-setup. When Dash is not reachable every test
// skips. The query and docset come from the environment, so nothing about
// the user's docsets is committed.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// itMaxPages caps the paging loop, so a NextOffset that never ends fails the
// test instead of hanging it.
const itMaxPages = 200

// itSafeFlags go before the command of every dash-cli the suite starts.
var itSafeFlags = []string{"-no-auto-launch", "-no-auto-setup"}

// itService returns a Service on the running Dash that never launches it
// or changes its settings, and the installed docsets. It skips the test when
// Dash is not running or its API is off: with AutoLaunch off, a missing or
// stale status.json makes ListDocsets fail as Unavailable.
func itService(t *testing.T) (*dash.Service, []dashapi.Docset) {
	t.Helper()
	statusFile, err := cmd.DefaultStatusFile()
	if err != nil {
		t.Fatalf("DefaultStatusFile() error = %v", err)
	}
	svc, err := dash.New(dash.Options{StatusFile: statusFile, AutoLaunch: false, AutoSetup: false})
	if err != nil {
		t.Fatalf("dash.New() error = %v", err)
	}
	out, err := svc.ListDocsets(t.Context())
	if de, ok := errors.AsType[*dashapi.Error](err); ok && de.Kind == dashapi.Unavailable {
		t.Skipf("Dash is not running or its API is off; start Dash and enable Settings > Integration (%s)", de.Text())
	}
	if err != nil {
		t.Fatalf("ListDocsets() error = %v", err)
	}
	return svc, out.Docsets
}

// itCommand returns a dash-cli command with itSafeFlags before args. It runs
// without DASH_API_URL, so it finds Dash through discovery as itService does.
func itCommand(t *testing.T, bin string, args ...string) *exec.Cmd {
	t.Helper()
	c := exec.CommandContext(t.Context(), bin, append(slices.Clone(itSafeFlags), args...)...) //nolint:gosec // bin is the test binary testscript.Main put on PATH as dash-cli.
	c.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "DASH_API_URL=") })
	return c
}

// itQuery returns DASH_IT_QUERY and DASH_IT_DOCSET, or skips the test when
// either is unset.
func itQuery(t *testing.T) (query, docset string) {
	t.Helper()
	query, docset = os.Getenv("DASH_IT_QUERY"), os.Getenv("DASH_IT_DOCSET")
	if query == "" || docset == "" {
		t.Skip("set DASH_IT_QUERY (a symbol) and DASH_IT_DOCSET (a docset identifier) to run the query-based tests")
	}
	return query, docset
}

// itSearch runs the search for query in docset and fails unless it returns
// results.
func itSearch(t *testing.T, svc *dash.Service, query, docset string) dash.SearchResults {
	t.Helper()
	out, err := svc.Search(t.Context(), dash.SearchInput{Query: query, DocsetIdentifiers: docset})
	if err != nil {
		t.Fatalf("Search(%q in %q) error = %v", query, docset, err)
	}
	if len(out.Results) == 0 {
		t.Fatalf("Search(%q in %q) returned no results; pick a query that docset has", query, docset)
	}
	return out
}

func TestIntegrationListDocsets(t *testing.T) {
	_, docsets := itService(t)
	if len(docsets) == 0 {
		t.Fatal("ListDocsets() returned no docsets; install at least one in Dash")
	}
}

func TestIntegrationSearchLoadURLsPassCheck(t *testing.T) {
	svc, _ := itService(t)
	query, docset := itQuery(t)
	out := itSearch(t, svc, query, docset)
	for i, r := range out.Results {
		if _, err := dash.Check(r.LoadURL); err != nil {
			t.Errorf("result %d (%q): Check(%q) error = %v", i, r.Name, r.LoadURL, err)
		}
	}
}

func TestIntegrationLoadPage(t *testing.T) {
	svc, _ := itService(t)
	query, docset := itQuery(t)
	results := itSearch(t, svc, query, docset).Results

	t.Run("every result loads", func(t *testing.T) {
		for i, r := range results {
			if _, err := svc.LoadPage(t.Context(), r.LoadURL, 0); err != nil {
				t.Errorf("result %d (%q): LoadPage(%q, 0) error = %v", i, r.Name, r.LoadURL, err)
			}
		}
	})

	first := results[0].LoadURL
	t.Run("first page contains the query", func(t *testing.T) {
		page, err := svc.LoadPage(t.Context(), first, 0)
		if err != nil {
			t.Fatalf("LoadPage(%q, 0) error = %v", first, err)
		}
		// Prose escapes Markdown characters (sort_by becomes sort\_by), so
		// the query may appear only with backslashes in it.
		content, want := strings.ToLower(page.Content), strings.ToLower(query)
		if !strings.Contains(content, want) && !strings.Contains(strings.ReplaceAll(content, `\`, ""), want) {
			t.Errorf("LoadPage(%q, 0) content does not contain %q (case-insensitive, escapes ignored); content starts:\n%.500s", first, query, page.Content)
		}
	})

	t.Run("paging ends with no next_offset", func(t *testing.T) {
		long := itLongPage(t, svc, results)
		offset, chunks := 0, 0
		for range itMaxPages {
			page, err := svc.LoadPage(t.Context(), long, offset)
			if err != nil {
				t.Fatalf("LoadPage(%q, %d) error = %v", long, offset, err)
			}
			chunks++
			if page.Truncated != (page.NextOffset != nil) {
				t.Fatalf("LoadPage(%q, %d) truncated = %v, next_offset = %v; want truncated exactly when next_offset is set", long, offset, page.Truncated, page.NextOffset)
			}
			if page.NextOffset == nil {
				t.Logf("LoadPage(%q) came in %d chunks", long, chunks)
				return
			}
			if *page.NextOffset <= offset {
				t.Fatalf("LoadPage(%q, %d) next_offset = %d, want more than the offset", long, offset, *page.NextOffset)
			}
			offset = *page.NextOffset
		}
		t.Fatalf("LoadPage(%q) still had a next_offset after %d pages", long, itMaxPages)
	})
}

// itLongPage returns the first result's load_url, without its #fragment, that
// loads as more than one chunk, so the paging test pages a whole page rather
// than one section. It skips the test when every page fits in one chunk.
func itLongPage(t *testing.T, svc *dash.Service, results []dashapi.SearchResult) string {
	t.Helper()
	seen := map[string]bool{}
	for _, r := range results {
		u, _, _ := strings.Cut(r.LoadURL, "#")
		if seen[u] {
			continue
		}
		seen[u] = true
		page, err := svc.LoadPage(t.Context(), u, 0)
		if err != nil {
			t.Fatalf("LoadPage(%q, 0) error = %v", u, err)
		}
		if page.Truncated {
			return u
		}
	}
	t.Skipf("none of the %d pages the results point to is longer than one chunk; pick a query whose docset has a long page", len(seen))
	return ""
}

func TestIntegrationEnableFTS(t *testing.T) {
	svc, docsets := itService(t)
	// Only a docset with FTS already on, so the suite changes nothing.
	var id string
	for _, d := range docsets {
		if d.FullTextSearch == "enabled" {
			id = d.Identifier
			break
		}
	}
	if id == "" {
		t.Skip(`no docset has full_text_search "enabled"; EnableFTS runs only on one that does`)
	}
	out, err := svc.EnableFTS(t.Context(), id)
	if err != nil {
		t.Fatalf("EnableFTS(%q) error = %v", id, err)
	}
	if !out.Result || out.Identifier != id {
		t.Errorf("EnableFTS(%q) = {Result: %v, Identifier: %q}, want {Result: true, Identifier: %q}", id, out.Result, out.Identifier, id)
	}
}

func TestIntegrationMCPMatchesCLI(t *testing.T) {
	itService(t)
	query, docset := itQuery(t)
	// testscript.Main put the test binary on PATH as dash-cli; run as
	// dash-cli, it is the CLI's main.
	bin, err := exec.LookPath("dash-cli")
	if err != nil {
		t.Fatalf("dash-cli not on PATH: %v", err)
	}

	// The CLI's JSON for the search.
	cli := itCommand(t, bin, "-f", "json", "search", query, "-d", docset)
	var stdout, stderr bytes.Buffer
	cli.Stdout, cli.Stderr = &stdout, &stderr
	if err := cli.Run(); err != nil {
		t.Fatalf("%s: %v\nstderr:\n%s", cli, err, stderr.String())
	}
	var want any
	if err := json.Unmarshal(stdout.Bytes(), &want); err != nil {
		t.Fatalf("dash-cli search output is not JSON: %v\n%s", err, stdout.String())
	}
	// Two empty results would compare equal and prove nothing.
	m, _ := want.(map[string]any)
	if rs, _ := m["results"].([]any); len(rs) == 0 {
		t.Fatalf("dash-cli search returned no results:\n%s", stdout.String())
	}

	// The same search through an MCP session.
	server := itCommand(t, bin, "mcp")
	var serverErr bytes.Buffer
	server.Stderr = &serverErr
	client := mcp.NewClient(&mcp.Implementation{Name: "dash-cli-integration", Version: "v0.0.1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.CommandTransport{Command: server}, nil)
	if err != nil {
		t.Fatalf("connect to dash-cli mcp: %v\nstderr:\n%s", err, serverErr.String())
	}
	res, callErr := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "search_documentation",
		Arguments: map[string]any{"query": query, "docset_identifiers": docset},
	})
	if err := session.Close(); err != nil {
		t.Errorf("dash-cli mcp did not exit cleanly: %v\nstderr:\n%s", err, serverErr.String())
	}
	if callErr != nil {
		t.Fatalf("call search_documentation: %v\nstderr:\n%s", callErr, serverErr.String())
	}
	if res.IsError {
		t.Fatalf("search_documentation returned an error result: %+v", res.Content)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("re-encode structuredContent: %v", err)
	}
	var got any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode structuredContent: %v\n%s", err, raw)
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("search_documentation structuredContent differs from the CLI's JSON\nmcp: %s\ncli: %s", raw, bytes.TrimSpace(stdout.Bytes()))
	}
}
