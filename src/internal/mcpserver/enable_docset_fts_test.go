package mcpserver

import (
	"context"
	"net/url"
	"testing"
)

func TestEnableDocsetFTSTool(t *testing.T) {
	tests := []struct {
		name        string
		args        map[string]any
		identifier  string // the Service input
		wantRequest bool
		wantErr     bool
	}{
		{name: "identifier", args: map[string]any{"identifier": "sowobjyd"}, identifier: "sowobjyd", wantRequest: true},
		{name: "blank identifier", args: map[string]any{"identifier": "   "}, identifier: "   ", wantErr: true},
		{name: "missing identifier", args: map[string]any{}, identifier: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, fake := newFakeService(t, nil)
			cs := connectServer(t, svc, Config{})

			res := callTool(t, cs, toolEnableFTS, tt.args)
			if tt.wantRequest {
				req := lastRequest(t, fake, "/docsets/enable_fts")
				q, err := url.ParseQuery(req.RawQuery)
				if err != nil {
					t.Fatalf("parse query %q: %v", req.RawQuery, err)
				}
				if got := q.Get("identifier"); got != tt.identifier {
					t.Errorf("identifier sent = %q, want %q", got, tt.identifier)
				}
			}

			want, wantErr := svc.EnableFTS(context.Background(), tt.identifier)
			if (wantErr != nil) != tt.wantErr {
				t.Fatalf("Service EnableFTS error = %v, want error %v (fixture setup)", wantErr, tt.wantErr)
			}
			checkToolResult(t, res, want, wantErr)
			if got := structuredMap(t, res)["result"]; got != !tt.wantErr {
				t.Errorf("structuredContent.result = %v, want %v", got, !tt.wantErr)
			}
		})
	}
}
