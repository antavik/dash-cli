package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/render"
)

// The tests register a test-only tool through handle, with a small In struct
// and dash.FTSResult as the Out type, so no Service is needed. FTSResult is
// one of the four Out types, so render.Markdown renders it as Markdown rather
// than falling back to JSON.

// probeIn is the In struct of the test tool.
type probeIn struct {
	Name  string `json:"name"`
	Count *int   `json:"count"`
}

// panicName makes the probe's call function panic with panicValue.
const (
	panicName  = "panic"
	panicValue = "kaboom: internal detail"
)

// errFailed is the expected failure the probe returns when its fail flag is
// set, shaped as the Service returns it.
var errFailed = &dashapi.Error{Kind: dashapi.Unavailable, Msg: "Dash is not running.", Hint: dashapi.HintEnableDash}

// probe is the call function of the test tool. It records every In it gets.
// On success it returns {Result: true, Identifier: Name}; with fail set it
// returns {Identifier: Name}.WithError(errFailed) and errFailed, the
// Service's error contract; with wrap also set the error is wrapped as
// "ctx: %w". With err set it returns a zero Out and err.
type probe struct {
	fail bool
	wrap bool
	err  error

	mu    sync.Mutex
	calls []probeIn
}

func (p *probe) call(_ context.Context, in probeIn) (dash.FTSResult, error) {
	p.mu.Lock()
	p.calls = append(p.calls, in)
	p.mu.Unlock()
	switch {
	case in.Name == panicName:
		panic(panicValue)
	case p.err != nil:
		return dash.FTSResult{}, p.err
	case p.fail:
		out := dash.FTSResult{Identifier: in.Name}.WithError(errFailed)
		if p.wrap {
			return out, fmt.Errorf("ctx: %w", errFailed)
		}
		return out, errFailed
	default:
		return dash.FTSResult{Result: true, Identifier: in.Name}, nil
	}
}

func (p *probe) recorded() []probeIn {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

// want returns the Out and error the probe returns for name.
func (p *probe) want(name string) (dash.FTSResult, error) {
	if p.fail {
		return dash.FTSResult{Identifier: name}.WithError(errFailed), errFailed
	}
	return dash.FTSResult{Result: true, Identifier: name}, nil
}

// syncBuffer is a bytes.Buffer safe for the logger's concurrent writes.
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

// callDirect runs the handler handle builds with raw as the wire arguments
// (nil means absent).
func callDirect(t *testing.T, cfg Config, p *probe, raw json.RawMessage) (*mcp.CallToolResult, error) {
	t.Helper()
	h := handle(cfg, p.call)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "probe", Arguments: raw}}
	return h(context.Background(), req)
}

// connectProbe serves the probe tool, built with handle, on an in-memory
// transport and returns a connected client session.
func connectProbe(t *testing.T, cfg Config, p *probe) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "probe-server", Version: "0"}, nil)
	srv.AddTool(&mcp.Tool{Name: "probe", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":true}`)}, handle(cfg, p.call))
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server Connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client Connect: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

func callClient(t *testing.T, cs *mcp.ClientSession, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "probe", Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%v): %v", args, err)
	}
	return res
}

// textOf returns the one text block of res.
func textOf(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) != 1 {
		t.Fatalf("Content has %d blocks, want exactly 1", len(res.Content))
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("Content[0] is %T, want *mcp.TextContent", res.Content[0])
	}
	return tc.Text
}

// structuredJSON returns res.StructuredContent re-encoded as JSON.
func structuredJSON(t *testing.T, res *mcp.CallToolResult) []byte {
	t.Helper()
	if res.StructuredContent == nil {
		t.Fatal("StructuredContent is nil")
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal StructuredContent: %v", err)
	}
	return b
}

// jsonValue decodes b into a generic value for comparison.
func jsonValue(t *testing.T, b []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("decode %q: %v", b, err)
	}
	return v
}

// checkStructuredEquals checks that structuredContent decodes to the same
// value as render.JSON(want).
func checkStructuredEquals(t *testing.T, res *mcp.CallToolResult, want dash.FTSResult) {
	t.Helper()
	got := jsonValue(t, structuredJSON(t, res))
	if w := jsonValue(t, []byte(render.JSON(want))); !reflect.DeepEqual(got, w) {
		t.Errorf("structuredContent = %v, want %v (render.JSON of the Out)", got, w)
	}
}

