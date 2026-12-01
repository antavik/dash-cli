package install

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tailscale/hujson"
)

// Claude Desktop has no CLI: dash-cli edits claude_desktop_config.json itself,
// touching only mcpServers["dash-api"], and never runs a process for it. Every
// config path here lives under t.TempDir(); the real app config is never read.

const (
	desktopNoSkill = "skills come from your claude.ai account"
	desktopNote    = "quit Claude Desktop before continuing"
	desktopFile    = "claude_desktop_config.json"
)

// desktopAgent is a detected Claude Desktop whose config file is path.
func desktopAgent(path string) Agent {
	return Agent{ID: "claude-desktop", Name: "Claude Desktop", Path: path, NoSkill: desktopNoSkill, Note: desktopNote}
}

// desktopEnv returns an Env whose Run fails the test, plus a config path in its
// own temp dir (not under Home), so Install/Uninstall must use a.Path.
func desktopEnv(t *testing.T) (Env, string) {
	t.Helper()
	env := newEnv(t, nil, nil, &fakeRun{})
	env.Run = failRun(t)
	env.GOOS = "darwin"
	dir := filepath.Join(t.TempDir(), "Claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return env, filepath.Join(dir, desktopFile)
}

// desktopApp is shaped like a config the app writes itself (JSON.stringify
// with 2-space indent, no trailing newline), with an old dash-api entry.
const desktopApp = `{
  "globalShortcut": "Alt+Space",
  "preferences": {
    "quickEntryShortcut": "off",
    "menuBarEnabled": false
  },
  "coworkUserFilesPath": "/Users/example/Documents/Claude",
  "mcpServers": {
    "appolo": {
      "command": "/Applications/Appolo.app/Contents/MacOS/appolo-mcp",
      "args": [
        "--stdio"
      ],
      "env": {
        "APPOLO_LOG": "warn"
      }
    },
    "dash-api": {
      "command": "/usr/local/old/dash-cli",
      "args": [
        "mcp"
      ]
    }
  }
}`

// desktopAppWithout is desktopApp with the dash-api member cut out: every byte
// outside mcpServers["dash-api"] is the app's own.
//
//nolint:gosec // G101: a JSON fixture, not a credential
const desktopAppWithout = `{
  "globalShortcut": "Alt+Space",
  "preferences": {
    "quickEntryShortcut": "off",
    "menuBarEnabled": false
  },
  "coworkUserFilesPath": "/Users/example/Documents/Claude",
  "mcpServers": {
    "appolo": {
      "command": "/Applications/Appolo.app/Contents/MacOS/appolo-mcp",
      "args": [
        "--stdio"
      ],
      "env": {
        "APPOLO_LOG": "warn"
      }
    }
  }
}`

// wantDoc returns the JSON document others (a JSON object) with
// mcpServers["dash-api"] set to dash-cli's entry for exe, decoded.
func wantDoc(t *testing.T, others, exe string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(others), &doc); err != nil {
		t.Fatalf("bad fixture %s: %v", others, err)
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
		doc["mcpServers"] = servers
	}
	servers[ServerName] = map[string]any{"command": exe, "args": []any{"mcp"}}
	return doc
}

// assertDoc checks that b is strict JSON decoding to exactly want.
func assertDoc(t *testing.T, b []byte, want map[string]any) {
	t.Helper()
	if !json.Valid(b) {
		t.Fatalf("result is not valid JSON:\n%s", b)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("result does not decode to an object: %v\n%s", err, b)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("result decodes to\n %v\nwant\n %v\nfile:\n%s", got, want, b)
	}
}

