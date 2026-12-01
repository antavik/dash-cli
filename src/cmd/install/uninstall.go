package install

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	inst "github.com/antavik/dash-cli/src/internal/install"
)

// removeQuestion asks which of the found agents to remove from.
const removeQuestion = "Remove from all found agents? [Y/n or numbers, e.g. 1,2]: "

func init() {
	cmd.Register(cmd.Command{
		Name:  "uninstall",
		Usage: []string{"uninstall [-y]\tremove the MCP server and skill from local agents"},
		Parse: parseRemove,
	})
}

func parseRemove(fs *flag.FlagSet, args []string) (cmd.Action, error) {
	yes := fs.Bool("y", false, "remove from every found agent without asking")
	a, err := cmd.ParseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if a.Sub != "" {
		return nil, errors.New("uninstall takes no arguments")
	}
	// No Service: uninstall talks to the agents' CLIs and config files, not
	// to Dash.
	return func(ctx context.Context, cfg config.Config, stdio cmd.IO) error {
		return remove(ctx, cfg, stdio, *yes)
	}, nil
}

// remove detects the agents, lists them, asks which to remove from unless
// yes, and removes the MCP server and skill from the chosen ones. Unlike
// install it needs no dash-cli path: nothing is registered.
func remove(ctx context.Context, cfg config.Config, stdio cmd.IO, yes bool) error {
	if cfg.Timeout <= 0 {
		return fmt.Errorf("%w: -timeout must be positive, got %v", cmd.ErrUsage, cfg.Timeout)
	}
	env, err := newEnv()
	if err != nil {
		return err
	}
	if err := refuseSudo(env, "uninstall"); err != nil {
		return err
	}
	env.Run = withTimeout(env.Run, cfg)

	found, missing := detect(ctx, env)
	if len(found) == 0 {
		return errors.New("no supported agents found (looked for Claude Code, Claude Desktop and opencode)")
	}
	// NoMCP limits what install can add; removal edits opencode's config
	// whatever its version, so the note would only mislead.
	for i := range found {
		found[i].NoMCP = ""
	}
	list(stdio.Out, found, missing)
	fmt.Fprintf(stdio.Out, "\nEach selected agent loses the MCP server %q and the skill %q where it has one.\n",
		inst.ServerName, inst.SkillName)

	selected := all(len(found))
	if !yes {
		var ok bool
		selected, ok, err = ask(ctx, stdio, len(found), removeQuestion)
		if err != nil || !ok {
			return err
		}
	}
	return applySelected(ctx, stdio.Out, found, selected, "uninstall", func(a inst.Agent) (string, bool) {
		r := inst.Uninstall(ctx, env, a)
		return removeLine(r), r.Failed()
	})
}

// removeLine describes both steps of r, e.g.
// `opencode: MCP server "dash-api" removed; skill not found`. A dash-api entry
// dash-cli did not add is reported as left in place, with its config file(s):
// `MCP server "dash-api" left in place in /path/opencode.json: not added by dash-cli`.
func removeLine(r inst.UninstallResult) string {
	var mcp string
	switch {
	case r.MCPRemoved && r.MCPErr != nil:
		mcp = fmt.Sprintf("MCP server %q partly removed: %v", inst.ServerName, r.MCPErr)
	case r.MCPErr != nil:
		mcp = "MCP server failed: " + r.MCPErr.Error()
	case r.MCPRemoved:
		mcp = fmt.Sprintf("MCP server %q removed", inst.ServerName)
	case len(r.MCPForeign) == 0:
		mcp = fmt.Sprintf("MCP server %q not found", inst.ServerName)
	}
	if len(r.MCPForeign) > 0 {
		kept := fmt.Sprintf("MCP server %q left in place in %s: not added by dash-cli",
			inst.ServerName, strings.Join(r.MCPForeign, ", "))
		if mcp == "" {
			mcp = kept
		} else {
			mcp += "; " + kept
		}
	}
	var skill string
	switch {
	case r.Agent.NoSkill != "":
		skill = "skill skipped (remove it in Claude Desktop under Customize > Skills)"
	case r.SkillErr != nil:
		skill = "skill failed: " + r.SkillErr.Error()
	case r.SkillRemoved:
		skill = "skill removed from " + r.SkillPath
	default:
		skill = "skill not found"
	}
	return r.Agent.Name + ": " + mcp + "; " + skill
}
