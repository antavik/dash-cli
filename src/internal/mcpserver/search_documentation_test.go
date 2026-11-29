package mcpserver

import (
	"context"
	"net/url"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

func TestSearchDocumentationTool(t *testing.T) {
	const query, docsets = "WithTimeout", "qrwirqkv"
	tests := []struct {
		name         string
		handlers     dashapitest.Handlers
		args         map[string]any
		in           dash.SearchInput
		wantSnippets string // sent to Dash; "" skips the snippets and max_results checks
		wantMax      string
		wantErr      bool
	}{
		{
			name:         "required params only use the Python defaults",
			args:         map[string]any{"query": query, "docset_identifiers": docsets},
			in:           dash.SearchInput{Query: query, DocsetIdentifiers: docsets},
			wantSnippets: "true",
			wantMax:      "100",
		},
		{
			name:         "optional params pass through",
			args:         map[string]any{"query": query, "docset_identifiers": docsets, "search_snippets": false, "max_results": 7},
			in:           dash.SearchInput{Query: query, DocsetIdentifiers: docsets, SearchSnippets: new(false), MaxResults: new(7)},
			wantSnippets: "false",
			wantMax:      "7",
		},
		{
			name:     "unknown docset",
			handlers: dashapitest.Handlers{"GET /search": "search_400_docset"},
			args:     map[string]any{"query": query, "docset_identifiers": "nosuchid"},
			in:       dash.SearchInput{Query: query, DocsetIdentifiers: "nosuchid"},
			wantErr:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, fake := newFakeService(t, tt.handlers)
			cs := connectServer(t, svc, Config{})

			res := callTool(t, cs, toolSearch, tt.args)
			req := lastRequest(t, fake, "/search")
			q, err := url.ParseQuery(req.RawQuery)
			if err != nil {
				t.Fatalf("parse query %q: %v", req.RawQuery, err)
			}
			if got := q.Get("query"); got != tt.in.Query {
				t.Errorf("query sent = %q, want %q", got, tt.in.Query)
			}
			if got := q.Get("docset_identifiers"); got != tt.in.DocsetIdentifiers {
				t.Errorf("docset_identifiers sent = %q, want %q", got, tt.in.DocsetIdentifiers)
			}
			if tt.wantSnippets != "" {
				if got := q.Get("search_snippets"); got != tt.wantSnippets {
					t.Errorf("search_snippets sent = %q, want %q", got, tt.wantSnippets)
				}
				if got := q.Get("max_results"); got != tt.wantMax {
					t.Errorf("max_results sent = %q, want %q", got, tt.wantMax)
				}
			}

			want, wantErr := svc.Search(context.Background(), tt.in)
			if (wantErr != nil) != tt.wantErr {
				t.Fatalf("Service Search error = %v, want error %v (fixture setup)", wantErr, tt.wantErr)
			}
			checkToolResult(t, res, want, wantErr)
		})
	}
}
