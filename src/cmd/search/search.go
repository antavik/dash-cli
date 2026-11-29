// Package search implements "dash-cli search": search docsets and snippets.
package search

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
		Name:  "search",
		Usage: []string{"search <query> -d id[,id] [-d id] [-no-snippets] [-limit n]\tsearch docsets and snippets"},
		Parse: parse,
	})
}

func parse(fs *flag.FlagSet, args []string) (cmd.Action, error) {
	var docsets cmd.StringList
	fs.Var(&docsets, "d", "docset `id` to search; repeat or comma-separate for more (required)")
	noSnippets := fs.Bool("no-snippets", false, "leave out snippet results")
	limit := fs.Int("limit", 100, "return at most `n` results, 1 to 1000")
	a, err := cmd.ParseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	// An empty query counts as missing: "search '' -d x" is bad usage,
	// while a blank one such as ' ' reaches the Service, which rejects it.
	if a.Sub == "" || len(a.Pos) > 0 {
		return nil, errors.New("search takes exactly one query; quote a query with spaces")
	}
	if len(docsets) == 0 {
		return nil, errors.New("search needs at least one -d docset identifier")
	}

	in := dash.SearchInput{Query: a.Sub, DocsetIdentifiers: docsets.String()}
	// Only a given -limit reaches the Service, so it can reject one out of
	// range; without it the Service uses its default.
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "limit" {
			in.MaxResults = limit
		}
	})
	if *noSnippets {
		in.SearchSnippets = new(false)
	}
	return cmd.WithService(func(ctx context.Context, svc *dash.Service, f render.Format, stdio cmd.IO) error {
		out, err := svc.Search(ctx, in)
		return cmd.Emit(stdio, f, out, err)
	}), nil
}
