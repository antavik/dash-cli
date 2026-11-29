package dashapi

import (
	"context"
	"encoding/json"
	"net/http"
)

// Docset is one installed docset, as GET /docsets/list reports it. Field
// order and JSON keys follow DocsetResult in the Python server.
type Docset struct {
	Name           string  `json:"name"`
	Identifier     string  `json:"identifier"`
	Platform       string  `json:"platform"`
	FullTextSearch string  `json:"full_text_search"`
	Notice         *string `json:"notice"`
}

// ListDocsets returns the installed docsets in Dash's order, with every text
// field through Printable. A 404 means no docsets are installed.
func (c *Client) ListDocsets(ctx context.Context) ([]Docset, error) {
	body, err := c.get(ctx, "docsets_list", "/docsets/list", "", jsonLimit)
	if err != nil {
		return nil, err
	}
	var res struct {
		Docsets []struct {
			Name           string  `json:"name"`
			Identifier     string  `json:"identifier"`
			Platform       string  `json:"platform"`
			FullTextSearch string  `json:"full_text_search"`
			Notice         *string `json:"notice"`
		} `json:"docsets"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, classify("docsets_list", http.StatusOK, body, err)
	}
	docsets := make([]Docset, 0, len(res.Docsets))
	for _, d := range res.Docsets {
		docsets = append(docsets, Docset{
			Name:           Printable(d.Name),
			Identifier:     Printable(d.Identifier),
			Platform:       Printable(d.Platform),
			FullTextSearch: Printable(d.FullTextSearch),
			Notice:         printablePtr(d.Notice),
		})
	}
	return docsets, nil
}

// printablePtr is Printable for an optional field: nil stays nil.
func printablePtr(s *string) *string {
	if s == nil {
		return nil
	}
	p := Printable(*s)
	return &p
}
