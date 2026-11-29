// Package docsets implements "dash-cli docsets": list the installed docsets.
package docsets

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
		Name:  "docsets",
		Usage: []string{"docsets\tlist installed docsets"},
		Parse: parse,
	})
}

func parse(fs *flag.FlagSet, args []string) (cmd.Action, error) {
	a, err := cmd.ParseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if a.Sub != "" {
		return nil, errors.New("docsets takes no arguments")
	}
	return cmd.WithService(func(ctx context.Context, svc *dash.Service, f render.Format, stdio cmd.IO) error {
		out, err := svc.ListDocsets(ctx)
		return cmd.Emit(stdio, f, out, err)
	}), nil
}
