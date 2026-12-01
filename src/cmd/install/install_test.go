package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	inst "github.com/antavik/dash-cli/src/internal/install"
	"github.com/antavik/dash-cli/src/skills"
)

// testExe is the dash-cli path the exePath seam reports in tests.
const testExe = "/opt/homebrew/bin/dash-cli"

// TestMain isolates the package from the real machine before any test runs:
// PATH holds nothing, HOME, CLAUDE_CONFIG_DIR and XDG_CONFIG_HOME point at
// throwaway directories, and the newEnv seam panics on any LookPath or Run,
// so a test that forgets to install a fake can never run the real claude or
// opencode or touch real agent config. Tests that swap newEnv or exePath do
// not run in parallel.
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
		d, err := os.MkdirTemp("", "cmd-install-test-"+strings.ToLower(key)+"-")
		if err != nil {
			panic(err)
		}
		dirs = append(dirs, d)
		if err := os.Setenv(key, d); err != nil {
			panic(err)
		}
	}
	home := os.Getenv("HOME")
	newEnv = func() (inst.Env, error) {
		return inst.Env{
			Home:   home,
			Getenv: func(string) string { return "" },
			LookPath: func(string) (string, error) {
				panic("test must set newEnv")
			},
			Run: func(context.Context, string, ...string) ([]byte, error) {
				panic("test must set newEnv")
			},
		}, nil
	}
	exePath = func() (string, error) { return testExe, nil }
	return m.Run()
}

// fake is a machine with some agents on PATH. Its Run records every call
// and answers "opencode --version" with version; fail maps
// "<binary> <args[1]>", e.g. "claude add-json", to the error that call
// returns.
type fake struct {
	home    string
	paths   map[string]string // binary name -> path on the fake PATH
	version string
	fail    map[string]error
	goos    string            // Env.GOOS; "" finds no Claude Desktop
	vars    map[string]string // Env.Getenv; unset keys are ""

	mu      sync.Mutex
	runs    []runCall
	lookups []string
}

type runCall struct {
	name        string
	args        []string
	deadline    time.Time
	hasDeadline bool
}

// newFake returns a fake with the named binaries ("claude", "opencode") on
// PATH under /fake/bin, opencode at v2.4.1 and a temporary home.
func newFake(t *testing.T, found ...string) *fake {
	t.Helper()
	f := &fake{
		home:    t.TempDir(),
		paths:   map[string]string{},
		version: "opencode v2.4.1",
		fail:    map[string]error{},
	}
	for _, name := range found {
		f.paths[name] = "/fake/bin/" + name
	}
	return f
}

func (f *fake) env() inst.Env {
	return inst.Env{
		Home:     f.home,
		Getenv:   func(k string) string { return f.vars[k] },
		LookPath: f.lookPath,
		Run:      f.run,
		GOOS:     f.goos,
	}
}

// addDesktop makes f a darwin machine with Claude Desktop installed: its
// config directory exists under the fake home, its config file does not yet.
func (f *fake) addDesktop(t *testing.T) {
	t.Helper()
	f.goos = "darwin"
	if err := os.MkdirAll(filepath.Dir(f.desktopJSON()), 0o750); err != nil {
		t.Fatal(err)
	}
}

// desktopJSON is Claude Desktop's config file under the fake home.
func (f *fake) desktopJSON() string {
	return filepath.Join(f.home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
}

// listLine returns the line of out listing the found agent "<n>. <name>",
// failing the test when there is none.
func listLine(t *testing.T, out, item string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "  "+item+" ") {
			return line
		}
	}
	t.Fatalf("stdout lists no %q\nstdout:\n%s", item, out)
	return ""
}

func (f *fake) lookPath(name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups = append(f.lookups, name)
	if p, ok := f.paths[name]; ok {
		return p, nil
	}
	return "", errors.New(name + ": executable file not found in $PATH")
}

