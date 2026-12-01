package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tailscale/hujson"
)

// --- Uninstall helpers ----------------------------------------------------

// failRun is a Run that fails the test when called: the opencode step edits
// files and must never run the opencode CLI.
func failRun(t *testing.T) func(context.Context, string, ...string) ([]byte, error) {
	t.Helper()
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		t.Errorf("unexpected Run(%q, %q)", name, args)
		return nil, errors.New("unexpected Run")
	}
}

// writeTestFile creates path's directory and writes data with mode perm.
func writeTestFile(t *testing.T, path, data string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), perm); err != nil {
		t.Fatal(err)
	}
	// WriteFile's perm is filtered by the umask; set it exactly.
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: paths are test fixtures under t.TempDir
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b
}

func assertBytes(t *testing.T, path string, want []byte) {
	t.Helper()
	if got := readTestFile(t, path); !bytes.Equal(got, want) {
		t.Errorf("%s changed:\n got: %s\nwant: %s", path, got, want)
	}
}

func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("%s: Lstat err = %v, want it to exist", path, err)
	}
}

func opencodeDefaultDir(home string) string {
	return filepath.Join(home, ".config", "opencode")
}

// opencodeServers parses JSONC b and returns its mcp.servers object.
func opencodeServers(t *testing.T, b []byte) (root, servers map[string]any) {
	t.Helper()
	std, err := hujson.Standardize(bytes.Clone(b))
	if err != nil {
		t.Fatalf("result is not valid JSONC: %v\n%s", err, b)
	}
	if err := json.Unmarshal(std, &root); err != nil {
		t.Fatalf("result does not unmarshal: %v\n%s", err, std)
	}
	mcp, ok := root["mcp"].(map[string]any)
	if !ok {
		t.Fatalf("result has no mcp object:\n%s", b)
	}
	servers, ok = mcp["servers"].(map[string]any)
	if !ok {
		t.Fatalf("result has no mcp.servers object:\n%s", b)
	}
	return root, servers
}

const claudeJSONWithEntry = `{
  "numStartups": 7,
  "mcpServers": {
    "other": {"type": "stdio", "command": "/usr/local/bin/other", "args": []},
    "dash-api": {"type": "stdio", "command": "/opt/homebrew/bin/dash-cli", "args": ["mcp"]}
  }
}
`

const claudeJSONWithoutEntry = `{
  "numStartups": 7,
  "mcpServers": {
    "other": {"type": "stdio", "command": "/usr/local/bin/other", "args": []}
  }
}
`

// opencodeWithEntry is a V2 opencode config with comments, trailing commas,
// another server and the dash-api entry.
const opencodeWithEntry = `{
  // user settings, keep this comment
  "$schema": "https://opencode.ai/config.json",
  "theme": "dark",
  "mcp": {
    "servers": {
      /* another server, keep it */
      "other": {"type": "local", "command": ["other-mcp"]},
      "dash-api": {"type": "local", "command": ["/opt/homebrew/bin/dash-cli", "mcp"]},
    },
  },
}
`

const opencodeWithoutEntry = `{
  // nothing of ours here
  "mcp": {
    "servers": {
      "other": {"type": "local", "command": ["other-mcp"]},
    },
  },
}
`

var removeCall = runCall{name: claudePath, args: []string{"mcp", "remove", "-s", "user", ServerName}}

// --- Uninstall: Claude MCP ------------------------------------------------

