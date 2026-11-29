package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
	"github.com/antavik/dash-cli/src/internal/render"
)

// The four tools as the server publishes them, checked against the Python
// server's tools/list (testdata/python_tools_list.json, captured in T0.3)
// and against the Go side: the In structs, the Service defaults and the Out
// types. Everything is read over a real client session, so these tests also
// check that server.go registers the tools.

// Tool names, as in the Python server.
const (
	toolListDocsets = "list_installed_docsets"
	toolSearch      = "search_documentation"
	toolLoadPage    = "load_documentation_page"
	toolEnableFTS   = "enable_docset_fts"
)

// readTools are the tools whose readOnlyHint follows Config.ReadOnly.
var readTools = []string{toolListDocsets, toolSearch, toolLoadPage}

// newParams are the properties each tool may add to the Python schema.
var newParams = map[string][]string{
	toolListDocsets: {"format"},
	toolSearch:      {"format"},
	toolLoadPage:    {"format", "offset"},
	toolEnableFTS:   {"format"},
}

// pythonTool is one tool of the golden tools/list.
type pythonTool struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	InputSchema inputSchema `json:"inputSchema"`
}

// loadPythonTools reads the golden tools/list, keyed by tool name.
func loadPythonTools(t *testing.T) map[string]pythonTool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "python_tools_list.json"))
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Tools []pythonTool `json:"tools"`
	}
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatalf("decode golden: %v", err)
	}
	tools := make(map[string]pythonTool, len(golden.Tools))
	for _, tl := range golden.Tools {
		tools[tl.Name] = tl
	}
	if len(tools) != 4 {
		t.Fatalf("golden has %d tools, want 4", len(tools))
	}
	return tools
}

// connectServer runs the real server (Run) for svc and cfg on an in-memory
// transport and returns a connected client session.
func connectServer(t *testing.T, svc *dash.Service, cfg Config) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	st, ct := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, svc, cfg, st) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		cancel()
		t.Fatalf("client Connect: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Run did not return after the client closed")
		}
	})
	return cs
}

// listTools returns the server's tools, keyed by name.
func listTools(t *testing.T, cs *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	tools := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tl := range res.Tools {
		tools[tl.Name] = tl
	}
	return tools
}

// serverTools lists the tools of a server with cfg.
func serverTools(t *testing.T, cfg Config) map[string]*mcp.Tool {
	t.Helper()
	svc, _ := newFakeService(t, nil)
	return listTools(t, connectServer(t, svc, cfg))
}

// mustTool returns tools[name], failing the test when it is missing.
func mustTool(t *testing.T, tools map[string]*mcp.Tool, name string) *mcp.Tool {
	t.Helper()
	tl, ok := tools[name]
	if !ok || tl == nil {
		t.Fatalf("tool %q is not registered; got %v", name, slices.Sorted(maps.Keys(tools)))
	}
	return tl
}

// inputSchema is the part of a tool input schema the tests read.
type inputSchema struct {
	Type                 string                    `json:"type"`
	Properties           map[string]map[string]any `json:"properties"`
	Required             []string                  `json:"required"`
	AdditionalProperties any                       `json:"additionalProperties"`
}

// decodeJSON re-encodes v as JSON and decodes it into a T.
func decodeJSON[T any](t *testing.T, v any) T {
	t.Helper()
	var out T
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("decode %s as %T: %v", b, out, err)
	}
	return out
}

// normalize collapses every run of whitespace to one space and trims.
func normalize(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// forbiddenKeywords returns the JSON paths of every enum, minimum, maximum or
// minLength keyword in v.
func forbiddenKeywords(path string, v any) []string {
	var found []string
	switch v := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			switch k {
			case "enum", "minimum", "maximum", "minLength":
				found = append(found, path+"."+k)
			}
			found = append(found, forbiddenKeywords(path+"."+k, v[k])...)
		}
	case []any:
		for _, e := range v {
			found = append(found, forbiddenKeywords(path+"[]", e)...)
		}
	}
	return found
}

