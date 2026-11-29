package render

import (
	"strings"

	"github.com/antavik/dash-cli/src/internal/dash"
)

// search renders the warning as an italic first line, the header, then one
// list item per result:
//
//	_Nothing found._
//
//	2 results
//
//	- **print** (Function) — Built-in Functions
//	  docset: Python 3 · platform: python · language: python · tags: io
//	  `http://127.0.0.1:50810/Dash/…/functions.html#print`
func search(o dash.SearchResults) string {
	if o.Error != nil {
		return errorText(*o.Error)
	}
	var b strings.Builder
	if w := deref(o.Warning); w != "" {
		b.WriteString("_" + single(w) + "_\n\n")
	}
	b.WriteString(header(len(o.Results), o.Truncated))
	if len(o.Results) > 0 {
		b.WriteString("\n")
	}
	for _, r := range o.Results {
		b.WriteString("\n-")
		if r.Name != "" {
			b.WriteString(" **" + single(r.Name) + "**")
		}
		if r.Type != "" {
			b.WriteString(" (" + single(r.Type) + ")")
		}
		if d := deref(r.Description); d != "" {
			b.WriteString(" — " + single(d))
		}
		if f := fields(
			"docset", deref(r.Docset),
			"platform", deref(r.Platform),
			"language", deref(r.Language),
			"tags", deref(r.Tags),
		); f != "" {
			b.WriteString("\n  " + f)
		}
		if r.LoadURL != "" {
			b.WriteString("\n  " + code(r.LoadURL))
		}
	}
	return b.String()
}
