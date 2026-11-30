package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rogpeppe/go-internal/testscript"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
	"github.com/antavik/dash-cli/src/internal/render"
	"github.com/antavik/dash-cli/src/skills"
)

// TestMain lets testdata/script run the CLI as "dash-cli".
func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){"dash-cli": main})
}

// TestScript runs testdata/script, each script against its own fake Dash.
// "exits <code> <cmd> [args...]" checks an exact exit code;
// "mcpcall [-format f] <tool> <json-args>" calls one MCP tool through
// "dash-cli mcp".
func TestScript(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir:                 "testdata/script",
		RequireExplicitExec: true,
		Setup:               setupScript,
		Cmds: map[string]func(*testscript.TestScript, bool, []string){
			"exits":   exits,
			"mcpcall": mcpcall,
		},
	})
}

// setupScript starts a fake Dash for one script: DefaultHandlers plus the
// routes in an optional handlers.json in the script's work dir, a JSON object
// of route to fixture name or "block", such as
// {"GET /docsets/list": "trial_403"}. It sets DASH_API_URL, so every script
// runs in override mode and never starts discovery, and DASH_ADDR, the
// fake's host:port, for cmpenv on output that carries load_urls.
func setupScript(env *testscript.Env) error {
	handlers := dashapitest.DefaultHandlers()
	data, err := os.ReadFile(filepath.Join(env.WorkDir, "handlers.json"))
	switch {
	case err == nil:
		var overrides dashapitest.Handlers
		if err := json.Unmarshal(data, &overrides); err != nil {
			return fmt.Errorf("handlers.json: %w", err)
		}
		maps.Copy(handlers, overrides)
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	// The fake stops when the script ends.
	srv := dashapitest.NewServer(env.T().(testing.TB), handlers)
	env.Setenv("DASH_API_URL", srv.URL)
	env.Setenv("DASH_ADDR", strings.TrimPrefix(srv.URL, "http://"))
	// Keep scripts away from the real agents and their config: PATH holds
	// only dash-cli, so "dash-cli install" can find no claude or opencode,
	// and the agent config directories live in the work dir.
	binDir, err := dashCLIDir(env.Getenv("PATH"))
	if err != nil {
		return err
	}
	env.Setenv("PATH", binDir)
	env.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(env.WorkDir, ".claude-config"))
	env.Setenv("XDG_CONFIG_HOME", filepath.Join(env.WorkDir, ".config"))
	// TestScript has no accessor for the whole environment, which mcpcall
	// passes to the process it starts: keep a snapshot here. A script that
	// runs "env" before mcpcall would need the current values instead.
	env.Values[envKey{}] = slices.Clone(env.Vars)
	return nil
}

// dashCLIDir returns the first directory in path that holds an executable
// dash-cli, which testscript.Main puts on PATH.
func dashCLIDir(path string) (string, error) {
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, "dash-cli"))
		if err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return dir, nil
		}
	}
	return "", errors.New("setup: no dash-cli executable on PATH")
}

// envKey is the env.Values key of the script's environment at setup.
type envKey struct{}

// mcpcallTimeout bounds one mcpcall, so a hung server fails the script
// instead of the whole test binary.
const mcpcallTimeout = 30 * time.Second