func (f *fake) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	dl, ok := ctx.Deadline()
	f.mu.Lock()
	f.runs = append(f.runs, runCall{name: name, args: slices.Clone(args), deadline: dl, hasDeadline: ok})
	f.mu.Unlock()
	if len(args) == 1 && args[0] == "--version" {
		return []byte(f.version + "\n"), nil
	}
	if len(args) >= 2 {
		if err := f.fail[filepath.Base(name)+" "+args[1]]; err != nil {
			return []byte("fake failure"), err
		}
	}
	return nil, nil
}

// calls returns a copy of the recorded Run calls.
func (f *fake) calls() []runCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.runs)
}

// mcpAdds returns the argv of each call that adds the MCP server with the
// named agent binary: "claude mcp add-json ..." or "opencode mcp add ...".
func (f *fake) mcpAdds(bin string) [][]string {
	var adds [][]string
	for _, c := range f.calls() {
		if filepath.Base(c.name) != bin || len(c.args) < 2 || c.args[0] != "mcp" {
			continue
		}
		if c.args[1] == "add-json" || c.args[1] == "add" {
			adds = append(adds, c.args)
		}
	}
	return adds
}

// installRuns returns the Run calls other than Detect's "--version".
func (f *fake) installRuns() []runCall {
	var runs []runCall
	for _, c := range f.calls() {
		if len(c.args) == 1 && c.args[0] == "--version" {
			continue
		}
		runs = append(runs, c)
	}
	return runs
}

func (f *fake) claudeSkill() string {
	return filepath.Join(f.home, ".claude", "skills", "dash-docs", "SKILL.md")
}

func (f *fake) opencodeSkill() string {
	return filepath.Join(f.home, ".config", "opencode", "skills", "dash-docs", "SKILL.md")
}

// skillWritten reports whether path holds the embedded SKILL.md, failing the
// test when it exists with other content.
func skillWritten(t *testing.T, path string) bool {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is under the test's temp home.
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(data) != skills.SKILL {
		t.Errorf("%s does not hold the embedded SKILL.md", path)
	}
	return true
}

// use points the newEnv and exePath seams at f and testExe for the test.
func use(t *testing.T, f *fake) {
	t.Helper()
	oldEnv, oldExe := newEnv, exePath
	t.Cleanup(func() { newEnv, exePath = oldEnv, oldExe })
	newEnv = func() (inst.Env, error) { return f.env(), nil }
	exePath = func() (string, error) { return testExe, nil }
}

// parseInstall parses args with the registered install command, as main
// does after the command name.
func parseInstall(t *testing.T, args []string) (cmd.Action, error) {
	t.Helper()
	c, ok := cmd.Lookup("install")
	if !ok {
		t.Fatal(`cmd.Lookup("install") found nothing; the package must register it in init`)
	}
	fs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return c.Parse(fs, args)
}

// validConfig is a config whose -timeout the action accepts.
func validConfig() config.Config {
	return config.Config{Format: "json", Timeout: 30 * time.Second, APIURL: "http://127.0.0.1:1"}
}

// runInstall parses args and runs the action with cfg and stdin in,
// returning what it wrote to stdout.
func runInstall(t *testing.T, args []string, cfg config.Config, in io.Reader) (string, error) {
	t.Helper()
	action, err := parseInstall(t, args)
	if err != nil {
		t.Fatalf("Parse(%q) error = %v", args, err)
	}
	var out, errOut bytes.Buffer
	err = action(t.Context(), cfg, cmd.IO{In: in, Out: &out, Err: &errOut})
	return out.String(), err
}

// failReader fails the test when read: -y must never read stdin.
type failReader struct{ t *testing.T }

