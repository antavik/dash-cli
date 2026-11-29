package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
	"github.com/antavik/dash-cli/src/internal/render"
)

// Every action here runs with cfg.APIURL pointing at a dashapitest server,
// so no test starts discovery or reaches the real Runner.

// waitFor bounds every wait on the server, so a hung session fails the test
// instead of the test binary's timeout.
const waitFor = 5 * time.Second

// syncBuffer is a bytes.Buffer safe for one writer goroutine and a reader.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// parseMCP parses args with the registered mcp command, as main does after
// the command name.
func parseMCP(t *testing.T, args []string) (cmd.Action, error) {
	t.Helper()
	c, ok := cmd.Lookup("mcp")
	if !ok {
		t.Fatal(`cmd.Lookup("mcp") found nothing; the package must register it in init`)
	}
	fs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return c.Parse(fs, args)
}

// session is one "dash-cli mcp" action running over io.Pipes, with an MCP
// client on the other ends.
type session struct {
	cs     *sdk.ClientSession
	stdinW *io.PipeWriter // the client's end of the action's stdio.In
	stdout *syncBuffer    // every byte the action wrote to stdio.Out
	stderr *syncBuffer    // every byte the action wrote to stdio.Err
	done   chan error     // the action's result
	exited chan struct{}  // closed when the action has returned
	cancel func()         // cancels the action's context
}

// startMCP parses and starts the mcp action with cfg, then connects a client
// to it. The action's stdout is recorded before it reaches the client:
// io.MultiWriter writes to the buffer first, so every byte is kept, and once
// the client closes its end the pipe write fails instead of blocking.
func startMCP(t *testing.T, cfg config.Config) *session {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	action, err := parseMCP(t, nil)
	if err != nil {
		t.Fatalf("Parse(nil) error = %v", err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &session{
		stdinW: inW,
		stdout: &syncBuffer{},
		stderr: &syncBuffer{},
		done:   make(chan error, 1),
		exited: make(chan struct{}),
	}

	ctx, cancel := context.WithCancel(t.Context())
	s.cancel = cancel
	go func() {
		defer close(s.exited)
		s.done <- action(ctx, cfg, cmd.IO{In: inR, Out: io.MultiWriter(s.stdout, outW), Err: s.stderr})
	}()
	t.Cleanup(func() {
		cancel()
		_ = inW.Close()
		select {
		case <-s.exited:
		case <-time.After(waitFor):
		}
		_ = outW.Close()
		_ = outR.Close()
	})

	connectCtx, cancelConnect := context.WithTimeout(t.Context(), 2*waitFor)
	t.Cleanup(cancelConnect)
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "mcp-test", Version: "0"}, nil).
		Connect(connectCtx, &sdk.IOTransport{Reader: outR, Writer: inW}, nil)
	if err != nil {
		select {
		case aerr := <-s.done:
			t.Fatalf("client Connect error = %v; the action returned %v", err, aerr)
		default:
			t.Fatalf("client Connect error = %v", err)
		}
	}
	s.cs = cs
	return s
}

// wait waits for the action to return and returns its error.
func (s *session) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-s.done:
		return err
	case <-time.After(waitFor):
		t.Fatal("the mcp action did not return")
		return nil
	}
}

// closeAndWait closes the client session, which closes the action's stdin,
// and returns the action's error.
func (s *session) closeAndWait(t *testing.T) error {
	t.Helper()
	if err := s.cs.Close(); err != nil {
		t.Errorf("client Close error = %v", err)
	}
	return s.wait(t)
}

// callText calls tool with no arguments and returns its one text block. It
// fails the test unless the call succeeds.
func callText(t *testing.T, cs *sdk.ClientSession, tool string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitFor)
	defer cancel()
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("CallTool(%s) error = %v", tool, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("CallTool(%s) returned %d content blocks, want 1", tool, len(res.Content))
	}
	text, ok := res.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("CallTool(%s) content = %T, want *mcp.TextContent", tool, res.Content[0])
	}
	if res.IsError {
		t.Fatalf("CallTool(%s) isError = true: %s", tool, text.Text)
	}
	return text.Text
}

// newService is a Service on the fake at apiURL, built directly, to compute
// what a tool should return.
func newService(t *testing.T, apiURL string) *dash.Service {
	t.Helper()
	svc, err := dash.New(dash.Options{BaseURL: apiURL, OpTimeout: waitFor, Runner: dash.UnsupportedRunner{}})
	if err != nil {
		t.Fatalf("dash.New(%q) error = %v", apiURL, err)
	}
	return svc
}

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{name: "no arguments", args: nil},
		{name: "an argument", args: []string{"x"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			action, err := parseMCP(t, tt.args)
			if tt.wantErr {
				if err == nil || action != nil {
					t.Errorf("Parse(%q) = action %v, error %v; want an error", tt.args, action != nil, err)
				}
				return
			}
			if err != nil || action == nil {
				t.Errorf("Parse(%q) = action %v, error %v; want an action", tt.args, action != nil, err)
			}
		})
	}
}