// without returns b with every member at JSON pointer ptr removed by hujson,
// i.e. the bytes outside that member.
func without(t *testing.T, b []byte, ptr string) []byte {
	t.Helper()
	v, err := hujson.Parse(bytes.Clone(b))
	if err != nil {
		t.Fatalf("result does not parse: %v\n%s", err, b)
	}
	patch, err := json.Marshal([]map[string]string{{"op": "remove", "path": ptr}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10 && v.Find(ptr) != nil; i++ {
		if err := v.Patch(patch); err != nil {
			t.Fatal(err)
		}
	}
	return v.Pack()
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != want {
		t.Errorf("%s mode = %v, want %v", path, info.Mode().Perm(), want)
	}
}

// assertNoSkillWritten checks the skill step left every skill dir alone.
func assertNoSkillWritten(t *testing.T, env Env) {
	t.Helper()
	assertNoFile(t, filepath.Join(env.Home, ".claude"))
	assertNoFile(t, filepath.Join(env.Home, ".config"))
}

// --- Detect: Claude Desktop -----------------------------------------------

func TestDetectClaudeDesktop(t *testing.T) {
	darwinDir := func(home, _ string) string { return filepath.Join(home, "Library", "Application Support", "Claude") }
	homeConfigDir := func(home, _ string) string { return filepath.Join(home, ".config", "Claude") }
	xdgDir := func(_, xdg string) string { return filepath.Join(xdg, "Claude") }

	tests := []struct {
		name string
		goos string
		xdg  string // "abs": a temp dir; else the literal value
		// dirs to create; each gets home and the XDG temp dir.
		dirs []func(home, xdg string) string
		// file to create where the Claude dir would be (not a dir).
		file func(home, xdg string) string
		// want is the expected config dir, nil when not found.
		want func(home, xdg string) string
	}{
		{name: "darwin dir present", goos: "darwin", dirs: []func(string, string) string{darwinDir}, want: darwinDir},
		{name: "darwin ignores XDG_CONFIG_HOME", goos: "darwin", xdg: "abs",
			dirs: []func(string, string) string{darwinDir, xdgDir}, want: darwinDir},
		{name: "darwin dir missing", goos: "darwin"},
		{name: "darwin with only the linux dir", goos: "darwin", dirs: []func(string, string) string{homeConfigDir}},
		{name: "darwin Claude is a file", goos: "darwin", file: darwinDir},
		{name: "linux ~/.config dir present", goos: "linux", dirs: []func(string, string) string{homeConfigDir}, want: homeConfigDir},
		{name: "linux XDG_CONFIG_HOME absolute", goos: "linux", xdg: "abs",
			dirs: []func(string, string) string{homeConfigDir, xdgDir}, want: xdgDir},
		{name: "linux XDG_CONFIG_HOME absolute, only ~/.config dir", goos: "linux", xdg: "abs",
			dirs: []func(string, string) string{homeConfigDir}},
		{name: "linux XDG_CONFIG_HOME relative", goos: "linux", xdg: "relative-xdg",
			dirs: []func(string, string) string{homeConfigDir}, want: homeConfigDir},
		{name: "linux with only the darwin dir", goos: "linux", dirs: []func(string, string) string{darwinDir}},
		{name: "linux Claude is a file", goos: "linux", file: homeConfigDir},
		{name: "windows", goos: "windows", dirs: []func(string, string) string{darwinDir, homeConfigDir}},
		{name: "empty GOOS", goos: "", dirs: []func(string, string) string{darwinDir, homeConfigDir}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cwd := t.TempDir()
			t.Chdir(cwd)
			xdg := t.TempDir()
			vars := map[string]string{}
			switch tt.xdg {
			case "":
			case "abs":
				vars["XDG_CONFIG_HOME"] = xdg
			default:
				vars["XDG_CONFIG_HOME"] = tt.xdg
				if err := os.MkdirAll(filepath.Join(cwd, tt.xdg, "Claude"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			env := newEnv(t, vars, nil, &fakeRun{})
			env.Run = failRun(t) // nothing found on PATH: no Run at all
			env.GOOS = tt.goos
			for _, d := range tt.dirs {
				if err := os.MkdirAll(d(env.Home, xdg), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tt.file != nil {
				writeTestFile(t, tt.file(env.Home, xdg), "not a dir", 0o600)
			}

			got := Detect(context.Background(), env)

			if len(got) != 3 {
				t.Fatalf("Detect returned %d agents, want 3: %+v", len(got), got)
			}
			d := got[1]
			if d.ID != "claude-desktop" || d.Name != "Claude Desktop" {
				t.Fatalf("agent[1] = %q/%q, want claude-desktop/Claude Desktop", d.ID, d.Name)
			}
			if tt.want == nil {
				if d.Path != "" {
					t.Errorf("Claude Desktop Path = %q, want \"\" (not found)", d.Path)
				}
				return
			}
			wantPath := filepath.Join(tt.want(env.Home, xdg), desktopFile)
			if d.Path != wantPath {
				t.Errorf("Claude Desktop Path = %q, want %q", d.Path, wantPath)
			}
			if d.NoSkill != desktopNoSkill {
				t.Errorf("Claude Desktop NoSkill = %q, want %q", d.NoSkill, desktopNoSkill)
			}
			if d.Note != desktopNote {
				t.Errorf("Claude Desktop Note = %q, want %q", d.Note, desktopNote)
			}
			if d.NoMCP != "" {
				t.Errorf("Claude Desktop NoMCP = %q, want empty", d.NoMCP)
			}
			// Detection only looks; the config file is not created.
			assertNoFile(t, wantPath)
		})
	}
}

func TestDetectOnlyDesktopHasNoSkillAndNote(t *testing.T) {
	run := &fakeRun{replies: map[string]runReply{"--version": {out: "opencode v2.4.1\n"}}}
	env := newEnv(t, nil, map[string]string{"claude": claudePath, "opencode": opencodePath}, run)
	env.GOOS = "darwin"
	dir := filepath.Join(env.Home, "Library", "Application Support", "Claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	got := Detect(context.Background(), env)

	if len(got) != 3 {
		t.Fatalf("Detect returned %d agents, want 3: %+v", len(got), got)
	}
	wantIDs := []string{"claude", "claude-desktop", "opencode"}
	for i, a := range got {
		if a.ID != wantIDs[i] {
			t.Errorf("agent[%d].ID = %q, want %q", i, a.ID, wantIDs[i])
		}
	}
	for _, i := range []int{0, 2} {
		if got[i].NoSkill != "" || got[i].Note != "" {
			t.Errorf("%s NoSkill/Note = %q/%q, want both empty", got[i].ID, got[i].NoSkill, got[i].Note)
		}
	}
	if got[1].Path != filepath.Join(dir, desktopFile) {
		t.Errorf("Claude Desktop Path = %q, want %q", got[1].Path, filepath.Join(dir, desktopFile))
	}
	// Only opencode's version check runs; Claude Desktop runs nothing.
	want := []runCall{{name: opencodePath, args: []string{"--version"}}}
	if !callsEqual(run.calls, want) {
		t.Errorf("Run calls = %+v, want %+v", run.calls, want)
	}
}

// --- Install: Claude Desktop ----------------------------------------------

// assertDesktopSkillSkipped checks the Install result's skill step for Desktop.
func assertDesktopSkillSkipped(t *testing.T, env Env, res Result) {
	t.Helper()
	if res.SkillPath != "" || res.SkillErr != nil {
		t.Errorf("skill = path %q, err %v; want \"\", nil (Desktop skills come from claude.ai)", res.SkillPath, res.SkillErr)
	}
	assertNoSkillWritten(t, env)
}

func TestInstallDesktopWritesEntry(t *testing.T) {
	const escExe = `/opt/My "Tools"\bin/dash-clí`
	tests := []struct {
		name    string
		initial *string // nil: no config file
		mode    os.FileMode
		exe     string
		// others is the expected document apart from mcpServers["dash-api"].
		others string
		// outside, when set, is the exact expected file content with every
		// mcpServers["dash-api"] member removed (outsidePtr: which member).
		outside    *string
		outsidePtr string
		wantMode   os.FileMode
	}{
		{
			name: "(a) no file: created 0600", others: `{}`, wantMode: 0o600,
		},
		{
			name: "(b) app-shaped file: only dash-api replaced", initial: ptr(desktopApp), mode: 0o644,
			others: desktopAppWithout, outside: ptr(desktopAppWithout), outsidePtr: "/mcpServers/dash-api", wantMode: 0o644,
		},
		{
			name: "(d) empty file treated as {}", initial: ptr(""), mode: 0o640,
			others: `{}`, wantMode: 0o640,
		},
		{
			name: "(d) whitespace-only file treated as {}", initial: ptr(" \n\t\n"), mode: 0o600,
			others: `{}`, wantMode: 0o600,
		},
		{
			name: "(f) duplicate dash-api entries become one", mode: 0o600,
			initial: ptr(`{
  "mcpServers": {
    "dash-api": {"command": "/old/one", "args": ["mcp"]},
    "appolo": {"command": "/usr/local/bin/appolo", "args": []},
    "dash-api": {"command": "/old/two", "args": ["mcp"], "env": {"X": "1"}}
  }
}`),
			others:   `{"mcpServers": {"appolo": {"command": "/usr/local/bin/appolo", "args": []}}}`,
			wantMode: 0o600,
		},
		{
			name: "file without mcpServers: added", mode: 0o600,
			initial: ptr("{\n  \"globalShortcut\": \"Alt+Space\"\n}"),
			others:  `{"globalShortcut": "Alt+Space"}`,
			outside: ptr("{\n  \"globalShortcut\": \"Alt+Space\"\n}"), outsidePtr: "/mcpServers",
			wantMode: 0o600,
		},
		{
			name: "empty mcpServers: added", mode: 0o600,
			initial:  ptr(`{"mcpServers": {}, "globalShortcut": ""}`),
			others:   `{"mcpServers": {}, "globalShortcut": ""}`,
			wantMode: 0o600,
		},
		{
			name: "exe needing JSON escaping", mode: 0o600, exe: escExe,
			initial: ptr(desktopApp), others: desktopAppWithout,
			outside: ptr(desktopAppWithout), outsidePtr: "/mcpServers/dash-api", wantMode: 0o600,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cfg := desktopEnv(t)
			if tt.exe != "" {
				env.Exe = tt.exe
			}
			if tt.initial != nil {
				writeTestFile(t, cfg, *tt.initial, tt.mode)
			}

			res := Install(context.Background(), env, desktopAgent(cfg))

			if res.MCPErr != nil {
				t.Fatalf("MCPErr = %v, want nil", res.MCPErr)
			}
			if res.Failed() {
				t.Error("Failed() = true, want false")
			}
			got := readTestFile(t, cfg)
			assertDoc(t, got, wantDoc(t, tt.others, env.Exe))
			if n := bytes.Count(got, []byte(`"`+ServerName+`"`)); n != 1 {
				t.Errorf("file holds %d %q keys, want exactly 1:\n%s", n, ServerName, got)
			}
			if tt.outside != nil {
				if rest := without(t, got, tt.outsidePtr); string(rest) != *tt.outside {
					t.Errorf("bytes outside %s changed:\n got: %s\nwant: %s", tt.outsidePtr, rest, *tt.outside)
				}
			}
			assertMode(t, cfg, tt.wantMode)
			assertDesktopSkillSkipped(t, env, res)
			// No temp file is left next to the config.
			entries, err := os.ReadDir(filepath.Dir(cfg))
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Errorf("config dir holds %d entries, want only %s", len(entries), desktopFile)
			}
		})
	}
}

func TestInstallDesktopRejectsBadConfig(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "(c) invalid JSON", content: `{"mcpServers": {"dash-api": `},
		{name: "(c) JSONC trailing comma", content: "{\n  \"globalShortcut\": \"Alt+Space\",\n}"},
		{name: "(c) JSONC comment", content: "{\n  // mine\n  \"globalShortcut\": \"Alt+Space\"\n}"},
		{name: "(c) top-level array", content: `[{"mcpServers": {}}]`},
		{name: "(c) top-level string", content: `"mcpServers"`},
		{name: "(c) mcpServers is a string", content: `{"mcpServers": "dash-api"}`},
		{name: "(c) mcpServers is an array", content: `{"mcpServers": [{"dash-api": {}}]}`},
		{name: "(c) mcpServers is null", content: `{"mcpServers": null}`},
		{name: "(c) duplicate top-level mcpServers", content: `{
  "mcpServers": {"appolo": {"command": "/usr/local/bin/appolo", "args": []}},
  "globalShortcut": "Alt+Space",
  "mcpServers": {"other": {"command": "/usr/local/bin/other", "args": []}}
}`},
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cfg := desktopEnv(t)
			writeTestFile(t, cfg, tt.content, 0o600)
			if err := os.Chtimes(cfg, old, old); err != nil {
				t.Fatal(err)
			}

			res := Install(context.Background(), env, desktopAgent(cfg))

			if res.MCPErr == nil || !strings.Contains(res.MCPErr.Error(), cfg) {
				t.Errorf("MCPErr = %v, want an error naming %s", res.MCPErr, cfg)
			}
			if !res.Failed() {
				t.Error("Failed() = false, want true")
			}
			assertBytes(t, cfg, []byte(tt.content))
			info, err := os.Stat(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !info.ModTime().Equal(old) {
				t.Errorf("%s mtime = %v, want %v (file must not be rewritten)", cfg, info.ModTime(), old)
			}
			assertDesktopSkillSkipped(t, env, res)
		})
	}
}

func TestInstallDesktopDanglingSymlinkRefused(t *testing.T) {
	env, cfg := desktopEnv(t)
	target := filepath.Join(t.TempDir(), "elsewhere", desktopFile)
	if err := os.Symlink(target, cfg); err != nil {
		t.Fatal(err)
	}

	res := Install(context.Background(), env, desktopAgent(cfg))

	if res.MCPErr == nil {
		t.Fatal("MCPErr = nil, want an error for a dangling symlink at the config path")
	}
	assertNoFile(t, target)
	assertNoFile(t, filepath.Dir(target))
	info, err := os.Lstat(cfg)
	if err != nil {
		t.Fatalf("symlink %s is gone: %v", cfg, err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("%s is no longer a symlink (mode %v)", cfg, info.Mode())
	}
	if dest, err := os.Readlink(cfg); err != nil || dest != target {
		t.Errorf("Readlink(%s) = %q, %v; want %q", cfg, dest, err, target)
	}
	assertDesktopSkillSkipped(t, env, res)
}

func TestInstallDesktopReadOnlyFileKept(t *testing.T) {
	env, cfg := desktopEnv(t)
	writeTestFile(t, cfg, desktopApp, 0o400)

	res := Install(context.Background(), env, desktopAgent(cfg))

	if res.MCPErr == nil {
		t.Fatal("MCPErr = nil, want a read-only error")
	}
	msg := res.MCPErr.Error()
	for _, want := range []string{cfg, "read-only", `"mcpServers.dash-api"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("MCPErr = %q, want it to contain %q", msg, want)
		}
	}
	assertBytes(t, cfg, []byte(desktopApp))
	assertDesktopSkillSkipped(t, env, res)
}

func TestInstallDesktopRefusesRelativeExe(t *testing.T) {
	env, cfg := desktopEnv(t)
	env.Exe = "dash-cli"
	writeTestFile(t, cfg, desktopApp, 0o600)

	res := Install(context.Background(), env, desktopAgent(cfg))

	if res.MCPErr == nil || !strings.Contains(res.MCPErr.Error(), "not absolute") {
		t.Errorf("MCPErr = %v, want a not-absolute error", res.MCPErr)
	}
	assertBytes(t, cfg, []byte(desktopApp))
}

// --- Uninstall: Claude Desktop --------------------------------------------

// assertDesktopSkillKept checks the Uninstall result's skill step for Desktop:
// Claude Code's skill (which Desktop's Code tab may read) is not Desktop's.
func assertDesktopSkillKept(t *testing.T, env Env, res UninstallResult) {
	t.Helper()
	if res.SkillPath != "" || res.SkillRemoved || res.SkillErr != nil {
		t.Errorf("skill = path %q, removed %v, err %v; want \"\", false, nil", res.SkillPath, res.SkillRemoved, res.SkillErr)
	}
	assertBytes(t, claudeDefaultSkill(env.Home), []byte("claude skill"))
}

func TestUninstallDesktopRemovesEntry(t *testing.T) {
	tests := []struct {
		name    string
		initial string
		want    string
		mode    os.FileMode
	}{
		{name: "app-shaped file", initial: desktopApp, want: desktopAppWithout, mode: 0o644},
		{
			name: "duplicate entries", mode: 0o600,
			initial: `{
  "mcpServers": {
    "dash-api": {"command": "/old/one/dash-cli", "args": ["mcp"]},
    "appolo": {"command": "/usr/local/bin/appolo", "args": []},
    "dash-api": {"command": "/old/two/dash-cli", "args": ["mcp"]}
  }
}`,
			want: `{
  "mcpServers": {
    "appolo": {"command": "/usr/local/bin/appolo", "args": []}
  }
}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cfg := desktopEnv(t)
			writeTestFile(t, cfg, tt.initial, tt.mode)
			writeTestFile(t, claudeDefaultSkill(env.Home), "claude skill", 0o600)

			res := Uninstall(context.Background(), env, desktopAgent(cfg))

			if !res.MCPRemoved || res.MCPErr != nil {
				t.Fatalf("MCP = removed %v, err %v; want removed, nil", res.MCPRemoved, res.MCPErr)
			}
			if res.Failed() {
				t.Error("Failed() = true, want false")
			}
			got := readTestFile(t, cfg)
			if string(got) != tt.want {
				t.Errorf("%s:\n got: %s\nwant: %s", cfg, got, tt.want)
			}
			if !json.Valid(got) {
				t.Errorf("result is not valid JSON:\n%s", got)
			}
			assertMode(t, cfg, tt.mode)
			assertDesktopSkillKept(t, env, res)
		})
	}
}

func TestUninstallDesktopNothingToRemove(t *testing.T) {
	tests := []struct {
		name    string
		content *string // nil: no config file
	}{
		{name: "missing file"},
		{name: "no entry", content: ptr(desktopAppWithout)},
		{name: "no mcpServers", content: ptr(`{"globalShortcut": "Alt+Space"}`)},
		{name: "empty file", content: ptr("")},
		{name: "whitespace-only file", content: ptr(" \n\t\n")},
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cfg := desktopEnv(t)
			writeTestFile(t, claudeDefaultSkill(env.Home), "claude skill", 0o600)
			if tt.content != nil {
				writeTestFile(t, cfg, *tt.content, 0o600)
				if err := os.Chtimes(cfg, old, old); err != nil {
					t.Fatal(err)
				}
			}

			res := Uninstall(context.Background(), env, desktopAgent(cfg))

			if res.MCPRemoved || res.MCPErr != nil {
				t.Errorf("MCP = removed %v, err %v; want not removed, nil", res.MCPRemoved, res.MCPErr)
			}
			if res.Failed() {
				t.Error("Failed() = true, want false")
			}
			if tt.content == nil {
				assertNoFile(t, cfg)
			} else {
				assertBytes(t, cfg, []byte(*tt.content))
				info, err := os.Stat(cfg)
				if err != nil {
					t.Fatal(err)
				}
				if !info.ModTime().Equal(old) {
					t.Errorf("%s mtime = %v, want %v (file must not be rewritten)", cfg, info.ModTime(), old)
				}
			}
			assertDesktopSkillKept(t, env, res)
		})
	}
}

