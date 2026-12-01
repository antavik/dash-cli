package install

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antavik/dash-cli/src/skills"
)

// TestMain isolates the package from the real machine: PATH holds nothing, and
// HOME, CLAUDE_CONFIG_DIR and XDG_CONFIG_HOME point at throwaway directories, so
// a bug can never run the real claude/opencode or touch real agent config.
func TestMain(m *testing.M) {
	os.Exit(runIsolated(m))
}

func runIsolated(m *testing.M) int {
	var dirs []string
	defer func() {
		for _, d := range dirs {
			_ = os.RemoveAll(d)
		}
	}()
	for _, key := range []string{"PATH", "HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME"} {
		d, err := os.MkdirTemp("", "install-test-"+strings.ToLower(key)+"-")
		if err != nil {
			panic(err)
		}
		dirs = append(dirs, d)
		if err := os.Setenv(key, d); err != nil {
			panic(err)
		}
	}
	return m.Run()
}

const (
	testExe      = "/opt/homebrew/bin/dash-cli"
	claudePath   = "/fake/bin/claude"
	opencodePath = "/fake/bin/opencode"
)

var (
	claudeAgent   = Agent{ID: "claude", Name: "Claude Code", Path: claudePath}
	opencodeAgent = Agent{ID: "opencode", Name: "opencode", Path: opencodePath}
)

type runCall struct {
	name string
	args []string
}

type runReply struct {
	out string
	err error
}

// fakeRun records every Run call and answers from replies, keyed by the
// sub-command: "--version" for a one-arg call, else args[1] ("remove",
// "add-json", "add"). Unscripted calls succeed with no output.
type fakeRun struct {
	replies map[string]runReply
	calls   []runCall
}

func (f *fakeRun) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, runCall{name: name, args: slices.Clone(args)})
	key := ""
	switch {
	case len(args) == 1:
		key = args[0]
	case len(args) >= 2:
		key = args[1]
	}
	r := f.replies[key]
	return []byte(r.out), r.err
}

func newEnv(t *testing.T, vars, bins map[string]string, run *fakeRun) Env {
	t.Helper()
	return Env{
		Home:   t.TempDir(),
		Getenv: func(k string) string { return vars[k] },
		LookPath: func(name string) (string, error) {
			if p, ok := bins[name]; ok {
				return p, nil
			}
			return "", errors.New("executable file not found in $PATH")
		},
		Run: run.run,
		Exe: testExe,
	}
}

func skillFile(dir string) string {
	return filepath.Join(dir, "skills", SkillName, "SKILL.md")
}

func claudeDefaultSkill(home string) string {
	return skillFile(filepath.Join(home, ".claude"))
}

func opencodeDefaultSkill(home string) string {
	return skillFile(filepath.Join(home, ".config", "opencode"))
}

func assertSkillWritten(t *testing.T, path string) {
	t.Helper()
	got, err := os.ReadFile(path) //nolint:gosec // G304: paths are skill paths chosen by the test
	if err != nil {
		t.Fatalf("read SKILL.md at %s: %v", path, err)
	}
	if string(got) != skills.SKILL {
		t.Errorf("SKILL.md at %s does not match skills.SKILL (got %d bytes, want %d)", path, len(got), len(skills.SKILL))
	}
}

func assertNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s exists (Lstat err = %v), want it not written", path, err)
	}
}

// --- Detect ---------------------------------------------------------------

