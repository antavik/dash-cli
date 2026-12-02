package dashapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type SearchQuery struct {
	Query             string
	DocsetIdentifiers string
	Snippets          bool
	MaxResults        int
}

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

type SearchResponse struct {
	Results []SearchResult
	Message *string
}

// Search runs q, sending DocsetIdentifiers verbatim. Dash's "no results"
// entries ({}) are dropped, then at most q.MaxResults kept, as Dash sends up
// to max_results+1. All text, load_url and message included, goes through Printable.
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

// decodeSearch decodes a /search body, keeping at most limit results. Empty
// entries are detected on the raw JSON, so an entry that only lacks the known
// keys is not mistaken for one, and each kept entry is decoded only once.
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
		var r SearchResult
		if err := json.Unmarshal(raw, &r); err != nil {
			return SearchResponse{}, err
		}
		r.Name, r.Type = Printable(r.Name), Printable(r.Type)
		// Agents single-quote load_urls in a shell (SKILL.md). %27 loads the
		// same page: Client.Page sends a path ' as %27 anyway, and
		// page.ParseFragment percent-decodes the fragment.
		r.LoadURL = strings.ReplaceAll(Printable(r.LoadURL), "'", "%27")
		r.Platform, r.Docset = printablePtr(r.Platform), printablePtr(r.Docset)
		r.Description, r.Language, r.Tags = printablePtr(r.Description), printablePtr(r.Language), printablePtr(r.Tags)
		results = append(results, r)
	}
	return SearchResponse{Results: results, Message: printablePtr(res.Message)}, nil
}

// isEmptyEntry reports whether raw is Dash's "no results" entry: null or {},
// with any JSON whitespace. Scanning bytes avoids a map decode per entry.
func isEmptyEntry(raw json.RawMessage) bool {
	b := bytes.Trim(raw, jsonSpace)
	if string(b) == "null" {
		return true
	}
	if len(b) < 2 || b[0] != '{' || b[len(b)-1] != '}' {
		return false
	}
	return len(bytes.Trim(b[1:len(b)-1], jsonSpace)) == 0
}

// jsonSpace is the whitespace JSON allows between tokens.
const jsonSpace = " \t\n\r"