func (r failReader) Read([]byte) (int, error) {
	r.t.Error("stdin was read, want it untouched")
	return 0, io.EOF
}

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{name: "no arguments", args: nil},
		{name: "-y", args: []string{"-y"}},
		{name: "an argument", args: []string{"x"}, wantErr: true},
		{name: "unknown flag", args: []string{"-bogus"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			action, err := parseInstall(t, tt.args)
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

// TestAnswers runs the prompt with both agents found and checks which ones
// each answer installs into: the MCP server through the agent's CLI and the
// skill file under the home directory.
func TestAnswers(t *testing.T) {
	const reprompt = "Answer y, n or agent numbers."
	tests := []struct {
		name          string
		input         string
		wantClaude    bool
		wantOpencode  bool
		wantReprompts int
		wantOut       []string
		wantNotOut    []string
	}{
		{
			name: "empty answer installs all", input: "\n",
			wantClaude: true, wantOpencode: true,
			wantOut: []string{restartFooter},
		},
		{
			name: "n installs nothing", input: "n\n",
			wantOut:    []string{"Nothing changed."},
			wantNotOut: []string{"Restart running agent sessions"},
		},
		{
			name: "a number installs that agent", input: "2\n",
			wantOpencode: true,
			wantOut:      []string{restartFooter},
		},
		{
			name: "an invalid answer asks again", input: "x\ny\n",
			wantClaude: true, wantOpencode: true, wantReprompts: 1,
		},
		{
			name: "a repeated number installs once", input: "1,1\n",
			wantClaude: true,
		},
		{
			name: "no answer installs nothing", input: "",
			wantOut:    []string{"No answer; nothing changed. Pass -y to skip the question."},
			wantNotOut: []string{"Restart running agent sessions"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, "claude", "opencode")
			use(t, f)

			out, err := runInstall(t, nil, validConfig(), strings.NewReader(tt.input))
			if err != nil {
				t.Fatalf("install error = %v, want nil\nstdout:\n%s", err, out)
			}

			if got, want := strings.Count(out, question), tt.wantReprompts+1; got != want {
				t.Errorf("prompt printed %d times, want %d\nstdout:\n%s", got, want, out)
			}
			if got := strings.Count(out, reprompt); got != tt.wantReprompts {
				t.Errorf("%q printed %d times, want %d\nstdout:\n%s", reprompt, got, tt.wantReprompts, out)
			}
			for _, s := range tt.wantOut {
				if !strings.Contains(out, s) {
					t.Errorf("stdout lacks %q\nstdout:\n%s", s, out)
				}
			}
			for _, s := range tt.wantNotOut {
				if strings.Contains(out, s) {
					t.Errorf("stdout has %q, want it absent\nstdout:\n%s", s, out)
				}
			}

			for _, a := range []struct {
				bin   string
				skill string
				want  bool
			}{
				{"claude", f.claudeSkill(), tt.wantClaude},
				{"opencode", f.opencodeSkill(), tt.wantOpencode},
			} {
				wantAdds := 0
				if a.want {
					wantAdds = 1
				}
				if got := len(f.mcpAdds(a.bin)); got != wantAdds {
					t.Errorf("%s MCP server added %d times, want %d", a.bin, got, wantAdds)
				}
				if got := skillWritten(t, a.skill); got != a.want {
					t.Errorf("%s skill written = %v, want %v", a.bin, got, a.want)
				}
			}
			if !tt.wantClaude && !tt.wantOpencode {
				if runs := f.installRuns(); len(runs) != 0 {
					t.Errorf("install ran %d commands, want none: %+v", len(runs), runs)
				}
			}
		})
	}
}

// TestYesInstallsAllWithoutAsking checks -y never reads stdin, installs into
// every found agent with dash-cli's path as the MCP command, and reports
// each agent's result.
func TestYesInstallsAllWithoutAsking(t *testing.T) {
	f := newFake(t, "claude", "opencode")
	use(t, f)

	out, err := runInstall(t, []string{"-y"}, validConfig(), failReader{t})
	if err != nil {
		t.Fatalf("install -y error = %v, want nil\nstdout:\n%s", err, out)
	}
	if strings.Contains(out, question) {
		t.Errorf("install -y prompted\nstdout:\n%s", out)
	}

	claudeAdds, opencodeAdds := f.mcpAdds("claude"), f.mcpAdds("opencode")
	if len(claudeAdds) != 1 || len(opencodeAdds) != 1 {
		t.Fatalf("MCP adds: claude %d, opencode %d; want 1 each", len(claudeAdds), len(opencodeAdds))
	}
	if payload := claudeAdds[0][len(claudeAdds[0])-1]; !strings.Contains(payload, testExe) {
		t.Errorf("claude add-json payload %s does not name %s", payload, testExe)
	}
	if got := opencodeAdds[0][len(opencodeAdds[0])-2:]; !slices.Equal(got, []string{testExe, "mcp"}) {
		t.Errorf("opencode mcp add ends with %q, want [%s mcp]", got, testExe)
	}
	if !skillWritten(t, f.claudeSkill()) || !skillWritten(t, f.opencodeSkill()) {
		t.Errorf("skills written: claude %v, opencode %v; want both",
			skillWritten(t, f.claudeSkill()), skillWritten(t, f.opencodeSkill()))
	}

	for _, s := range []string{
		"Found agents:",
		"1. Claude Code",
		"/fake/bin/claude",
		"2. opencode",
		"/fake/bin/opencode",
		`Each selected agent gets the MCP server "dash-api", replacing any existing "dash-api" entry, and the skill "dash-docs" where it supports one.`,
		"Not found: Claude Desktop\n",
		`Claude Code: MCP server "dash-api" added; skill written to ` + f.claudeSkill(),
		`opencode: MCP server "dash-api" added; skill written to ` + f.opencodeSkill(),
		restartFooter,
	} {
		if !strings.Contains(out, s) {
			t.Errorf("stdout lacks %q\nstdout:\n%s", s, out)
		}
	}
	if strings.Contains(out, "Not found on PATH") {
		t.Errorf("stdout has the old \"Not found on PATH\" line\nstdout:\n%s", out)
	}
}

func TestNotFoundAgentListed(t *testing.T) {
	f := newFake(t, "claude")
	use(t, f)

	out, err := runInstall(t, nil, validConfig(), strings.NewReader("\n"))
	if err != nil {
		t.Fatalf("install error = %v, want nil\nstdout:\n%s", err, out)
	}
	notFound := strings.Index(out, "Not found: Claude Desktop, opencode\n")
	if notFound < 0 {
		t.Fatalf("stdout lacks the not-found line\nstdout:\n%s", out)
	}
	if p := strings.Index(out, question); p < notFound {
		t.Errorf("prompt at %d, want it after the not-found line at %d\nstdout:\n%s", p, notFound, out)
	}
	if len(f.mcpAdds("claude")) != 1 || !skillWritten(t, f.claudeSkill()) {
		t.Errorf("claude not installed\nstdout:\n%s", out)
	}
	if skillWritten(t, f.opencodeSkill()) {
		t.Error("opencode skill written although opencode is not on PATH")
	}
}

// TestNoMCPAgent checks an opencode too old for the MCP server shows why in
// the list before the question, gets the skill only, and does not fail.
func TestNoMCPAgent(t *testing.T) {
	const note = "MCP needs opencode v2, found 1.0.5"
	f := newFake(t, "claude", "opencode")
	f.version = "1.0.5"
	use(t, f)

	out, err := runInstall(t, nil, validConfig(), strings.NewReader("\n"))
	if err != nil {
		t.Fatalf("install error = %v, want nil\nstdout:\n%s", err, out)
	}
	n, p := strings.Index(out, "("+note+")"), strings.Index(out, question)
	if n < 0 || p < 0 || n > p {
		t.Errorf("note at %d, prompt at %d; want the note listed before the prompt\nstdout:\n%s", n, p, out)
	}
	if adds := f.mcpAdds("opencode"); len(adds) != 0 {
		t.Errorf("opencode MCP server added %d times, want none: %q", len(adds), adds)
	}
	if !skillWritten(t, f.opencodeSkill()) {
		t.Error("opencode skill not written")
	}
	if len(f.mcpAdds("claude")) != 1 || !skillWritten(t, f.claudeSkill()) {
		t.Error("claude not installed")
	}
	for _, s := range []string{
		"opencode: MCP server skipped (" + note + "); skill written to " + f.opencodeSkill(),
		restartFooter,
	} {
		if !strings.Contains(out, s) {
			t.Errorf("stdout lacks %q\nstdout:\n%s", s, out)
		}
	}
}

func TestNoAgentsFound(t *testing.T) {
	f := newFake(t)
	use(t, f)

	out, err := runInstall(t, []string{"-y"}, validConfig(), failReader{t})
	if want := "no supported agents found (looked for Claude Code, Claude Desktop and opencode)"; err == nil || err.Error() != want {
		t.Fatalf("install error = %v, want one saying no supported agents were found\nstdout:\n%s", err, out)
	}
	if calls := f.calls(); len(calls) != 0 {
		t.Errorf("ran %d commands, want none: %+v", len(calls), calls)
	}
	if skillWritten(t, f.claudeSkill()) || skillWritten(t, f.opencodeSkill()) {
		t.Error("a skill was written with no agents found")
	}
}

// TestFailedStep checks a failed MCP add shows on that agent's line and makes
// the action fail with an operation error, while the other agent still
// installs.
func TestFailedStep(t *testing.T) {
	f := newFake(t, "claude", "opencode")
	f.fail["claude add-json"] = errors.New("boom")
	use(t, f)

	out, err := runInstall(t, []string{"-y"}, validConfig(), failReader{t})
	if err == nil {
		t.Fatalf("install error = nil, want one\nstdout:\n%s", out)
	}
	if errors.Is(err, cmd.ErrUsage) {
		t.Errorf("install error = %v, a usage error; want an operation error", err)
	}
	if !strings.Contains(err.Error(), "1 agent") {
		t.Errorf("install error = %q, want it to count 1 failed agent", err)
	}
	if !strings.Contains(out, "Claude Code: MCP server failed: ") || !strings.Contains(out, "boom") {
		t.Errorf("stdout lacks claude's failed MCP line with the cause\nstdout:\n%s", out)
	}
	if want := `opencode: MCP server "dash-api" added; skill written to ` + f.opencodeSkill(); !strings.Contains(out, want) {
		t.Errorf("stdout lacks %q\nstdout:\n%s", want, out)
	}
	if !skillWritten(t, f.opencodeSkill()) {
		t.Error("opencode skill not written")
	}
	// opencode succeeded, so its changes need the restart too.
	if !strings.Contains(out, restartFooter) {
		t.Errorf("stdout lacks %q although opencode installed\nstdout:\n%s", restartFooter, out)
	}
}

// TestAllFailedNoFooter checks the restart footer is not printed when every
// selected agent failed.
func TestAllFailedNoFooter(t *testing.T) {
	f := newFake(t, "claude")
	f.fail["claude add-json"] = errors.New("boom")
	use(t, f)

	out, err := runInstall(t, []string{"-y"}, validConfig(), failReader{t})
	if err == nil || !strings.Contains(err.Error(), "install failed for 1 agent") {
		t.Fatalf("install error = %v, want install failed for 1 agent\nstdout:\n%s", err, out)
	}
	if strings.Contains(out, "Restart running agent sessions") {
		t.Errorf("stdout has the restart footer with every agent failed\nstdout:\n%s", out)
	}
}

// TestInstallClaudeDesktop checks -y with Claude Desktop found lists it with
// its notes, writes dash-api into its config file without running anything
// for it, skips its skill, and prints the restart footer.
func TestInstallClaudeDesktop(t *testing.T) {
	f := newFake(t, "claude")
	f.addDesktop(t)
	use(t, f)

	out, err := runInstall(t, []string{"-y"}, validConfig(), failReader{t})
	if err != nil {
		t.Fatalf("install -y error = %v, want nil\nstdout:\n%s", err, out)
	}

	line := listLine(t, out, "2. Claude Desktop")
	if !strings.Contains(line, "  "+f.desktopJSON()) {
		t.Errorf("Claude Desktop list line %q does not show %s", line, f.desktopJSON())
	}
	if want := "  (quit Claude Desktop before continuing; skills come from your claude.ai account)"; !strings.HasSuffix(line, want) {
		t.Errorf("Claude Desktop list line = %q, want it to end with %q", line, want)
	}
	for _, s := range []string{
		"Not found: opencode\n",
		`Claude Desktop: MCP server "dash-api" added; skill skipped (upload it in Claude Desktop under Customize > Skills)` + "\n",
		`Claude Code: MCP server "dash-api" added; skill written to ` + f.claudeSkill(),
		restartFooter + "\n",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("stdout lacks %q\nstdout:\n%s", s, out)
		}
	}

	var cfg struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	data, err := os.ReadFile(f.desktopJSON())
	if err != nil {
		t.Fatalf("read Claude Desktop config: %v", err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("Claude Desktop config %s does not parse: %v", data, err)
	}
	if got, ok := cfg.MCPServers["dash-api"]; !ok || got.Command != testExe || !slices.Equal(got.Args, []string{"mcp"}) {
		t.Errorf("Claude Desktop config mcpServers.dash-api = %+v (present %v), want command %s, args [mcp]", got, ok, testExe)
	}

	for _, c := range f.installRuns() {
		if c.name != "/fake/bin/claude" {
			t.Errorf("ran %s %q, want only Claude Code's commands", c.name, c.args)
		}
	}
	if got := len(f.mcpAdds("claude")); got != 1 {
		t.Errorf("claude MCP server added %d times, want 1", got)
	}
}

// syncBuffer is a bytes.Buffer safe to write from the action's goroutine
// while the test reads it.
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

// TestCancelWhilePrompting checks canceling the context while the prompt
// waits on a stdin that never answers returns context.Canceled promptly and
// installs nothing.
func TestCancelWhilePrompting(t *testing.T) {
	f := newFake(t, "claude", "opencode")
	use(t, f)
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })

	action, err := parseInstall(t, nil)
	if err != nil {
		t.Fatalf("Parse(nil) error = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out, errOut syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- action(ctx, validConfig(), cmd.IO{In: pr, Out: &out, Err: &errOut})
	}()

	// Cancel once the action is waiting for an answer.
	for deadline := time.Now().Add(2 * time.Second); !strings.Contains(out.String(), question); {
		if time.Now().After(deadline) {
			t.Fatalf("no prompt within 2s\nstdout:\n%s", out.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("install error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("install did not return within 2s of the cancel")
	}
	if runs := f.installRuns(); len(runs) != 0 {
		t.Errorf("install ran %d commands, want none: %+v", len(runs), runs)
	}
	if skillWritten(t, f.claudeSkill()) || skillWritten(t, f.opencodeSkill()) {
		t.Error("a skill was written after the cancel")
	}
}

// TestPerOperationTimeout checks every agent command, Detect's included,
// runs under a deadline of -timeout.
func TestPerOperationTimeout(t *testing.T) {
	const timeout = 42 * time.Minute
	f := newFake(t, "claude", "opencode")
	use(t, f)
	cfg := validConfig()
	cfg.Timeout = timeout

	start := time.Now()
	if out, err := runInstall(t, []string{"-y"}, cfg, failReader{t}); err != nil {
		t.Fatalf("install -y error = %v, want nil\nstdout:\n%s", err, out)
	}
	calls := f.calls()
	if len(calls) == 0 {
		t.Fatal("no commands ran")
	}
	for _, c := range calls {
		if !c.hasDeadline {
			t.Errorf("%s %q ran without a deadline", c.name, c.args)
			continue
		}
		// Each call gets its own deadline, -timeout after it starts.
		if left := c.deadline.Sub(start); left < timeout || left > timeout+time.Minute {
			t.Errorf("%s %q deadline %v after start, want about %v", c.name, c.args, left, timeout)
		}
	}
}

func TestBadTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			f := newFake(t, "claude", "opencode")
			use(t, f)
			cfg := validConfig()
			cfg.Timeout = timeout

			out, err := runInstall(t, []string{"-y"}, cfg, failReader{t})
			if !errors.Is(err, cmd.ErrUsage) {
				t.Errorf("install -timeout %v error = %v, want cmd.ErrUsage", timeout, err)
			}
			if out != "" {
				t.Errorf("stdout = %q, want nothing", out)
			}
			if calls := f.calls(); len(calls) != 0 {
				t.Errorf("ran %d commands, want none", len(calls))
			}
		})
	}
}

