// Package dash is the service layer shared by the CLI and the MCP server:
// the operations, Dash discovery, and the result types both serialize.
package dash

import (
	"errors"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// Optional result fields have no omitempty, so they encode as null; slices
// are never nil once a Service or WithError has returned them.

type DocsetResults struct {
	Docsets   []dashapi.Docset `json:"docsets"`
	Truncated bool             `json:"truncated"`
	Total     int              `json:"total"`
	Error     *string          `json:"error"`
}

type SearchResults struct {
	Results   []dashapi.SearchResult `json:"results"`
	Truncated bool                   `json:"truncated"`
	Warning   *string                `json:"warning"`
	Error     *string                `json:"error"`
}

type DocumentationPage struct {
	Content    string  `json:"content"`
	LoadURL    string  `json:"load_url"`
	Truncated  bool    `json:"truncated"`
	NextOffset *int    `json:"next_offset"`
	Error      *string `json:"error"`
}

type FTSResult struct {
	Result     bool    `json:"result"`
	Identifier string  `json:"identifier"`
	Error      *string `json:"error"`
}

func (r DocsetResults) WithError(e *dashapi.Error) DocsetResults {
	if r.Docsets == nil {
		r.Docsets = []dashapi.Docset{}
	}
	r.Error = errorText(e)
	return r
}

func (r SearchResults) WithError(e *dashapi.Error) SearchResults {
	if r.Results == nil {
		r.Results = []dashapi.SearchResult{}
	}
	r.Error = errorText(e)
	return r
}

func (r DocumentationPage) WithError(e *dashapi.Error) DocumentationPage {
	r.Error = errorText(e)
	return r
}

func (r FTSResult) WithError(e *dashapi.Error) FTSResult {
	r.Error = errorText(e)
	return r
}

func errorText(e *dashapi.Error) *string {
	s := e.Text()
	return &s
}

// finish returns out.WithError(err) and err for a *dashapi.Error, else out
// unchanged and err (nil, or context.Canceled from withDash).
func finish[T interface{ WithError(*dashapi.Error) T }](out T, err error) (T, error) {
	var de *dashapi.Error
	if errors.As(err, &de) {
		return out.WithError(de), de
	}
	return out, err
}

// invalidInput is a hint-less validation failure stating the rule (§7.2).
func invalidInput(msg string) *dashapi.Error {
	return &dashapi.Error{Kind: dashapi.InvalidInput, Msg: msg}
}