// mcpcall starts "dash-cli mcp [-format f]" from the script's PATH with the
// script's environment, calls tool with the JSON object args through an
// mcp.Client over mcp.CommandTransport, and writes the result's text block
// plus a newline to stdout and the server's stderr to stderr. It closes the
// session and fails unless the server exits 0. It fails when the result is
// an error; "! mcpcall" fails unless it is one.
func mcpcall(ts *testscript.TestScript, neg bool, args []string) {
	flags := flag.NewFlagSet("mcpcall", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	format := flags.String("format", "", "the -format of dash-cli mcp")
	if err := flags.Parse(args); err != nil || flags.NArg() != 2 {
		ts.Fatalf("usage: mcpcall [-format f] <tool> <json-args>")
	}
	tool, rawArgs := flags.Arg(0), flags.Arg(1)
	if !json.Valid([]byte(rawArgs)) {
		ts.Fatalf("mcpcall: arguments are not JSON: %s", rawArgs)
	}

	bin := lookPath(ts, "dash-cli")
	argv := []string{"mcp"}
	if *format != "" {
		argv = append(argv, "-format", *format)
	}
	ctx, cancel := context.WithTimeout(context.Background(), mcpcallTimeout)
	defer cancel()
	// The context kills a server that hangs past mcpcallTimeout.
	c := exec.CommandContext(ctx, bin, argv...) //nolint:gosec // bin is the test binary testscript.Main put on PATH as dash-cli.
	c.Dir = ts.MkAbs(".")
	c.Env = ts.Value(envKey{}).([]string)
	var serverErr bytes.Buffer
	c.Stderr = &serverErr

	client := mcp.NewClient(&mcp.Implementation{Name: "mcpcall", Version: "v0.0.1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: c}, nil)
	if err != nil {
		ts.Fatalf("mcpcall: connect to dash-cli mcp: %v\nstderr:\n%s", err, serverErr.String())
	}
	res, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(rawArgs)})
	closeErr := session.Close()
	_, _ = io.WriteString(ts.Stderr(), serverErr.String())
	if callErr != nil {
		ts.Fatalf("mcpcall: call %s: %v", tool, callErr)
	}
	// Close returns CommandTransport's cmd.Wait error, an *exec.ExitError on
	// a non-zero exit, so nil means the server exited 0.
	if closeErr != nil {
		ts.Fatalf("mcpcall: dash-cli mcp did not exit cleanly: %v", closeErr)
	}

	if len(res.Content) != 1 {
		ts.Fatalf("mcpcall: %s returned %d content blocks, want 1 text block", tool, len(res.Content))
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		ts.Fatalf("mcpcall: %s returned a %T block, want text", tool, res.Content[0])
	}
	_, _ = io.WriteString(ts.Stdout(), text.Text+"\n")
	switch {
	case res.IsError && !neg:
		ts.Fatalf("mcpcall: %s returned an error result", tool)
	case !res.IsError && neg:
		ts.Fatalf("mcpcall: %s succeeded, want an error result", tool)
	}
}

// lookPath finds an executable named name on the script's PATH, which
// testscript.Main prepends with the directory holding dash-cli.
func lookPath(ts *testscript.TestScript, name string) string {
	for _, dir := range filepath.SplitList(ts.Getenv("PATH")) {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return p
		}
	}
	ts.Fatalf("mcpcall: %s not found on the script's PATH", name)
	return ""
}

// exits runs a command like exec and fails unless it exits with code.
func exits(ts *testscript.TestScript, neg bool, args []string) {
	if neg {
		ts.Fatalf("unsupported: ! exits")
	}
	if len(args) < 2 {
		ts.Fatalf("usage: exits <code> <command> [args...]")
	}
	want, err := strconv.Atoi(args[0])
	ts.Check(err)
	got := 0
	if err := ts.Exec(args[1], args[2:]...); err != nil {
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			ts.Fatalf("%s: %v", args[1], err)
		}
		got = exit.ExitCode()
	}
	if got != want {
		ts.Fatalf("%s exited with code %d, want %d", args[1], got, want)
	}
}

// fakeName is a command only these tests register. It has one flag of its
// own, -n, and takes at most one positional argument. fake2 has another flag,
// -m, so the tests can check one command's help leaves out the other's flags.
const (
	fakeName     = "fake"
	fakeUsage    = "fake [arg] [-n count]\tdo a fake thing"
	fakeFlagHelp = "a fake count"

	fake2Name     = "fake2"
	fake2Usage    = "fake2 [-m]\tdo another fake thing"
	fake2FlagHelp = "another fake flag"
)

var registerFake sync.Once

// useFake registers the fake commands once per test binary: inside the test,
// not in init, so they stay out of the real binary's help and -count=2 does
// not register them twice.
func useFake(t *testing.T) {
	t.Helper()
	registerFake.Do(func() {
		cmd.Register(cmd.Command{
			Name:  fake2Name,
			Usage: []string{fake2Usage},
			Parse: func(fs *flag.FlagSet, args []string) (cmd.Action, error) {
				fs.Bool("m", false, fake2FlagHelp)
				if _, err := cmd.ParseArgs(fs, args); err != nil {
					return nil, err
				}
				return func(context.Context, config.Config, cmd.IO) error { return nil }, nil
			},
		})
		cmd.Register(cmd.Command{
			Name:  fakeName,
			Usage: []string{fakeUsage},
			Parse: func(fs *flag.FlagSet, args []string) (cmd.Action, error) {
				n := fs.Int("n", 0, fakeFlagHelp)
				a, err := cmd.ParseArgs(fs, args)
				if err != nil {
					return nil, err
				}
				if len(a.Pos) > 0 {
					return nil, errors.New("fake takes at most one argument")
				}
				return func(_ context.Context, cfg config.Config, stdio cmd.IO) error {
					_, err := fmt.Fprintf(stdio.Out, "fake n=%d sub=%s format=%s timeout=%s",
						*n, a.Sub, cfg.Format, cfg.Timeout)
					return err
				}, nil
			},
		})
	})
}

// parse runs parseCommandLine the way main does, with a fresh FlagSet and
// Config.
func parse(argv []string) (cmd.Action, *config.Config, error) {
	var cfg config.Config
	action, err := parseCommandLine(newFlagSet(&cfg), &cfg, argv)
	return action, &cfg, err
}

