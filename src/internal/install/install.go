// Package install registers dash-cli with the coding agents found on the
// machine: it adds the "dash-api" MCP server through each agent's own CLI (or,
// for Claude Desktop, which has none, by editing its config file) and writes
// the dash-docs skill into the agent's user-level skills directory where the
// agent has one. Uninstall takes both back out.
//
// Everything that touches the world outside the process (home directory,
// environment, PATH lookups and running commands) goes through Env, so tests
// never run a real agent or write real agent config.
package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/antavik/dash-cli/src/skills"
)

const (
	// ServerName is the MCP server name registered in every agent.
	ServerName = "dash-api"
	// SkillName is the skill directory name and its frontmatter name.
	SkillName = "dash-docs"
)

// Agent IDs, as reported in Agent.ID.
const (
	claudeID   = "claude"
	desktopID  = "claude-desktop"
	opencodeID = "opencode"
)

// waitDelay bounds how long a command may linger after its context is done
// and it was sent an interrupt, before it is killed.
const waitDelay = 5 * time.Second

// Env is everything install touches outside the process, so tests can fake it.
type Env struct {
	Home     string
	Getenv   func(string) string
	LookPath func(string) (string, error)
	// Run runs name with args and returns its combined stdout+stderr.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Exe is the dash-cli path registered as the MCP command. OSEnv leaves it
	// empty; the caller sets it from ExePath.
	Exe string
	// GOOS is the operating system, as runtime.GOOS. It decides where Claude
	// Desktop keeps its config; an unknown or empty GOOS finds no Claude Desktop.
	GOOS string
}

// OSEnv returns the real Env, without Exe: the user's home directory,
// os.Getenv, exec.LookPath, a runner that runs commands from the home
// directory and runtime.GOOS.
func OSEnv() (Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Env{}, fmt.Errorf("home directory: %w", err)
	}
	return Env{
		Home:     home,
		Getenv:   os.Getenv,
		LookPath: exec.LookPath,
		Run:      execRun(home),
		GOOS:     runtime.GOOS,
	}, nil
}

// execRun returns a Run that runs commands without a shell, from dir home,
// capturing their combined output. When ctx is done the command gets an
// interrupt and, after waitDelay, is killed. A failure names the command and
// carries its trimmed output, e.g. "claude mcp add-json: exit status 1: <output>".
func execRun(home string) func(ctx context.Context, name string, args ...string) ([]byte, error) {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: name is an agent binary from LookPath, args are fixed by this package
		cmd.Dir = home
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = waitDelay
		out, err := cmd.CombinedOutput()
		if err != nil {
			label := strings.Join(append([]string{filepath.Base(name)}, args[:min(len(args), 2)]...), " ")
			// A command stopped by ctx exits with "signal: interrupt"; report
			// the deadline or cancel instead, so -timeout gets the blame.
			if ctxErr := ctx.Err(); ctxErr != nil {
				err = fmt.Errorf("%w (%w)", ctxErr, err)
			}
			if msg := strings.TrimSpace(string(out)); msg != "" {
				return out, fmt.Errorf("%s: %w: %s", label, err, msg)
			}
			return out, fmt.Errorf("%s: %w", label, err)
		}
		return out, nil
	}
}

// ExePath picks the dash-cli path to register as the MCP command. It prefers
// the "dash-cli" found on PATH when that is the same file as executable, so an
// upgrade-stable symlink (e.g. /opt/homebrew/bin/dash-cli) is registered
// rather than a versioned path behind it; otherwise it uses executable.
//
// It fails when the chosen path, with symlinks resolved, is temporary: inside
// tempDir, under /tmp/ or /private/tmp/, or in a Go build cache ("go run").
// The returned path is not resolved.
func ExePath(executable string, lookPath func(string) (string, error), tempDir string) (string, error) {
	candidate := executable
	if lp, err := lookPath("dash-cli"); err == nil && sameFile(lp, executable) {
		candidate = lp
	}
	if !filepath.IsAbs(candidate) {
		return "", fmt.Errorf("dash-cli path %q is not absolute", candidate)
	}

	resolved := resolve(candidate)
	if isUnder(resolved, resolve(tempDir)) ||
		isUnder(resolved, "/tmp") || isUnder(resolved, "/private/tmp") ||
		inGoBuildDir(resolved) {
		return "", fmt.Errorf("dash-cli runs from a temporary path (%s); run install from an installed dash-cli, not \"go run\"", candidate)
	}
	return candidate, nil
}

