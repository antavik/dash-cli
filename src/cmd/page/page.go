// Package page implements "dash-cli page": load a documentation page as
// Markdown content.
package page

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
		Name:  "page",
		Usage: []string{"page <load_url> [-offset n]\tload a documentation page as Markdown content"},
		Parse: parse,
	})
}

func parse(fs *flag.FlagSet, args []string) (cmd.Action, error) {
	offset := fs.Int("offset", 0, "start at rune `n` of the page's Markdown; pass the next_offset of the previous result")
	a, err := cmd.ParseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if a.Sub == "" || len(a.Pos) > 0 {
		return nil, errors.New("page takes exactly one load_url")
	}
	loadURL := a.Sub
	return cmd.WithService(func(ctx context.Context, svc *dash.Service, f render.Format, stdio cmd.IO) error {
		out, err := svc.LoadPage(ctx, loadURL, *offset)
		return cmd.Emit(stdio, f, out, err)
	}), nil
}