func TestToolsParityNames(t *testing.T) {
	golden := loadPythonTools(t)
	tools := serverTools(t, Config{})

	got := slices.Sorted(maps.Keys(tools))
	want := slices.Sorted(maps.Keys(golden))
	if !slices.Equal(got, want) {
		t.Errorf("tool names = %q, want the Python names %q", got, want)
	}
}

func TestToolsParityInputSchema(t *testing.T) {
	golden := loadPythonTools(t)
	tools := serverTools(t, Config{})

	for _, name := range slices.Sorted(maps.Keys(golden)) {
		t.Run(name, func(t *testing.T) {
			raw := mustTool(t, tools, name).InputSchema
			schema := decodeJSON[inputSchema](t, raw)
			props := schema.Properties
			pyProps := golden[name].InputSchema.Properties

			if got, want := slices.Sorted(slices.Values(schema.Required)), slices.Sorted(slices.Values(golden[name].InputSchema.Required)); !slices.Equal(got, want) {
				t.Errorf("required = %q, want the Python set %q", got, want)
			}

			for pname, pp := range pyProps {
				p, ok := props[pname]
				if !ok {
					t.Errorf("Python parameter %q is missing", pname)
					continue
				}
				if !reflect.DeepEqual(p["type"], pp["type"]) {
					t.Errorf("%s: type = %v, want the Python type %v", pname, p["type"], pp["type"])
				}
				gotDef, gotHas := p["default"]
				wantDef, wantHas := pp["default"]
				if gotHas != wantHas || !reflect.DeepEqual(gotDef, wantDef) {
					t.Errorf("%s: default = %v (present %v), want the Python default %v (present %v)",
						pname, gotDef, gotHas, wantDef, wantHas)
				}
			}

			var extra []string
			for pname := range props {
				if _, ok := pyProps[pname]; !ok {
					extra = append(extra, pname)
				}
			}
			slices.Sort(extra)
			want := slices.Sorted(slices.Values(newParams[name]))
			if !slices.Equal(extra, want) {
				t.Errorf("properties beyond Python = %q, want exactly %q", extra, want)
			}

			for pname, p := range props {
				d, _ := p["description"].(string)
				if strings.TrimSpace(d) == "" {
					t.Errorf("%s: description = %v, want a non-empty string", pname, p["description"])
				}
			}

			if found := forbiddenKeywords("inputSchema", decodeJSON[map[string]any](t, raw)); len(found) > 0 {
				t.Errorf("input schema has range or enum keywords %q, want none (ranges go in descriptions)", found)
			}
			if f, ok := props["format"]; ok {
				if d, has := f["default"]; has {
					t.Errorf("format: default = %v, want no default", d)
				}
				if f["type"] != "string" {
					t.Errorf("format: type = %v, want string", f["type"])
				}
			}
			if schema.AdditionalProperties != true {
				t.Errorf("additionalProperties = %v, want true", schema.AdditionalProperties)
			}
			if schema.Type != "object" {
				t.Errorf("type = %q, want object", schema.Type)
			}
		})
	}
}

func TestToolsParityDescription(t *testing.T) {
	golden := loadPythonTools(t)
	tools := serverTools(t, Config{})

	// The tools whose Python text states a token limit get the real one in
	// the suffix.
	statesLimit := map[string]bool{toolListDocsets: true, toolSearch: true}

	for _, name := range slices.Sorted(maps.Keys(golden)) {
		t.Run(name, func(t *testing.T) {
			got := normalize(mustTool(t, tools, name).Description)
			py := normalize(golden[name].Description)
			if !strings.HasPrefix(got, py) {
				t.Fatalf("description does not start with the Python text\ngot  %q\nwant prefix %q", got, py)
			}
			suffix := strings.TrimSpace(strings.TrimPrefix(got, py))
			if suffix == "" {
				t.Fatal("description has no additive suffix after the Python text")
			}
			for _, p := range newParams[name] {
				if !strings.Contains(suffix, p) {
					t.Errorf("suffix %q does not name the new parameter %q", suffix, p)
				}
			}
			if statesLimit[name] && !strings.Contains(suffix, "12,500") {
				t.Errorf("suffix %q does not state the 12.5k-token limit", suffix)
			}
		})
	}
}

