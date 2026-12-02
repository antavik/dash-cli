package render

import (
	"errors"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// errorBlock renders "**Error:** <Msg>" and, with a hint, "**Hint:** <Hint>"
// on the next line. Line breaks collapse because Msg can carry a response
// body from whatever process holds the port, and a newline must not forge a
// Hint line or start a Markdown block.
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

// errorText renders the one-line "**Error:** <text>". It also renders an Out
// value's Error field (Msg and Hint already joined) when Markdown gets no err.
func errorText(text string) string {
	return "**Error:** " + oneLine(text)
}
