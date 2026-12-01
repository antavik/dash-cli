package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	inst "github.com/antavik/dash-cli/src/internal/install"
)

// uninstallQuestion is the prompt uninstall prints before removing anything.
const uninstallQuestion = "Remove from all found agents? [Y/n or numbers, e.g. 1,2]: "

// restartFooter is printed by install and uninstall when at least one
// selected agent succeeded.
const restartFooter = "Restart running agent sessions, and open Claude Desktop again if you quit it, to load the changes."

// claudeWithServer is a .claude.json holding a user-scope dash-api server.
const claudeWithServer = `{"mcpServers":{"dash-api":{"type":"stdio","command":"/opt/homebrew/bin/dash-cli","args":["mcp"]},"other":{"command":"x"}}}`

// opencodeWithServer is an opencode.json holding dash-api (v2 shape) and
// another server that must survive.
const opencodeWithServer = `{"mcp":{"servers":{"dash-api":{"type":"local","command":["/opt/homebrew/bin/dash-cli","mcp"]},"other":{"type":"local","command":["x"]}}}}`

// useUninstall points newEnv at f and makes exePath fail the test: uninstall
// registers nothing, so it must never ask for dash-cli's path.
func useUninstall(t *testing.T, f *fake) {
	t.Helper()
	oldEnv, oldExe := newEnv, exePath
	t.Cleanup(func() { newEnv, exePath = oldEnv, oldExe })
	newEnv = func() (inst.Env, error) { return f.env(), nil }
	exePath = func() (string, error) {
		t.Fatal("uninstall called exePath, want it never called")
		return "", errors.New("unreachable")
	}
}

// parseUninstall parses args with the registered uninstall command, as main
// does after the command name.
func parseUninstall(t *testing.T, args []string) (cmd.Action, error) {
	t.Helper()
	c, ok := cmd.Lookup("uninstall")
	if !ok {
		t.Fatal(`cmd.Lookup("uninstall") found nothing; the package must register it in init`)
	}
	fs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return c.Parse(fs, args)
}

// runUninstall parses args and runs the action with cfg and stdin in,
// returning what it wrote to stdout.
func runUninstall(t *testing.T, args []string, cfg config.Config, in io.Reader) (string, error) {
	t.Helper()
	action, err := parseUninstall(t, args)
	if err != nil {
		t.Fatalf("Parse(%q) error = %v", args, err)
	}
	var out, errOut bytes.Buffer
	err = action(t.Context(), cfg, cmd.IO{In: in, Out: &out, Err: &errOut})
	return out.String(), err
}

func (f *fake) claudeJSON() string {
	return filepath.Join(f.home, ".claude.json")
}

func (f *fake) opencodeJSON() string {
	return filepath.Join(f.home, ".config", "opencode", "opencode.json")
}

func (f *fake) opencodeJSONC() string {
	return filepath.Join(f.home, ".config", "opencode", "opencode.jsonc")
}

// mcpRemoves returns the argv of each "mcp remove" call made with the named
// agent binary.
func (f *fake) mcpRemoves(bin string) [][]string {
	var removes [][]string
	for _, c := range f.calls() {
		if filepath.Base(c.name) == bin && len(c.args) >= 2 && c.args[0] == "mcp" && c.args[1] == "remove" {
			removes = append(removes, c.args)
		}
	}
	return removes
}

// writeFile creates path, and its directories, holding content.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// readFile returns the content of path, failing the test if it can't.
func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: path is under the test's temp home.
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatalf("lstat %s: %v", path, err)
	}
	return true
}