func TestUninstallClaudeMCP(t *testing.T) {
	removeErr := errors.New("exit status 1")
	tests := []struct {
		name        string
		claudeJSON  *string // nil: no .claude.json
		removeErr   error
		wantRun     bool
		wantRemoved bool
		wantErr     bool
	}{
		{name: "entry present", claudeJSON: ptr(claudeJSONWithEntry), wantRun: true, wantRemoved: true},
		{name: "no dash-api entry", claudeJSON: ptr(claudeJSONWithoutEntry)},
		{name: "no mcpServers key", claudeJSON: ptr(`{"numStartups": 1}`)},
		{name: "missing file, remove succeeds", wantRun: true, wantRemoved: true},
		{name: "missing file, remove fails means not found", removeErr: removeErr, wantRun: true},
		{name: "unparseable file, remove succeeds", claudeJSON: ptr(`{not json`), wantRun: true, wantRemoved: true},
		{name: "unparseable file, remove fails", claudeJSON: ptr(`{not json`), removeErr: removeErr, wantRun: true, wantErr: true},
		{name: "entry present, remove fails", claudeJSON: ptr(claudeJSONWithEntry), removeErr: removeErr, wantRun: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := &fakeRun{replies: map[string]runReply{"remove": {out: "No MCP server found\n", err: tt.removeErr}}}
			env := newEnv(t, nil, nil, run)
			cfg := filepath.Join(env.Home, ".claude.json")
			if tt.claudeJSON != nil {
				writeTestFile(t, cfg, *tt.claudeJSON, 0o600)
			}

			res := Uninstall(context.Background(), env, claudeAgent)

			var want []runCall
			if tt.wantRun {
				want = []runCall{removeCall}
			}
			if !callsEqual(run.calls, want) {
				t.Errorf("Run calls = %+v, want %+v", run.calls, want)
			}
			if res.MCPRemoved != tt.wantRemoved {
				t.Errorf("MCPRemoved = %v, want %v", res.MCPRemoved, tt.wantRemoved)
			}
			if tt.wantErr {
				if !errors.Is(res.MCPErr, removeErr) {
					t.Errorf("MCPErr = %v, want it to wrap %v", res.MCPErr, removeErr)
				}
			} else if res.MCPErr != nil {
				t.Errorf("MCPErr = %v, want nil", res.MCPErr)
			}
			if res.Agent != claudeAgent {
				t.Errorf("Agent = %+v, want %+v", res.Agent, claudeAgent)
			}
			// .claude.json is only read; Claude's own CLI edits it.
			if tt.claudeJSON != nil {
				assertBytes(t, cfg, []byte(*tt.claudeJSON))
			} else {
				assertNoFile(t, cfg)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func TestUninstallClaudeMCPFailureStillRemovesSkill(t *testing.T) {
	removeErr := errors.New("exit status 1")
	run := &fakeRun{replies: map[string]runReply{"remove": {out: "boom\n", err: removeErr}}}
	env := newEnv(t, nil, nil, run)
	writeTestFile(t, filepath.Join(env.Home, ".claude.json"), claudeJSONWithEntry, 0o600)
	skill := claudeDefaultSkill(env.Home)
	writeTestFile(t, skill, "skill", 0o600)

	res := Uninstall(context.Background(), env, claudeAgent)

	if !errors.Is(res.MCPErr, removeErr) {
		t.Errorf("MCPErr = %v, want it to wrap %v", res.MCPErr, removeErr)
	}
	if res.MCPRemoved {
		t.Error("MCPRemoved = true, want false when remove failed")
	}
	if !res.Failed() {
		t.Error("Failed() = false, want true")
	}
	if res.SkillErr != nil || !res.SkillRemoved {
		t.Errorf("skill = removed %v, err %v; want removed, nil", res.SkillRemoved, res.SkillErr)
	}
	assertNoFile(t, skill)
}

func TestUninstallClaudeConfigDir(t *testing.T) {
	tests := []struct {
		name       string
		homeJSON   string
		configJSON string
		wantRun    bool
	}{
		{name: "entry only in CLAUDE_CONFIG_DIR", homeJSON: claudeJSONWithoutEntry, configJSON: claudeJSONWithEntry, wantRun: true},
		{name: "entry only in home is ignored", homeJSON: claudeJSONWithEntry, configJSON: claudeJSONWithoutEntry, wantRun: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configDir := t.TempDir()
			run := &fakeRun{}
			env := newEnv(t, map[string]string{"CLAUDE_CONFIG_DIR": configDir}, nil, run)
			writeTestFile(t, filepath.Join(env.Home, ".claude.json"), tt.homeJSON, 0o600)
			writeTestFile(t, filepath.Join(configDir, ".claude.json"), tt.configJSON, 0o600)
			skill := skillFile(configDir)
			writeTestFile(t, skill, "skill", 0o600)

			res := Uninstall(context.Background(), env, claudeAgent)

			var want []runCall
			if tt.wantRun {
				want = []runCall{removeCall}
			}
			if !callsEqual(run.calls, want) {
				t.Errorf("Run calls = %+v, want %+v", run.calls, want)
			}
			if res.MCPRemoved != tt.wantRun || res.MCPErr != nil {
				t.Errorf("MCP = removed %v, err %v; want removed %v, nil", res.MCPRemoved, res.MCPErr, tt.wantRun)
			}
			if res.SkillPath != skill {
				t.Errorf("SkillPath = %q, want %q", res.SkillPath, skill)
			}
			if !res.SkillRemoved || res.SkillErr != nil {
				t.Errorf("skill = removed %v, err %v; want removed, nil", res.SkillRemoved, res.SkillErr)
			}
			assertNoFile(t, skill)
		})
	}
}

func TestUninstallClaudeRelativeConfigDirFails(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	run := &fakeRun{}
	env := newEnv(t, map[string]string{"CLAUDE_CONFIG_DIR": "relative-claude"}, nil, run)
	writeTestFile(t, filepath.Join(env.Home, ".claude.json"), claudeJSONWithEntry, 0o600)

	res := Uninstall(context.Background(), env, claudeAgent)

	if res.MCPErr == nil || !strings.Contains(res.MCPErr.Error(), "CLAUDE_CONFIG_DIR") {
		t.Errorf("MCPErr = %v, want a CLAUDE_CONFIG_DIR error", res.MCPErr)
	}
	if res.SkillErr == nil {
		t.Error("SkillErr = nil, want an error for a relative CLAUDE_CONFIG_DIR")
	}
	if !res.Failed() {
		t.Error("Failed() = false, want true")
	}
	if len(run.calls) != 0 {
		t.Errorf("Run calls = %+v, want none", run.calls)
	}
	assertNoFile(t, filepath.Join(cwd, "relative-claude"))
}

// --- Uninstall: opencode MCP ----------------------------------------------

func TestUninstallOpencodeRemovesOnlyEntry(t *testing.T) {
	tests := []struct {
		name  string
		file  string
		xdg   bool // set XDG_CONFIG_HOME to an absolute dir
		noMCP string
	}{
		{name: "opencode.json", file: "opencode.json"},
		{name: "opencode.jsonc", file: "opencode.jsonc"},
		{name: "XDG_CONFIG_HOME", file: "opencode.json", xdg: true},
		{name: "NoMCP is ignored", file: "opencode.json", noMCP: "MCP needs opencode v2, found 1.0.5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			xdg := t.TempDir()
			vars := map[string]string{}
			if tt.xdg {
				vars["XDG_CONFIG_HOME"] = xdg
			}
			env := newEnv(t, vars, nil, &fakeRun{})
			env.Run = failRun(t)
			dir := opencodeDefaultDir(env.Home)
			if tt.xdg {
				dir = filepath.Join(xdg, "opencode")
			}
			cfg := filepath.Join(dir, tt.file)
			writeTestFile(t, cfg, opencodeWithEntry, 0o640)
			a := opencodeAgent
			a.NoMCP = tt.noMCP

			res := Uninstall(context.Background(), env, a)

			if !res.MCPRemoved || res.MCPErr != nil {
				t.Fatalf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
			}
			got := readTestFile(t, cfg)
			if bytes.Contains(got, []byte(ServerName)) {
				t.Errorf("%s still mentions %s:\n%s", cfg, ServerName, got)
			}
			for _, keep := range []string{"// user settings, keep this comment", "/* another server, keep it */"} {
				if !bytes.Contains(got, []byte(keep)) {
					t.Errorf("%s lost %q:\n%s", cfg, keep, got)
				}
			}
			root, servers := opencodeServers(t, got)
			if _, ok := servers["other"]; !ok {
				t.Errorf("mcp.servers lost \"other\": %v", servers)
			}
			if root["theme"] != "dark" || root["$schema"] != "https://opencode.ai/config.json" {
				t.Errorf("top-level settings changed: %v", root)
			}
			info, err := os.Stat(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o640 {
				t.Errorf("%s mode = %v, want 0640 kept", cfg, info.Mode().Perm())
			}
		})
	}
}

func TestUninstallOpencodeDuplicateEntries(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	env.Run = failRun(t)
	cfg := filepath.Join(opencodeDefaultDir(env.Home), "opencode.json")
	writeTestFile(t, cfg, `{
  "mcp": {
    "servers": {
      "dash-api": {"type": "local", "command": ["/old/dash-cli", "mcp"]},
      "other": {"type": "local", "command": ["other-mcp"]},
      "dash-api": {"type": "local", "command": ["/opt/homebrew/bin/dash-cli", "mcp"]}
    }
  }
}
`, 0o600)

	res := Uninstall(context.Background(), env, opencodeAgent)

	if !res.MCPRemoved || res.MCPErr != nil {
		t.Fatalf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
	}
	got := readTestFile(t, cfg)
	if bytes.Contains(got, []byte(ServerName)) {
		t.Errorf("duplicate %s entries not all removed:\n%s", ServerName, got)
	}
	if _, servers := opencodeServers(t, got); servers["other"] == nil {
		t.Errorf("mcp.servers lost \"other\": %v", servers)
	}
}

func TestUninstallOpencodeBothFilesCleaned(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	env.Run = failRun(t)
	dir := opencodeDefaultDir(env.Home)
	files := []string{filepath.Join(dir, "opencode.json"), filepath.Join(dir, "opencode.jsonc")}
	for _, f := range files {
		writeTestFile(t, f, opencodeWithEntry, 0o600)
	}

	res := Uninstall(context.Background(), env, opencodeAgent)

	if !res.MCPRemoved || res.MCPErr != nil {
		t.Fatalf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
	}
	for _, f := range files {
		got := readTestFile(t, f)
		if bytes.Contains(got, []byte(ServerName)) {
			t.Errorf("%s still mentions %s:\n%s", f, ServerName, got)
		}
		opencodeServers(t, got)
	}
}

func TestUninstallOpencodeNothingToRemove(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string // file name -> content; empty map: no config at all
	}{
		{name: "no config files", files: map[string]string{}},
		{name: "no entry", files: map[string]string{"opencode.json": opencodeWithoutEntry}},
		{name: "no mcp key", files: map[string]string{"opencode.jsonc": "{\n  // only a comment\n  \"theme\": \"dark\",\n}\n"}},
		{name: "empty file", files: map[string]string{"opencode.json": ""}},
		{name: "whitespace-only file", files: map[string]string{"opencode.jsonc": " \n\t\n"}},
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newEnv(t, nil, nil, &fakeRun{})
			env.Run = failRun(t)
			dir := opencodeDefaultDir(env.Home)
			for name, content := range tt.files {
				p := filepath.Join(dir, name)
				writeTestFile(t, p, content, 0o600)
				if err := os.Chtimes(p, old, old); err != nil {
					t.Fatal(err)
				}
			}

			res := Uninstall(context.Background(), env, opencodeAgent)

			if res.MCPRemoved || res.MCPErr != nil {
				t.Errorf("MCP = removed %v, err %v; want not removed, nil", res.MCPRemoved, res.MCPErr)
			}
			for name, content := range tt.files {
				p := filepath.Join(dir, name)
				assertBytes(t, p, []byte(content))
				info, err := os.Stat(p)
				if err != nil {
					t.Fatal(err)
				}
				if !info.ModTime().Equal(old) {
					t.Errorf("%s mtime = %v, want %v (file must not be rewritten)", p, info.ModTime(), old)
				}
			}
			if len(tt.files) == 0 {
				assertNoFile(t, filepath.Join(dir, "opencode.json"))
				assertNoFile(t, filepath.Join(dir, "opencode.jsonc"))
			}
		})
	}
}

