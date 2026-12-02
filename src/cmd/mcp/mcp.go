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
	// No deadline on the action: -timeout bounds each operation, and the
	// session runs until the client closes stdin or a signal cancels ctx.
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

func serverConfig(cfg config.Config, f render.Format, stderr io.Writer) mcpserver.Config {
	return mcpserver.Config{
		DefaultFormat: f,
		ReadOnly:      !cfg.AutoSetup || cfg.APIURL != "",
		Version:       cfg.Version,
		Logger:        cmd.NewLogger(cfg, stderr),
	}
}

// nopWriteCloser keeps the transport from closing the caller's stdio.Out.
type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
