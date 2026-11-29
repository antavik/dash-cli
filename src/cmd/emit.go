package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/antavik/dash-cli/src/internal/render"
)

// Emit writes the result of one operation to stdio.Out in format f, followed
// by one newline, and returns err so main can pick the exit code. An error
// result is written too (design §9). A cancelled operation writes nothing:
// main exits 130 with stdout empty.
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