func TestUninstallOpencodeInvalidFilePartial(t *testing.T) {
	const invalid = `{ "mcp": { "servers": { "dash-api": `
	tests := []struct {
		bad, good string
	}{
		{bad: "opencode.json", good: "opencode.jsonc"},
		{bad: "opencode.jsonc", good: "opencode.json"},
	}
	for _, tt := range tests {
		t.Run("invalid "+tt.bad, func(t *testing.T) {
			env := newEnv(t, nil, nil, &fakeRun{})
			env.Run = failRun(t)
			dir := opencodeDefaultDir(env.Home)
			bad, good := filepath.Join(dir, tt.bad), filepath.Join(dir, tt.good)
			writeTestFile(t, bad, invalid, 0o600)
			writeTestFile(t, good, opencodeWithEntry, 0o600)

			res := Uninstall(context.Background(), env, opencodeAgent)

			if !res.MCPRemoved {
				t.Error("MCPRemoved = false, want true (the valid file was cleaned)")
			}
			if res.MCPErr == nil || !strings.Contains(res.MCPErr.Error(), bad) {
				t.Errorf("MCPErr = %v, want an error naming %s", res.MCPErr, bad)
			}
			if !res.Failed() {
				t.Error("Failed() = false, want true")
			}
			assertBytes(t, bad, []byte(invalid))
			if got := readTestFile(t, good); bytes.Contains(got, []byte(ServerName)) {
				t.Errorf("%s still mentions %s:\n%s", good, ServerName, got)
			}
		})
	}
}