func TestDetectReturnsBothAgentsInOrder(t *testing.T) {
	tests := []struct {
		name         string
		bins         map[string]string
		wantClaude   string
		wantOpencode string
	}{
		{"both found", map[string]string{"claude": claudePath, "opencode": opencodePath}, claudePath, opencodePath},
		{"none found", map[string]string{}, "", ""},
		{"only claude", map[string]string{"claude": claudePath}, claudePath, ""},
		{"only opencode", map[string]string{"opencode": opencodePath}, "", opencodePath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := &fakeRun{replies: map[string]runReply{"--version": {out: "opencode v2.4.1\n"}}}
			env := newEnv(t, nil, tt.bins, run)

			got := Detect(context.Background(), env)

			if len(got) != 3 {
				t.Fatalf("Detect returned %d agents, want 3: %+v", len(got), got)
			}
			if got[0].ID != "claude" || got[0].Name != "Claude Code" {
				t.Errorf("agent[0] = %q/%q, want claude/Claude Code", got[0].ID, got[0].Name)
			}
			if got[1].ID != "claude-desktop" || got[1].Name != "Claude Desktop" {
				t.Errorf("agent[1] = %q/%q, want claude-desktop/Claude Desktop", got[1].ID, got[1].Name)
			}
			if got[2].ID != "opencode" || got[2].Name != "opencode" {
				t.Errorf("agent[2] = %q/%q, want opencode/opencode", got[2].ID, got[2].Name)
			}
			if got[0].Path != tt.wantClaude {
				t.Errorf("claude Path = %q, want %q", got[0].Path, tt.wantClaude)
			}
			// GOOS is unset in newEnv, so Claude Desktop is never found.
			if got[1].Path != "" {
				t.Errorf("Claude Desktop Path = %q, want \"\" with GOOS unset", got[1].Path)
			}
			if got[2].Path != tt.wantOpencode {
				t.Errorf("opencode Path = %q, want %q", got[2].Path, tt.wantOpencode)
			}
			if got[0].NoMCP != "" {
				t.Errorf("claude NoMCP = %q, want empty", got[0].NoMCP)
			}
			for _, c := range run.calls {
				if c.name == claudePath {
					t.Errorf("Detect ran claude: %v", c.args)
				}
			}
			if tt.wantOpencode == "" && len(run.calls) != 0 {
				t.Errorf("Detect ran %v with opencode not found, want no Run", run.calls)
			}
		})
	}
}

func TestDetectOpencodeVersion(t *testing.T) {
	tests := []struct {
		name        string
		reply       runReply
		wantNoMCP   bool
		wantContain string
	}{
		{name: "v2 prefixed", reply: runReply{out: "opencode v2.4.1\n"}},
		{name: "v2 bare", reply: runReply{out: "2.0.0\n"}},
		{name: "v3", reply: runReply{out: "3.1.0"}},
		{name: "v1", reply: runReply{out: "1.0.5\n"}, wantNoMCP: true, wantContain: "1.0.5"},
		{name: "garbage", reply: runReply{out: "something went wrong\n"}, wantNoMCP: true, wantContain: "version unknown"},
		{name: "run error", reply: runReply{out: "2.4.1", err: errors.New("exit status 1")}, wantNoMCP: true, wantContain: "version unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := &fakeRun{replies: map[string]runReply{"--version": tt.reply}}
			env := newEnv(t, nil, map[string]string{"claude": claudePath, "opencode": opencodePath}, run)

			got := Detect(context.Background(), env)
			if len(got) != 3 {
				t.Fatalf("Detect returned %d agents, want 3", len(got))
			}
			oc := got[2]

			if tt.wantNoMCP {
				if !strings.Contains(oc.NoMCP, tt.wantContain) {
					t.Errorf("opencode NoMCP = %q, want it to contain %q", oc.NoMCP, tt.wantContain)
				}
			} else if oc.NoMCP != "" {
				t.Errorf("opencode NoMCP = %q, want empty", oc.NoMCP)
			}
			if got[0].NoMCP != "" {
				t.Errorf("claude NoMCP = %q, want empty", got[0].NoMCP)
			}

			want := []runCall{{name: opencodePath, args: []string{"--version"}}}
			if !callsEqual(run.calls, want) {
				t.Errorf("Run calls = %+v, want %+v (claude must never run)", run.calls, want)
			}
		})
	}
}

func callsEqual(a, b []runCall) bool {
	return slices.EqualFunc(a, b, func(x, y runCall) bool {
		return x.name == y.name && slices.Equal(x.args, y.args)
	})
}

// --- Install: Claude MCP --------------------------------------------------

// addJSONArg checks the add-json call's fixed args and returns its JSON.
func addJSONArg(t *testing.T, c runCall) string {
	t.Helper()
	if c.name != claudePath {
		t.Errorf("add-json Run name = %q, want %q", c.name, claudePath)
	}
	wantPrefix := []string{"mcp", "add-json", "-s", "user", ServerName}
	if len(c.args) != len(wantPrefix)+1 || !slices.Equal(c.args[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("add-json args = %q, want %q + <json>", c.args, wantPrefix)
	}
	return c.args[len(wantPrefix)]
}

func assertServerJSON(t *testing.T, raw, wantCommand string) {
	t.Helper()
	var got struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("add-json payload %q is not JSON: %v", raw, err)
	}
	if got.Type != "stdio" || got.Command != wantCommand || !slices.Equal(got.Args, []string{"mcp"}) {
		t.Errorf("add-json payload = %+v, want type=stdio command=%q args=[mcp]", got, wantCommand)
	}
}

