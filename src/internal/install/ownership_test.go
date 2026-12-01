package install

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tailscale/hujson"
)

// Uninstall only removes dash-api entries dash-cli added itself: an entry runs
// a "dash-cli" binary with "mcp" as its first argument. Anything else under
// the same name (another tool's server, a remote server with credentials) is
// left in place byte-for-byte and reported in UninstallResult.MCPForeign.

func TestOurs(t *testing.T) {
	tests := []struct {
		command string
		args    []string
		want    bool
	}{
		{command: "/opt/homebrew/bin/dash-cli", args: []string{"mcp"}, want: true},
		{command: "/opt/homebrew/bin/dash-cli", args: []string{"mcp", "-format", "markdown"}, want: true},
		{command: "dash-cli", args: []string{"mcp"}, want: true},
		{command: "/usr/bin/uvx", args: []string{"dash-mcp-server"}},
		{command: "npx", args: []string{"some-other-dash-api"}},
		{command: "", args: nil},
		{command: "/x/dash-cli", args: []string{"search"}},
		{command: "/x/dash-cli", args: nil},
		{command: "/x/dash-cli-wrapper", args: []string{"mcp"}},
		{command: "/x/dash-cli/other", args: []string{"mcp"}},
	}
	for _, tt := range tests {
		if got := ours(tt.command, tt.args); got != tt.want {
			t.Errorf("ours(%q, %q) = %v, want %v", tt.command, tt.args, got, tt.want)
		}
	}
}

// Foreign entries: same server name, not dash-cli's.
const (
	opencodeForeignRemote = `{"type": "remote", "url": "https://mcp.example.com/dash", "headers": {"Authorization": "Bearer SECRET"}}`
	opencodeForeignLocal  = `{"type": "local", "command": ["/usr/bin/uvx", "dash-mcp-server"]}`
	opencodeOurs          = `{"type": "local", "command": ["/opt/homebrew/bin/dash-cli", "mcp"]}`

	desktopForeign = `{"command": "npx", "args": ["some-other-dash-api"], "env": {"API_KEY": "SECRET"}}`
	desktopOurs    = `{"command": "/opt/homebrew/bin/dash-cli", "args": ["mcp"]}`
)

// opencodeConfigWith returns a JSONC opencode config whose mcp.servers holds
// "other" and then a dash-api member for each entry, in order.
func opencodeConfigWith(entries ...string) string {
	var b strings.Builder
	b.WriteString("{\n  // keep this comment\n  \"mcp\": {\n    \"servers\": {\n")
	b.WriteString(`      "other": {"type": "local", "command": ["other-mcp"]},` + "\n")
	for _, e := range entries {
		b.WriteString(`      "dash-api": ` + e + ",\n")
	}
	b.WriteString("    },\n  },\n}\n")
	return b.String()
}

// desktopConfigWith returns a plain-JSON Claude Desktop config whose
// mcpServers holds "appolo" and then a dash-api member for each entry.
func desktopConfigWith(entries ...string) string {
	var b strings.Builder
	b.WriteString("{\n  \"mcpServers\": {\n")
	b.WriteString(`    "appolo": {"command": "/usr/local/bin/appolo", "args": []}`)
	for _, e := range entries {
		b.WriteString(",\n    \"dash-api\": " + e)
	}
	b.WriteString("\n  }\n}")
	return b.String()
}

// decode returns the JSON(C) value s decoded.
func decode(t *testing.T, s string) any {
	t.Helper()
	std, err := hujson.Standardize([]byte(s))
	if err != nil {
		t.Fatalf("bad fixture %s: %v", s, err)
	}
	var v any
	if err := json.Unmarshal(std, &v); err != nil {
		t.Fatalf("bad fixture %s: %v", s, err)
	}
	return v
}

// dashAPIMembers returns the dash-api members of the object at JSON pointer
// serversPtr in JSONC b, decoded, in file order (duplicates included).
func dashAPIMembers(t *testing.T, b []byte, serversPtr string) []any {
	t.Helper()
	v, err := hujson.Parse(bytes.Clone(b))
	if err != nil {
		t.Fatalf("result does not parse: %v\n%s", err, b)
	}
	servers := v.Find(serversPtr)
	if servers == nil {
		t.Fatalf("result has no %s:\n%s", serversPtr, b)
	}
	obj, ok := servers.Value.(*hujson.Object)
	if !ok {
		t.Fatalf("%s is not an object:\n%s", serversPtr, b)
	}
	var got []any
	for _, m := range obj.Members {
		if memberName(m) != ServerName {
			continue
		}
		got = append(got, decode(t, string(m.Value.Pack())))
	}
	return got
}

