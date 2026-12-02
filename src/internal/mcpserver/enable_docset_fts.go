package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/internal/dash"
)

var enableDocsetFTSSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"identifier": {"type": "string", "description": "The docset identifier, from list_installed_docsets."},
		` + formatProperty + `
	},
	"required": ["identifier"],
	"additionalProperties": true
}`)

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

type enableDocsetFTSIn struct {
	Identifier string `json:"identifier"`
}

// enableDocsetFTSTool is never read-only: it changes a docset's settings.
func enableDocsetFTSTool() *mcp.Tool {
	return &mcp.Tool{
		Name:        "enable_docset_fts",
		Description: enableDocsetFTSDescription,
		InputSchema: enableDocsetFTSSchema,
		Annotations: annotations(false),
	}
}

func enableDocsetFTS(svc *dash.Service) func(context.Context, enableDocsetFTSIn) (dash.FTSResult, error) {
	return func(ctx context.Context, in enableDocsetFTSIn) (dash.FTSResult, error) {
		return svc.EnableFTS(ctx, in.Identifier)
	}
}
