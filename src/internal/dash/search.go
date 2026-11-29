package dash

import (
	"context"
	"fmt"
	"strings"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// Search defaults and limits (design §5.2), as in the Python server.
const (
	defaultMaxResults = 100
	minMaxResults     = 1
	maxMaxResults     = 1000
)

// nothingFoundWarning is the warning for a query with a space that found
// nothing, the Python server's text.
const nothingFoundWarning = "Nothing found. Try to search for fewer terms."

// SearchInput holds the arguments of Search. A nil SearchSnippets means
// true and a nil MaxResults means 100.
type SearchInput struct {
	Query, DocsetIdentifiers string
	SearchSnippets           *bool
	MaxResults               *int
}

// Search searches the docsets in DocsetIdentifiers (comma-separated) for
// Query. Validation failures make no request. Dash's message, the "nothing
// found" notice and a truncation notice go into Warning, not Error. The
// results get the per-copy budget minus the envelope (the estimate of the
// empty result).
func (s *Service) Search(ctx context.Context, in SearchInput) (SearchResults, error) {
	out := SearchResults{Results: []dashapi.SearchResult{}}
	q, verr := in.query()
	if verr != nil {
		return finish(out, verr)
	}
	var resp dashapi.SearchResponse
	err := s.withDash(ctx, "search", func(ctx context.Context, c *dashapi.Client) error {
		var err error
		resp, err = c.Search(ctx, q)
		return err
	})
	if err != nil {
		return finish(out, err)
	}
	all := resp.Results
	if all == nil {
		all = []dashapi.SearchResult{}
	}
	var warnings []string
	if resp.Message != nil && *resp.Message != "" {
		warnings = append(warnings, *resp.Message)
	}
	if len(all) == 0 && strings.Contains(in.Query, " ") {
		warnings = append(warnings, nothingFoundWarning)
	}
	// The envelope counts the warnings too, the truncation notice at its
	// longest, so a truncated result with a Dash message stays in budget.
	longest := strings.Join(append(warnings, truncatedWarning(len(all), len(all))), " ")
	envelope := estimate(SearchResults{Results: out.Results, Warning: &longest})
	out.Results, out.Truncated = Truncate(all, s.budget-envelope)
	if out.Truncated {
		warnings = append(warnings, truncatedWarning(len(out.Results), len(all)))
	}
	if len(warnings) > 0 {
		w := strings.Join(warnings, " ")
		out.Warning = &w
	}
	return out, nil
}

// truncatedWarning says that kept of total results are returned.
func truncatedWarning(kept, total int) string {
	return fmt.Sprintf(
		"Returning %d of %d results to stay within the response budget; narrow the query or lower max_results.",
		kept, total)
}

// query validates in and returns the Dash query with the defaults applied.
// Blank strings are checked after TrimSpace; the strings go out verbatim.
func (in SearchInput) query() (dashapi.SearchQuery, *dashapi.Error) {
	if strings.TrimSpace(in.Query) == "" {
		return dashapi.SearchQuery{}, invalidInput("Query cannot be empty.")
	}
	if strings.TrimSpace(in.DocsetIdentifiers) == "" {
		return dashapi.SearchQuery{}, invalidInput("Docset identifiers cannot be empty; list installed docsets (list_installed_docsets / dash-cli docsets) to get them.")
	}
	q := dashapi.SearchQuery{
		Query:             in.Query,
		DocsetIdentifiers: in.DocsetIdentifiers,
		Snippets:          true,
		MaxResults:        defaultMaxResults,
	}
	if in.SearchSnippets != nil {
		q.Snippets = *in.SearchSnippets
	}
	if in.MaxResults != nil {
		q.MaxResults = *in.MaxResults
	}
	if q.MaxResults < minMaxResults || q.MaxResults > maxMaxResults {
		return dashapi.SearchQuery{}, invalidInput(fmt.Sprintf("max_results must be between %d and %d.", minMaxResults, maxMaxResults))
	}
	return q, nil
}
