package render

import (
	"strings"

	"github.com/antavik/dash-cli/src/internal/dash"
)

// docsets renders the header, then one list item per docset:
//
//	3 results
//
//	- **Python 3** · identifier: python3 · platform: python · full-text search: enabled
func docsets(o dash.DocsetResults) string {
	if o.Error != nil {
		return errorText(*o.Error)
	}
	var b strings.Builder
	b.WriteString(header(len(o.Docsets), o.Truncated))
	if len(o.Docsets) > 0 {
		b.WriteString("\n")
	}
	for _, d := range o.Docsets {
		b.WriteString("\n-")
		if d.Name != "" {
			b.WriteString(" **" + single(d.Name) + "**")
		}
		if f := fields(
			"identifier", d.Identifier,
			"platform", d.Platform,
			"full-text search", d.FullTextSearch,
			"notice", deref(d.Notice),
		); f != "" {
			if d.Name != "" {
				b.WriteString(" ·")
			}
			b.WriteString(" " + f)
		}
	}
	return b.String()
}
