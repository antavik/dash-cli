package render

import "github.com/antavik/dash-cli/src/internal/dash"

// fts renders one line naming the outcome and the docset.
func fts(o dash.FTSResult) string {
	if o.Error != nil {
		return errorText(*o.Error)
	}
	s := "Full-text search enabled"
	if !o.Result {
		s = "Full-text search not enabled"
	}
	if o.Identifier != "" {
		s += " for **" + single(o.Identifier) + "**"
	}
	return s + "."
}
