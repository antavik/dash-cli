package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/internal/dash"
)

// enableDocsetFTSSchema is the input schema: Python's identifier plus a
// description and format.
var enableDocsetFTSSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"identifier": {"type": "string", "description": "The docset identifier, from list_installed_docsets."},
		` + formatProperty + `
	},
	"required": ["identifier"],
	"additionalProperties": true
}`)

// enableDocsetFTSDescription is the Python text, verbatim, plus the additive
// suffix.
const enableDocsetFTSDescription = "\n" +
	"    Enable full-text search for a specific docset.\n" +
	"\n" +
	"    Args:\n" +
	"        identifier: The docset identifier (from list_installed_docsets)\n" +
	"\n" +
	"    Returns:\n" +
	"        True if FTS was successfully enabled, False otherwise\n" +
	"    " +
	"\n\n" +
	"The result is an object: result is the boolean above and identifier echoes the input; " +
	"on failure, error holds the message and isError is set. " +
	"format (optional) selects the text block: json or markdown (md); without it, the server's -format (json unless set)."

// enableDocsetFTSIn holds the tool's arguments.
type enableDocsetFTSIn struct {
	Identifier string `json:"identifier"`
}

// enableDocsetFTSTool describes enable_docset_fts. It changes a docset's
// settings, so it is never read-only.
func enableDocsetFTSTool() *mcp.Tool {
	return &mcp.Tool{
		Name:        "enable_docset_fts",
		Description: enableDocsetFTSDescription,
		InputSchema: enableDocsetFTSSchema,
		Annotations: annotations(false),
	}
}

// enableDocsetFTS maps the call to Service.EnableFTS.
func enableDocsetFTS(svc *dash.Service) func(context.Context, enableDocsetFTSIn) (dash.FTSResult, error) {
	return func(ctx context.Context, in enableDocsetFTSIn) (dash.FTSResult, error) {
		return svc.EnableFTS(ctx, in.Identifier)
	}
}