func TestUninstallOpencodeSymlinkedConfig(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	env.Run = failRun(t)
	target := filepath.Join(env.Home, "dotfiles", "opencode.jsonc")
	writeTestFile(t, target, opencodeWithEntry, 0o644)
	link := filepath.Join(opencodeDefaultDir(env.Home), "opencode.json")
	if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	res := Uninstall(context.Background(), env, opencodeAgent)

	if !res.MCPRemoved || res.MCPErr != nil {
		t.Fatalf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("%s is no longer a symlink (mode %v)", link, info.Mode())
	}
	if dest, err := os.Readlink(link); err != nil || dest != target {
		t.Errorf("Readlink(%s) = %q, %v; want %q", link, dest, err, target)
	}
	got := readTestFile(t, target)
	if bytes.Contains(got, []byte(ServerName)) {
		t.Errorf("symlink target still mentions %s:\n%s", ServerName, got)
	}
	opencodeServers(t, got)
	ti, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if ti.Mode().Perm() != 0o644 {
		t.Errorf("target mode = %v, want 0644 kept", ti.Mode().Perm())
	}
}

func TestUninstallOpencodeWriteFailureKeepsFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	env := newEnv(t, nil, nil, &fakeRun{})
	env.Run = failRun(t)
	dir := opencodeDefaultDir(env.Home)
	cfg := filepath.Join(dir, "opencode.json")
	writeTestFile(t, cfg, opencodeWithEntry, 0o600)
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // G302: a read-only dir forces the write failure
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // G302: restore so t.TempDir can clean up

	res := Uninstall(context.Background(), env, opencodeAgent)

	if res.MCPRemoved {
		t.Error("MCPRemoved = true, want false when the write failed")
	}
	if res.MCPErr == nil {
		t.Fatal("MCPErr = nil, want a write error")
	}
	msg := res.MCPErr.Error()
	if !strings.Contains(msg, cfg) || !strings.Contains(msg, "mcp.servers.dash-api") {
		t.Errorf("MCPErr = %q, want it to name %s and say to remove mcp.servers.dash-api by hand", msg, cfg)
	}
	assertBytes(t, cfg, []byte(opencodeWithEntry))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("config dir holds %v, want only opencode.json (no leftover temp file)", names)
	}
}