func TestInstallClaudeRegistersServer(t *testing.T) {
	tests := []struct {
		name      string
		removeErr error
	}{
		{name: "remove succeeds", removeErr: nil},
		{name: "remove failure is ignored", removeErr: errors.New("exit status 1")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := &fakeRun{replies: map[string]runReply{
				"remove": {out: "No MCP server found\n", err: tt.removeErr},
			}}
			env := newEnv(t, nil, nil, run)

			res := Install(context.Background(), env, claudeAgent)

			if res.MCPErr != nil {
				t.Errorf("MCPErr = %v, want nil", res.MCPErr)
			}
			if res.SkillErr != nil {
				t.Errorf("SkillErr = %v, want nil", res.SkillErr)
			}
			if res.Failed() {
				t.Error("Failed() = true, want false")
			}
			if len(run.calls) != 2 {
				t.Fatalf("Run calls = %+v, want exactly remove then add-json", run.calls)
			}
			wantRemove := runCall{name: claudePath, args: []string{"mcp", "remove", "-s", "user", ServerName}}
			if !callsEqual(run.calls[:1], []runCall{wantRemove}) {
				t.Errorf("first Run = %+v, want %+v", run.calls[0], wantRemove)
			}
			assertServerJSON(t, addJSONArg(t, run.calls[1]), testExe)
			assertSkillWritten(t, claudeDefaultSkill(env.Home))
		})
	}
}

func TestInstallClaudeAddJSONFailure(t *testing.T) {
	// A single quote in the path exercises the POSIX quoting of the hint.
	const quotedExe = "/opt/it's/dash-cli"
	addErr := errors.New("exit status 1")

	tests := []struct {
		name        string
		removeErr   error
		wantRemoved bool
	}{
		{name: "after successful remove", removeErr: nil, wantRemoved: true},
		{name: "after failed remove", removeErr: errors.New("exit status 1"), wantRemoved: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := &fakeRun{replies: map[string]runReply{
				"remove":   {err: tt.removeErr},
				"add-json": {out: "boom\n", err: addErr},
			}}
			env := newEnv(t, nil, nil, run)
			env.Exe = quotedExe

			res := Install(context.Background(), env, claudeAgent)

			if res.MCPErr == nil {
				t.Fatal("MCPErr = nil, want add-json failure")
			}
			if !errors.Is(res.MCPErr, addErr) {
				t.Errorf("MCPErr = %v, want it to wrap the add-json error", res.MCPErr)
			}
			if !res.Failed() {
				t.Error("Failed() = false, want true")
			}
			if len(run.calls) != 2 {
				t.Fatalf("Run calls = %+v, want remove then add-json", run.calls)
			}
			payload := addJSONArg(t, run.calls[1])
			assertServerJSON(t, payload, quotedExe)

			msg := res.MCPErr.Error()
			hint := `claude mcp add-json -s user dash-api '` + strings.ReplaceAll(payload, `'`, `'\''`) + `'`
			if tt.wantRemoved {
				if !strings.Contains(msg, "was removed") {
					t.Errorf("MCPErr = %q, want it to say the entry was removed", msg)
				}
				if !strings.Contains(msg, hint) {
					t.Errorf("MCPErr = %q, want it to contain the re-add command %q", msg, hint)
				}
			} else if strings.Contains(msg, "was removed") {
				t.Errorf("MCPErr = %q, must not claim removal when remove failed", msg)
			}

			// The skill step is independent of the MCP step.
			if res.SkillErr != nil {
				t.Errorf("SkillErr = %v, want nil", res.SkillErr)
			}
			assertSkillWritten(t, claudeDefaultSkill(env.Home))
		})
	}
}

// --- Install: opencode MCP ------------------------------------------------

