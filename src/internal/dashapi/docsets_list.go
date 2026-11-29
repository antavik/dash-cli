package dashapi

// Docset is one installed docset, as GET /docsets/list reports it. Field
// order and JSON keys follow DocsetResult in the Python server.
type Docset struct {
	Name           string  `json:"name"`
	Identifier     string  `json:"identifier"`
	Platform       string  `json:"platform"`
	FullTextSearch string  `json:"full_text_search"`
	Notice         *string `json:"notice"`
}