// checkFullShapeError checks a handle-made failure: IsError, structuredContent
// with exactly the FTSResult keys, zero-value fields and a non-empty error,
// and a text block equal to render.JSON of that value. It returns the error
// text.
func checkFullShapeError(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if !res.IsError {
		t.Error("IsError = false, want true")
	}
	b := structuredJSON(t, res)
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		t.Fatalf("structuredContent %s is not an object: %v", b, err)
	}
	gotKeys := make([]string, 0, len(keys))
	for k := range keys {
		gotKeys = append(gotKeys, k)
	}
	slices.Sort(gotKeys)
	if want := []string{"error", "identifier", "result"}; !slices.Equal(gotKeys, want) {
		t.Errorf("structuredContent keys = %q, want %q (full FTSResult shape)", gotKeys, want)
	}
	var out dash.FTSResult
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("decode structuredContent %s: %v", b, err)
	}
	if out.Error == nil || *out.Error == "" {
		t.Fatalf("structuredContent.error = %v, want a non-empty message", out.Error)
	}
	if out.Result || out.Identifier != "" {
		t.Errorf("structuredContent = %s, want the zero Out with only error set", b)
	}
	if got, want := textOf(t, res), render.JSON(out); got != want {
		t.Errorf("text = %q, want render.JSON of structuredContent %q", got, want)
	}
	return *out.Error
}

func intPtr(n int) *int { return &n }

func TestHandleDecodesArguments(t *testing.T) {
	tests := []struct {
		name string
		raw  json.RawMessage
		want probeIn
	}{
		{name: "absent", raw: nil},
		{name: "empty", raw: json.RawMessage{}},
		{name: "null", raw: json.RawMessage(`null`)},
		{name: "empty object", raw: json.RawMessage(`{}`)},
		{name: "fields", raw: json.RawMessage(`{"name":"go","count":3}`), want: probeIn{Name: "go", Count: intPtr(3)}},
		{name: "explicit null field", raw: json.RawMessage(`{"name":"go","count":null}`), want: probeIn{Name: "go"}},
		{name: "unknown key ignored", raw: json.RawMessage(`{"name":"go","extra":{"x":[1,2]},"other":true}`), want: probeIn{Name: "go"}},
		{name: "format is not part of In", raw: json.RawMessage(`{"format":"json","name":"go"}`), want: probeIn{Name: "go"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &probe{}
			res, err := callDirect(t, Config{}, p, tt.raw)
			if err != nil {
				t.Fatalf("handler error = %v, want nil", err)
			}
			if res.IsError {
				t.Errorf("IsError = true, want false; text %q", textOf(t, res))
			}
			calls := p.recorded()
			if len(calls) != 1 {
				t.Fatalf("call function ran %d times, want 1", len(calls))
			}
			if !reflect.DeepEqual(calls[0], tt.want) {
				got, _ := json.Marshal(calls[0])
				want, _ := json.Marshal(tt.want)
				t.Errorf("call got In %s, want %s", got, want)
			}
		})
	}
}

func TestHandleRejectsBadArguments(t *testing.T) {
	tests := []struct {
		name string
		raw  json.RawMessage
	}{
		{name: "number for string field", raw: json.RawMessage(`{"name":5}`)},
		{name: "string for int field", raw: json.RawMessage(`{"count":"3"}`)},
		{name: "fraction for int field", raw: json.RawMessage(`{"count":50.5}`)},
		{name: "exponent for int field", raw: json.RawMessage(`{"count":1e3}`)},
		{name: "object for string field", raw: json.RawMessage(`{"name":{"a":1}}`)},
		{name: "wrong type for format", raw: json.RawMessage(`{"format":5}`)},
		{name: "array arguments", raw: json.RawMessage(`[1,2]`)},
		{name: "string arguments", raw: json.RawMessage(`"name"`)},
		{name: "number arguments", raw: json.RawMessage(`5`)},
		{name: "bool arguments", raw: json.RawMessage(`true`)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &probe{}
			res, err := callDirect(t, Config{}, p, tt.raw)
			if err != nil {
				t.Fatalf("handler error = %v, want an IsError result", err)
			}
			checkFullShapeError(t, res)
			if calls := p.recorded(); len(calls) != 0 {
				t.Errorf("call function ran with %v, want no call", calls)
			}
		})
	}
}