func assertForeign(t *testing.T, res UninstallResult, want ...string) {
	t.Helper()
	if !slices.Equal(res.MCPForeign, want) {
		t.Errorf("MCPForeign = %q, want %q", res.MCPForeign, want)
	}
}

// --- opencode -------------------------------------------------------------

func TestUninstallOpencodeForeignEntryKept(t *testing.T) {
	tests := []struct {
		name  string
		entry string
	}{
		{name: "remote server with credentials", entry: opencodeForeignRemote},
		{name: "another local server", entry: opencodeForeignLocal},
		{name: "dash-cli without mcp", entry: `{"type": "local", "command": ["/opt/homebrew/bin/dash-cli", "search"]}`},
		{name: "command is not an array", entry: `{"type": "local", "command": "/opt/homebrew/bin/dash-cli mcp"}`},
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newEnv(t, nil, nil, &fakeRun{})
			env.Run = failRun(t)
			cfg := filepath.Join(opencodeDefaultDir(env.Home), "opencode.json")
			content := opencodeConfigWith(tt.entry)
			writeTestFile(t, cfg, content, 0o600)
			if err := os.Chtimes(cfg, old, old); err != nil {
				t.Fatal(err)
			}

			res := Uninstall(context.Background(), env, opencodeAgent)

			if res.MCPRemoved || res.MCPErr != nil {
				t.Errorf("MCP = removed %v, err %v; want not removed, nil", res.MCPRemoved, res.MCPErr)
			}
			if res.Failed() {
				t.Error("Failed() = true, want false: a foreign entry is not a failure")
			}
			assertForeign(t, res, cfg)
			assertBytes(t, cfg, []byte(content))
			info, err := os.Stat(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !info.ModTime().Equal(old) {
				t.Errorf("%s mtime = %v, want %v (file must not be rewritten)", cfg, info.ModTime(), old)
			}
		})
	}
}

func TestUninstallOpencodeMixedDuplicates(t *testing.T) {
	tests := []struct {
		name    string
		entries []string
	}{
		{name: "ours then foreign", entries: []string{opencodeOurs, opencodeForeignRemote}},
		{name: "foreign then ours", entries: []string{opencodeForeignRemote, opencodeOurs}},
		{name: "foreign between two of ours", entries: []string{opencodeOurs, opencodeForeignRemote, opencodeOurs}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newEnv(t, nil, nil, &fakeRun{})
			env.Run = failRun(t)
			cfg := filepath.Join(opencodeDefaultDir(env.Home), "opencode.jsonc")
			writeTestFile(t, cfg, opencodeConfigWith(tt.entries...), 0o600)

			res := Uninstall(context.Background(), env, opencodeAgent)

			if !res.MCPRemoved || res.MCPErr != nil {
				t.Errorf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
			}
			assertForeign(t, res, cfg)
			got := readTestFile(t, cfg)
			want := []any{decode(t, opencodeForeignRemote)}
			if left := dashAPIMembers(t, got, "/mcp/servers"); !reflect.DeepEqual(left, want) {
				t.Errorf("dash-api entries left = %v, want only the foreign one %v\n%s", left, want, got)
			}
			if !bytes.Contains(got, []byte("Bearer SECRET")) {
				t.Errorf("foreign entry's headers lost:\n%s", got)
			}
			if !bytes.Contains(got, []byte("// keep this comment")) {
				t.Errorf("comment lost:\n%s", got)
			}
			if _, servers := opencodeServers(t, got); servers["other"] == nil {
				t.Errorf("mcp.servers lost \"other\": %v", servers)
			}
		})
	}
}

// The foreign entry of one file does not stop the other file's entry of ours
// from being removed.
func TestUninstallOpencodeForeignInOneFileOursInOther(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	env.Run = failRun(t)
	dir := opencodeDefaultDir(env.Home)
	foreign := filepath.Join(dir, "opencode.json")
	mine := filepath.Join(dir, "opencode.jsonc")
	foreignContent := opencodeConfigWith(opencodeForeignLocal)
	writeTestFile(t, foreign, foreignContent, 0o600)
	writeTestFile(t, mine, opencodeConfigWith(opencodeOurs), 0o600)

	res := Uninstall(context.Background(), env, opencodeAgent)

	if !res.MCPRemoved || res.MCPErr != nil {
		t.Errorf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
	}
	assertForeign(t, res, foreign)
	assertBytes(t, foreign, []byte(foreignContent))
	if got := readTestFile(t, mine); bytes.Contains(got, []byte(ServerName)) {
		t.Errorf("%s still mentions %s:\n%s", mine, ServerName, got)
	}
}

