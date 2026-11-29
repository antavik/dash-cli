// Package mcp implements "dash-cli mcp": serve the dash Service as an MCP
// server on stdin and stdout (design §8).
package mcp

import (
	"context"
	"errors"
	"flag"
	"io"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/mcpserver"
	"github.com/antavik/dash-cli/src/internal/render"
)

func init() {
	cmd.Register(cmd.Command{
		Name:  "mcp",
		Usage: []string{"mcp\trun the MCP server on stdio"},
		Parse: parse,
	})
}

func parse(fs *flag.FlagSet, args []string) (cmd.Action, error) {
	a, err := cmd.ParseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if a.Sub != "" {
		return nil, errors.New("mcp takes no arguments")
	}
	// The action has no deadline of its own (WithService puts none on ctx):
	// -timeout bounds each operation, and the session runs until the client
	// closes stdin or a signal cancels ctx.
	return func(ctx context.Context, cfg config.Config, stdio cmd.IO) error {
		return cmd.WithService(func(ctx context.Context, svc *dash.Service, f render.Format, stdio cmd.IO) error {
			t := &sdk.IOTransport{Reader: io.NopCloser(stdio.In), Writer: nopWriteCloser{stdio.Out}}
			err := mcpserver.Run(ctx, svc, serverConfig(cfg, f, stdio.Err), t)
			// stdin EOF is the client's normal way to end the session.
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		})(ctx, cfg, stdio)
	}, nil
}

// serverConfig builds the server's config from the flags, the parsed
// -format and stderr. The read tools are read-only unless discovery may
// write Dash's preferences, which needs no -api-url and no -no-auto-setup.
func serverConfig(cfg config.Config, f render.Format, stderr io.Writer) mcpserver.Config {
	return mcpserver.Config{
		DefaultFormat: f,
		ReadOnly:      cfg.NoAutoSetup || cfg.APIURL != "",
		Version:       cfg.Version,
		Logger:        cmd.NewLogger(cfg, stderr),
	}
}

// nopWriteCloser keeps the transport from closing stdio.Out, which belongs
// to the caller.
type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
