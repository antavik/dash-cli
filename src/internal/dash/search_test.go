package dash

import (
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// nothingFound is the warning for a multi-word query with no results, as in
// the Python server.
const nothingFound = "Nothing found. Try to search for fewer terms."

// validSearch is a SearchInput that passes validation, with the defaults
// left unset. Query and DocsetIdentifiers differ, so a swap shows.
func validSearch() SearchInput {
	return SearchInput{Query: "WithTimeout", DocsetIdentifiers: "qrwirqkv,sowobjyd"}
}

// searchQuery returns the query parameters of the one /search request the
// fake received.
func searchQuery(t *testing.T, f *fakeDash) url.Values {
	t.Helper()
	var found []dashapitest.Request
	for _, r := range f.tr.Requests() {
		if r.Path == "/search" {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d /search requests, want 1: %+v", len(found), f.tr.Requests())
	}
	q, err := url.ParseQuery(found[0].RawQuery)
	if err != nil {
		t.Fatalf("query %q: %v", found[0].RawQuery, err)
	}
	return q
}

func TestSearchDefaults(t *testing.T) {
	tests := []struct {
		name         string
		snippets     *bool
		maxResults   *int
		wantSnippets string
		wantMax      string
	}{
		{"nil snippets and max results", nil, nil, "true", "100"},
		{"snippets off", new(false), nil, "false", "100"},
		{"snippets on", new(true), nil, "true", "100"},
		{"max results set", nil, new(7), "true", "7"},
		{"max results 1", nil, new(1), "true", "1"},
		{"max results 1000", nil, new(1000), "true", "1000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := newService(t, f.overrideOptions(t))
				in := validSearch()
				in.SearchSnippets, in.MaxResults = tt.snippets, tt.maxResults

				if _, err := s.Search(t.Context(), in); err != nil {
					t.Fatalf("Search(%+v): %v", in, err)
				}
				q := searchQuery(t, f)
				if got := q.Get("query"); got != in.Query {
					t.Errorf("query = %q, want the input Query %q", got, in.Query)
				}
				if got := q.Get("docset_identifiers"); got != in.DocsetIdentifiers {
					t.Errorf("docset_identifiers = %q, want the input DocsetIdentifiers %q", got, in.DocsetIdentifiers)
				}
				if got := q.Get("search_snippets"); got != tt.wantSnippets {
					t.Errorf("search_snippets = %q, want %q", got, tt.wantSnippets)
				}
				if got := q.Get("max_results"); got != tt.wantMax {
					t.Errorf("max_results = %q, want %q", got, tt.wantMax)
				}
			})
		})
	}
}

func TestSearchReturnsResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := newService(t, f.overrideOptions(t))

		out, err := s.Search(t.Context(), validSearch())
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(out.Results) != 3 {
			t.Fatalf("%d results, want the fixture's 3: %+v", len(out.Results), out.Results)
		}
		if out.Results[0].Name != "WithTimeout" || out.Results[2].Name != "WithTimeoutCause" {
			t.Errorf("results = %+v, want the fixture's results in order", out.Results)
		}
		wantHost := "http://127.0.0.1:" + strconv.Itoa(overridePort) + "/Dash/"
		if !strings.HasPrefix(out.Results[0].LoadURL, wantHost) {
			t.Errorf("load_url = %q, want it on the fake's address %s", out.Results[0].LoadURL, wantHost)
		}
		if out.Truncated || out.Warning != nil || out.Error != nil {
			t.Errorf("Out = {Truncated: %v, Warning: %v, Error: %v}, want false, nil, nil", out.Truncated, out.Warning, out.Error)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

// TestSearchDiscovery checks that Search goes through discovery (withDash),
// not only the override.
func TestSearchDiscovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := discoveredService(t, f)

		out, err := s.Search(t.Context(), validSearch())
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(out.Results) == 0 || out.Error != nil {
			t.Errorf("Out = %+v, want the fixture's results and no error", out)
		}
		requireDiscoveredCall(t, f, "/search")
	})
}

func TestSearchValidation(t *testing.T) {
	tests := []struct {
		name string
		in   SearchInput
	}{
		{"empty query", SearchInput{Query: "", DocsetIdentifiers: "qrwirqkv"}},
		{"blank query", SearchInput{Query: "  \t\n ", DocsetIdentifiers: "qrwirqkv"}},
		{"empty identifiers", SearchInput{Query: "WithTimeout", DocsetIdentifiers: ""}},
		{"blank identifiers", SearchInput{Query: "WithTimeout", DocsetIdentifiers: " \t "}},
		{"max results 0", SearchInput{Query: "WithTimeout", DocsetIdentifiers: "qrwirqkv", MaxResults: new(0)}},
		{"max results negative", SearchInput{Query: "WithTimeout", DocsetIdentifiers: "qrwirqkv", MaxResults: new(-1)}},
		{"max results 1001", SearchInput{Query: "WithTimeout", DocsetIdentifiers: "qrwirqkv", MaxResults: new(1001)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := validatingService(t, f)

				out, err := s.Search(t.Context(), tt.in)
				requireDashError(t, err, dashapi.InvalidInput, "")
				requireErrorField(t, out.Error, err)
				if out.Results == nil {
					t.Error("Results = nil, want a non-nil empty slice")
				}
				requireNothingSent(t, f)
			})
		})
	}
}