// TestSetupErrors checks a failing environment or dash-cli path is returned
// before anything is printed, prompted or detected.
func TestSetupErrors(t *testing.T) {
	errSetup := errors.New("setup failed")
	tests := []struct {
		name   string
		newEnv bool // fail newEnv; otherwise fail exePath
	}{
		{name: "environment", newEnv: true},
		{name: "dash-cli path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, "claude", "opencode")
			use(t, f)
			if tt.newEnv {
				newEnv = func() (inst.Env, error) { return inst.Env{}, errSetup }
			} else {
				exePath = func() (string, error) { return "", errSetup }
			}

			out, err := runInstall(t, nil, validConfig(), failReader{t})
			if !errors.Is(err, errSetup) {
				t.Errorf("install error = %v, want %v", err, errSetup)
			}
			if out != "" {
				t.Errorf("stdout = %q, want nothing", out)
			}
			f.mu.Lock()
			runs, lookups := len(f.runs), len(f.lookups)
			f.mu.Unlock()
			if runs != 0 || lookups != 0 {
				t.Errorf("detected agents (%d runs, %d PATH lookups), want nothing", runs, lookups)
			}
			if skillWritten(t, f.claudeSkill()) || skillWritten(t, f.opencodeSkill()) {
				t.Error("a skill was written")
			}
		})
	}
}