// --- Uninstall: skill -----------------------------------------------------

func TestUninstallSkillRemoved(t *testing.T) {
	for _, a := range []Agent{claudeAgent, opencodeAgent} {
		t.Run(a.ID, func(t *testing.T) {
			env := newEnv(t, nil, nil, &fakeRun{})
			if a.ID == opencodeID {
				env.Run = failRun(t)
			}
			skill := claudeDefaultSkill(env.Home)
			if a.ID == opencodeID {
				skill = opencodeDefaultSkill(env.Home)
			}
			writeTestFile(t, skill, "skill", 0o600)

			res := Uninstall(context.Background(), env, a)

			if res.SkillPath != skill {
				t.Errorf("SkillPath = %q, want %q", res.SkillPath, skill)
			}
			if !res.SkillRemoved || res.SkillErr != nil {
				t.Errorf("skill = removed %v, err %v; want removed, nil", res.SkillRemoved, res.SkillErr)
			}
			assertNoFile(t, skill)
			assertNoFile(t, filepath.Dir(skill))
			assertExists(t, filepath.Dir(filepath.Dir(skill))) // skills/ itself stays
		})
	}
}

func TestUninstallSkillDirWithUserFileKept(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	skill := claudeDefaultSkill(env.Home)
	writeTestFile(t, skill, "skill", 0o600)
	extra := filepath.Join(filepath.Dir(skill), "notes.md")
	writeTestFile(t, extra, "mine", 0o600)

	res := Uninstall(context.Background(), env, claudeAgent)

	if !res.SkillRemoved || res.SkillErr != nil {
		t.Errorf("skill = removed %v, err %v; want removed, nil", res.SkillRemoved, res.SkillErr)
	}
	assertNoFile(t, skill)
	assertBytes(t, extra, []byte("mine"))
}

