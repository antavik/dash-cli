package dashapi

import (
	"encoding/json"
	"testing"
)

// Pin the C2 field names of the types that have no JSON contract of their own.
var (
	_ = SearchQuery{Query: "q", DocsetIdentifiers: "a,b", Snippets: true, MaxResults: 100}
	_ = SearchResponse{Results: []SearchResult{}, Message: nil}
)

func strPtr(s string) *string { return &s }

// Expected JSON keys and their order follow the pydantic models in the
// Python server.py: DocsetResult(name, identifier, platform,
// full_text_search, notice) and SearchResult(name, type, platform, load_url,
// docset, description, language, tags).
func TestPublicTypesMarshalWithPythonKeys(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{
			name: "Docset all set",
			in: Docset{
				Name:           "Python 3",
				Identifier:     "python3",
				Platform:       "python",
				FullTextSearch: "enabled",
				Notice:         strPtr("indexing"),
			},
			want: `{"name":"Python 3","identifier":"python3","platform":"python","full_text_search":"enabled","notice":"indexing"}`,
		},
		{
			name: "Docset nil notice is null",
			in: Docset{
				Name:           "Go",
				Identifier:     "go",
				Platform:       "go",
				FullTextSearch: "not supported",
			},
			want: `{"name":"Go","identifier":"go","platform":"go","full_text_search":"not supported","notice":null}`,
		},
		{
			name: "SearchResult all set",
			in: SearchResult{
				Name:        "print",
				Type:        "Function",
				Platform:    strPtr("python"),
				LoadURL:     "http://127.0.0.1:50001/Dash/abc/library/functions.html#print",
				Docset:      strPtr("Python 3"),
				Description: strPtr("Built-in Functions"),
				Language:    strPtr("python"),
				Tags:        strPtr("io"),
			},
			want: `{"name":"print","type":"Function","platform":"python","load_url":"http://127.0.0.1:50001/Dash/abc/library/functions.html#print","docset":"Python 3","description":"Built-in Functions","language":"python","tags":"io"}`,
		},
		{
			name: "SearchResult nil pointers are null",
			in: SearchResult{
				Name:    "fmt.Println",
				Type:    "Function",
				LoadURL: "http://127.0.0.1:50001/Dash/xyz/fmt/index.html",
			},
			want: `{"name":"fmt.Println","type":"Function","platform":null,"load_url":"http://127.0.0.1:50001/Dash/xyz/fmt/index.html","docset":null,"description":null,"language":null,"tags":null}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.in)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("json.Marshal =\n  %s\nwant\n  %s", got, tt.want)
			}
		})
	}
}