// jsonTags returns the json names of the exported fields of the struct t.
func jsonTags(t *testing.T, typ reflect.Type) []string {
	t.Helper()
	if typ.Kind() != reflect.Struct {
		t.Fatalf("%v is a %v, want a struct", typ, typ.Kind())
	}
	var names []string
	for f := range typ.Fields() {
		if !f.IsExported() {
			continue
		}
		tag, ok := f.Tag.Lookup("json")
		name, _, _ := strings.Cut(tag, ",")
		if !ok || name == "" {
			t.Errorf("%v.%s has no json name", typ, f.Name)
			continue
		}
		if name != "-" {
			names = append(names, name)
		}
	}
	return names
}

func TestToolSchemaMatchesIn(t *testing.T) {
	tools := serverTools(t, Config{})
	tests := []struct {
		tool string
		in   reflect.Type
	}{
		{toolListDocsets, reflect.TypeFor[listInstalledDocsetsIn]()},
		{toolSearch, reflect.TypeFor[searchDocumentationIn]()},
		{toolLoadPage, reflect.TypeFor[loadDocumentationPageIn]()},
		{toolEnableFTS, reflect.TypeFor[enableDocsetFTSIn]()},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			props := decodeJSON[inputSchema](t, mustTool(t, tools, tt.tool).InputSchema).Properties
			// format is decoded by handle, so the In struct may or may not
			// carry it.
			tags := append(jsonTags(t, tt.in), "format")
			slices.Sort(tags)
			tags = slices.Compact(tags)
			if got := slices.Sorted(maps.Keys(props)); !slices.Equal(got, tags) {
				t.Errorf("schema properties = %q, want the %v json tags plus format %q", got, tt.in, tags)
			}
		})
	}
}

func TestToolSchemaDefaults(t *testing.T) {
	tools := serverTools(t, Config{})
	tests := []struct {
		tool, param string
		wantType    string
		want        any // as decoded from JSON
	}{
		{toolSearch, "search_snippets", "boolean", true},
		{toolSearch, "max_results", "integer", float64(100)},
		{toolLoadPage, "offset", "integer", float64(0)},
	}
	for _, tt := range tests {
		t.Run(tt.tool+"/"+tt.param, func(t *testing.T) {
			props := decodeJSON[inputSchema](t, mustTool(t, tools, tt.tool).InputSchema).Properties
			p, ok := props[tt.param]
			if !ok {
				t.Fatalf("parameter %q is missing", tt.param)
			}
			if p["type"] != tt.wantType {
				t.Errorf("type = %v, want %s", p["type"], tt.wantType)
			}
			if got, has := p["default"]; !has || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("default = %v (present %v), want the Service default %v", got, has, tt.want)
			}
		})
	}
}

// resolveOutputSchema returns the published output schema of tl, resolved.
func resolveOutputSchema(t *testing.T, tl *mcp.Tool) *jsonschema.Resolved {
	t.Helper()
	if tl.OutputSchema == nil {
		t.Fatalf("tool %q has no outputSchema", tl.Name)
	}
	b, err := json.Marshal(tl.OutputSchema)
	if err != nil {
		t.Fatalf("marshal outputSchema: %v", err)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("decode outputSchema %s: %v", b, err)
	}
	rs, err := s.Resolve(nil)
	if err != nil {
		t.Fatalf("resolve outputSchema %s: %v", b, err)
	}
	return rs
}

// instance is the JSON value of out as structuredContent carries it.
func instance(t *testing.T, out any) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(render.JSON(out)), &m); err != nil {
		t.Fatalf("decode render.JSON(%T): %v", out, err)
	}
	return m
}