// runAction runs action with buffers for stdout and stderr.
func runAction(t *testing.T, action cmd.Action, cfg config.Config) (stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := action(t.Context(), cfg, cmd.IO{In: strings.NewReader(""), Out: &out, Err: &errOut}); err != nil {
		t.Fatalf("action error = %v", err)
	}
	return out.String(), errOut.String()
}

func TestParseCommandLineValid(t *testing.T) {
	useFake(t)
	valid := [][]string{
		{"fake"},
		{"fake", "x"},
		{"fake", "-n", "3", "x"},
		{"fake", "x", "-n", "3"},
		{"fake", "x", "--n=3"},
		// Global flags before the command, after it and after operands.
		{"-f", "markdown", "fake"},
		{"-format", "markdown", "-timeout", "5s", "fake", "x"},
		{"fake", "-format", "markdown", "x"},
		{"fake", "x", "-timeout=5s", "-api-url", "http://127.0.0.1:1"},
		{"-v", "fake", "-no-auto-launch", "-auto-setup"},
		// Unlike glinet-cli, the timeout is not checked here (design §9:
		// every config check lives in WithService).
		{"-timeout", "0", "fake"},
		{"fake", "-timeout", "-1s"},
		{"-timeout", "0", "fake", "-h"},
	}
	for _, args := range valid {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			action, _, err := parse(args)
			if err != nil || action == nil {
				t.Errorf("parseCommandLine(%q) = action %v, error %v; want an action", args, action != nil, err)
			}
		})
	}
}

func TestParseCommandLineInvalid(t *testing.T) {
	useFake(t)
	invalid := [][]string{
		{"nosuch"},
		{"nosuch", "-h"},
		{"help", "nosuch"},
		{"help", fakeName, "extra"},
		{"fake", "a", "b"},
		{"fake", "-bogus"},
		{"fake", "x", "-bogus"},
		{"-bogus", "fake"},
		// -n belongs to fake; before the command it is an unknown global flag.
		{"-n", "3", "fake"},
	}
	for _, args := range invalid {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			action, _, err := parse(args)
			if err == nil || action != nil {
				t.Errorf("parseCommandLine(%q) = action %v, error %v; want an error", args, action != nil, err)
			}
			if errors.Is(err, errNoCommand) {
				t.Errorf("parseCommandLine(%q) error = errNoCommand, want a usage error", args)
			}
		})
	}
}