func TestInstallOpencodeRegistersServer(t *testing.T) {
	run := &fakeRun{}
	env := newEnv(t, nil, nil, run)

	res := Install(context.Background(), env, opencodeAgent)

	if res.MCPErr != nil || res.SkillErr != nil {
		t.Fatalf("Install errors = %v / %v, want nil", res.MCPErr, res.SkillErr)
	}
	want := []runCall{{
		name: opencodePath,
		args: []string{"mcp", "add", ServerName, "--global", "--", testExe, "mcp"},
	}}
	if !callsEqual(run.calls, want) {
		t.Errorf("Run calls = %+v, want %+v", run.calls, want)
	}
	assertSkillWritten(t, opencodeDefaultSkill(env.Home))
}

func TestInstallOpencodeMCPFailureStillWritesSkill(t *testing.T) {
	addErr := errors.New("exit status 2")
	run := &fakeRun{replies: map[string]runReply{"add": {out: "unknown command\n", err: addErr}}}
	env := newEnv(t, nil, nil, run)

	res := Install(context.Background(), env, opencodeAgent)

	if !errors.Is(res.MCPErr, addErr) {
		t.Errorf("MCPErr = %v, want it to wrap %v", res.MCPErr, addErr)
	}
	if res.SkillErr != nil {
		t.Errorf("SkillErr = %v, want nil", res.SkillErr)
	}
	if !res.Failed() {
		t.Error("Failed() = false, want true")
	}
	assertSkillWritten(t, opencodeDefaultSkill(env.Home))
}

func TestInstallOpencodeNoMCPSkipsServer(t *testing.T) {
	run := &fakeRun{}
	env := newEnv(t, nil, nil, run)
	a := opencodeAgent
	a.NoMCP = "MCP needs opencode v2, found 1.0.5"

	res := Install(context.Background(), env, a)

	if len(run.calls) != 0 {
		t.Errorf("Run calls = %+v, want none when NoMCP is set", run.calls)
	}
	if res.MCPErr != nil {
		t.Errorf("MCPErr = %v, want nil when NoMCP is set", res.MCPErr)
	}
	if res.SkillErr != nil {
		t.Errorf("SkillErr = %v, want nil", res.SkillErr)
	}
	assertSkillWritten(t, opencodeDefaultSkill(env.Home))
}

// --- Install: skill paths -------------------------------------------------

func TestInstallSkillPath(t *testing.T) {
	tests := []struct {
		name  string
		agent Agent
		key   string
		// value returns the env var value; abs is a fresh temp dir.
		value func(abs string) string
		// want returns the expected SKILL.md path.
		want func(home, abs string) string
	}{
		{
			name: "claude CLAUDE_CONFIG_DIR absolute", agent: claudeAgent, key: "CLAUDE_CONFIG_DIR",
			value: func(abs string) string { return abs },
			want:  func(_, abs string) string { return skillFile(abs) },
		},
		{
			name: "claude CLAUDE_CONFIG_DIR empty", agent: claudeAgent, key: "CLAUDE_CONFIG_DIR",
			value: func(string) string { return "" },
			want:  func(home, _ string) string { return claudeDefaultSkill(home) },
		},
		{
			name: "opencode XDG_CONFIG_HOME absolute", agent: opencodeAgent, key: "XDG_CONFIG_HOME",
			value: func(abs string) string { return abs },
			want:  func(_, abs string) string { return skillFile(filepath.Join(abs, "opencode")) },
		},
		{
			name: "opencode XDG_CONFIG_HOME empty", agent: opencodeAgent, key: "XDG_CONFIG_HOME",
			value: func(string) string { return "" },
			want:  func(home, _ string) string { return opencodeDefaultSkill(home) },
		},
		{
			name: "opencode XDG_CONFIG_HOME relative", agent: opencodeAgent, key: "XDG_CONFIG_HOME",
			value: func(string) string { return "relative-xdg" },
			want:  func(home, _ string) string { return opencodeDefaultSkill(home) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A relative value must never be resolved against the cwd.
			cwd := t.TempDir()
			t.Chdir(cwd)
			abs := t.TempDir()
			env := newEnv(t, map[string]string{tt.key: tt.value(abs)}, nil, &fakeRun{})

			res := Install(context.Background(), env, tt.agent)

			if res.SkillErr != nil {
				t.Fatalf("SkillErr = %v, want nil", res.SkillErr)
			}
			want := tt.want(env.Home, abs)
			if res.SkillPath != want {
				t.Errorf("SkillPath = %q, want %q", res.SkillPath, want)
			}
			assertSkillWritten(t, want)
			assertNoFile(t, filepath.Join(cwd, "relative-xdg"))
		})
	}
}

