package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/antavik/dash-cli/src/internal/render"
)

// Emit writes out, or the error result, to stdio.Out in format f
// and returns err so main can pick the exit code. A cancelled operation
// writes nothing, so main exits 130 with empty stdout.
func Emit(stdio IO, f render.Format, out any, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	text := render.JSON(out)
	if f == render.FormatMarkdown {
		text = render.Markdown(out, err)
	}
	if _, werr := fmt.Fprintln(stdio.Out, text); werr != nil && err == nil {
		return werr
	}
	return err
}
