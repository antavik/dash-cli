package render

import (
	"strconv"
	"strings"

	"github.com/antavik/dash-cli/src/internal/dash"
)

// page renders the load_url as inline code on the first line, then the
// content as is, then, when the page is truncated, the footer
// "_Truncated. next_offset: N._" after a blank line.
func page(o dash.DocumentationPage) string {
	if o.Error != nil {
		return errorText(*o.Error)
	}
	var b strings.Builder
	if o.LoadURL != "" {
		b.WriteString(code(o.LoadURL) + "\n\n")
	}
	b.WriteString(o.Content)
	if o.Truncated {
		s := b.String()
		if !strings.HasSuffix(s, "\n") {
			b.WriteString("\n")
		}
		if !strings.HasSuffix(s, "\n\n") {
			b.WriteString("\n")
		}
		if o.NextOffset != nil {
			b.WriteString("_Truncated. next_offset: " + strconv.Itoa(*o.NextOffset) + "._")
		} else {
			b.WriteString("_Truncated._")
		}
	}
	return b.String()
}