func TestInstallClaudeRelativeConfigDirFails(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	env := newEnv(t, map[string]string{"CLAUDE_CONFIG_DIR": "relative-claude"}, nil, &fakeRun{})

	res := Install(context.Background(), env, claudeAgent)

	if res.SkillErr == nil {
		t.Fatal("SkillErr = nil, want an error for a relative CLAUDE_CONFIG_DIR")
	}
	if !strings.Contains(res.SkillErr.Error(), "CLAUDE_CONFIG_DIR") || !strings.Contains(res.SkillErr.Error(), "absolute") {
		t.Errorf("SkillErr = %q, want it to say CLAUDE_CONFIG_DIR must be absolute", res.SkillErr)
	}
	if !res.Failed() {
		t.Error("Failed() = false, want true")
	}
	assertNoFile(t, filepath.Join(cwd, "relative-claude"))
	assertNoFile(t, claudeDefaultSkill(env.Home))
}

func TestInstallSkillOverwritesExisting(t *testing.T) {
	env := newEnv(t, nil, nil, &fakeRun{})
	path := claudeDefaultSkill(env.Home)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("stale skill"), 0o600); err != nil {
		t.Fatal(err)
	}

	res := Install(context.Background(), env, claudeAgent)

	if res.SkillErr != nil {
		t.Fatalf("SkillErr = %v, want nil", res.SkillErr)
	}
	assertSkillWritten(t, path)
}

func TestInstallSkillUnwritable(t *testing.T) {
	tests := []struct {
		name    string
		agent   Agent
		blocker string // a regular file where a directory must be created
	}{
		{name: "claude", agent: claudeAgent, blocker: ".claude"},
		{name: "opencode", agent: opencodeAgent, blocker: ".config"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := &fakeRun{}
			env := newEnv(t, nil, nil, run)
			if err := os.WriteFile(filepath.Join(env.Home, tt.blocker), []byte("not a dir"), 0o600); err != nil {
				t.Fatal(err)
			}

			res := Install(context.Background(), env, tt.agent)

			if res.SkillErr == nil {
				t.Error("SkillErr = nil, want an error when the skill dir can't be created")
			}
			if res.MCPErr != nil {
				t.Errorf("MCPErr = %v, want nil (MCP step is independent)", res.MCPErr)
			}
			if !res.Failed() {
				t.Error("Failed() = false, want true")
			}
		})
	}
}

// --- Install: not found and cancelled -------------------------------------

func TestInstallAgentNotFound(t *testing.T) {
	for _, a := range []Agent{
		{ID: "claude", Name: "Claude Code"},
		{ID: "opencode", Name: "opencode"},
	} {
		t.Run(a.ID, func(t *testing.T) {
			run := &fakeRun{}
			env := newEnv(t, nil, nil, run)

			res := Install(context.Background(), env, a)

			if !res.Failed() {
				t.Error("Failed() = false, want true for an agent that isn't installed")
			}
			for name, err := range map[string]error{"MCPErr": res.MCPErr, "SkillErr": res.SkillErr} {
				if err == nil || !strings.Contains(err.Error(), "not found") {
					t.Errorf("%s = %v, want a \"not found\" error", name, err)
				}
			}
			if len(run.calls) != 0 {
				t.Errorf("Run calls = %+v, want none", run.calls)
			}
			assertNoFile(t, claudeDefaultSkill(env.Home))
			assertNoFile(t, opencodeDefaultSkill(env.Home))
		})
	}
}

func TestInstallCancelledContext(t *testing.T) {
	for _, a := range []Agent{claudeAgent, opencodeAgent} {
		t.Run(a.ID, func(t *testing.T) {
			run := &fakeRun{}
			env := newEnv(t, nil, nil, run)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			res := Install(ctx, env, a)

			if !errors.Is(res.MCPErr, context.Canceled) {
				t.Errorf("MCPErr = %v, want it to wrap context.Canceled", res.MCPErr)
			}
			if !errors.Is(res.SkillErr, context.Canceled) {
				t.Errorf("SkillErr = %v, want it to wrap context.Canceled", res.SkillErr)
			}
			if !res.Failed() {
				t.Error("Failed() = false, want true")
			}
			if len(run.calls) != 0 {
				t.Errorf("Run calls = %+v, want none with a cancelled context", run.calls)
			}
			assertNoFile(t, claudeDefaultSkill(env.Home))
			assertNoFile(t, opencodeDefaultSkill(env.Home))
		})
	}
}