// Exactly maxDuplicates entries of ours are all removed (the limit is not
// off by one).
func TestUninstallOpencodeMaxDuplicatesRemoved(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	env.Run = failRun(t)
	cfg := filepath.Join(opencodeDefaultDir(env.Home), "opencode.json")
	entries := make([]string, maxDuplicates)
	for i := range entries {
		entries[i] = opencodeOurs
	}
	writeTestFile(t, cfg, opencodeConfigWith(entries...), 0o600)

	res := Uninstall(context.Background(), env, opencodeAgent)

	if !res.MCPRemoved || res.MCPErr != nil {
		t.Fatalf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
	}
	assertForeign(t, res)
	got := readTestFile(t, cfg)
	if left := dashAPIMembers(t, got, "/mcp/servers"); len(left) != 0 {
		t.Errorf("%d dash-api entries left, want none:\n%s", len(left), got)
	}
}

// More dash-api entries than maxDuplicates: refuse rather than report success
// with entries left behind.
func TestUninstallOpencodeTooManyDuplicates(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	env.Run = failRun(t)
	cfg := filepath.Join(opencodeDefaultDir(env.Home), "opencode.json")
	entries := make([]string, maxDuplicates+1)
	for i := range entries {
		entries[i] = opencodeOurs
	}
	content := opencodeConfigWith(entries...)
	writeTestFile(t, cfg, content, 0o600)

	res := Uninstall(context.Background(), env, opencodeAgent)

	if res.MCPErr == nil || res.MCPRemoved {
		t.Fatalf("MCPRemoved, MCPErr = %v, %v; want false and an error", res.MCPRemoved, res.MCPErr)
	}
	msg := res.MCPErr.Error()
	for _, want := range []string{cfg, "by hand", "mcp.servers.dash-api"} {
		if !strings.Contains(msg, want) {
			t.Errorf("MCPErr = %q, want it to contain %q", msg, want)
		}
	}
	if !res.Failed() {
		t.Error("Failed() = false, want true")
	}
	assertBytes(t, cfg, []byte(content))
}

// --- Claude Desktop -------------------------------------------------------

func TestUninstallDesktopForeignEntryKept(t *testing.T) {
	tests := []struct {
		name  string
		entry string
	}{
		{name: "npx server with env secret", entry: desktopForeign},
		{name: "uvx server", entry: `{"command": "/usr/bin/uvx", "args": ["dash-mcp-server"]}`},
		{name: "dash-cli without args", entry: `{"command": "/opt/homebrew/bin/dash-cli"}`},
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cfg := desktopEnv(t)
			content := desktopConfigWith(tt.entry)
			writeTestFile(t, cfg, content, 0o600)
			if err := os.Chtimes(cfg, old, old); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, claudeDefaultSkill(env.Home), "claude skill", 0o600)

			res := Uninstall(context.Background(), env, desktopAgent(cfg))

			if res.MCPRemoved || res.MCPErr != nil {
				t.Errorf("MCP = removed %v, err %v; want not removed, nil", res.MCPRemoved, res.MCPErr)
			}
			if res.Failed() {
				t.Error("Failed() = true, want false: a foreign entry is not a failure")
			}
			assertForeign(t, res, cfg)
			assertBytes(t, cfg, []byte(content))
			info, err := os.Stat(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !info.ModTime().Equal(old) {
				t.Errorf("%s mtime = %v, want %v (file must not be rewritten)", cfg, info.ModTime(), old)
			}
			assertDesktopSkillKept(t, env, res)
		})
	}
}