func TestToolOutputSchemas(t *testing.T) {
	tools := serverTools(t, Config{})
	errUnavailable := &dashapi.Error{Kind: dashapi.Unavailable, Msg: "Dash is not running.", Hint: dashapi.HintEnableDash}
	notice := "Indexing"
	platform, docset, desc, lang, tags := "go", "Go", "Package context.", "go", "ctx"
	warning := "Nothing found. Try to search for fewer terms."
	next := 51000

	tests := []struct {
		tool     string
		success  []any
		failure  any
		wrongKey string // set to wrongValue, the instance must be rejected
		wrong    any
	}{
		{
			tool: toolListDocsets,
			success: []any{
				dash.DocsetResults{Docsets: []dashapi.Docset{}},
				dash.DocsetResults{
					Docsets: []dashapi.Docset{
						{Name: "Bash", Identifier: "sowobjyd", Platform: "bash", FullTextSearch: "disabled"},
						{Name: "Go", Identifier: "qrwirqkv", Platform: "go", FullTextSearch: "indexing", Notice: &notice},
					},
					Truncated: true,
					Total:     7,
				},
			},
			failure:  dash.DocsetResults{}.WithError(errUnavailable),
			wrongKey: "docsets",
			wrong:    "not an array",
		},
		{
			tool: toolSearch,
			success: []any{
				dash.SearchResults{Results: []dashapi.SearchResult{}, Warning: &warning},
				dash.SearchResults{
					Results: []dashapi.SearchResult{
						{Name: "WithTimeout", Type: "Function", LoadURL: "http://127.0.0.1:50777/Dash/x.html#WithTimeout"},
						{
							Name: "ctx", Type: "Snippet", Platform: &platform, LoadURL: "http://127.0.0.1:50777/Dash/y.html",
							Docset: &docset, Description: &desc, Language: &lang, Tags: &tags,
						},
					},
					Truncated: true,
					Warning:   &warning,
				},
			},
			failure:  dash.SearchResults{}.WithError(errUnavailable),
			wrongKey: "results",
			wrong:    "not an array",
		},
		{
			tool: toolLoadPage,
			success: []any{
				dash.DocumentationPage{Content: "# Page", LoadURL: "http://127.0.0.1:50777/Dash/x.html"},
				dash.DocumentationPage{Content: "# Big", LoadURL: "http://127.0.0.1:50777/Dash/big.html", Truncated: true, NextOffset: &next},
			},
			failure:  dash.DocumentationPage{LoadURL: "http://example.com/"}.WithError(errUnavailable),
			wrongKey: "content",
			wrong:    float64(1),
		},
		{
			tool: toolEnableFTS,
			success: []any{
				dash.FTSResult{Result: true, Identifier: "sowobjyd"},
			},
			failure:  dash.FTSResult{Identifier: "sowobjyd"}.WithError(errUnavailable),
			wrongKey: "result",
			wrong:    "yes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			rs := resolveOutputSchema(t, mustTool(t, tools, tt.tool))
			for i, out := range tt.success {
				if err := rs.Validate(instance(t, out)); err != nil {
					t.Errorf("success value %d %s does not validate: %v", i, render.JSON(out), err)
				}
			}
			if err := rs.Validate(instance(t, tt.failure)); err != nil {
				t.Errorf("error value %s does not validate: %v", render.JSON(tt.failure), err)
			}
			bad := instance(t, tt.failure)
			bad[tt.wrongKey] = tt.wrong
			if err := rs.Validate(bad); err == nil {
				t.Errorf("value with %s = %v validates, want the schema to reject it (it describes the Out type)", tt.wrongKey, tt.wrong)
			}
		})
	}
}

