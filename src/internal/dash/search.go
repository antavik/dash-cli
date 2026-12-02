package dash

import (
	"context"
	"fmt"
	"strings"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

const (
	defaultMaxResults = 100
	minMaxResults     = 1
	maxMaxResults     = 1000
)

const nothingFoundWarning = "Nothing found. Try to search for fewer terms."

type SearchInput struct {
	Query, DocsetIdentifiers string
	SearchSnippets           *bool
	MaxResults               *int
}

// Search searches the comma-separated DocsetIdentifiers for Query. Dash's
// message and the nothing-found and truncation notices go into Warning.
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
	// The envelope includes the warnings, with the truncation notice at its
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

func truncatedWarning(kept, total int) string {
	return fmt.Sprintf(
		"Returning %d of %d results to stay within the response budget; narrow the query or lower max_results.",
		kept, total)
}

// query validates in and applies the defaults. Blank checks use TrimSpace,
// but the strings are sent verbatim.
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
