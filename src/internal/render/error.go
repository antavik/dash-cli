package render

import (
	"errors"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// errorBlock renders err as the error block: "**Error:** <Msg>" and, when
// there is a hint, "**Hint:** <Hint>" on the next line. Msg and Hint keep
// their backticks, which are inline code, but their line breaks collapse
// (oneLine): Msg can carry a response-body excerpt from whatever process
// holds the port, and a newline in it must not start a fake Hint line or a
// Markdown block of its own. An error that is not a *dashapi.Error renders
// its Error() text the same way.
func errorBlock(err error) string {
	var de *dashapi.Error
	if !errors.As(err, &de) {
		return errorText(err.Error())
	}
	s := errorText(de.Msg)
	if de.Hint != "" {
		s += "\n**Hint:** " + oneLine(de.Hint)
	}
	return s
}

// errorText renders text as the one-line "**Error:** <text>". It also
// renders an Out value's Error field, already Msg plus Hint, when Markdown
// gets no error value to split it by.
func errorText(text string) string {
	return "**Error:** " + oneLine(text)
}