// TestParseAnswer covers the answers TestAnswers leaves out.
func TestParseAnswer(t *testing.T) {
	tests := []struct {
		line  string
		want  []bool // nil when no agent is selected
		ok    bool
		valid bool
	}{
		{line: "NO", valid: true},
		{line: "Y", want: []bool{true, true}, ok: true, valid: true},
		{line: "1 2", want: []bool{true, true}, ok: true, valid: true},
		{line: "1,,2", want: []bool{true, true}, ok: true, valid: true},
		{line: "0"},
		{line: "3"},
		{line: "-1"},
		{line: "y,1"},
		{line: ","},
	}
	for _, tt := range tests {
		t.Run(tt.line, func(t *testing.T) {
			got, ok, valid := parseAnswer(tt.line, 2)
			if !slices.Equal(got, tt.want) || ok != tt.ok || valid != tt.valid {
				t.Errorf("parseAnswer(%q, 2) = %v, %v, %v; want %v, %v, %v", tt.line, got, ok, valid, tt.want, tt.ok, tt.valid)
			}
		})
	}
}

// TestCancelDuringInstall checks a cancel that lands while the last agent
// installs still ends the action with context.Canceled (exit 130), not a
// plain failure.
func TestCancelDuringInstall(t *testing.T) {
	f := newFake(t, "claude")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	oldEnv, oldExe := newEnv, exePath
	t.Cleanup(func() { newEnv, exePath = oldEnv, oldExe })
	exePath = func() (string, error) { return testExe, nil }
	newEnv = func() (inst.Env, error) {
		env := f.env()
		env.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if len(args) >= 2 && args[1] == "add-json" {
				cancel()
				return nil, ctx.Err()
			}
			return f.run(ctx, name, args...)
		}
		return env, nil
	}

	action, err := parseInstall(t, []string{"-y"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = action(ctx, validConfig(), cmd.IO{In: failReader{t}, Out: &out, Err: io.Discard})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("install error = %v, want context.Canceled\nstdout:\n%s", err, out.String())
	}
}