func TestSearchWarning(t *testing.T) {
	tests := []struct {
		name        string
		fixture     string
		query       string
		wantResults int
		wantWarning *string
	}{
		{
			"Dash message", "search_message", "WithTimeout", 1,
			strPtr("Full-text search index is still being built for Bash; results may be incomplete."),
		},
		{"multi-word miss", "search_empty", "with timeout", 0, strPtr(nothingFound)},
		{"single-word miss", "search_empty", "nosuchthing", 0, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, dashapitest.Handlers{"GET /search": tt.fixture})
				s := newService(t, f.overrideOptions(t))

				out, err := s.Search(t.Context(), SearchInput{Query: tt.query, DocsetIdentifiers: "qrwirqkv"})
				if err != nil {
					t.Fatalf("Search: %v, want no error", err)
				}
				if out.Error != nil {
					t.Errorf("Error = %q, want nil", *out.Error)
				}
				if out.Results == nil {
					t.Error("Results = nil, want a non-nil slice")
				}
				if len(out.Results) != tt.wantResults {
					t.Errorf("%d results, want %d", len(out.Results), tt.wantResults)
				}
				if !reflect.DeepEqual(out.Warning, tt.wantWarning) {
					t.Errorf("Warning = %v, want %v", deref(out.Warning), deref(tt.wantWarning))
				}
			})
		})
	}
}

// TestSearchBudget checks that a lowered budget truncates the results to
// the per-copy budget minus the envelope (the estimate of the empty
// result with its warnings), and that the warning says how many were kept. The budgets fall
// between item boundaries, so an envelope a few tokens off gives the same
// result.
func TestSearchBudget(t *testing.T) {
	// The envelope holds the truncation notice at its longest (3 of 3).
	env := estimate(SearchResults{Results: []dashapi.SearchResult{}, Warning: strPtr(truncatedWarning(3, 3))})
	tests := []struct {
		name string
		// budget is s.budget, from the item costs.
		budget   func(c []int) int
		wantKept int
	}{
		{"room for two items after the envelope", func(c []int) int { return env + c[0] + c[1] + c[2]/2 }, 2},
		{
			// Exactly two items fit without the envelope; with it only one.
			"envelope is taken off the budget",
			func(c []int) int { return c[0] + c[1] },
			1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := newService(t, f.overrideOptions(t))
				all, err := s.Search(t.Context(), validSearch())
				if err != nil {
					t.Fatalf("reference search: %v", err)
				}
				if len(all.Results) != 3 {
					t.Fatalf("reference search gave %d results, want 3", len(all.Results))
				}
				c := make([]int, 3)
				for i, r := range all.Results {
					c[i] = estimate(r)
				}
				if env < 2 || c[1] < env+4 || c[2] < 4 {
					t.Fatalf("fixture assumptions broken: envelope %d, costs %v", env, c)
				}
				s.budget = tt.budget(c)

				out, err := s.Search(t.Context(), validSearch())
				if err != nil {
					t.Fatalf("Search (budget %d): %v", s.budget, err)
				}
				if !reflect.DeepEqual(out.Results, all.Results[:tt.wantKept]) {
					t.Errorf("budget %d kept %d results, want the first %d (envelope %d, costs %v)",
						s.budget, len(out.Results), tt.wantKept, env, c)
				}
				if !out.Truncated {
					t.Error("Truncated = false, want true")
				}
				if out.Warning == nil {
					t.Fatal("Warning = nil, want a truncation notice")
				}
				if re := regexp.MustCompile(`\b` + strconv.Itoa(tt.wantKept) + `\b`); !re.MatchString(*out.Warning) {
					t.Errorf("Warning = %q, want it to say %d results were kept", *out.Warning, tt.wantKept)
				}
				if out.Error != nil {
					t.Errorf("Error = %q, want nil", *out.Error)
				}
			})
		})
	}
}

// TestSearchFailure pins the full-shape Out of a failure. The Kind and Hint
// of each status are dashapi's rows and are not re-tested here.
func TestSearchFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, dashapitest.Handlers{"GET /search": "search_400_docset"})
		s := newService(t, f.overrideOptions(t))

		out, err := s.Search(t.Context(), validSearch())
		requireErrorField(t, out.Error, err)
		if out.Results == nil || len(out.Results) != 0 {
			t.Errorf("Results = %#v, want a non-nil empty slice", out.Results)
		}
		if out.Truncated || out.Warning != nil {
			t.Errorf("Out = {Truncated: %v, Warning: %v}, want false, nil", out.Truncated, deref(out.Warning))
		}
	})
}

func TestSearchCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, dashapitest.Handlers{"GET /search": dashapitest.Block})
		s := newService(t, f.overrideOptions(t))

		out, err := s.Search(cancelAfter(t, time.Second), validSearch())
		requireCanceled(t, err)
		if out.Error != nil {
			t.Errorf("Error = %q, want nil on cancellation", *out.Error)
		}
	})
}

// Dash's message and the truncation notice are joined in Warning, and the
// envelope counts both, so the result stays within the budget.
func TestSearchWarningsJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const message = "Full-text search index is still being built for Bash; results may be incomplete."
		f := newFakeDash(t, dashapitest.Handlers{"GET /search": "search_message"})
		s := newService(t, f.overrideOptions(t))
		s.budget = estimate(SearchResults{Results: []dashapi.SearchResult{}, Warning: strPtr(message + " " + truncatedWarning(1, 1))})

		out, err := s.Search(t.Context(), SearchInput{Query: "WithTimeout", DocsetIdentifiers: "qrwirqkv"})
		if err != nil {
			t.Fatalf("Search: %v, want no error", err)
		}
		if len(out.Results) != 0 || !out.Truncated {
			t.Errorf("%d results, Truncated %v, want 0 and true", len(out.Results), out.Truncated)
		}
		want := message + " " + truncatedWarning(0, 1)
		if out.Warning == nil || *out.Warning != want {
			t.Errorf("Warning = %v, want %q", deref(out.Warning), want)
		}
		if got := estimate(out); got > s.budget {
			t.Errorf("result estimate %d is over the budget %d", got, s.budget)
		}
	})
}