func TestUninstallDesktopMixedDuplicates(t *testing.T) {
	tests := []struct {
		name    string
		entries []string
	}{
		{name: "ours then foreign", entries: []string{desktopOurs, desktopForeign}},
		{name: "foreign then ours", entries: []string{desktopForeign, desktopOurs}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cfg := desktopEnv(t)
			writeTestFile(t, cfg, desktopConfigWith(tt.entries...), 0o600)
			writeTestFile(t, claudeDefaultSkill(env.Home), "claude skill", 0o600)

			res := Uninstall(context.Background(), env, desktopAgent(cfg))

			if !res.MCPRemoved || res.MCPErr != nil {
				t.Errorf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
			}
			assertForeign(t, res, cfg)
			got := readTestFile(t, cfg)
			if !json.Valid(got) {
				t.Fatalf("result is not valid JSON:\n%s", got)
			}
			want := []any{decode(t, desktopForeign)}
			if left := dashAPIMembers(t, got, "/mcpServers"); !reflect.DeepEqual(left, want) {
				t.Errorf("dash-api entries left = %v, want only the foreign one %v\n%s", left, want, got)
			}
			if !bytes.Contains(got, []byte(`"appolo"`)) {
				t.Errorf("mcpServers lost \"appolo\":\n%s", got)
			}
			assertDesktopSkillKept(t, env, res)
		})
	}
}

// --- Claude Code ----------------------------------------------------------

