package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/internal/dash"
)

// loadDocumentationPageSchema is the input schema: Python's load_url plus
// descriptions, offset and format.
var loadDocumentationPageSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"load_url": {"type": "string", "description": "The load_url of a search_documentation result."},
		"offset": {"type": "integer", "default": 0, "description": "Where the chunk starts, in characters of the page: 0, or the next_offset of the previous chunk."},
		` + formatProperty + `
	},
	"required": ["load_url"],
	"additionalProperties": true
}`)

// loadDocumentationPageDescription is the Python text, verbatim, plus the
// additive suffix.
const loadDocumentationPageDescription = "\n" +
	"    Load a documentation page from a load_url returned by search_documentation.\n" +
	"\n" +
	"    Args:\n" +
	"        load_url: The load_url value from a search result (must point to the local Dash API at 127.0.0.1)\n" +
	"\n" +
	"    Returns:\n" +
	"        The documentation page content as plain text with markdown-style links\n" +
	"    " +
	"\n\n" +
	"Long pages come in chunks of about 50 KB, so that each copy of the result (the text block and structuredContent) " +
	"stays within about 12,500 tokens. When truncated is true, call again with offset (optional, default 0) " +
	"set to next_offset for the next chunk. " +
	"format (optional) selects the text block: json or markdown (md); without it, the server's -format (json unless set)."

// loadDocumentationPageIn holds the tool's arguments. A missing offset is 0,
// the schema default.
type loadDocumentationPageIn struct {
	LoadURL string `json:"load_url"`
	Offset  int    `json:"offset"`
}

// loadDocumentationPageTool describes load_documentation_page. It is
// read-only when discovery cannot change Dash's settings.
func loadDocumentationPageTool(readOnly bool) *mcp.Tool {
	return &mcp.Tool{
		Name:        "load_documentation_page",
		Description: loadDocumentationPageDescription,
		InputSchema: loadDocumentationPageSchema,
		Annotations: annotations(readOnly),
	}
}

// loadDocumentationPage maps the call to Service.LoadPage.
func loadDocumentationPage(svc *dash.Service) func(context.Context, loadDocumentationPageIn) (dash.DocumentationPage, error) {
	return func(ctx context.Context, in loadDocumentationPageIn) (dash.DocumentationPage, error) {
		return svc.LoadPage(ctx, in.LoadURL, in.Offset)
	}
}