// TestMCPServes checks the action serves the Service over stdin and stdout:
// serverInfo.version is cfg.Version, the text block follows -format, and the
// action returns nil when the client closes the session.
func TestMCPServes(t *testing.T) {
	tests := []struct {
		format string
		render func(out dash.DocsetResults) string
	}{
		{format: "json", render: func(out dash.DocsetResults) string { return render.JSON(out) }},
		{format: "markdown", render: func(out dash.DocsetResults) string { return render.Markdown(out, nil) }},
		{format: "MD", render: func(out dash.DocsetResults) string { return render.Markdown(out, nil) }},
	}
	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
			cfg := config.Config{Format: tt.format, Timeout: waitFor, APIURL: srv.URL, Version: "1.2.3-test"}
			s := startMCP(t, cfg)

			init := s.cs.InitializeResult()
			if init == nil || init.ServerInfo == nil {
				t.Fatalf("InitializeResult = %+v, want serverInfo", init)
			}
			if got := init.ServerInfo.Version; got != cfg.Version {
				t.Errorf("serverInfo.version = %q, want cfg.Version %q", got, cfg.Version)
			}

			got := callText(t, s.cs, "list_installed_docsets")
			out, err := newService(t, srv.URL).ListDocsets(t.Context())
			if err != nil {
				t.Fatalf("ListDocsets error = %v", err)
			}
			if want := tt.render(out); got != want {
				t.Errorf("text block with -format %s =\n%s\nwant:\n%s", tt.format, got, want)
			}

			if err := s.closeAndWait(t); err != nil {
				t.Errorf("action after the client closed = %v, want nil", err)
			}
		})
	}
}

// TestMCPReadOnly checks the action passes the hint through to tools/list:
// with -api-url set the read tools are read-only, with or without
// -no-auto-setup. TestServerConfig covers the case without -api-url.
func TestMCPReadOnly(t *testing.T) {
	for _, noAutoSetup := range []bool{false, true} {
		t.Run("no-auto-setup="+strconv.FormatBool(noAutoSetup), func(t *testing.T) {
			srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
			cfg := config.Config{Format: "json", Timeout: waitFor, APIURL: srv.URL, NoAutoSetup: noAutoSetup}
			s := startMCP(t, cfg)

			ctx, cancel := context.WithTimeout(t.Context(), waitFor)
			defer cancel()
			res, err := s.cs.ListTools(ctx, nil)
			if err != nil {
				t.Fatalf("ListTools error = %v", err)
			}
			read := map[string]bool{"list_installed_docsets": false, "search_documentation": false, "load_documentation_page": false}
			for _, tool := range res.Tools {
				if _, ok := read[tool.Name]; !ok {
					continue
				}
				read[tool.Name] = true
				if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
					t.Errorf("%s readOnlyHint = false with -api-url set, want true (annotations %+v)", tool.Name, tool.Annotations)
				}
			}
			for name, seen := range read {
				if !seen {
					t.Errorf("tools/list lacks %s", name)
				}
			}

			if err := s.closeAndWait(t); err != nil {
				t.Errorf("action after the client closed = %v, want nil", err)
			}
		})
	}
}

// TestMCPOutlivesTimeout checks -timeout bounds each operation, not the
// session: with -timeout 100ms, two calls 300 ms apart both succeed.
func TestMCPOutlivesTimeout(t *testing.T) {
	srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	cfg := config.Config{Format: "json", Timeout: 100 * time.Millisecond, APIURL: srv.URL}
	s := startMCP(t, cfg)

	callText(t, s.cs, "list_installed_docsets")
	time.Sleep(300 * time.Millisecond)
	select {
	case err := <-s.done:
		t.Fatalf("the mcp action returned %v before the client closed stdin, want it still serving", err)
	default:
	}
	callText(t, s.cs, "list_installed_docsets")

	if err := s.closeAndWait(t); err != nil {
		t.Errorf("action after the client closed = %v, want nil", err)
	}
}