// goBuildDir matches the directory name "go run" builds into, e.g. go-build4242.
var goBuildDir = regexp.MustCompile(`^go-build\d+$`)

// inGoBuildDir reports whether any element of p is a Go build directory.
func inGoBuildDir(p string) bool {
	for _, elem := range strings.Split(p, string(filepath.Separator)) {
		if goBuildDir.MatchString(elem) {
			return true
		}
	}
	return false
}

// sameFile reports whether a and b name the same existing file.
func sameFile(a, b string) bool {
	ia, err := os.Stat(a)
	if err != nil {
		return false
	}
	ib, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ia, ib)
}

// resolve returns p with symlinks resolved, or p cleaned when that fails
// (e.g. p does not exist). An empty p stays empty.
func resolve(p string) string {
	if p == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// isUnder reports whether p is strictly inside dir. An empty dir (or "/")
// contains nothing, so a missing tempDir never rejects every path.
func isUnder(p, dir string) bool {
	dir = strings.TrimSuffix(dir, string(filepath.Separator))
	return dir != "" && strings.HasPrefix(p, dir+string(filepath.Separator))
}

// Agent is a supported coding agent and whether it is installed.
type Agent struct {
	ID   string // "claude" | "claude-desktop" | "opencode"
	Name string // "Claude Code" | "Claude Desktop" | "opencode"
	// Path is the binary path from LookPath or, for Claude Desktop, its config
	// file; "" when not found.
	Path    string
	NoMCP   string // non-empty reason when the MCP server can't be installed
	NoSkill string // non-empty reason when the skill is not installed on disk
	Note    string // non-empty advice to show before installing or uninstalling
}

// versionRE finds the first x.y.z version, with or without a "v" prefix.
var versionRE = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)`)

// Detect returns exactly three agents, claude, claude-desktop then opencode,
// whether found or not. Claude Code and opencode are looked up on PATH,
// Claude Desktop by its config directory (see detectDesktop). For a found
// opencode it runs "opencode --version": the MCP server needs opencode v2 or
// later, so an older or unknown version sets NoMCP. Detect never runs claude
// and runs nothing for Claude Desktop; neither ever has NoMCP.
func Detect(ctx context.Context, env Env) []Agent {
	claude := Agent{ID: claudeID, Name: "Claude Code", Path: lookPath(env, "claude")}
	opencode := Agent{ID: opencodeID, Name: "opencode", Path: lookPath(env, "opencode")}
	if opencode.Path != "" {
		opencode.NoMCP = opencodeNoMCP(ctx, env, opencode.Path)
	}
	return []Agent{claude, detectDesktop(env), opencode}
}

// lookPath returns the path of name on PATH, or "" when it is not found.
func lookPath(env Env, name string) string {
	p, err := env.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

// opencodeNoMCP returns why the MCP server can't be added to the opencode at
// path, or "" when its version is 2 or later.
func opencodeNoMCP(ctx context.Context, env Env, path string) string {
	const unknown = "MCP needs opencode v2, version unknown"
	out, err := env.Run(ctx, path, "--version")
	if err != nil {
		return unknown
	}
	m := versionRE.FindStringSubmatch(string(out))
	if m == nil {
		return unknown
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return unknown
	}
	if major < 2 {
		return fmt.Sprintf("MCP needs opencode v2, found %s.%s.%s", m[1], m[2], m[3])
	}
	return ""
}

// Result is the outcome of installing into one agent.
type Result struct {
	Agent     Agent
	MCPErr    error
	SkillPath string // target SKILL.md path (set whenever it could be computed)
	SkillErr  error
}

// Failed reports whether either step failed.
func (r Result) Failed() bool {
	return r.MCPErr != nil || r.SkillErr != nil
}

// Install adds the MCP server (unless a.NoMCP is set) and then writes the
// skill (unless a.NoSkill is set) for a found agent. The steps are
// independent: an MCP failure still writes the skill. An agent that was not
// found fails both steps without running or writing anything. A step whose context is already done fails
// with an error wrapping ctx.Err() and does nothing.
func Install(ctx context.Context, env Env, a Agent) Result {
	res := Result{Agent: a}
	if a.Path == "" {
		err := fmt.Errorf("%s not found", a.Name)
		res.MCPErr, res.SkillErr = err, err
		return res
	}

	if a.NoMCP == "" {
		if err := ctx.Err(); err != nil {
			res.MCPErr = fmt.Errorf("MCP server not added: %w", err)
		} else {
			res.MCPErr = addServer(ctx, env, a)
		}
	}
	if a.NoSkill != "" {
		return res
	}

	path, err := skillPath(env, a)
	if err != nil {
		res.SkillErr = err
		return res
	}
	res.SkillPath = path
	if err := ctx.Err(); err != nil {
		res.SkillErr = fmt.Errorf("skill not written: %w", err)
		return res
	}
	res.SkillErr = writeSkill(path)
	return res
}

// addServer registers the dash-api MCP server through the agent's CLI.
func addServer(ctx context.Context, env Env, a Agent) error {
	if !filepath.IsAbs(env.Exe) {
		return fmt.Errorf("dash-cli path %q is not absolute", env.Exe)
	}
	switch a.ID {
	case claudeID:
		return addClaudeServer(ctx, env, a.Path)
	case desktopID:
		return addDesktopServer(a.Path, env.Exe)
	case opencodeID:
		_, err := env.Run(ctx, a.Path, "mcp", "add", ServerName, "--global", "--", env.Exe, "mcp")
		return err
	default:
		return fmt.Errorf("unknown agent %q", a.ID)
	}
}

// addClaudeServer replaces any user-scope dash-api entry with dash-cli's.
// Claude has no "add or replace", so the old entry is removed first (a failed
// remove, e.g. no such entry, is ignored). If the add then fails after a
// successful remove, the error says so and gives the command to re-add it.
func addClaudeServer(ctx context.Context, env Env, path string) error {
	payload, err := json.Marshal(struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}{Type: "stdio", Command: env.Exe, Args: []string{"mcp"}})
	if err != nil {
		return fmt.Errorf("MCP server JSON: %w", err)
	}

	_, removeErr := env.Run(ctx, path, "mcp", "remove", "-s", "user", ServerName)
	_, err = env.Run(ctx, path, "mcp", "add-json", "-s", "user", ServerName, string(payload))
	if err == nil {
		return nil
	}
	if removeErr != nil {
		return err
	}
	return fmt.Errorf("%w; previous %q entry was removed (its settings were not kept); to add dash-cli's run: claude mcp add-json -s user %s %s",
		err, ServerName, ServerName, shellQuote(string(payload)))
}

// shellQuote quotes s for a POSIX shell: wrapped in single quotes, with each
// embedded single quote closed, backslash-escaped and reopened.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// skillPath returns the user-level SKILL.md path for the agent:
//
//   - Claude Code: $CLAUDE_CONFIG_DIR (must be absolute) or ~/.claude, then
//     skills/dash-docs/SKILL.md.
//   - opencode: $XDG_CONFIG_HOME when absolute, else ~/.config, then
//     opencode/skills/dash-docs/SKILL.md.
func skillPath(env Env, a Agent) (string, error) {
	var dir string
	switch a.ID {
	case claudeID:
		d, err := claudeConfigDir(env)
		if err != nil {
			return "", err
		}
		dir = d
	case opencodeID:
		dir = opencodeConfigDir(env)
	default:
		return "", fmt.Errorf("unknown agent %q", a.ID)
	}
	return filepath.Join(dir, "skills", SkillName, "SKILL.md"), nil
}

// claudeConfigDir returns Claude Code's config directory: $CLAUDE_CONFIG_DIR,
// which must be absolute, or ~/.claude when it is unset.
func claudeConfigDir(env Env) (string, error) {
	dir := env.Getenv("CLAUDE_CONFIG_DIR")
	switch {
	case dir == "":
		return filepath.Join(env.Home, ".claude"), nil
	case !filepath.IsAbs(dir):
		return "", errors.New("CLAUDE_CONFIG_DIR must be an absolute path")
	}
	return dir, nil
}

// opencodeConfigDir returns opencode's global config directory:
// $XDG_CONFIG_HOME/opencode when $XDG_CONFIG_HOME is absolute, else
// ~/.config/opencode.
func opencodeConfigDir(env Env) string {
	return filepath.Join(xdgConfigHome(env), "opencode")
}

// xdgConfigHome returns $XDG_CONFIG_HOME when it is absolute, else ~/.config.
func xdgConfigHome(env Env) string {
	base := env.Getenv("XDG_CONFIG_HOME")
	if base == "" || !filepath.IsAbs(base) {
		base = filepath.Join(env.Home, ".config")
	}
	return base
}

// writeSkill writes the embedded skill to path, creating its directory and
// overwriting an existing file (following it if it is a symlink).
func writeSkill(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create skill directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(skills.SKILL), 0o600); err != nil {
		return fmt.Errorf("write skill: %w", err)
	}
	return nil
}