func TestUninstallSkillMissing(t *testing.T) {
	for _, a := range []Agent{claudeAgent, opencodeAgent} {
		t.Run(a.ID, func(t *testing.T) {
			env := newEnv(t, nil, nil, &fakeRun{})
			if a.ID == opencodeID {
				env.Run = failRun(t)
			}
			want := claudeDefaultSkill(env.Home)
			if a.ID == opencodeID {
				want = opencodeDefaultSkill(env.Home)
			}

			res := Uninstall(context.Background(), env, a)

			if res.SkillRemoved || res.SkillErr != nil {
				t.Errorf("skill = removed %v, err %v; want not removed, nil", res.SkillRemoved, res.SkillErr)
			}
			if res.SkillPath != want {
				t.Errorf("SkillPath = %q, want %q", res.SkillPath, want)
			}
			if res.Failed() {
				t.Errorf("Failed() = true, want false when nothing was installed (MCPErr %v)", res.MCPErr)
			}
		})
	}
}

func TestUninstallSkillDirSymlinkKept(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	realDir := filepath.Join(env.Home, "my-skills", SkillName)
	writeTestFile(t, filepath.Join(realDir, "SKILL.md"), "skill", 0o600)
	skill := claudeDefaultSkill(env.Home)
	link := filepath.Dir(skill)
	if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, link); err != nil {
		t.Fatal(err)
	}

	res := Uninstall(context.Background(), env, claudeAgent)

	if !res.SkillRemoved || res.SkillErr != nil {
		t.Errorf("skill = removed %v, err %v; want removed, nil", res.SkillRemoved, res.SkillErr)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("skill dir symlink %s was removed: %v", link, err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("%s is no longer a symlink (mode %v)", link, info.Mode())
	}
	assertNoFile(t, filepath.Join(realDir, "SKILL.md"))
	assertExists(t, realDir)
}

func TestUninstallSkillRemoveFails(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	skill := claudeDefaultSkill(env.Home)
	// A non-empty directory named SKILL.md can't be removed with os.Remove.
	writeTestFile(t, filepath.Join(skill, "inner"), "x", 0o600)

	res := Uninstall(context.Background(), env, claudeAgent)

	if res.SkillErr == nil {
		t.Error("SkillErr = nil, want the remove error")
	}
	if res.SkillRemoved {
		t.Error("SkillRemoved = true, want false")
	}
	if !res.Failed() {
		t.Error("Failed() = false, want true")
	}
	assertExists(t, filepath.Join(skill, "inner"))
}

// --- Uninstall: not found and cancelled -----------------------------------

// installedFixture lays out a dash-api entry and the skill for both agents
// under env.Home and returns every file with its content.
func installedFixture(t *testing.T, env Env) map[string]string {
	t.Helper()
	files := map[string]string{
		filepath.Join(env.Home, ".claude.json"):                      claudeJSONWithEntry,
		filepath.Join(opencodeDefaultDir(env.Home), "opencode.json"): opencodeWithEntry,
		claudeDefaultSkill(env.Home):                                 "claude skill",
		opencodeDefaultSkill(env.Home):                               "opencode skill",
	}
	for p, c := range files {
		writeTestFile(t, p, c, 0o600)
	}
	return files
}

