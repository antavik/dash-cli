// Package dash is the service layer shared by the CLI and the MCP server:
// one file per operation, the discovery of a running Dash, and the Out types
// both front ends serialize.
package dash

import (
	"errors"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// The Out types are serialized as MCP structuredContent and as the json
// format. Optional fields have no omitempty, so they serialize as null; the
// slices are never nil once a Service or WithError has returned them.

// DocsetResults is the result of ListDocsets.
type DocsetResults struct {
	Docsets   []dashapi.Docset `json:"docsets"`
	Truncated bool             `json:"truncated"`
	Total     int              `json:"total"`
	Error     *string          `json:"error"`
}

// SearchResults is the result of Search.
type SearchResults struct {
	Results   []dashapi.SearchResult `json:"results"`
	Truncated bool                   `json:"truncated"`
	Warning   *string                `json:"warning"`
	Error     *string                `json:"error"`
}

// DocumentationPage is the result of LoadPage.
type DocumentationPage struct {
	Content    string  `json:"content"`
	LoadURL    string  `json:"load_url"`
	Truncated  bool    `json:"truncated"`
	NextOffset *int    `json:"next_offset"`
	Error      *string `json:"error"`
}

// FTSResult is the result of EnableFTS.
type FTSResult struct {
	Result     bool    `json:"result"`
	Identifier string  `json:"identifier"`
	Error      *string `json:"error"`
}

// WithError returns a copy of r with a non-nil Docsets and Error set to
// e.Text().
func (r DocsetResults) WithError(e *dashapi.Error) DocsetResults {
	if r.Docsets == nil {
		r.Docsets = []dashapi.Docset{}
	}
	r.Error = errorText(e)
	return r
}

// WithError returns a copy of r with a non-nil Results and Error set to
// e.Text().
func (r SearchResults) WithError(e *dashapi.Error) SearchResults {
	if r.Results == nil {
		r.Results = []dashapi.SearchResult{}
	}
	r.Error = errorText(e)
	return r
}

// WithError returns a copy of r with Error set to e.Text().
func (r DocumentationPage) WithError(e *dashapi.Error) DocumentationPage {
	r.Error = errorText(e)
	return r
}

// WithError returns a copy of r with Error set to e.Text().
func (r FTSResult) WithError(e *dashapi.Error) FTSResult {
	r.Error = errorText(e)
	return r
}

func errorText(e *dashapi.Error) *string {
	s := e.Text()
	return &s
}

// finish applies the error contract of every operation to out and err, an
// error from withDash or from validation: nil returns out as is, a
// *dashapi.Error returns out.WithError(err) and the error, and anything else
// (context.Canceled, which withDash returns as is) leaves Error nil.
func finish[T interface{ WithError(*dashapi.Error) T }](out T, err error) (T, error) {
	var de *dashapi.Error
	if errors.As(err, &de) {
		return out.WithError(de), de
	}
	return out, err
}

// invalidInput is a validation failure: InvalidInput with no hint, the
// message stating the rule (design §7.2).
func invalidInput(msg string) *dashapi.Error {
	return &dashapi.Error{Kind: dashapi.InvalidInput, Msg: msg}
}