// opencodeServers returns the server names under mcp.servers in the plain
// JSON opencode config at path.
func opencodeServers(t *testing.T, path string) []string {
	t.Helper()
	var cfg struct {
		MCP struct {
			Servers map[string]json.RawMessage `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &cfg); err != nil {
		t.Fatalf("%s no longer parses: %v", path, err)
	}
	var names []string
	for n := range cfg.MCP.Servers {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// seedClaude gives f's home a Claude Code install: the dash-api server in
// .claude.json and the skill.
func seedClaude(t *testing.T, f *fake) {
	t.Helper()
	writeFile(t, f.claudeJSON(), claudeWithServer)
	writeFile(t, f.claudeSkill(), "skill")
}

// seedOpencode gives f's home an opencode install: the dash-api server in
// opencode.json and the skill.
func seedOpencode(t *testing.T, f *fake) {
	t.Helper()
	writeFile(t, f.opencodeJSON(), opencodeWithServer)
	writeFile(t, f.opencodeSkill(), "skill")
}

func TestUninstallParse(t *testing.T) {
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
			action, err := parseUninstall(t, tt.args)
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

// TestUninstallYesRemovesFromAll checks -y never reads stdin and removes the
// MCP server and the skill from every found agent: Claude Code through
// "claude mcp remove -s user dash-api", opencode by editing its config.
func TestUninstallYesRemovesFromAll(t *testing.T) {
	f := newFake(t, "claude", "opencode")
	seedClaude(t, f)
	seedOpencode(t, f)
	useUninstall(t, f)

	out, err := runUninstall(t, []string{"-y"}, validConfig(), failReader{t})
	if err != nil {
		t.Fatalf("uninstall -y error = %v, want nil\nstdout:\n%s", err, out)
	}
	if strings.Contains(out, uninstallQuestion) {
		t.Errorf("uninstall -y prompted\nstdout:\n%s", out)
	}

	var claudeRemoves []runCall
	for _, c := range f.installRuns() {
		switch filepath.Base(c.name) {
		case "claude":
			claudeRemoves = append(claudeRemoves, c)
		default:
			t.Errorf("ran %s %q, want only claude's mcp remove", c.name, c.args)
		}
	}
	if len(claudeRemoves) != 1 {
		t.Fatalf("claude ran %d commands, want 1 mcp remove: %+v", len(claudeRemoves), claudeRemoves)
	}
	c := claudeRemoves[0]
	if want := []string{"mcp", "remove", "-s", "user", "dash-api"}; c.name != "/fake/bin/claude" || !slices.Equal(c.args, want) {
		t.Errorf("claude call = %s %q, want /fake/bin/claude %q", c.name, c.args, want)
	}
	if got := readFile(t, f.claudeJSON()); got != claudeWithServer {
		t.Errorf(".claude.json changed to %s; only claude's own CLI may edit it", got)
	}

	if got, want := opencodeServers(t, f.opencodeJSON()), []string{"other"}; !slices.Equal(got, want) {
		t.Errorf("opencode.json servers = %q, want %q", got, want)
	}
	for _, p := range []string{f.claudeSkill(), f.opencodeSkill()} {
		if exists(t, p) {
			t.Errorf("%s still exists, want it removed", p)
		}
	}

	for _, s := range []string{
		"Found agents:",
		"1. Claude Code",
		"/fake/bin/claude",
		"2. opencode",
		"/fake/bin/opencode",
		`Each selected agent loses the MCP server "dash-api" and the skill "dash-docs" where it has one.`,
		`Claude Code: MCP server "dash-api" removed; skill removed from ` + f.claudeSkill(),
		`opencode: MCP server "dash-api" removed; skill removed from ` + f.opencodeSkill(),
		restartFooter,
	} {
		if !strings.Contains(out, s) {
			t.Errorf("stdout lacks %q\nstdout:\n%s", s, out)
		}
	}
	if strings.Contains(out, "Each selected agent gets") {
		t.Errorf("stdout has install's description line\nstdout:\n%s", out)
	}
}

// TestUninstallAnswers runs the prompt with both agents installed and checks
// which agents each answer removes from.
func TestUninstallAnswers(t *testing.T) {
	tests := []struct {
		name         string
		input        string
		wantClaude   bool // removed from Claude Code
		wantOpencode bool // removed from opencode
		wantOut      []string
		wantNotOut   []string
	}{
		{
			name: "empty answer removes from all", input: "\n",
			wantClaude: true, wantOpencode: true,
			wantOut: []string{restartFooter},
		},
		{
			name: "n changes nothing", input: "n\n",
			wantOut:    []string{"Nothing changed."},
			wantNotOut: []string{restartFooter, "removed"},
		},
		{
			name: "a number removes from that agent", input: "2\n",
			wantOpencode: true,
			wantOut:      []string{`opencode: MCP server "dash-api" removed`, restartFooter},
			wantNotOut:   []string{"Claude Code: MCP"},
		},
		{
			name: "no answer changes nothing", input: "",
			wantOut:    []string{"No answer; nothing changed. Pass -y to skip the question."},
			wantNotOut: []string{restartFooter, "removed"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, "claude", "opencode")
			seedClaude(t, f)
			seedOpencode(t, f)
			useUninstall(t, f)

			out, err := runUninstall(t, nil, validConfig(), strings.NewReader(tt.input))
			if err != nil {
				t.Fatalf("uninstall error = %v, want nil\nstdout:\n%s", err, out)
			}
			if got := strings.Count(out, uninstallQuestion); got != 1 {
				t.Errorf("question %q printed %d times, want 1\nstdout:\n%s", uninstallQuestion, got, out)
			}
			if p, l := strings.Index(out, uninstallQuestion), strings.Index(out, "2. opencode"); p < l {
				t.Errorf("question at %d, want it after the agent list at %d\nstdout:\n%s", p, l, out)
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

			wantRemoves := 0
			if tt.wantClaude {
				wantRemoves = 1
			}
			if got := len(f.mcpRemoves("claude")); got != wantRemoves {
				t.Errorf("claude mcp remove ran %d times, want %d", got, wantRemoves)
			}
			if got := exists(t, f.claudeSkill()); got == tt.wantClaude {
				t.Errorf("claude skill exists = %v, want %v", got, !tt.wantClaude)
			}

			wantServers := []string{"dash-api", "other"}
			if tt.wantOpencode {
				wantServers = []string{"other"}
			}
			if got := opencodeServers(t, f.opencodeJSON()); !slices.Equal(got, wantServers) {
				t.Errorf("opencode.json servers = %q, want %q", got, wantServers)
			}
			if !tt.wantOpencode {
				if got := readFile(t, f.opencodeJSON()); got != opencodeWithServer {
					t.Errorf("opencode.json rewritten to %s, want it untouched", got)
				}
			}
			if got := exists(t, f.opencodeSkill()); got == tt.wantOpencode {
				t.Errorf("opencode skill exists = %v, want %v", got, !tt.wantOpencode)
			}
		})
	}
}

// TestUninstallResultLines checks each agent's result line for every step
// outcome, and that any failed agent fails the action with a count.
func TestUninstallResultLines(t *testing.T) {
	tests := []struct {
		name  string
		found []string
		setup func(t *testing.T, f *fake)
		// wantLines are substrings of stdout, in order of the agents.
		wantLines []string
		wantFail  bool
		// wantFooter: another selected agent succeeded despite the failure.
		wantFooter bool
	}{
		{
			name:  "removed",
			found: []string{"claude", "opencode"},
			setup: func(t *testing.T, f *fake) {
				seedClaude(t, f)
				seedOpencode(t, f)
			},
			wantLines: []string{
				`Claude Code: MCP server "dash-api" removed; skill removed from `,
				`opencode: MCP server "dash-api" removed; skill removed from `,
			},
		},
		{
			name:  "not found",
			found: []string{"claude", "opencode"},
			setup: func(t *testing.T, f *fake) {
				// .claude.json without dash-api: no remove runs.
				writeFile(t, f.claudeJSON(), `{"mcpServers":{"other":{"command":"x"}}}`)
			},
			wantLines: []string{
				`Claude Code: MCP server "dash-api" not found; skill not found`,
				`opencode: MCP server "dash-api" not found; skill not found`,
			},
		},
		{
			name:  "MCP server failed",
			found: []string{"claude", "opencode"},
			setup: func(t *testing.T, f *fake) {
				seedClaude(t, f)
				seedOpencode(t, f)
				f.fail["claude remove"] = errors.New("boom")
			},
			wantLines: []string{
				`Claude Code: MCP server failed: boom; skill removed from `,
				`opencode: MCP server "dash-api" removed; skill removed from `,
			},
			wantFail:   true,
			wantFooter: true,
		},
		{
			name:  "skill failed",
			found: []string{"opencode"},
			setup: func(t *testing.T, f *fake) {
				writeFile(t, f.opencodeJSON(), opencodeWithServer)
				// A SKILL.md that is a non-empty directory can't be removed.
				writeFile(t, filepath.Join(f.opencodeSkill(), "keep"), "x")
			},
			wantLines: []string{`opencode: MCP server "dash-api" removed; skill failed: `},
			wantFail:  true,
		},
		{
			name:  "MCP server partly removed",
			found: []string{"opencode"},
			setup: func(t *testing.T, f *fake) {
				writeFile(t, f.opencodeJSON(), opencodeWithServer)
				writeFile(t, f.opencodeJSONC(), "{ not json")
			},
			wantLines: []string{`opencode: MCP server "dash-api" partly removed: `, "opencode.jsonc", "; skill not found"},
			wantFail:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, tt.found...)
			tt.setup(t, f)
			useUninstall(t, f)

			out, err := runUninstall(t, []string{"-y"}, validConfig(), failReader{t})

			last := -1
			for _, s := range tt.wantLines {
				i := strings.Index(out, s)
				if i < 0 {
					t.Errorf("stdout lacks %q\nstdout:\n%s", s, out)
					continue
				}
				if i < last {
					t.Errorf("%q at %d, want it after the previous line part at %d\nstdout:\n%s", s, i, last, out)
				}
				last = i
			}

			if !tt.wantFail {
				if err != nil {
					t.Errorf("uninstall error = %v, want nil\nstdout:\n%s", err, out)
				}
				if !strings.Contains(out, restartFooter) {
					t.Errorf("stdout lacks %q\nstdout:\n%s", restartFooter, out)
				}
				return
			}
			if err == nil {
				t.Fatalf("uninstall error = nil, want one\nstdout:\n%s", out)
			}
			if errors.Is(err, cmd.ErrUsage) {
				t.Errorf("uninstall error = %v, a usage error; want an operation error", err)
			}
			if msg := err.Error(); !strings.Contains(msg, "uninstall failed") || !strings.Contains(msg, "1 agent") {
				t.Errorf("uninstall error = %q, want it to say uninstall failed for 1 agent", msg)
			}
			if got := strings.Contains(out, restartFooter); got != tt.wantFooter {
				t.Errorf("stdout has %q = %v, want %v\nstdout:\n%s", restartFooter, got, tt.wantFooter, out)
			}
		})
	}
}

// TestUninstallNoMCPNote checks an opencode too old for install's MCP server
// gets no "(MCP needs opencode v2 …)" note in the list, and its config entry
// is still removed.
func TestUninstallNoMCPNote(t *testing.T) {
	f := newFake(t, "claude", "opencode")
	f.version = "1.0.5"
	seedOpencode(t, f)
	writeFile(t, f.claudeJSON(), `{}`)
	useUninstall(t, f)

	out, err := runUninstall(t, nil, validConfig(), strings.NewReader("\n"))
	if err != nil {
		t.Fatalf("uninstall error = %v, want nil\nstdout:\n%s", err, out)
	}
	if strings.Contains(out, "MCP needs opencode v2") {
		t.Errorf("stdout has the NoMCP note, want none for uninstall\nstdout:\n%s", out)
	}
	if want := `opencode: MCP server "dash-api" removed; skill removed from ` + f.opencodeSkill(); !strings.Contains(out, want) {
		t.Errorf("stdout lacks %q\nstdout:\n%s", want, out)
	}
	if got := opencodeServers(t, f.opencodeJSON()); !slices.Equal(got, []string{"other"}) {
		t.Errorf("opencode.json servers = %q, want [other]", got)
	}
}

// TestUninstallClaudeDesktop checks -y with Claude Desktop found lists it
// with its notes, removes dash-api from its config file while keeping the
// rest, leaves the skill alone and prints the restart footer.
func TestUninstallClaudeDesktop(t *testing.T) {
	const before = `{"globalShortcut":"","mcpServers":{"dash-api":{"command":"/opt/homebrew/bin/dash-cli","args":["mcp"]},"other":{"command":"x"}}}`
	f := newFake(t)
	f.addDesktop(t)
	writeFile(t, f.desktopJSON(), before)
	// A Claude Code skill on disk is not Claude Desktop's: it must stay.
	writeFile(t, f.claudeSkill(), "skill")
	useUninstall(t, f)

	out, err := runUninstall(t, []string{"-y"}, validConfig(), failReader{t})
	if err != nil {
		t.Fatalf("uninstall -y error = %v, want nil\nstdout:\n%s", err, out)
	}

	line := listLine(t, out, "1. Claude Desktop")
	if want := "  (quit Claude Desktop before continuing; skills come from your claude.ai account)"; !strings.HasSuffix(line, want) {
		t.Errorf("Claude Desktop list line = %q, want it to end with %q", line, want)
	}
	for _, s := range []string{
		"Not found: Claude Code, opencode\n",
		`Claude Desktop: MCP server "dash-api" removed; skill skipped (remove it in Claude Desktop under Customize > Skills)` + "\n",
		restartFooter + "\n",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("stdout lacks %q\nstdout:\n%s", s, out)
		}
	}

	var cfg map[string]json.RawMessage
	if err := json.Unmarshal([]byte(readFile(t, f.desktopJSON())), &cfg); err != nil {
		t.Fatalf("Claude Desktop config no longer parses: %v", err)
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(cfg["mcpServers"], &servers); err != nil {
		t.Fatalf("Claude Desktop mcpServers = %s: %v", cfg["mcpServers"], err)
	}
	if _, ok := servers["dash-api"]; ok {
		t.Errorf("Claude Desktop mcpServers still holds dash-api: %s", cfg["mcpServers"])
	}
	if _, ok := servers["other"]; !ok {
		t.Errorf("Claude Desktop mcpServers lost \"other\": %s", cfg["mcpServers"])
	}
	if _, ok := cfg["globalShortcut"]; !ok {
		t.Error("Claude Desktop config lost globalShortcut")
	}
	if !exists(t, f.claudeSkill()) {
		t.Error("Claude Code's skill was removed by Claude Desktop's uninstall")
	}
	if calls := f.calls(); len(calls) != 0 {
		t.Errorf("ran %d commands, want none for Claude Desktop: %+v", len(calls), calls)
	}
}

func TestUninstallNoAgentsFound(t *testing.T) {
	f := newFake(t)
	useUninstall(t, f)

	out, err := runUninstall(t, []string{"-y"}, validConfig(), failReader{t})
	if want := "no supported agents found (looked for Claude Code, Claude Desktop and opencode)"; err == nil || err.Error() != want {
		t.Fatalf("uninstall error = %v, want one saying no supported agents were found\nstdout:\n%s", err, out)
	}
	if calls := f.calls(); len(calls) != 0 {
		t.Errorf("ran %d commands, want none: %+v", len(calls), calls)
	}
}

func TestUninstallBadTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			f := newFake(t, "claude", "opencode")
			seedClaude(t, f)
			seedOpencode(t, f)
			useUninstall(t, f)
			cfg := validConfig()
			cfg.Timeout = timeout

			out, err := runUninstall(t, []string{"-y"}, cfg, failReader{t})
			if !errors.Is(err, cmd.ErrUsage) {
				t.Errorf("uninstall -timeout %v error = %v, want cmd.ErrUsage", timeout, err)
			}
			if out != "" {
				t.Errorf("stdout = %q, want nothing", out)
			}
			if calls := f.calls(); len(calls) != 0 {
				t.Errorf("ran %d commands, want none", len(calls))
			}
			if !exists(t, f.claudeSkill()) || !exists(t, f.opencodeSkill()) {
				t.Error("a skill was removed")
			}
		})
	}
}

// TestUninstallForeignEntryKept checks a dash-api entry dash-cli did not add
// is left in place and reported as such, for each agent, without failing the
// action.
func TestUninstallForeignEntryKept(t *testing.T) {
	const (
		claudeForeign   = `{"mcpServers":{"dash-api":{"type":"stdio","command":"uvx","args":["dash-mcp-server"]}}}`
		opencodeForeign = `{"mcp":{"servers":{"dash-api":{"type":"remote","url":"https://mcp.example.com/dash","headers":{"Authorization":"Bearer SECRET"}}}}}`
		desktopForeign  = `{"mcpServers":{"dash-api":{"command":"npx","args":["some-other-dash-api"],"env":{"API_KEY":"SECRET"}}}}`
	)
	f := newFake(t, "claude", "opencode")
	f.addDesktop(t)
	writeFile(t, f.claudeJSON(), claudeForeign)
	writeFile(t, f.opencodeJSON(), opencodeForeign)
	writeFile(t, f.desktopJSON(), desktopForeign)
	useUninstall(t, f)

	out, err := runUninstall(t, []string{"-y"}, validConfig(), failReader{t})
	if err != nil {
		t.Fatalf("uninstall error = %v, want nil: a foreign entry is not a failure\nstdout:\n%s", err, out)
	}

	for _, a := range []struct{ name, path string }{
		{"Claude Code", f.claudeJSON()},
		{"Claude Desktop", f.desktopJSON()},
		{"opencode", f.opencodeJSON()},
	} {
		line := ""
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, a.name+": ") {
				line = l
			}
		}
		if line == "" {
			t.Errorf("stdout has no %s result line\nstdout:\n%s", a.name, out)
			continue
		}
		for _, want := range []string{"not added by dash-cli", a.path} {
			if !strings.Contains(line, want) {
				t.Errorf("%s line = %q, want it to contain %q", a.name, line, want)
			}
		}
		if strings.Contains(line, `"dash-api" removed`) || strings.Contains(line, `"dash-api" not found`) {
			t.Errorf("%s line = %q, want it to say the entry was left in place", a.name, line)
		}
	}
	if got := f.mcpRemoves("claude"); len(got) != 0 {
		t.Errorf("claude removes = %q, want none for a foreign entry", got)
	}
	for path, want := range map[string]string{
		f.claudeJSON():   claudeForeign,
		f.opencodeJSON(): opencodeForeign,
		f.desktopJSON():  desktopForeign,
	} {
		if got := readFile(t, path); got != want {
			t.Errorf("%s changed:\n got: %s\nwant: %s", path, got, want)
		}
	}
}