func TestUninstallClaudeForeignEntryNotRemoved(t *testing.T) {
	tests := []struct {
		name  string
		entry string
	}{
		{name: "uvx server", entry: `{"type": "stdio", "command": "uvx", "args": ["dash-mcp-server"]}`},
		{name: "http server", entry: `{"type": "http", "url": "https://mcp.example.com/dash", "headers": {"Authorization": "Bearer SECRET"}}`},
		{name: "dash-cli without mcp", entry: `{"type": "stdio", "command": "/opt/homebrew/bin/dash-cli", "args": ["search"]}`},
		{name: "args not an array", entry: `{"type": "stdio", "command": "/opt/homebrew/bin/dash-cli", "args": "mcp"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := &fakeRun{}
			env := newEnv(t, nil, nil, run)
			cfg := filepath.Join(env.Home, ".claude.json")
			content := `{"numStartups": 7, "mcpServers": {"dash-api": ` + tt.entry + `}}`
			writeTestFile(t, cfg, content, 0o600)
			skill := claudeDefaultSkill(env.Home)
			writeTestFile(t, skill, "skill", 0o600)

			res := Uninstall(context.Background(), env, claudeAgent)

			if len(run.calls) != 0 {
				t.Errorf("Run calls = %+v, want none: claude mcp remove must not run for a foreign entry", run.calls)
			}
			if res.MCPRemoved || res.MCPErr != nil {
				t.Errorf("MCP = removed %v, err %v; want not removed, nil", res.MCPRemoved, res.MCPErr)
			}
			if res.Failed() {
				t.Error("Failed() = true, want false: a foreign entry is not a failure")
			}
			assertForeign(t, res, cfg)
			assertBytes(t, cfg, []byte(content))
			// The skill step is independent of the MCP entry's owner.
			if !res.SkillRemoved || res.SkillErr != nil {
				t.Errorf("skill = removed %v, err %v; want removed, nil", res.SkillRemoved, res.SkillErr)
			}
		})
	}
}

// A legacy .config.json may be what Claude reads, but it does not make a
// foreign entry in .claude.json removable: claude mcp remove would delete it.
func TestUninstallClaudeForeignEntryWithLegacyConfig(t *testing.T) {
	run := &fakeRun{}
	env := newEnv(t, nil, nil, run)
	cfg := filepath.Join(env.Home, ".claude.json")
	const content = `{"mcpServers": {"dash-api": {"type": "stdio", "command": "uvx", "args": ["dash-mcp-server"]}}}`
	writeTestFile(t, cfg, content, 0o600)
	writeTestFile(t, filepath.Join(env.Home, ".claude", ".config.json"), claudeJSONWithEntry, 0o600)

	res := Uninstall(context.Background(), env, claudeAgent)

	if len(run.calls) != 0 {
		t.Errorf("Run calls = %+v, want none: claude mcp remove must not run for a foreign entry", run.calls)
	}
	if res.MCPRemoved || res.MCPErr != nil {
		t.Errorf("MCP = removed %v, err %v; want not removed, nil", res.MCPRemoved, res.MCPErr)
	}
	assertForeign(t, res, cfg)
	assertBytes(t, cfg, []byte(content))
}

// dash-cli's own entry, and a .claude.json that can't be read for ownership,
// keep today's behaviour: claude mcp remove runs and nothing is foreign.
func TestUninstallClaudeOursOrUnknownStillRemoves(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "ours", content: claudeJSONWithEntry},
		{name: "ours with extra args", content: `{"mcpServers": {"dash-api": {"type": "stdio", "command": "/usr/local/bin/dash-cli", "args": ["mcp", "-format", "markdown"]}}}`},
		{name: "unparseable file", content: `{not json`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := &fakeRun{}
			env := newEnv(t, nil, nil, run)
			writeTestFile(t, filepath.Join(env.Home, ".claude.json"), tt.content, 0o600)

			res := Uninstall(context.Background(), env, claudeAgent)

			if !callsEqual(run.calls, []runCall{removeCall}) {
				t.Errorf("Run calls = %+v, want %+v", run.calls, []runCall{removeCall})
			}
			if !res.MCPRemoved || res.MCPErr != nil {
				t.Errorf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
			}
			assertForeign(t, res)
		})
	}
}

// claudeServer matches "mcpServers" exactly, the last duplicate winning, as
// Claude's JSON.parse does: a differently cased key is some other setting.
func TestClaudeServerExactKey(t *testing.T) {
	const foreign = `{"type": "stdio", "command": "uvx", "args": ["dash-mcp-server"]}`
	tests := []struct {
		name    string
		content string
		want    claudeEntry
	}{
		{name: "upper-case key beside an empty mcpServers", content: `{"MCPSERVERS": {"dash-api": ` + foreign + `}, "mcpServers": {}}`, want: claudeNone},
		{name: "upper-case key alone", content: `{"MCPSERVERS": {"dash-api": ` + foreign + `}}`, want: claudeNone},
		{name: "mixed-case key alone", content: `{"McpServers": {"dash-api": ` + desktopOurs + `}}`, want: claudeNone},
		{name: "ours", content: `{"mcpServers": {"dash-api": ` + desktopOurs + `}}`, want: claudeOurs},
		{name: "foreign", content: `{"mcpServers": {"dash-api": ` + foreign + `}}`, want: claudeForeign},
		{name: "last duplicate wins, empty", content: `{"mcpServers": {"dash-api": ` + foreign + `}, "mcpServers": {}}`, want: claudeNone},
		{name: "last duplicate wins, foreign", content: `{"mcpServers": {}, "mcpServers": {"dash-api": ` + foreign + `}}`, want: claudeForeign},
		{name: "no mcpServers", content: `{"numStartups": 7}`, want: claudeNone},
		{name: "null mcpServers", content: `{"mcpServers": null}`, want: claudeNone},
		{name: "mcpServers not an object", content: `{"mcpServers": "x"}`, want: claudeOurs},
		{name: "not an object", content: `[]`, want: claudeOurs},
		{name: "unparseable", content: `{not json`, want: claudeOurs},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := claudeServer([]byte(tt.content)); got != tt.want {
				t.Errorf("claudeServer(%s) = %v, want %v", tt.content, got, tt.want)
			}
		})
	}
}

// A foreign dash-api entry under a differently cased "MCPSERVERS" key is not
// Claude's server list: uninstall finds no entry and runs nothing.
func TestUninstallClaudeCaseFoldedKeyIsNoEntry(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	env.Run = failRun(t)
	cfg := filepath.Join(env.Home, ".claude.json")
	const content = `{"MCPSERVERS": {"dash-api": {"type": "stdio", "command": "uvx", "args": ["dash-mcp-server"]}}, "mcpServers": {}}`
	writeTestFile(t, cfg, content, 0o600)

	res := Uninstall(context.Background(), env, claudeAgent)

	if res.MCPRemoved || res.MCPErr != nil {
		t.Errorf("MCP = removed %v, err %v; want not removed, nil", res.MCPRemoved, res.MCPErr)
	}
	assertForeign(t, res)
	assertBytes(t, cfg, []byte(content))
}

// Entries of ours leave MCPForeign empty for every agent.
func TestUninstallOursReportsNoForeign(t *testing.T) {
	t.Run("opencode", func(t *testing.T) {
		env := newEnv(t, nil, nil, &fakeRun{})
		env.Run = failRun(t)
		writeTestFile(t, filepath.Join(opencodeDefaultDir(env.Home), "opencode.json"), opencodeWithEntry, 0o600)

		res := Uninstall(context.Background(), env, opencodeAgent)

		if !res.MCPRemoved || res.MCPErr != nil {
			t.Errorf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
		}
		assertForeign(t, res)
	})
	t.Run("desktop", func(t *testing.T) {
		env, cfg := desktopEnv(t)
		writeTestFile(t, cfg, desktopApp, 0o600)

		res := Uninstall(context.Background(), env, desktopAgent(cfg))

		if !res.MCPRemoved || res.MCPErr != nil {
			t.Errorf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
		}
		assertForeign(t, res)
	})
}
