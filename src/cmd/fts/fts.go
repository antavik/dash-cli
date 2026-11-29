// Package fts implements "dash-cli fts enable": enable full-text search for
// a docset.
package fts

import (
	"context"
	"errors"
	"flag"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/render"
)

func init() {
	cmd.Register(cmd.Command{
		Name:  "fts",
		Usage: []string{"fts enable <identifier>\tenable full-text search for a docset"},
		Parse: parse,
	})
}

func parse(fs *flag.FlagSet, args []string) (cmd.Action, error) {
	a, err := cmd.ParseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if a.Sub != "enable" {
		return nil, errors.New(`fts needs the subcommand "enable"`)
	}
	if len(a.Pos) != 1 || a.Pos[0] == "" {
		return nil, errors.New("fts enable takes exactly one docset identifier")
	}
	id := a.Pos[0]
	return cmd.WithService(func(ctx context.Context, svc *dash.Service, f render.Format, stdio cmd.IO) error {
		out, err := svc.EnableFTS(ctx, id)
		return cmd.Emit(stdio, f, out, err)
	}), nil
}
