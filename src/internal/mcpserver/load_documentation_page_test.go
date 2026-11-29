package mcpserver

import (
	"context"
	"testing"
)

// Page paths on the fake: docsetPath is served by page_docset (the
// "GET /Dash/" route), bigPath by the generated page of about 120 KB, more
// than one chunk.
const (
	docsetPath = "/Dash/qrwirqkv/pkg.go.dev/context@go1.27.html"
	bigPath    = "/Dash/big/page.html"
)

func TestLoadDocumentationPageTool(t *testing.T) {
	tests := []struct {
		name    string
		path    string // appended to the fake's URL; ignored when loadURL is set
		loadURL string
		wantErr bool
	}{
		{name: "docset page, default offset", path: docsetPath},
		{name: "big page, default offset", path: bigPath},
		{name: "load_url off the loopback", loadURL: "http://example.com/Dash/x/page.html", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, fake := newFakeService(t, nil)
			cs := connectServer(t, svc, Config{})
			loadURL := tt.loadURL
			if loadURL == "" {
				loadURL = fake.URL + tt.path
			}

			res := callTool(t, cs, toolLoadPage, map[string]any{"load_url": loadURL})

			want, wantErr := svc.LoadPage(context.Background(), loadURL, 0)
			if (wantErr != nil) != tt.wantErr {
				t.Fatalf("Service LoadPage error = %v, want error %v (fixture setup)", wantErr, tt.wantErr)
			}
			checkToolResult(t, res, want, wantErr)
			if !tt.wantErr {
				if c, _ := structuredMap(t, res)["content"].(string); c == "" {
					t.Error("structuredContent.content is empty, want the page")
				}
			}
		})
	}
}

func TestLoadDocumentationPageToolOffset(t *testing.T) {
	svc, fake := newFakeService(t, nil)
	cs := connectServer(t, svc, Config{})
	loadURL := fake.URL + bigPath

	first := structuredMap(t, callTool(t, cs, toolLoadPage, map[string]any{"load_url": loadURL}))
	if first["truncated"] != true {
		t.Fatalf("first chunk: truncated = %v, want true for the big page", first["truncated"])
	}
	nextF, ok := first["next_offset"].(float64)
	if !ok || nextF <= 0 {
		t.Fatalf("first chunk: next_offset = %v, want a positive number", first["next_offset"])
	}
	next := int(nextF)

	res := callTool(t, cs, toolLoadPage, map[string]any{"load_url": loadURL, "offset": next})
	want, wantErr := svc.LoadPage(context.Background(), loadURL, next)
	if wantErr != nil {
		t.Fatalf("Service LoadPage(offset %d): %v", next, wantErr)
	}
	checkToolResult(t, res, want, nil)
	second := structuredMap(t, res)
	if second["content"] == first["content"] {
		t.Error("the chunk at next_offset equals the first chunk, want the next one")
	}
}
