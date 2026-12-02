# Agent setup details

This page explains exactly what `dash-cli install` and `dash-cli uninstall` do for each agent. For the short version, see [Set up your agents](../README.md#set-up-your-agents) in the README.

## Supported agents

| Agent | How dash-cli finds it | MCP server `dash-api` | Skill `dash-docs` |
|---|---|---|---|
| Claude Code | `claude` on your `PATH` | Added | `~/.claude/skills/dash-docs/SKILL.md` (or `$CLAUDE_CONFIG_DIR/skills/…`) |
| opencode | `opencode` on your `PATH` | Added for v2 only | `~/.config/opencode/skills/dash-docs/SKILL.md` (or `$XDG_CONFIG_HOME/opencode/skills/…`) |
| Claude Desktop | Its settings folder | Added | Not installed; [upload it yourself](#add-the-skill-to-claude-desktop) |

opencode v1 gets only the skill, because its MCP setup is interactive.

dash-cli looks for Claude Code and opencode on `PATH` only. An agent you run only through a shell alias (such as Claude Code's old `~/.claude/local` install) is not found. `install` and `uninstall` use the same detection.

## What `install` does

```sh
dash-cli install      # list the agents it found, ask which ones to set up
dash-cli install -y   # set up every agent it found without asking
```

### The MCP server

The server `dash-api` points at the absolute path of the `dash-cli` you ran. It is registered through the agent's own CLI where one exists:

| Agent | How it is registered |
|---|---|
| Claude Code | `claude mcp add-json -s user dash-api …`. User scope makes it available in every project. |
| opencode | `opencode mcp add dash-api --global -- …` |
| Claude Desktop | It has no CLI, so dash-cli adds `mcpServers.dash-api` to `claude_desktop_config.json` itself. The file is in `~/Library/Application Support/Claude/` on macOS and `~/.config/Claude/` on Linux. |

For Claude Desktop, dash-cli keeps the settings the app stores in the same file. It stops if the file isn't valid JSON, or if the app changes the file in the meantime.

Any existing `dash-api` entry is replaced, along with its settings (for example, a `-format markdown` argument).

### The skill

dash-cli writes the `dash-docs` skill to the paths in the [table above](#supported-agents). It is the same text that `dash-cli skill` prints.

### Add the skill to Claude Desktop

Claude Desktop's chat only loads skills from your claude.ai account, so `install` can't add it there. To add it yourself:

1. Run `dash-cli skill > SKILL.md`.
2. Put the file in a folder named `dash-docs`.
3. Zip the folder.
4. Upload the zip in Claude Desktop under Customize > Skills.

Desktop's Code tab already reads `~/.claude/skills/`, which the Claude Code setup covers.

## What `uninstall` does

```sh
dash-cli uninstall      # ask which of the agents it found to clean up
dash-cli uninstall -y   # clean up every agent it found without asking
```

For each agent you pick, `uninstall` does two things.

**It removes the `dash-api` MCP server**, but only an entry dash-cli added: its command is a `dash-cli` binary and its arguments start with `mcp`. Any other `dash-api` entry (another server, or a remote one with credentials) is left in place, and the result line names the file that holds it.

| Agent | How it is removed |
|---|---|
| Claude Code | Runs `claude mcp remove -s user dash-api`. It skips this when `.claude.json` (in `$CLAUDE_CONFIG_DIR` or your home folder) shows no such entry, or an entry dash-cli did not add. dash-cli only reads that file and never writes it. |
| opencode | Deletes `mcp.servers.dash-api` from `opencode.json` and `opencode.jsonc`. The rest of the file keeps its comments and formatting, except a comment written directly above the entry, which goes with it. A file you made read-only is left alone. |
| Claude Desktop | Deletes `mcpServers.dash-api` from `claude_desktop_config.json`, with the same safety checks as `install`. |

**It deletes the `dash-docs` skill's `SKILL.md`**, and the folder too if nothing else is in it. A skill you uploaded to Claude Desktop has to be removed there, under Customize > Skills.

## Notes and edge cases

### After you install

- Restart running agent sessions.
- Run `dash-cli install` again after you upgrade dash-cli, so the installed skill matches the new binary.

### Claude Desktop

- Quit Claude Desktop before you run `install` or `uninstall`, and open it again afterwards. The app rewrites its config file from memory, so a change made while it runs can be lost. If `dash-api` is gone after a relaunch, quit the app and run the command again.
- Claude Desktop starts `dash-cli mcp` without your shell's environment, so it doesn't see a `DASH_API_URL` set in your shell.

### Claude Code

- A Claude Code server named `dash-api` at local or project scope takes precedence over the user-scope one that `install` adds.

### Where and how to run `install`

- Run `install` from an installed `dash-cli`, not from `go run` or a temporary directory. The agents keep calling the path that `install` registers.
- Run `install` and `uninstall` as yourself, not with `sudo`. Both refuse to run as root on behalf of another user, since they would leave root-owned files in that user's home. Running as root in root's own home (for example, in a container) works.