func TestUninstallAgentNotFound(t *testing.T) {
	for _, a := range []Agent{
		{ID: "claude", Name: "Claude Code"},
		{ID: "opencode", Name: "opencode"},
	} {
		t.Run(a.ID, func(t *testing.T) {
			env := newEnv(t, nil, nil, &fakeRun{})
			env.Run = failRun(t)
			files := installedFixture(t, env)

			res := Uninstall(context.Background(), env, a)

			if !res.Failed() {
				t.Error("Failed() = false, want true for an agent that isn't installed")
			}
			want := a.Name + " not found"
			for name, err := range map[string]error{"MCPErr": res.MCPErr, "SkillErr": res.SkillErr} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s = %v, want %q", name, err, want)
				}
			}
			if res.MCPRemoved || res.SkillRemoved {
				t.Errorf("removed MCP %v / skill %v, want nothing removed", res.MCPRemoved, res.SkillRemoved)
			}
			for p, c := range files {
				assertBytes(t, p, []byte(c))
			}
		})
	}
}

func TestUninstallCancelledContext(t *testing.T) {
	for _, a := range []Agent{claudeAgent, opencodeAgent} {
		t.Run(a.ID, func(t *testing.T) {
			env := newEnv(t, nil, nil, &fakeRun{})
			env.Run = failRun(t)
			files := installedFixture(t, env)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			res := Uninstall(ctx, env, a)

			if !errors.Is(res.MCPErr, context.Canceled) {
				t.Errorf("MCPErr = %v, want it to wrap context.Canceled", res.MCPErr)
			}
			if !errors.Is(res.SkillErr, context.Canceled) {
				t.Errorf("SkillErr = %v, want it to wrap context.Canceled", res.SkillErr)
			}
			if res.MCPRemoved || res.SkillRemoved {
				t.Errorf("removed MCP %v / skill %v, want nothing removed", res.MCPRemoved, res.SkillRemoved)
			}
			if !res.Failed() {
				t.Error("Failed() = false, want true")
			}
			for p, c := range files {
				assertBytes(t, p, []byte(c))
			}
		})
	}
}

// A legacy .config.json in Claude's config dir may be the file Claude reads,
// so an entry-less .claude.json is not proof that dash-api is gone.
func TestUninstallClaudeLegacyConfigStillRemoves(t *testing.T) {
	run := &fakeRun{}
	env := newEnv(t, nil, nil, run)
	writeTestFile(t, filepath.Join(env.Home, ".claude.json"), claudeJSONWithoutEntry, 0o600)
	writeTestFile(t, filepath.Join(env.Home, ".claude", ".config.json"), claudeJSONWithEntry, 0o600)

	res := Uninstall(context.Background(), env, claudeAgent)

	if !callsEqual(run.calls, []runCall{removeCall}) {
		t.Errorf("Run calls = %+v, want %+v", run.calls, []runCall{removeCall})
	}
	if !res.MCPRemoved || res.MCPErr != nil {
		t.Errorf("MCPRemoved, MCPErr = %v, %v; want true, nil", res.MCPRemoved, res.MCPErr)
	}
}

// With no .claude.json a failed remove means "not found", but a timeout is
// still a failure.
func TestUninstallClaudeMissingFileTimeoutFails(t *testing.T) {
	timeout := fmt.Errorf("claude mcp remove: %w", context.DeadlineExceeded)
	run := &fakeRun{replies: map[string]runReply{"remove": {err: timeout}}}
	env := newEnv(t, nil, nil, run)

	res := Uninstall(context.Background(), env, claudeAgent)

	if !errors.Is(res.MCPErr, context.DeadlineExceeded) || res.MCPRemoved {
		t.Errorf("MCPRemoved, MCPErr = %v, %v; want false and a deadline error", res.MCPRemoved, res.MCPErr)
	}
}

// A config file the user made read-only is not replaced behind their back.
func TestUninstallOpencodeReadOnlyFileKept(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	env.Run = failRun(t)
	cfg := filepath.Join(opencodeDefaultDir(env.Home), "opencode.json")
	writeTestFile(t, cfg, opencodeWithEntry, 0o400)

	res := Uninstall(context.Background(), env, opencodeAgent)

	if res.MCPErr == nil || !strings.Contains(res.MCPErr.Error(), "read-only") || res.MCPRemoved {
		t.Errorf("MCPRemoved, MCPErr = %v, %v; want false and a read-only error", res.MCPRemoved, res.MCPErr)
	}
	assertBytes(t, cfg, []byte(opencodeWithEntry))
}
