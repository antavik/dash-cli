package dashapi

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