func TestUninstallDesktopRejectsBadConfig(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "invalid JSON", content: `{"mcpServers": {"dash-api": `},
		{name: "JSONC trailing comma", content: "{\n  \"mcpServers\": {\"dash-api\": {}},\n}"},
		{name: "top-level array", content: `[{"mcpServers": {"dash-api": {}}}]`},
		{name: "mcpServers is a string", content: `{"mcpServers": "dash-api"}`},
		{name: "duplicate top-level mcpServers", content: `{
  "mcpServers": {"dash-api": {"command": "/old/dash-cli", "args": ["mcp"]}},
  "mcpServers": {"other": {"command": "/usr/local/bin/other", "args": []}}
}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cfg := desktopEnv(t)
			writeTestFile(t, cfg, tt.content, 0o600)
			writeTestFile(t, claudeDefaultSkill(env.Home), "claude skill", 0o600)

			res := Uninstall(context.Background(), env, desktopAgent(cfg))

			if res.MCPErr == nil || !strings.Contains(res.MCPErr.Error(), cfg) {
				t.Errorf("MCPErr = %v, want an error naming %s", res.MCPErr, cfg)
			}
			if res.MCPRemoved {
				t.Error("MCPRemoved = true, want false")
			}
			assertBytes(t, cfg, []byte(tt.content))
			assertDesktopSkillKept(t, env, res)
		})
	}
}

func TestUninstallDesktopReadOnlyFileKept(t *testing.T) {
	env, cfg := desktopEnv(t)
	writeTestFile(t, cfg, desktopApp, 0o400)
	writeTestFile(t, claudeDefaultSkill(env.Home), "claude skill", 0o600)

	res := Uninstall(context.Background(), env, desktopAgent(cfg))

	if res.MCPErr == nil || res.MCPRemoved {
		t.Fatalf("MCP = removed %v, err %v; want false and a read-only error", res.MCPRemoved, res.MCPErr)
	}
	msg := res.MCPErr.Error()
	for _, want := range []string{cfg, "read-only", "mcpServers.dash-api"} {
		if !strings.Contains(msg, want) {
			t.Errorf("MCPErr = %q, want it to contain %q", msg, want)
		}
	}
	assertBytes(t, cfg, []byte(desktopApp))
	assertDesktopSkillKept(t, env, res)
}

// unchangedSince is the guard against Claude Desktop rewriting its config
// between dash-cli's read and its write.
func TestUnchangedSince(t *testing.T) {
	path := filepath.Join(t.TempDir(), desktopConfigFile)
	writeTestFile(t, path, "{}", 0o600)

	if err := unchangedSince(path, []byte("{}")); err != nil {
		t.Errorf("same bytes: error = %v, want nil", err)
	}
	err := unchangedSince(path, []byte(`{"a":1}`))
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "quit Claude Desktop") {
		t.Errorf("changed bytes: error = %v, want one naming the file and asking to quit Claude Desktop", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := unchangedSince(path, []byte("{}")); err == nil {
		t.Error("removed file: error = nil, want one")
	}
}

// Uninstall must not report success while dash-api entries are left.
func TestUninstallDesktopTooManyDuplicates(t *testing.T) {
	env, cfg := desktopEnv(t)
	var b strings.Builder
	b.WriteString(`{"mcpServers": {`)
	for i := range maxDuplicates + 1 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`"dash-api": {"command": "/x/dash-cli", "args": ["mcp"]}`)
	}
	b.WriteString("}}")
	writeTestFile(t, cfg, b.String(), 0o600)

	res := Uninstall(context.Background(), env, desktopAgent(cfg))

	if res.MCPErr == nil || res.MCPRemoved {
		t.Errorf("MCPRemoved, MCPErr = %v, %v; want false and an error", res.MCPRemoved, res.MCPErr)
	}
	assertBytes(t, cfg, []byte(b.String()))
}
