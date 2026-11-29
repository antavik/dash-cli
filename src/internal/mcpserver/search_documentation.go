package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/internal/dash"
)

// searchDocumentationSchema is the input schema: Python's parameters, types,
// defaults and required set, plus descriptions and format. The range of
// max_results is stated in its description, not as a keyword.
var searchDocumentationSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"query": {"type": "string", "description": "The search query."},
		"docset_identifiers": {"type": "string", "description": "Comma-separated docset identifiers to search in, from list_installed_docsets."},
		"search_snippets": {"type": "boolean", "default": true, "description": "Whether to include snippets in the results."},
		"max_results": {"type": "integer", "default": 100, "description": "Maximum number of results to return, 1 to 1000."},
		` + formatProperty + `
	},
	"required": ["query", "docset_identifiers"],
	"additionalProperties": true
}`)

// searchDocumentationDescription is the Python text, verbatim, plus the
// additive suffix.
const searchDocumentationDescription = "\n" +
	"    Search for documentation across docset identifiers and snippets.\n" +
	"\n" +
	"    Args:\n" +
	"        query: The search query string\n" +
	"        docset_identifiers: Comma-separated list of docset identifiers to search in (from list_installed_docsets)\n" +
	"        search_snippets: Whether to include snippets in search results\n" +
	"        max_results: Maximum number of results to return (1-1000)\n" +
	"\n" +
	"    Results are automatically truncated if they would exceed 25,000 tokens.\n" +
	"    " +
	"\n\n" +
	"At most max_results results are returned. The real limit is about 12,500 tokens per copy of the result " +
	"(the text block and structuredContent each carry it); when the results are cut, truncated is true and warning says so. " +
	"Dash's notices, such as \"Nothing found\", arrive in warning, not error. " +
	"format (optional) selects the text block: json or markdown (md); without it, the server's -format (json unless set)."

// searchDocumentationIn holds the tool's arguments. nil pointers take the
// Service defaults, which equal the schema defaults.
type searchDocumentationIn struct {
	Query             string `json:"query"`
	DocsetIdentifiers string `json:"docset_identifiers"`
	SearchSnippets    *bool  `json:"search_snippets"`
	MaxResults        *int   `json:"max_results"`
}

// searchDocumentationTool describes search_documentation. It is read-only
// when discovery cannot change Dash's settings.
func searchDocumentationTool(readOnly bool) *mcp.Tool {
	return &mcp.Tool{
		Name:        "search_documentation",
		Description: searchDocumentationDescription,
		InputSchema: searchDocumentationSchema,
		Annotations: annotations(readOnly),
	}
}

// searchDocumentation maps the call to Service.Search.
func searchDocumentation(svc *dash.Service) func(context.Context, searchDocumentationIn) (dash.SearchResults, error) {
	return func(ctx context.Context, in searchDocumentationIn) (dash.SearchResults, error) {
		return svc.Search(ctx, dash.SearchInput{
			Query:             in.Query,
			DocsetIdentifiers: in.DocsetIdentifiers,
			SearchSnippets:    in.SearchSnippets,
			MaxResults:        in.MaxResults,
		})
	}
}
