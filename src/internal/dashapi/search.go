package dashapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// SearchQuery holds the parameters of GET /search.
type SearchQuery struct {
	Query             string
	DocsetIdentifiers string
	Snippets          bool
	MaxResults        int
}

// SearchResult is one search hit. Field order and JSON keys follow
// SearchResult in the Python server.
type SearchResult struct {
	Name        string  `json:"name"`
	Type        string  `json:"type"`
	Platform    *string `json:"platform"`
	LoadURL     string  `json:"load_url"`
	Docset      *string `json:"docset"`
	Description *string `json:"description"`
	Language    *string `json:"language"`
	Tags        *string `json:"tags"`
}

// SearchResponse is the decoded body of GET /search. Message is Dash's
// top-level message, if any.
type SearchResponse struct {
	Results []SearchResult
	Message *string
}

// Search runs q. DocsetIdentifiers goes out verbatim. Dash's "no results"
// entries ({}) are dropped, then at most q.MaxResults results are kept: Dash
// sends up to max_results+1. Every text field, load_url included, and the
// message go through Printable.
func (c *Client) Search(ctx context.Context, q SearchQuery) (SearchResponse, error) {
	query := url.Values{
		"query":              {q.Query},
		"docset_identifiers": {q.DocsetIdentifiers},
		"search_snippets":    {strconv.FormatBool(q.Snippets)},
		"max_results":        {strconv.Itoa(q.MaxResults)},
	}.Encode()
	body, err := c.get(ctx, "search", "/search", query, jsonLimit)
	if err != nil {
		return SearchResponse{}, err
	}
	resp, err := decodeSearch(body, q.MaxResults)
	if err != nil {
		return SearchResponse{}, classify("search", http.StatusOK, body, err)
	}
	return resp, nil
}

// wireResult is one /search entry as Dash sends it. It is a named type so
// that a decode error names dashapi.wireResult, not a long anonymous struct.
type wireResult struct {
	Name        string  `json:"name"`
	Type        string  `json:"type"`
	Platform    *string `json:"platform"`
	LoadURL     string  `json:"load_url"`
	Docset      *string `json:"docset"`
	Description *string `json:"description"`
	Language    *string `json:"language"`
	Tags        *string `json:"tags"`
}

// decodeSearch decodes a /search body. Empty entries are dropped on the raw
// JSON, before decoding into wireResult, so an entry that only lacks the
// known keys is not mistaken for one. isEmptyEntry scans the bytes instead
// of probing each entry with a map decode, so every kept entry is decoded
// once. At most limit results are kept.
func decodeSearch(body []byte, limit int) (SearchResponse, error) {
	var res struct {
		Results []json.RawMessage `json:"results"`
		Message *string           `json:"message"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return SearchResponse{}, err
	}
	results := []SearchResult{}
	for _, raw := range res.Results {
		if len(results) >= limit {
			break
		}
		if isEmptyEntry(raw) {
			continue
		}
		var r wireResult
		if err := json.Unmarshal(raw, &r); err != nil {
			return SearchResponse{}, err
		}
		results = append(results, SearchResult{
			Name:        Printable(r.Name),
			Type:        Printable(r.Type),
			Platform:    printablePtr(r.Platform),
			LoadURL:     Printable(r.LoadURL),
			Docset:      printablePtr(r.Docset),
			Description: printablePtr(r.Description),
			Language:    printablePtr(r.Language),
			Tags:        printablePtr(r.Tags),
		})
	}
	return SearchResponse{Results: results, Message: printablePtr(res.Message)}, nil
}

// isEmptyEntry reports whether raw is Dash's "no results" entry: null, or an
// object with no members, with any JSON whitespace around or inside it. It
// scans the bytes so that skipping such an entry does not cost a map decode.
func isEmptyEntry(raw json.RawMessage) bool {
	b := trimJSONSpace(raw)
	if string(b) == "null" {
		return true
	}
	if len(b) < 2 || b[0] != '{' || b[len(b)-1] != '}' {
		return false
	}
	return len(trimJSONSpace(b[1:len(b)-1])) == 0
}

// trimJSONSpace trims the four JSON whitespace bytes from both ends of b.
func trimJSONSpace(b []byte) []byte {
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
	for len(b) > 0 && isSpace(b[0]) {
		b = b[1:]
	}
	for len(b) > 0 && isSpace(b[len(b)-1]) {
		b = b[:len(b)-1]
	}
	return b
}
