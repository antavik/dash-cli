package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/internal/dash"
)

// listInstalledDocsetsSchema is the input schema: Python's (no parameters)
// plus format.
var listInstalledDocsetsSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		` + formatProperty + `
	},
	"additionalProperties": true
}`)

// listInstalledDocsetsDescription is the Python text, verbatim, plus the
// additive suffix.
const listInstalledDocsetsDescription = "List all installed documentation sets in Dash. An empty list is returned if the user has no docsets installed.\n" +
	"    Results are automatically truncated if they would exceed 25,000 tokens." +
	"\n\n" +
	"The real limit is about 12,500 tokens per copy of the result (the text block and structuredContent each carry it); " +
	"when the list is cut, truncated is true and total is the number of installed docsets. " +
	"format (optional) selects the text block: json or markdown (md); without it, the server's -format (json unless set)."

// listInstalledDocsetsIn holds the tool's arguments: none besides format,
// which handle decodes.
type listInstalledDocsetsIn struct{}

// listInstalledDocsetsTool describes list_installed_docsets. It is read-only
// when discovery cannot change Dash's settings.
func listInstalledDocsetsTool(readOnly bool) *mcp.Tool {
	return &mcp.Tool{
		Name:        "list_installed_docsets",
		Description: listInstalledDocsetsDescription,
		InputSchema: listInstalledDocsetsSchema,
		Annotations: annotations(readOnly),
	}
}

// listInstalledDocsets maps the call to Service.ListDocsets.
func listInstalledDocsets(svc *dash.Service) func(context.Context, listInstalledDocsetsIn) (dash.DocsetResults, error) {
	return func(ctx context.Context, _ listInstalledDocsetsIn) (dash.DocsetResults, error) {
		return svc.ListDocsets(ctx)
	}
}
