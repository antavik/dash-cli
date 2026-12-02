package install

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	inst "github.com/antavik/dash-cli/src/internal/install"
)

// newEnv returns the machine install works on; tests fake it.
var newEnv = inst.OSEnv

// exePath returns the dash-cli path to register as the MCP command.
var exePath = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("dash-cli path: %w", err)
	}
	return inst.ExePath(exe, exec.LookPath, os.TempDir())
}

var geteuid = os.Geteuid

// homeOwner returns the uid owning home, following symlinks: what matters is
// who owns the directory the agents' files are written into.
var homeOwner = func(home string) (uid int, err error) {
	info, err := os.Stat(home)
	if err != nil {
		return 0, fmt.Errorf("home directory owner: %w", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("home directory owner: no owner for %s", home)
	}
	return int(st.Uid), nil
}

// refuseSudo fails when running as root on behalf of a user: under sudo
// (SUDO_UID set) or in a home root does not own (e.g. su keeping HOME). That
// would leave root-owned files in the user's home and follow its symlinks as
// root. Root in its own home (e.g. a container) may go on.
func refuseSudo(env inst.Env, verb string) error {
	if geteuid() != 0 {
		return nil
	}
	refuse := fmt.Errorf("%w: do not run with sudo: run dash-cli %s as the user whose agents you configure", cmd.ErrUsage, verb)
	if env.Getenv("SUDO_UID") != "" {
		return refuse
	}
	uid, err := homeOwner(env.Home)
	if err != nil {
		return fmt.Errorf("running as root: %w", err)
	}
	if uid != 0 {
		return refuse
	}
	return nil
}

const question = "Install into all found agents? [Y/n or numbers, e.g. 1,2]: "

func init() {
	cmd.Register(cmd.Command{
		Name:  "install",
		Usage: []string{"install [-y]\tadd the MCP server and skill to local agents"},
		Parse: parse,
	})
}

func parse(fs *flag.FlagSet, args []string) (cmd.Action, error) {
	yes := fs.Bool("y", false, "install into every found agent without asking")
	a, err := cmd.ParseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if a.Sub != "" {
		return nil, errors.New("install takes no arguments")
	}
	// No Service: install talks to the agents' CLIs, not to Dash.
	return func(ctx context.Context, cfg config.Config, stdio cmd.IO) error {
		return run(ctx, cfg, stdio, *yes)
	}, nil
}

func run(ctx context.Context, cfg config.Config, stdio cmd.IO, yes bool) error {
	if cfg.Timeout <= 0 {
		return fmt.Errorf("%w: -timeout must be positive, got %v", cmd.ErrUsage, cfg.Timeout)
	}
	env, err := newEnv()
	if err != nil {
		return err
	}
	if err := refuseSudo(env, "install"); err != nil {
		return err
	}
	env.Exe, err = exePath()
	if err != nil {
		return err
	}
	env.Run = withTimeout(env.Run, cfg)

	found, missing := detect(ctx, env)
	if len(found) == 0 {
		return errors.New("no supported agents found (looked for Claude Code, Claude Desktop and opencode)")
	}
	list(stdio.Out, found, missing)
	fmt.Fprintf(stdio.Out, "\nEach selected agent gets the MCP server %q, replacing any existing %q entry, and the skill %q where it supports one.\n",
		inst.ServerName, inst.ServerName, inst.SkillName)

	selected := all(len(found))
	if !yes {
		var ok bool
		selected, ok, err = ask(ctx, stdio, len(found), question)
		if err != nil || !ok {
			return err
		}
	}
	return applySelected(ctx, stdio.Out, found, selected, "install", func(a inst.Agent) (string, bool) {
		r := inst.Install(ctx, env, a)
		return resultLine(r), r.Failed()
	})
}

// runFunc is the type of inst.Env.Run.
type runFunc = func(ctx context.Context, name string, args ...string) ([]byte, error)

// withTimeout bounds each call of run by -timeout.
func withTimeout(run runFunc, cfg config.Config) runFunc {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
		defer cancel()
		return run(ctx, name, args...)
	}
}

// detect returns the agents found and the names of those that were not.
func detect(ctx context.Context, env inst.Env) (found []inst.Agent, missing []string) {
	for _, a := range inst.Detect(ctx, env) {
		if a.Path == "" {
			missing = append(missing, a.Name)
			continue
		}
		found = append(found, a)
	}
	return found, missing
}

// list prints the found agents, numbered, and the missing ones.
func list(w io.Writer, found []inst.Agent, missing []string) {
	fmt.Fprintln(w, "Found agents:")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for i, a := range found {
		var notes []string
		for _, n := range []string{a.NoMCP, a.Note, a.NoSkill} {
			if n != "" {
				notes = append(notes, n)
			}
		}
		note := ""
		if len(notes) > 0 {
			note = "  (" + strings.Join(notes, "; ") + ")"
		}
		fmt.Fprintf(tw, "  %d. %s\t%s%s\n", i+1, a.Name, a.Path, note)
	}
	_ = tw.Flush()
	if len(missing) > 0 {
		fmt.Fprintf(w, "Not found: %s\n", strings.Join(missing, ", "))
	}
}