// TestParseCommandLine is the parse table of the real commands main.go
// imports (glinet-cli's pattern). Only parsing runs here, never an action.
func TestParseCommandLine(t *testing.T) {
	for _, name := range []string{"docsets", "search", "page", "fts", "skill", "mcp", "install"} {
		if _, ok := cmd.Lookup(name); !ok {
			t.Fatalf("command %q is not registered: main.go must blank-import src/cmd/%s", name, name)
		}
	}
	const u = "http://127.0.0.1:1/Dash/x/page.html#frag"
	tests := []struct {
		args       []string
		wantErr    bool
		wantFormat string // the global -format after parsing; "" means the default, json
	}{
		// Valid.
		{args: []string{"docsets"}},
		{args: []string{"search", "q", "-d", "a"}},
		{args: []string{"search", "-d", "a,b", "q", "-limit", "5", "-no-snippets"}},
		{args: []string{"search", "q", "-d", "a", "-d", "b"}},
		{args: []string{"search", "a query with spaces", "-d", "a"}},
		{args: []string{"page", u}},
		{args: []string{"page", u, "-offset", "100"}},
		{args: []string{"page", "-offset", "100", u}},
		{args: []string{"fts", "enable", "ID"}},
		// Global flags before and after each command.
		{args: []string{"-f", "markdown", "docsets"}, wantFormat: "markdown"},
		{args: []string{"docsets", "-format", "markdown", "-timeout", "5s"}, wantFormat: "markdown"},
		{args: []string{"-v", "search", "q", "-d", "a"}},
		{args: []string{"search", "q", "-f", "markdown", "-d", "a", "-no-auto-launch"}, wantFormat: "markdown"},
		{args: []string{"-timeout", "5s", "page", u}},
		{args: []string{"page", u, "-api-url", "http://127.0.0.1:9", "-offset", "5", "-f", "markdown"}, wantFormat: "markdown"},
		{args: []string{"-format", "markdown", "fts", "enable", "ID"}, wantFormat: "markdown"},
		{args: []string{"fts", "enable", "ID", "-auto-setup", "-f", "markdown"}, wantFormat: "markdown"},
		{args: []string{"fts", "-v", "enable", "ID"}},
		{args: []string{"skill"}},
		{args: []string{"skill", "-f", "markdown"}, wantFormat: "markdown"},
		{args: []string{"mcp"}},
		{args: []string{"mcp", "-format", "markdown"}, wantFormat: "markdown"},
		{args: []string{"-f", "markdown", "mcp"}, wantFormat: "markdown"},
		{args: []string{"-timeout", "100ms", "mcp", "-v", "-auto-setup"}},
		{args: []string{"install", "-y"}},

		// Invalid.
		{args: []string{"docsets", "extra"}, wantErr: true},
		{args: []string{"search"}, wantErr: true},
		{args: []string{"search", "-d", "a"}, wantErr: true},
		{args: []string{"search", "", "-d", "a"}, wantErr: true},
		{args: []string{"search", "q"}, wantErr: true},
		{args: []string{"search", "q", "extra", "-d", "a"}, wantErr: true},
		{args: []string{"page"}, wantErr: true},
		{args: []string{"page", "-offset", "5"}, wantErr: true},
		{args: []string{"page", "a", "b"}, wantErr: true},
		{args: []string{"fts"}, wantErr: true},
		{args: []string{"fts", "enable"}, wantErr: true},
		{args: []string{"fts", "enable", "a", "b"}, wantErr: true},
		{args: []string{"fts", "disable", "x"}, wantErr: true},
		{args: []string{"fts", "ID"}, wantErr: true},
		{args: []string{"skill", "x"}, wantErr: true},
		{args: []string{"mcp", "x"}, wantErr: true},
		{args: []string{"mcp", "-format", "markdown", "x"}, wantErr: true},
		{args: []string{"install", "x"}, wantErr: true},
		// An unknown flag on each command, including another command's flag.
		{args: []string{"docsets", "-bogus"}, wantErr: true},
		{args: []string{"docsets", "-limit", "5"}, wantErr: true},
		{args: []string{"search", "q", "-d", "a", "-bogus"}, wantErr: true},
		{args: []string{"search", "q", "-d", "a", "-offset", "5"}, wantErr: true},
		{args: []string{"page", u, "-bogus"}, wantErr: true},
		{args: []string{"page", u, "-d", "a"}, wantErr: true},
		{args: []string{"fts", "enable", "ID", "-bogus"}, wantErr: true},
		{args: []string{"fts", "-bogus", "enable", "ID"}, wantErr: true},
		{args: []string{"skill", "-bogus"}, wantErr: true},
		{args: []string{"skill", "-offset", "5"}, wantErr: true},
		{args: []string{"mcp", "-bogus"}, wantErr: true},
		{args: []string{"mcp", "-limit", "5"}, wantErr: true},
		// Bad flag values.
		{args: []string{"search", "q", "-d", "a", "-limit", "abc"}, wantErr: true},
		{args: []string{"search", "q", "-d", "a", "-limit"}, wantErr: true},
		{args: []string{"page", u, "-offset", "abc"}, wantErr: true},
		{args: []string{"page", u, "-offset"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			action, cfg, err := parse(tt.args)
			if tt.wantErr {
				if err == nil || action != nil {
					t.Errorf("parseCommandLine(%q) = action %v, error %v; want an error", tt.args, action != nil, err)
				}
				if errors.Is(err, errNoCommand) {
					t.Errorf("parseCommandLine(%q) error = errNoCommand, want a usage error", tt.args)
				}
				return
			}
			if err != nil || action == nil {
				t.Fatalf("parseCommandLine(%q) = action %v, error %v; want an action", tt.args, action != nil, err)
			}
			want := tt.wantFormat
			if want == "" {
				want = "json"
			}
			if cfg.Format != want {
				t.Errorf("parseCommandLine(%q) config Format = %q, want %q", tt.args, cfg.Format, want)
			}
		})
	}
}

func TestParseCommandLineNoCommand(t *testing.T) {
	useFake(t)
	for _, args := range [][]string{nil, {}, {"-v"}, {"-f", "json", "-timeout", "5s"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			action, _, err := parse(args)
			if !errors.Is(err, errNoCommand) {
				t.Errorf("parseCommandLine(%q) error = %v, want errNoCommand", args, err)
			}
			if action != nil {
				t.Errorf("parseCommandLine(%q) returned an action with errNoCommand", args)
			}
		})
	}
}

// TestParseCommandLineGlobalFlags checks that global flags reach the Config
// wherever they appear, and the command's own flags reach the command.
func TestParseCommandLineGlobalFlags(t *testing.T) {
	useFake(t)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"fake"}, "fake n=0 sub= format=json timeout=30s"},
		{[]string{"-f", "markdown", "fake", "-n", "3", "x", "-timeout", "5s"}, "fake n=3 sub=x format=markdown timeout=5s"},
		{[]string{"fake", "x", "-format", "markdown", "-n=7"}, "fake n=7 sub=x format=markdown timeout=30s"},
		{[]string{"-timeout", "1m", "fake", "-f", "json"}, "fake n=0 sub= format=json timeout=1m0s"},
		{[]string{"-timeout", "0", "fake"}, "fake n=0 sub= format=json timeout=0s"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			action, cfg, err := parse(tt.args)
			if err != nil {
				t.Fatalf("parseCommandLine(%q) error = %v", tt.args, err)
			}
			if got, _ := runAction(t, action, *cfg); got != tt.want {
				t.Errorf("parseCommandLine(%q) action wrote %q, want %q", tt.args, got, tt.want)
			}
		})
	}

	t.Run("api-url and switches", func(t *testing.T) {
		args := []string{"-v", "fake", "-api-url", "http://127.0.0.1:9", "-no-auto-launch", "-auto-setup"}
		_, cfg, err := parse(args)
		if err != nil {
			t.Fatalf("parseCommandLine(%q) error = %v", args, err)
		}
		if !cfg.Verbose || !cfg.NoAutoLaunch || !cfg.AutoSetup || cfg.APIURL != "http://127.0.0.1:9" {
			t.Errorf("parseCommandLine(%q) config = %+v, want Verbose, NoAutoLaunch, AutoSetup and APIURL set", args, *cfg)
		}
	})
}