func TestHandleFormat(t *testing.T) {
	tests := []struct {
		name         string
		def          render.Format
		args         map[string]any
		wantMarkdown bool
	}{
		{name: "absent, default json", def: render.FormatJSON, args: map[string]any{"name": "go"}},
		{name: "absent, default markdown", def: render.FormatMarkdown, args: map[string]any{"name": "go"}, wantMarkdown: true},
		{name: "empty falls back to default markdown", def: render.FormatMarkdown, args: map[string]any{"name": "go", "format": ""}, wantMarkdown: true},
		{name: "empty falls back to default json", def: render.FormatJSON, args: map[string]any{"name": "go", "format": ""}},
		{name: "markdown wins over default json", def: render.FormatJSON, args: map[string]any{"name": "go", "format": "markdown"}, wantMarkdown: true},
		{name: "md wins over default json", def: render.FormatJSON, args: map[string]any{"name": "go", "format": "md"}, wantMarkdown: true},
		{name: "case-insensitive", def: render.FormatJSON, args: map[string]any{"name": "go", "format": "MarkDown"}, wantMarkdown: true},
		{name: "json wins over default markdown", def: render.FormatMarkdown, args: map[string]any{"name": "go", "format": "json"}},
		{name: "JSON wins over default markdown", def: render.FormatMarkdown, args: map[string]any{"name": "go", "format": "JSON"}},
	}
	for _, fail := range []bool{false, true} {
		for _, tt := range tests {
			name := tt.name
			if fail {
				name = "failure/" + name
			} else {
				name = "success/" + name
			}
			t.Run(name, func(t *testing.T) {
				p := &probe{fail: fail}
				raw, err := json.Marshal(tt.args)
				if err != nil {
					t.Fatal(err)
				}
				res, err := callDirect(t, Config{DefaultFormat: tt.def}, p, raw)
				if err != nil {
					t.Fatalf("handler error = %v", err)
				}
				out, callErr := p.want("go")
				want := render.JSON(out)
				if tt.wantMarkdown {
					want = render.Markdown(out, callErr)
				}
				if res.IsError != fail {
					t.Errorf("IsError = %v, want %v", res.IsError, fail)
				}
				if got := textOf(t, res); got != want {
					t.Errorf("text = %q, want %q", got, want)
				}
				// structuredContent is JSON whatever the format.
				checkStructuredEquals(t, res, out)
			})
		}
	}
}

func TestHandleInvalidFormat(t *testing.T) {
	for _, def := range []render.Format{render.FormatJSON, render.FormatMarkdown} {
		for _, format := range []string{"xml", "text", "JSON ", "markdown2"} {
			t.Run(def.String()+"/"+format, func(t *testing.T) {
				p := &probe{}
				raw, err := json.Marshal(map[string]any{"name": "go", "format": format})
				if err != nil {
					t.Fatal(err)
				}
				res, err := callDirect(t, Config{DefaultFormat: def}, p, raw)
				if err != nil {
					t.Fatalf("handler error = %v, want an IsError result", err)
				}
				// The text block is JSON even when the default is Markdown.
				checkFullShapeError(t, res)
				if calls := p.recorded(); len(calls) != 0 {
					t.Errorf("call function ran with %v, want no call", calls)
				}
			})
		}
	}
}

func TestHandleEnvelope(t *testing.T) {
	tests := []struct {
		name string
		fail bool
	}{
		{name: "success json"},
		{name: "failure json", fail: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &probe{fail: tt.fail}
			cs := connectProbe(t, Config{DefaultFormat: render.FormatJSON}, p)
			res := callClient(t, cs, map[string]any{"name": "<go & \"rust\">"})

			out, callErr := p.want("<go & \"rust\">")
			if res.IsError != (callErr != nil) {
				t.Errorf("IsError = %v, want %v", res.IsError, callErr != nil)
			}
			if got, want := textOf(t, res), render.JSON(out); got != want {
				t.Errorf("text = %q, want %q", got, want)
			}
			checkStructuredEquals(t, res, out)
		})
	}
}

func TestHandleCanceledIsGoError(t *testing.T) {
	p := &probe{err: context.Canceled}
	res, err := callDirect(t, Config{}, p, json.RawMessage(`{"name":"go"}`))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("handler error = %v, want context.Canceled", err)
	}
	if res != nil {
		t.Errorf("handler result = %+v, want nil alongside context.Canceled", res)
	}
}