// answer is one line read from stdin, or the error that ended the input.
type answer struct {
	line string
	err  error
}

// ask repeats question until it gets a valid answer and returns which of the
// n agents to change. ok is false, after a message, when the user declines or
// stdin ends. One goroutine reads stdin for the whole prompt, so a read still
// blocked when ctx is done never swallows a later answer.
func ask(ctx context.Context, stdio cmd.IO, n int, question string) ([]bool, bool, error) {
	answers := make(chan answer)
	stop := make(chan struct{})
	defer close(stop)
	go readAnswers(stdio.In, answers, stop)

	for {
		fmt.Fprint(stdio.Out, question)
		var a answer
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case a = <-answers:
		}
		switch {
		case errors.Is(a.err, io.EOF):
			fmt.Fprintln(stdio.Out, "\nNo answer; nothing changed. Pass -y to skip the question.")
			return nil, false, nil
		case a.err != nil:
			return nil, false, fmt.Errorf("read answer: %w", a.err)
		}
		selected, ok, valid := parseAnswer(a.line, n)
		if valid {
			if !ok {
				fmt.Fprintln(stdio.Out, "Nothing changed.")
			}
			return selected, ok, nil
		}
		fmt.Fprintln(stdio.Out, "Answer y, n or agent numbers.")
	}
}

// readAnswers sends each trimmed line of r on answers, then the error that
// ended r (io.EOF at the end). It returns early once stop is closed.
func readAnswers(r io.Reader, answers chan<- answer, stop <-chan struct{}) {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			select {
			case answers <- answer{line: strings.TrimSpace(line)}:
			case <-stop:
				return
			}
		}
		if err != nil {
			select {
			case answers <- answer{err: err}:
			case <-stop:
			}
			return
		}
	}
}

// parseAnswer parses an answer for n agents, case-insensitively: "", "y" or
// "yes" selects all, "n" or "no" none (ok false), and numbers 1..n separated
// by commas or spaces select those. valid is false for anything else.
func parseAnswer(line string, n int) (selected []bool, ok, valid bool) {
	switch strings.ToLower(line) {
	case "", "y", "yes":
		return all(n), true, true
	case "n", "no":
		return nil, false, true
	}
	fields := strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' })
	if len(fields) == 0 {
		return nil, false, false
	}
	selected = make([]bool, n)
	for _, f := range fields {
		num, err := strconv.Atoi(f)
		if err != nil || num < 1 || num > n {
			return nil, false, false
		}
		selected[num-1] = true
	}
	return selected, true, true
}

func all(n int) []bool {
	selected := make([]bool, n)
	for i := range selected {
		selected[i] = true
	}
	return selected
}

const footer = "Restart running agent sessions, and open Claude Desktop again if you quit it, to load the changes."

// applySelected runs do on each selected agent in order, printing its result
// line, and fails if any agent failed; verb names the command in the error.
// The footer is printed if any agent succeeded, even when another failed.
func applySelected(ctx context.Context, w io.Writer, found []inst.Agent, selected []bool, verb string,
	do func(inst.Agent) (line string, failed bool),
) error {
	failed, ok := 0, 0
	for i, a := range found {
		if !selected[i] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		line, bad := do(a)
		fmt.Fprintln(w, line)
		if bad {
			failed++
		} else {
			ok++
		}
	}
	// A cancel during the last agent shows only in its failed steps; report
	// it as a cancel, so the exit code is 130 wherever Ctrl-C landed.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%s failed for %d agent(s): %w", verb, failed, err)
	}
	if ok > 0 {
		fmt.Fprintln(w, footer)
	}
	if failed > 0 {
		return fmt.Errorf("%s failed for %d agent(s)", verb, failed)
	}
	return nil
}

// resultLine describes both steps of r, e.g.
// `Claude Code: MCP server "dash-api" added; skill written to /path/SKILL.md`.
func resultLine(r inst.Result) string {
	var mcp string
	switch {
	case r.Agent.NoMCP != "":
		mcp = "MCP server skipped (" + r.Agent.NoMCP + ")"
	case r.MCPErr != nil:
		mcp = "MCP server failed: " + r.MCPErr.Error()
	default:
		mcp = fmt.Sprintf("MCP server %q added", inst.ServerName)
	}
	skill := "skill written to " + r.SkillPath
	switch {
	case r.Agent.NoSkill != "":
		skill = "skill skipped (upload it in Claude Desktop under Customize > Skills)"
	case r.SkillErr != nil:
		skill = "skill failed: " + r.SkillErr.Error()
	}
	return r.Agent.Name + ": " + mcp + "; " + skill
}