// setVersion sets the build version for one test.
func setVersion(t *testing.T, v string) {
	t.Helper()
	old := version
	version = v
	t.Cleanup(func() { version = old })
}

// TestVersion checks -version prints the build's version by itself: the
// Config's Version is left empty, as parseCommandLine leaves it.
func TestVersion(t *testing.T) {
	useFake(t)
	setVersion(t, "1.2.3")

	for _, args := range [][]string{{"-version"}, {"fake", "-version"}, {"fake", "x", "-version"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			action, cfg, err := parse(args)
			if err != nil {
				t.Fatalf("parseCommandLine(%q) error = %v", args, err)
			}
			stdout, stderr := runAction(t, action, *cfg)
			if want := "dash-cli 1.2.3\n"; stdout != want {
				t.Errorf("%q wrote %q to stdout, want %q", args, stdout, want)
			}
			if stderr != "" {
				t.Errorf("%q wrote %q to stderr, want nothing", args, stderr)
			}
		})
	}
}

// helpOutput parses args, which must give a help action, and returns what it
// writes to stdout. Help never writes to stderr.
func helpOutput(t *testing.T, args []string) string {
	t.Helper()
	action, cfg, err := parse(args)
	if err != nil {
		t.Fatalf("parseCommandLine(%q) error = %v", args, err)
	}
	stdout, stderr := runAction(t, action, *cfg)
	if stderr != "" {
		t.Errorf("%q wrote %q to stderr, want nothing", args, stderr)
	}
	return stdout
}

// wantUsageHead and wantUsageTail are the parts of the top-level help that do not
// depend on the registered commands, copied from design §9. The commands
// are listed between them.
const (
	wantUsageHead = "Usage: dash-cli [flags] <command>\n\nCommands:\n"
	wantUsageTail = `Environment:
  DASH_API_URL   Dash API base URL; skips discovery (loopback only)

Flags:
  -f, -format json|markdown   output format (default json)
  -timeout 30s                deadline for each operation
  -no-auto-launch             never launch Dash
  -auto-setup                 let dash-cli turn on Dash's API in its preferences
  -api-url URL                Dash API base URL (env DASH_API_URL)
  -v                          debug logs to stderr
  -version                    print version and exit

Run "dash-cli help <command>" for command details.
`
)

// hasFlag reports whether help lists flag name as a whole word, so "-v"
// does not match inside "-version" and "-n" not inside "[-n count]".
func hasFlag(help, name string) bool {
	return regexp.MustCompile(`(?m)(^|[\s,])-` + regexp.QuoteMeta(name) + `([\s,]|$)`).MatchString(help)
}

// checkTopLevelHelp checks got is the design §9 usage with every registered
// command and every global flag, and none of the commands' own flags.
func checkTopLevelHelp(t *testing.T, got string) {
	t.Helper()
	if !strings.HasPrefix(got, wantUsageHead) {
		t.Errorf("help does not start with %q:\n%s", wantUsageHead, got)
	}
	if i := strings.Index(got, "\nEnvironment:\n"); i < 0 {
		t.Errorf("help has no Environment section:\n%s", got)
	} else if tail := got[i+1:]; tail != wantUsageTail {
		t.Errorf("help from \"Environment:\" on =\n%s\nwant (design §9):\n%s", tail, wantUsageTail)
	}

	// A flag added to config later must not go missing from the help.
	var cfg config.Config
	names := []string{"version"}
	newFlagSet(&cfg).VisitAll(func(f *flag.Flag) { names = append(names, f.Name) })
	for _, name := range names {
		if !hasFlag(got, name) {
			t.Errorf("help does not list global flag -%s:\n%s", name, got)
		}
	}

	for _, s := range []string{fakeFlagHelp, fake2FlagHelp} {
		if strings.Contains(got, s) {
			t.Errorf("help shows a command's own flag (%q):\n%s", s, got)
		}
	}
	// Every registered command is listed with its synopsis and summary.
	for _, c := range cmd.All() {
		for _, u := range c.Usage {
			synopsis, summary, _ := strings.Cut(u, "\t")
			if !strings.Contains(got, synopsis) || !strings.Contains(got, summary) {
				t.Errorf("help lacks %s usage %q:\n%s", c.Name, u, got)
			}
		}
	}
}