// TestHandleNonServiceErrors covers call errors that are not a bare
// *dashapi.Error: a plain error is shaped as Failed "internal error: ..."
// and applied to the Out; a wrapped *dashapi.Error is unwrapped for the
// Markdown block and the Out is left as the call returned it.
func TestHandleNonServiceErrors(t *testing.T) {
	internal := &dashapi.Error{Kind: dashapi.Failed, Msg: "internal error: boom"}
	tests := []struct {
		name      string
		fail      bool
		wrap      bool
		err       error
		wantOut   dash.FTSResult
		wantErr   *dashapi.Error
		wantError string
	}{
		{
			name:      "plain error",
			err:       errors.New("boom"),
			wantOut:   dash.FTSResult{}.WithError(internal),
			wantErr:   internal,
			wantError: "internal error: boom",
		},
		{
			name:      "wrapped dashapi.Error",
			fail:      true,
			wrap:      true,
			wantOut:   dash.FTSResult{Identifier: "go"}.WithError(errFailed),
			wantErr:   errFailed,
			wantError: errFailed.Text(),
		},
	}
	for _, tt := range tests {
		for _, def := range []render.Format{render.FormatJSON, render.FormatMarkdown} {
			t.Run(tt.name+"/"+def.String(), func(t *testing.T) {
				p := &probe{fail: tt.fail, wrap: tt.wrap, err: tt.err}
				res, err := callDirect(t, Config{DefaultFormat: def}, p, json.RawMessage(`{"name":"go"}`))
				if err != nil {
					t.Fatalf("handler error = %v, want an IsError result", err)
				}
				if !res.IsError {
					t.Error("IsError = false, want true")
				}
				var got dash.FTSResult
				if err := json.Unmarshal(structuredJSON(t, res), &got); err != nil {
					t.Fatalf("decode structuredContent: %v", err)
				}
				if got.Error == nil || *got.Error != tt.wantError {
					t.Errorf("structuredContent.error = %v, want %q", got.Error, tt.wantError)
				}
				// Full shape: every FTSResult key, equal to render.JSON(wantOut).
				checkStructuredEquals(t, res, tt.wantOut)
				want := render.JSON(tt.wantOut)
				if def == render.FormatMarkdown {
					want = render.Markdown(tt.wantOut, tt.wantErr)
				}
				if got := textOf(t, res); got != want {
					t.Errorf("text = %q, want %q", got, want)
				}
			})
		}
	}
}

func TestHandlePanic(t *testing.T) {
	var logs syncBuffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	p := &probe{}
	cs := connectProbe(t, Config{Logger: logger}, p)

	res := callClient(t, cs, map[string]any{"name": panicName})
	msg := checkFullShapeError(t, res)
	if strings.Contains(msg, "kaboom") || strings.Contains(textOf(t, res), "kaboom") {
		t.Errorf("panic result leaks the panic value: error %q", msg)
	}

	log := logs.String()
	for _, want := range []string{"kaboom", "goroutine ", "(*probe).call"} {
		if !strings.Contains(log, want) {
			t.Errorf("log does not contain %q (panic value and stack); log:\n%s", want, log)
		}
	}

	// The session survives: the next call on it works.
	res = callClient(t, cs, map[string]any{"name": "after"})
	if res.IsError {
		t.Fatalf("call after the panic: IsError = true, text %q", textOf(t, res))
	}
	checkStructuredEquals(t, res, dash.FTSResult{Result: true, Identifier: "after"})
}

// TestHandleNilLoggerDiscards checks that with a nil Config.Logger a panic
// is still recovered and nothing is written to the default logger. It swaps
// slog.Default, so it must not run in parallel.
func TestHandleNilLoggerDiscards(t *testing.T) {
	var defaultLogs syncBuffer
	prevDefault := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&defaultLogs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prevDefault) })

	p := &probe{}
	res, err := callDirect(t, Config{Logger: nil}, p, json.RawMessage(`{"name":"`+panicName+`"}`))
	if err != nil {
		t.Fatalf("handler error = %v, want an IsError result", err)
	}
	checkFullShapeError(t, res)

	if got := defaultLogs.String(); got != "" {
		t.Errorf("nil Config.Logger wrote to slog.Default:\n%s", got)
	}

	// A plain call with a nil logger works too.
	res, err = callDirect(t, Config{}, p, json.RawMessage(`{"name":"go"}`))
	if err != nil || res == nil || res.IsError {
		t.Fatalf("call with nil logger: err %v, result %+v", err, res)
	}
}

// A decode failure after the format resolved renders in that format: here
// a type error under a markdown default gives Markdown, not JSON.
func TestHandleDecodeErrorUsesFormat(t *testing.T) {
	for _, tt := range []struct {
		name string
		def  render.Format
		raw  string
	}{
		{"markdown default", render.FormatMarkdown, `{"name":"go","count":"3"}`},
		{"markdown param", render.FormatJSON, `{"name":"go","count":50.5,"format":"md"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := &probe{}
			res, err := callDirect(t, Config{DefaultFormat: tt.def}, p, json.RawMessage(tt.raw))
			if err != nil {
				t.Fatalf("handler error = %v", err)
			}
			if !res.IsError {
				t.Error("IsError = false, want true")
			}
			if text := textOf(t, res); json.Valid([]byte(text)) {
				t.Errorf("text = %q, want Markdown, not JSON", text)
			}
			p.mu.Lock()
			calls := len(p.calls)
			p.mu.Unlock()
			if calls != 0 {
				t.Errorf("call ran %d times, want 0", calls)
			}
		})
	}
}
