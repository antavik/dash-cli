package mcpserver

import (
	"context"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

func TestListInstalledDocsetsTool(t *testing.T) {
	tests := []struct {
		name     string
		handlers dashapitest.Handlers
		args     map[string]any
		wantErr  bool
	}{
		{name: "no arguments", args: nil},
		{name: "empty arguments", args: map[string]any{}},
		{name: "dash fails", handlers: dashapitest.Handlers{"GET /docsets/list": "docsets_list_404"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, fake := newFakeService(t, tt.handlers)
			cs := connectServer(t, svc, Config{})

			res := callTool(t, cs, toolListDocsets, tt.args)
			lastRequest(t, fake, "/docsets/list")

			want, wantErr := svc.ListDocsets(context.Background())
			if (wantErr != nil) != tt.wantErr {
				t.Fatalf("Service ListDocsets error = %v, want error %v (fixture setup)", wantErr, tt.wantErr)
			}
			checkToolResult(t, res, want, wantErr)
			if !tt.wantErr {
				if docsets, _ := structuredMap(t, res)["docsets"].([]any); len(docsets) == 0 {
					t.Error("structuredContent.docsets is empty, want the fixture's docsets")
				}
			}
		})
	}
}