func TestTopLevelHelp(t *testing.T) {
	useFake(t)
	var first string
	for i, args := range [][]string{{"help"}, {"-h"}, {"-help"}, {"--help"}, {"help", "help"}, {"help", "-h"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			got := helpOutput(t, args)
			checkTopLevelHelp(t, got)
			if i == 0 {
				first = got
			} else if got != first {
				t.Errorf("%q help differs from \"help\":\n%s\nwant:\n%s", args, got, first)
			}
		})
	}
}

// TestCommandHelp checks each help form for a command prints the same text,
// with its own flags and without global or other commands' flags.
func TestCommandHelp(t *testing.T) {
	useFake(t)
	// Global flags stay out of a command's help.
	globals := []string{"-api-url", "-timeout", "-no-auto-launch", "-format", "Environment:"}
	fakeSynopsis, fakeSummary, _ := strings.Cut(fakeUsage, "\t")
	fake2Synopsis, fake2Summary, _ := strings.Cut(fake2Usage, "\t")

	tests := []struct {
		name    string
		forms   [][]string // each must print the same help
		want    []string
		flag    string // its own flag, listed as a whole word
		notWant []string
	}{
		{
			name:    fakeName,
			forms:   [][]string{{"help", fakeName}, {fakeName, "-h"}, {fakeName, "x", "-help"}, {"-v", fakeName, "--help"}},
			want:    []string{"Usage:", "dash-cli " + fakeSynopsis, fakeSummary, "Flags:", fakeFlagHelp},
			flag:    "n",
			notWant: append([]string{fake2FlagHelp}, globals...),
		},
		{
			name:    fake2Name,
			forms:   [][]string{{"help", fake2Name}, {fake2Name, "-h"}},
			want:    []string{"Usage:", "dash-cli " + fake2Synopsis, fake2Summary, "Flags:", fake2FlagHelp},
			flag:    "m",
			notWant: append([]string{fakeFlagHelp}, globals...),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var first string
			for i, args := range tt.forms {
				t.Run(strings.Join(args, " "), func(t *testing.T) {
					got := helpOutput(t, args)
					for _, s := range tt.want {
						if !strings.Contains(got, s) {
							t.Errorf("%q help lacks %q:\n%s", args, s, got)
						}
					}
					if !hasFlag(got, tt.flag) {
						t.Errorf("%q help does not list -%s:\n%s", args, tt.flag, got)
					}
					for _, s := range tt.notWant {
						if strings.Contains(got, s) {
							t.Errorf("%q help shows %q:\n%s", args, s, got)
						}
					}
					if i == 0 {
						first = got
					} else if got != first {
						t.Errorf("%q help differs from %q:\n%s\nwant:\n%s", args, tt.forms[0], got, first)
					}
				})
			}
		})
	}
}

// TestEveryCommandHelp checks each registered command's help shows its forms
// and none of the global flags, and that its flags do not clash with global
// ones.
func TestEveryCommandHelp(t *testing.T) {
	useFake(t)
	for _, c := range cmd.All() {
		t.Run(c.Name+" parse", func(t *testing.T) {
			// A command flag that clashes with a global flag panics here.
			_, _, _ = parse([]string{c.Name})
		})
		t.Run(c.Name, func(t *testing.T) {
			got := helpOutput(t, []string{"help", c.Name})
			for _, u := range c.Usage {
				synopsis, _, _ := strings.Cut(u, "\t")
				if !strings.Contains(got, "dash-cli "+synopsis) {
					t.Errorf("%s help lacks %q:\n%s", c.Name, "dash-cli "+synopsis, got)
				}
			}
			if strings.Contains(got, "-api-url") {
				t.Errorf("%s help shows global flags:\n%s", c.Name, got)
			}
		})
	}
}

func TestExitCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, 0},
		{"canceled", context.Canceled, 130},
		{"wrapped canceled", fmt.Errorf("op: %w", context.Canceled), 130},
		{"invalid input", &dashapi.Error{Kind: dashapi.InvalidInput, Msg: "bad"}, 2},
		{"unavailable", &dashapi.Error{Kind: dashapi.Unavailable, Msg: "down"}, 3},
		{"trial expired", &dashapi.Error{Kind: dashapi.TrialExpired, Msg: "trial"}, 4},
		{"timeout", &dashapi.Error{Kind: dashapi.Timeout, Msg: "slow"}, 5},
		{"failed", &dashapi.Error{Kind: dashapi.Failed, Msg: "broke"}, 1},
		{"wrapped dashapi", fmt.Errorf("op: %w", &dashapi.Error{Kind: dashapi.Unavailable, Msg: "down"}), 3},
		{"usage", cmd.ErrUsage, 2},
		{"wrapped usage", fmt.Errorf("%w: search needs a query", cmd.ErrUsage), 2},
		{"plain", errors.New("boom"), 1},
		{"deadline", context.DeadlineExceeded, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exitCode(tt.err); got != tt.want {
				t.Errorf("exitCode(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestErrorLine(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"dashapi with hint", &dashapi.Error{Kind: dashapi.Unavailable, Msg: "Dash is not running.", Hint: dashapi.HintEnableDash},
			"dash-cli: Dash is not running. " + dashapi.HintEnableDash},
		{"dashapi without hint", &dashapi.Error{Kind: dashapi.Failed, Msg: "internal error"}, "dash-cli: internal error"},
		// Found with errors.As, like exitCode: the hint is what an agent acts on.
		{"wrapped dashapi with hint", fmt.Errorf("op: %w", &dashapi.Error{Kind: dashapi.Unavailable, Msg: "down", Hint: dashapi.HintEnableDash}),
			"dash-cli: down " + dashapi.HintEnableDash},
		{"plain", errors.New("boom"), "dash-cli: boom"},
		{"usage", fmt.Errorf("%w: search needs a query", cmd.ErrUsage), "dash-cli: usage: search needs a query"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := errorLine(tt.err); got != tt.want {
				t.Errorf("errorLine(%v) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

// TestRun checks run hands the action a live context with no deadline, the
// process's standard streams and the Config with Version set to the build's
// version, and returns the action's error. The signal wiring is not tested.
func TestRun(t *testing.T) {
	setVersion(t, "9.9.9")
	want := errors.New("action failed")
	cfg := config.Config{Format: "markdown", Timeout: 5 * time.Second, APIURL: "http://127.0.0.1:1", Verbose: true}
	wantCfg := cfg
	wantCfg.Version = "9.9.9"
	called := false
	err := run(cfg, func(ctx context.Context, got config.Config, stdio cmd.IO) error {
		called = true
		if _, ok := ctx.Deadline(); ok {
			t.Error("run's context has a deadline, want none")
		}
		if ctx.Err() != nil {
			t.Errorf("run's context is done: %v", ctx.Err())
		}
		if got != wantCfg {
			t.Errorf("run passed config %+v, want %+v", got, wantCfg)
		}
		if stdio.In != os.Stdin || stdio.Out != os.Stdout || stdio.Err != os.Stderr {
			t.Errorf("run passed IO %+v, want os.Stdin, os.Stdout and os.Stderr", stdio)
		}
		return want
	})
	if !called {
		t.Fatal("run did not call the action")
	}
	if !errors.Is(err, want) {
		t.Errorf("run() error = %v, want %v", err, want)
	}
}

// A synopsis wider than synopsisMax puts its summary on the next line, and
// every summary starts in the same column.
func TestPrintUsageAlignsSummaries(t *testing.T) {
	var b strings.Builder
	printUsage(&b)
	got := b.String()
	lines := strings.Split(got, "\n")
	col := -1
	for _, c := range cmd.All() {
		for _, u := range c.Usage {
			synopsis, summary, _ := strings.Cut(u, "\t")
			for i, l := range lines {
				if !strings.HasPrefix(l, "  "+synopsis) {
					continue
				}
				if len(synopsis) > synopsisMax {
					if l != "  "+synopsis || i+1 == len(lines) {
						t.Fatalf("long synopsis %q not alone on its line:\n%s", synopsis, got)
					}
					l = lines[i+1]
				}
				at := strings.Index(l, summary)
				if at < 0 {
					t.Fatalf("summary %q not found after %q:\n%s", summary, synopsis, got)
				}
				if col >= 0 && at != col {
					t.Errorf("summary %q starts at column %d, want %d:\n%s", summary, at, col, got)
				}
				col = at
				break
			}
		}
	}
	if col < 0 {
		t.Fatal("no command summaries found")
	}
	for _, l := range lines {
		if utf8.RuneCountInString(l) > 80 {
			t.Errorf("help line is %d columns, want at most 80: %q", utf8.RuneCountInString(l), l)
		}
	}
}

// skillShLines returns the lines inside the ```sh blocks of md, without
// blank lines and # comments.
func skillShLines(md string) []string {
	var lines []string
	open, inSh := false, false // inside a fenced block; inside a ```sh block
	for l := range strings.Lines(md) {
		trimmed := strings.TrimSpace(l)
		if info, ok := strings.CutPrefix(trimmed, "```"); ok {
			if open {
				open, inSh = false, false
			} else {
				open, inSh = true, strings.TrimSpace(info) == "sh"
			}
			continue
		}
		if !inSh || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		lines = append(lines, trimmed)
	}
	return lines
}

// shellMeta holds the characters that strings.Fields does not lex the way a
// shell does: pipes, quotes, variables, redirects, separators and escapes.
const shellMeta = "|\"'$`<>&;\\"

// passesFormat reports whether args set -f or -format.
func passesFormat(args []string) bool {
	for _, a := range args {
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if strings.HasPrefix(a, "-") && (name == "f" || name == "format") {
			return true
		}
	}
	return false
}

// checkSkillExample parses one ```sh line of SKILL.md the way main does and
// returns the command it names.
func checkSkillExample(line string) (string, error) {
	if i := strings.IndexAny(line, shellMeta); i >= 0 {
		return "", fmt.Errorf("contains %q; examples must be plain lines that strings.Fields splits like a shell", line[i])
	}
	fields := strings.Fields(line)
	if len(fields) == 0 || fields[0] != "dash-cli" {
		return "", errors.New(`does not start with "dash-cli"; sh blocks hold only dash-cli examples`)
	}
	args := fields[1:]
	if !passesFormat(args) {
		return "", errors.New("does not pass -f")
	}
	action, cfg, err := parse(args)
	if err != nil {
		return "", fmt.Errorf("parseCommandLine: %w", err)
	}
	if action == nil {
		return "", errors.New("parseCommandLine returned no action")
	}
	if _, _, err := render.ParseFormat(cfg.Format); err != nil {
		return "", err
	}
	for _, a := range args {
		if _, ok := cmd.Lookup(a); ok {
			return a, nil
		}
	}
	return "", errors.New("names no command")
}

func TestCheckSkillExample(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		wantCmd string // "" means an error is wanted
	}{
		{"docsets", "dash-cli docsets -f json", "docsets"},
		{"search", "dash-cli search Context -d go -f md", "search"},
		{"page with offset", "dash-cli page http://127.0.0.1:50001/Dash/x/index.html -offset 100 -f md", "page"},
		{"format before command", "dash-cli -format markdown docsets", "docsets"},
		{"format with equals", "dash-cli docsets -f=json", "docsets"},
		{"no format", "dash-cli docsets", ""},
		{"bad format", "dash-cli docsets -f xml", ""},
		{"unknown flag", "dash-cli docsets -f json -bogus", ""},
		{"unknown command", "dash-cli bogus -f json", ""},
		{"missing docset", "dash-cli search Context -f md", ""},
		{"pipe", "dash-cli docsets -f json | jq .", ""},
		{"double quote", `dash-cli search "a b" -d go -f md`, ""},
		{"single quote", "dash-cli search 'a b' -d go -f md", ""},
		{"variable", "dash-cli page $URL -f md", ""},
		{"redirect", "dash-cli docsets -f json > out.json", ""},
		{"other program", "mkdir -p dir -f", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := checkSkillExample(tt.line)
			if tt.wantCmd == "" {
				if err == nil {
					t.Errorf("checkSkillExample(%q) = %q, nil; want an error", tt.line, got)
				}
				return
			}
			if err != nil || got != tt.wantCmd {
				t.Errorf("checkSkillExample(%q) = %q, %v; want %q, nil", tt.line, got, err, tt.wantCmd)
			}
		})
	}
}

// TestSkillExamples keeps the examples in SKILL.md valid: every line of its
// ```sh blocks must parse as a dash-cli command line that passes -f (design
// §14.5), and together they show the docsets, search, page workflow.
func TestSkillExamples(t *testing.T) {
	lines := skillShLines(skills.SKILL)
	if len(lines) == 0 {
		t.Fatal("SKILL.md has no dash-cli examples in ```sh blocks")
	}
	seen := map[string]bool{}
	for _, line := range lines {
		t.Run(line, func(t *testing.T) {
			name, err := checkSkillExample(line)
			if err != nil {
				t.Fatalf("SKILL.md example %q: %v", line, err)
			}
			seen[name] = true
			if name == "page" && slices.Contains(strings.Fields(line), "-offset") {
				seen["page -offset"] = true
			}
		})
	}
	for _, want := range []string{"docsets", "search", "page", "page -offset"} {
		if !seen[want] {
			t.Errorf("SKILL.md has no valid %q example in a ```sh block", want)
		}
	}
}

func TestSkillShLines(t *testing.T) {
	md := "---\nname: x\n---\n" +
		"```sh\n# a comment\ndash-cli docsets -f json\n\n  dash-cli page u -f md\n```\n" +
		"Text dash-cli search q -f md\n" +
		"```bash\nmkdir -p d && dash-cli skill > d/SKILL.md\n```\n" +
		"```json\n{\"a\": 1}\n```\n" +
		"```sh\ndash-cli search q -d go -f md\n```\n"
	got := skillShLines(md)
	want := []string{"dash-cli docsets -f json", "dash-cli page u -f md", "dash-cli search q -d go -f md"}
	if !slices.Equal(got, want) {
		t.Errorf("skillShLines() = %q, want %q", got, want)
	}
}