func TestResultFailed(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name string
		res  Result
		want bool
	}{
		{"no errors", Result{}, false},
		{"MCP error", Result{MCPErr: boom}, true},
		{"skill error", Result{SkillErr: boom}, true},
		{"both errors", Result{MCPErr: boom, SkillErr: boom}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.res.Failed(); got != tt.want {
				t.Errorf("Failed() = %v, want %v", got, tt.want)
			}
		})
	}
}

// --- ExePath --------------------------------------------------------------

// The ExePath fixtures live in testdata (not t.TempDir) because the temp dir
// is under /tmp on Linux, which ExePath rejects by design.
// testdata/exepath/link/dash-cli is a symlink to ../real/dash-cli.
func exeFixture(t *testing.T, rel string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("testdata", "exepath", rel, "dash-cli"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture %s: %v", p, err)
	}
	return p
}

func lookPathReturning(p string, err error) func(string) (string, error) {
	return func(name string) (string, error) {
		if name != "dash-cli" {
			return "", errors.New("unexpected lookup of " + name)
		}
		return p, err
	}
}

func TestExePathPicksInstalledPath(t *testing.T) {
	realExe := exeFixture(t, "real")
	link := exeFixture(t, "link")
	other := exeFixture(t, "other")

	tests := []struct {
		name       string
		executable string
		lookPath   func(string) (string, error)
		want       string
	}{
		{
			name:       "PATH entry is the same file: keep the symlink path",
			executable: realExe,
			lookPath:   lookPathReturning(link, nil),
			want:       link,
		},
		{
			name:       "PATH entry is a different file",
			executable: realExe,
			lookPath:   lookPathReturning(other, nil),
			want:       realExe,
		},
		{
			name:       "PATH entry does not exist",
			executable: realExe,
			lookPath:   lookPathReturning(filepath.Join(filepath.Dir(other), "missing"), nil),
			want:       realExe,
		},
		{
			name:       "not on PATH",
			executable: realExe,
			lookPath:   lookPathReturning("", errors.New("not found")),
			want:       realExe,
		},
		{
			name:       "executable missing on disk is returned as is",
			executable: testExe,
			lookPath:   lookPathReturning("", errors.New("not found")),
			want:       testExe,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExePath(tt.executable, tt.lookPath, t.TempDir())
			if err != nil {
				t.Fatalf("ExePath error = %v, want nil", err)
			}
			if got != tt.want {
				t.Errorf("ExePath = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExePathRejectsTemporaryPaths(t *testing.T) {
	notFound := lookPathReturning("", errors.New("not found"))

	// A real binary inside the temp dir, reached through the real path while
	// the temp dir is given as a symlink (and vice versa via the plain case).
	realTmp := t.TempDir()
	inTmp := filepath.Join(realTmp, "dash-cli")
	if err := os.WriteFile(inTmp, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkTmp := filepath.Join(t.TempDir(), "tmp-link")
	if err := os.Symlink(realTmp, linkTmp); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		executable string
		tempDir    string
	}{
		{name: "inside tempDir", executable: inTmp, tempDir: realTmp},
		{name: "inside symlinked tempDir", executable: inTmp, tempDir: linkTmp},
		{name: "executable via symlinked tempDir", executable: filepath.Join(linkTmp, "dash-cli"), tempDir: realTmp},
		{name: "under /tmp", executable: "/tmp/dash-cli-test-x/dash-cli", tempDir: t.TempDir()},
		{name: "under /private/tmp", executable: "/private/tmp/dash-cli-test-x/dash-cli", tempDir: t.TempDir()},
		{name: "go build cache", executable: "/opt/cache/go-build4242/b001/exe/dash-cli", tempDir: t.TempDir()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExePath(tt.executable, notFound, tt.tempDir)
			if err == nil {
				t.Fatalf("ExePath(%q) = %q, nil; want a temporary-path error", tt.executable, got)
			}
			if !strings.Contains(err.Error(), "temporary path") || !strings.Contains(err.Error(), "go run") {
				t.Errorf("error = %q, want it to mention the temporary path and go run", err)
			}
		})
	}
}

// --- execRun and OSEnv ----------------------------------------------------

// execRun is only exercised with harmless system binaries, never an agent CLI.
func TestExecRun(t *testing.T) {
	home := t.TempDir()
	run := execRun(home)

	t.Run("success", func(t *testing.T) {
		if _, err := run(context.Background(), "/usr/bin/true"); err != nil {
			t.Errorf("run(true) error = %v, want nil", err)
		}
	})

	t.Run("failure", func(t *testing.T) {
		_, err := run(context.Background(), "/usr/bin/false")
		if err == nil {
			t.Fatal("run(false) error = nil, want an error")
		}
		if !strings.Contains(err.Error(), "false") {
			t.Errorf("error = %q, want it to name the command", err)
		}
	})

	t.Run("failure includes output", func(t *testing.T) {
		out, err := run(context.Background(), "/bin/sh", "-c", "echo boom >&2; exit 3")
		if err == nil {
			t.Fatal("error = nil, want exit status 3")
		}
		if !strings.Contains(string(out), "boom") {
			t.Errorf("output = %q, want the combined output", out)
		}
		if !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "sh") {
			t.Errorf("error = %q, want the command name and its output", err)
		}
	})

	t.Run("runs in home", func(t *testing.T) {
		out, err := run(context.Background(), "/bin/pwd", "-P")
		if err != nil {
			t.Fatalf("run(pwd) error = %v", err)
		}
		want, err := filepath.EvalSymlinks(home)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(out)); got != want {
			t.Errorf("working dir = %q, want %q", got, want)
		}
	})

	t.Run("deadline is honored", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := run(ctx, "/bin/sleep", "30")
		if err == nil {
			t.Fatal("error = nil, want the deadline to stop sleep")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error = %v, want it to wrap context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(start); elapsed > 10*time.Second {
			t.Errorf("run took %v, want it stopped near the 100ms deadline", elapsed)
		}
	})
}

func TestOSEnv(t *testing.T) {
	env, err := OSEnv()
	if err != nil {
		t.Fatalf("OSEnv error = %v", err)
	}
	// TestMain points HOME at a temp dir.
	if env.Home != os.Getenv("HOME") {
		t.Errorf("Home = %q, want $HOME %q", env.Home, os.Getenv("HOME"))
	}
	if env.Exe != "" {
		t.Errorf("Exe = %q, want empty (the caller sets it from ExePath)", env.Exe)
	}
	if got := env.Getenv("XDG_CONFIG_HOME"); got != os.Getenv("XDG_CONFIG_HOME") {
		t.Errorf("Getenv(XDG_CONFIG_HOME) = %q, want %q", got, os.Getenv("XDG_CONFIG_HOME"))
	}
	// TestMain empties PATH, so nothing resolves.
	if p, err := env.LookPath("claude"); err == nil {
		t.Errorf("LookPath(claude) = %q, want an error with the isolated PATH", p)
	}
	if env.Run == nil {
		t.Error("Run = nil, want the exec runner")
	}
	if env.GOOS != runtime.GOOS {
		t.Errorf("GOOS = %q, want runtime.GOOS %q", env.GOOS, runtime.GOOS)
	}
}

func TestExePathAbsoluteAndNotTemporary(t *testing.T) {
	notFound := lookPathReturning("", errors.New("not found"))
	if got, err := ExePath("dash-cli", notFound, t.TempDir()); err == nil {
		t.Errorf("ExePath(relative) = %q, nil; want an error", got)
	}
	// Only a go-build<N> directory is Go's build cache.
	const p = "/opt/src/go-builder/dash-cli"
	if got, err := ExePath(p, notFound, t.TempDir()); err != nil || got != p {
		t.Errorf("ExePath(%q) = %q, %v; want it unchanged", p, got, err)
	}
}

func TestInstallRefusesRelativeExe(t *testing.T) {
	run := &fakeRun{}
	env := newEnv(t, nil, nil, run)
	env.Exe = "dash-cli"

	res := Install(context.Background(), env, opencodeAgent)

	if res.MCPErr == nil || !strings.Contains(res.MCPErr.Error(), "not absolute") {
		t.Errorf("MCPErr = %v, want a not-absolute error", res.MCPErr)
	}
	if len(run.calls) != 0 {
		t.Errorf("Run calls = %+v, want none", run.calls)
	}
}