// TestServerConfig checks the mcpserver.Config the action builds from the
// flags: the read tools are read-only unless discovery may write Dash's
// preferences (no -api-url and no -no-auto-setup), serverInfo.version is
// cfg.Version, the default format is the parsed -format, and handler panics
// are logged to stderr.
func TestServerConfig(t *testing.T) {
	tests := []struct {
		name         string
		apiURL       string
		noAutoSetup  bool
		wantReadOnly bool
	}{
		{name: "discovery with setup", apiURL: "", noAutoSetup: false, wantReadOnly: false},
		{name: "discovery without setup", apiURL: "", noAutoSetup: true, wantReadOnly: true},
		{name: "api-url", apiURL: "http://127.0.0.1:1", noAutoSetup: false, wantReadOnly: true},
		{name: "api-url without setup", apiURL: "http://127.0.0.1:1", noAutoSetup: true, wantReadOnly: true},
	}
	for _, tt := range tests {
		for _, f := range []render.Format{render.FormatJSON, render.FormatMarkdown} {
			t.Run(tt.name+"/"+f.String(), func(t *testing.T) {
				cfg := config.Config{
					Format:      "json",
					Timeout:     waitFor,
					APIURL:      tt.apiURL,
					NoAutoSetup: tt.noAutoSetup,
					Version:     "9.8.7-test",
				}
				var errW bytes.Buffer
				got := serverConfig(cfg, f, &errW)

				if got.ReadOnly != tt.wantReadOnly {
					t.Errorf("ReadOnly = %v, want %v (APIURL %q, NoAutoSetup %v)", got.ReadOnly, tt.wantReadOnly, tt.apiURL, tt.noAutoSetup)
				}
				if got.Version != cfg.Version {
					t.Errorf("Version = %q, want cfg.Version %q", got.Version, cfg.Version)
				}
				if got.DefaultFormat != f {
					t.Errorf("DefaultFormat = %v, want %v", got.DefaultFormat, f)
				}
				if got.Logger == nil {
					t.Fatal("Logger = nil, want a logger on stderr so handler panics are not dropped")
				}
				got.Logger.Error("handler panic")
				if !strings.Contains(errW.String(), "msg=\"handler panic\"") {
					t.Errorf("stderr after Logger.Error = %q, want the log line", errW.String())
				}
			})
		}
	}
}

// TestMCPCanceled checks a cancelled context, as on SIGINT or SIGTERM, ends
// the session with context.Canceled, not nil, so main exits 130.
func TestMCPCanceled(t *testing.T) {
	srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	s := startMCP(t, config.Config{Format: "json", Timeout: waitFor, APIURL: srv.URL})

	callText(t, s.cs, "list_installed_docsets")
	s.cancel()
	if err := s.wait(t); !errors.Is(err, context.Canceled) {
		t.Errorf("action after cancel = %v, want an error wrapping context.Canceled", err)
	}
	_ = s.cs.Close()
}

// TestMCPStdinEOF checks the action returns nil when the client closes
// stdin, here without closing its session first.
func TestMCPStdinEOF(t *testing.T) {
	srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	s := startMCP(t, config.Config{Format: "json", Timeout: waitFor, APIURL: srv.URL})

	if err := s.stdinW.Close(); err != nil {
		t.Fatalf("closing stdin: %v", err)
	}
	if err := s.wait(t); err != nil {
		t.Errorf("action after stdin EOF = %v, want nil", err)
	}
	_ = s.cs.Close()
}

// TestMCPStdoutHygiene checks stdout carries only JSON-RPC messages, one per
// line, even with -v, and the logs go to stderr.
func TestMCPStdoutHygiene(t *testing.T) {
	srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	cfg := config.Config{Format: "markdown", Timeout: waitFor, APIURL: srv.URL, Verbose: true}
	s := startMCP(t, cfg)

	callText(t, s.cs, "list_installed_docsets")
	if err := s.closeAndWait(t); err != nil {
		t.Errorf("action after the client closed = %v, want nil", err)
	}

	stdout := s.stdout.String()
	if stdout == "" {
		t.Fatal("stdout is empty, want the JSON-RPC responses")
	}
	if !strings.HasSuffix(stdout, "\n") {
		t.Errorf("stdout does not end with a newline: %q", stdout)
	}
	for i, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
		var msg struct {
			JSONRPC string `json:"jsonrpc"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.JSONRPC != "2.0" {
			t.Errorf("stdout line %d is not a JSON-RPC message (error %v): %q", i+1, err, line)
		}
	}

	// With -v the Service logs each operation at debug level, on stderr.
	if stderr := s.stderr.String(); !strings.Contains(stderr, "level=DEBUG msg=operation op=list_docsets ") {
		t.Errorf("stderr = %q, want the -v debug log of the tool call", stderr)
	}
}

// TestMCPBadConfig checks a bad global flag is a usage error at startup:
// the action returns an error wrapping cmd.ErrUsage and writes nothing to
// stdout, so the client reports the failed start.
func TestMCPBadConfig(t *testing.T) {
	srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	tests := []struct {
		name string
		cfg  config.Config
	}{
		{name: "bad format", cfg: config.Config{Format: "yaml", Timeout: waitFor, APIURL: srv.URL}},
		{name: "zero timeout", cfg: config.Config{Format: "json", Timeout: 0, APIURL: srv.URL}},
		{name: "non-loopback api-url", cfg: config.Config{Format: "json", Timeout: waitFor, APIURL: "http://example.com:1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			action, err := parseMCP(t, nil)
			if err != nil {
				t.Fatalf("Parse(nil) error = %v", err)
			}
			var out, errOut bytes.Buffer
			done := make(chan error, 1)
			go func() {
				done <- action(t.Context(), tt.cfg, cmd.IO{In: strings.NewReader(""), Out: &out, Err: &errOut})
			}()
			select {
			case err = <-done:
			case <-time.After(waitFor):
				t.Fatal("the mcp action did not return")
			}
			if !errors.Is(err, cmd.ErrUsage) {
				t.Errorf("action error = %v, want an error wrapping cmd.ErrUsage", err)
			}
			if out.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", out.String())
			}
		})
	}
}