func TestToolAnnotations(t *testing.T) {
	for _, readOnly := range []bool{true, false} {
		name := "read-write"
		if readOnly {
			name = "read-only"
		}
		t.Run(name, func(t *testing.T) {
			tools := serverTools(t, Config{ReadOnly: readOnly})
			for _, tool := range []string{toolListDocsets, toolSearch, toolLoadPage, toolEnableFTS} {
				a := mustTool(t, tools, tool).Annotations
				if a == nil {
					t.Errorf("%s: annotations are missing", tool)
					continue
				}
				wantRO := readOnly && slices.Contains(readTools, tool)
				if a.ReadOnlyHint != wantRO {
					t.Errorf("%s: readOnlyHint = %v, want %v", tool, a.ReadOnlyHint, wantRO)
				}
				if !a.IdempotentHint {
					t.Errorf("%s: idempotentHint = false, want true", tool)
				}
				if a.DestructiveHint == nil || *a.DestructiveHint {
					t.Errorf("%s: destructiveHint = %v, want explicitly false", tool, fmtBoolPtr(a.DestructiveHint))
				}
				if a.OpenWorldHint == nil || *a.OpenWorldHint {
					t.Errorf("%s: openWorldHint = %v, want explicitly false", tool, fmtBoolPtr(a.OpenWorldHint))
				}
			}
		})
	}
}

func fmtBoolPtr(b *bool) string {
	if b == nil {
		return "absent"
	}
	if *b {
		return "true"
	}
	return "false"
}

// The per-tool tests share these helpers.

// newFakeService returns a Service in override mode against a fake Dash
// with DefaultHandlers plus overrides, and the fake.
func newFakeService(t *testing.T, overrides dashapitest.Handlers) (*dash.Service, *dashapitest.Server) {
	t.Helper()
	h := dashapitest.DefaultHandlers()
	maps.Copy(h, overrides)
	fake := dashapitest.NewServer(t, h)
	svc, err := dash.New(dash.Options{BaseURL: fake.URL})
	if err != nil {
		t.Fatalf("dash.New: %v", err)
	}
	return svc, fake
}

// callTool calls the tool name with args over cs.
func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s, %v): %v", name, args, err)
	}
	return res
}

// checkToolResult checks res against the Service's own answer for the same
// input: IsError exactly when wantErr is set, structuredContent equal to
// render.JSON(want), and on failure structuredContent.error equal to the
// error's Text().
func checkToolResult(t *testing.T, res *mcp.CallToolResult, want any, wantErr error) {
	t.Helper()
	if res.IsError != (wantErr != nil) {
		t.Errorf("IsError = %v, want %v (Service error: %v)", res.IsError, wantErr != nil, wantErr)
	}
	got := jsonValue(t, structuredJSON(t, res))
	if w := jsonValue(t, []byte(render.JSON(want))); !reflect.DeepEqual(got, w) {
		t.Errorf("structuredContent = %v\nwant the Service result %v", got, w)
	}
	if wantErr == nil {
		return
	}
	var de *dashapi.Error
	if !errors.As(wantErr, &de) {
		t.Fatalf("Service error %v (%T) is not a *dashapi.Error", wantErr, wantErr)
	}
	m, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("structuredContent = %v, want an object", got)
	}
	if m["error"] != de.Text() {
		t.Errorf("structuredContent.error = %v, want the Service's error text %q", m["error"], de.Text())
	}
}

// structuredMap returns structuredContent as a JSON object.
func structuredMap(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	m, ok := jsonValue(t, structuredJSON(t, res)).(map[string]any)
	if !ok {
		t.Fatalf("structuredContent is not an object: %s", structuredJSON(t, res))
	}
	return m
}

// lastRequest returns the last request the fake got for path.
func lastRequest(t *testing.T, fake *dashapitest.Server, path string) dashapitest.Request {
	t.Helper()
	var found *dashapitest.Request
	for _, r := range fake.Requests() {
		if r.Path == path {
			found = &r
		}
	}
	if found == nil {
		t.Fatalf("the fake got no request for %s; got %+v", path, fake.Requests())
	}
	return *found
}
