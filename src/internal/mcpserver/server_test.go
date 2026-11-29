package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/internal/render"
)

func TestRunServerInfo(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{name: "json default, nil logger", cfg: Config{Version: "1.2.3-test"}},
		{name: "markdown default, read-only", cfg: Config{DefaultFormat: render.FormatMarkdown, ReadOnly: true, Version: "v0.0.0-dev"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			st, ct := mcp.NewInMemoryTransports()
			done := make(chan error, 1)
			svc, _ := newFakeService(t, nil)
			go func() { done <- Run(ctx, svc, tt.cfg, st) }()

			cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil).Connect(ctx, ct, nil)
			if err != nil {
				t.Fatalf("client Connect: %v", err)
			}
			init := cs.InitializeResult()
			if init == nil || init.ServerInfo == nil {
				t.Fatalf("InitializeResult = %+v, want serverInfo", init)
			}
			if got, want := init.ServerInfo.Name, "Dash Documentation API"; got != want {
				t.Errorf("serverInfo.name = %q, want %q", got, want)
			}
			if got := init.ServerInfo.Version; got != tt.cfg.Version {
				t.Errorf("serverInfo.version = %q, want Config.Version %q", got, tt.cfg.Version)
			}
			if init.Instructions == "" {
				t.Error("instructions are empty, want a non-empty text")
			}

			// The client disconnecting (stdin EOF over stdio) ends Run
			// without an error.
			if err := cs.Close(); err != nil {
				t.Fatalf("client Close: %v", err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("Run after the client closed = %v, want nil", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Run did not return after the client closed")
			}
		})
	}
}
