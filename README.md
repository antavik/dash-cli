# dash-cli

A single Go binary that serves the [Dash](https://kapeli.com/dash) documentation API to agents as an MCP server (`dash-cli mcp`) and as JSON/Markdown CLI commands.

It talks to the API that Dash runs on your Mac. It never listens on a socket and needs no Python, uv or Node. When Dash is not running, dash-cli starts it in the background; `-no-auto-launch` turns that off. dash-cli never reads or changes Dash's settings on its own. With `-auto-setup`, it turns the API on in Dash's preferences when it is off (see the [global flags](#cli-usage)). `fts <identifier>` and the MCP tool `enable_docset_fts` turn on full-text search for the one docset you name, when you ask.

It replaces the Python [`dash-mcp-server`](https://github.com/Kapeli/dash-mcp-server). To switch, see [Migrating from dash-mcp-server](docs/migrating-from-dash-mcp-server.md).

## Install

### Homebrew

```sh
brew install antavik/apps/dash-cli
```

### Release archive

Download the archive for your platform from the [releases page](https://github.com/antavik/dash-cli/releases), check it against `checksums.txt`, unpack it and put `dash-cli` on your `PATH`.

Each release also carries a build provenance attestation. To check that an archive was built from this repository by its release workflow, use the [GitHub CLI](https://cli.github.com):

```sh
gh attestation verify dash-cli_<version>_<os>_<arch>.tar.gz --repo antavik/dash-cli
```

The binaries are not signed or notarized by Apple. If you downloaded the archive with a browser, macOS blocks the binary the first time. Remove the quarantine flag once:

```sh
xattr -d com.apple.quarantine dash-cli
```

Homebrew and `curl` don't set this flag, so they need no extra step.

Dash runs only on macOS. The Linux builds work only with `-api-url` pointing at a forwarded Dash API, and `page` also needs Dash's doc server port, which changes each time Dash starts.

### From source

You need Go (the version in `go.mod`).

```sh
make build
```

This builds `./dash-cli`. Don't use `go install`: the main package lives in `src/`, so the binary would be named `src`.

## Set up your agents

`dash-cli install` adds the MCP server and the agent skill to the agents it finds. It supports Claude Code (`claude` on your `PATH`), Claude Desktop (found by its settings folder) and opencode (`opencode` on your `PATH`, v2 for the MCP server).

```sh
dash-cli install      # list the agents it found, ask which ones to set up
dash-cli install -y   # set up every agent it found without asking
```

Each agent you pick gets:

- **The MCP server `dash-api`**, pointing at the absolute path of the `dash-cli` you ran. It is registered through the agent's own CLI where one exists:
  - Claude Code: `claude mcp add-json -s user dash-api …`, which makes it available in every project.
  - opencode: `opencode mcp add dash-api --global -- …`.
  - Claude Desktop, which has no CLI: dash-cli adds `mcpServers.dash-api` to `claude_desktop_config.json` (`~/Library/Application Support/Claude/` on macOS, `~/.config/Claude/` on Linux). It keeps the settings the app stores in the same file, and stops if the file isn't valid JSON or the app changes it in the meantime.

  Any existing `dash-api` entry is replaced, along with its settings (for example, a `-format markdown` argument).
- **The skill `dash-docs`**, written to:
  - Claude Code: `~/.claude/skills/dash-docs/SKILL.md` (or `$CLAUDE_CONFIG_DIR/skills/…`).
  - opencode: `~/.config/opencode/skills/dash-docs/SKILL.md` (or `$XDG_CONFIG_HOME/opencode/skills/…`).
  - Claude Desktop: not installed. Its chat only loads skills from your claude.ai account. To add it, run `dash-cli skill > SKILL.md`, put the file in a folder named `dash-docs`, zip the folder, and upload the zip in Claude Desktop under Customize > Skills. Desktop's Code tab already reads `~/.claude/skills/`, which the Claude Code setup covers.

Notes:

- Restart running agent sessions afterwards.
- Quit Claude Desktop before you run `install` or `uninstall`, and open it again afterwards. The app rewrites its config file from memory, so a change made while it runs can be lost. If `dash-api` is gone after a relaunch, quit the app and run the command again.
- Claude Desktop starts `dash-cli mcp` without your shell's environment, so a `DASH_API_URL` set in your shell isn't seen there.
- Run `dash-cli install` again after you upgrade dash-cli, so the installed skill matches the new binary.
- opencode v1 gets only the skill, because its MCP setup is interactive.
- A Claude Code server named `dash-api` at local or project scope takes precedence over the user-scope one that `install` adds.
- `install` looks for Claude Code and opencode on `PATH` only, so an agent you run only through a shell alias (such as Claude Code's old `~/.claude/local` install) is not found.
- Run `install` from an installed `dash-cli`, not from `go run` or a temporary directory: the agents keep calling the path that `install` registers.
- Run `install` and `uninstall` as yourself, not with `sudo`: both refuse to run as root on behalf of another user, since they would leave root-owned files in that user's home. Running as root in root's own home (for example in a container) works.

To take it all back out, run `dash-cli uninstall` (`-y` skips the question). For each agent you pick, it:

- removes the `dash-api` MCP server, but only an entry dash-cli added: its command is a `dash-cli` binary and its arguments start with `mcp`. Any other `dash-api` entry (another server, a remote one with credentials) is left in place, and the result line names the file that holds it.
  - Claude Code: runs `claude mcp remove -s user dash-api`. It skips this when `.claude.json` (in `$CLAUDE_CONFIG_DIR` or your home folder) shows no such entry, or an entry dash-cli did not add. dash-cli only reads that file and never writes it.
  - opencode: deletes `mcp.servers.dash-api` from `opencode.json` and `opencode.jsonc`. The rest of the file keeps its comments and formatting, except a comment written directly above the entry, which goes with it. A file you made read-only is left alone.
  - Claude Desktop: deletes `mcpServers.dash-api` from `claude_desktop_config.json`, with the same safety checks as `install`.
- deletes the `dash-docs` skill's `SKILL.md`, and the folder if nothing else is in it. A skill uploaded to Claude Desktop has to be removed there, under Customize > Skills.

Like `install`, `uninstall` only finds agents that it can detect: Claude Code and opencode on `PATH`, and Claude Desktop by its settings folder.

To set things up by hand instead, follow the next two sections.

## MCP client setup

Use the server key `dash-api`. The tools then show up as `mcp__dash-api__*`, the same names the Python server had.

Claude Desktop and other clients with a JSON config:

```json
{
  "mcpServers": {
    "dash-api": {
      "command": "dash-cli",
      "args": ["mcp"]
    }
  }
}
```

GUI apps such as Claude Desktop may not see your shell's `PATH`. If the server fails to start, set `command` to the full path that `which dash-cli` prints, such as `/opt/homebrew/bin/dash-cli`.

Claude Code (add `-s user` to make it available in every project):

```sh
claude mcp add dash-api -- dash-cli mcp
```

Results are JSON by default. For Markdown, add `-format markdown`:

```sh
claude mcp add dash-api -- dash-cli mcp -format markdown
```

or `"args": ["mcp", "-format", "markdown"]` in the JSON config. A client can still pick the format per call with the `format` parameter (`json` or `markdown`). `structuredContent` is always JSON.

The server has four tools:

| Tool | What it does |
|---|---|
| `list_installed_docsets` | List the installed docsets and their identifiers |
| `search_documentation` | Search one or more docsets by identifier |
| `load_documentation_page` | Load a page by the `load_url` a search returned; long pages come in chunks (`offset`, `next_offset`) |
| `enable_docset_fts` | Turn on full-text search for a docset |

## CLI usage

```
dash-cli [flags] <command>
```

| Command | What it does |
|---|---|
| `docsets` | List installed docsets |
| `search <query> -d id[,id] [-d id] [-no-snippets] [-limit n]` | Search docsets and snippets |
| `page <load_url> [-offset n]` | Load a documentation page as Markdown content |
| `fts <identifier>` | Enable full-text search for a docset |
| `install [-y]` | Add the MCP server and skill to local agents (Claude Code, Claude Desktop, opencode) |
| `uninstall [-y]` | Remove the MCP server and skill from local agents |
| `skill` | Print the agent skill (SKILL.md) |
| `mcp` | Run the MCP server on stdio |

Examples:

```sh
dash-cli docsets -f md
dash-cli search WithTimeout -d ezfkjafw -f md
dash-cli search sort_by -d jeibrnfh,mumpkvmm -limit 5
dash-cli page 'http://127.0.0.1:50001/Dash/ezfkjafw/pkg.go.dev/context@go1.27.html' -f md
dash-cli fts ezfkjafw
```

Notes:

- A docset identifier is an opaque id such as `ezfkjafw`. Get it from `dash-cli docsets`.
- Search for a symbol name, not a sentence.
- Pass `page` a `load_url` exactly as `search` returned it. Quote it in the shell.
- A long page comes in chunks. When `truncated` is true, pass `next_offset` back with `-offset`.
- Flags and arguments can come in any order.
- `dash-cli help <command>` shows a command's flags.

Global flags (they work before or after the command):

| Flag | Meaning |
|---|---|
| `-f`, `-format json\|markdown` | Output format (default `json`; `md` also works) |
| `-timeout 30s` | Deadline for each operation |
| `-no-auto-launch` | Never launch Dash |
| `-auto-setup` | Let dash-cli turn on Dash's API in its preferences (off by default: without it, dash-cli never turns the API on) |
| `-api-url URL` | Dash API base URL (loopback only); skips discovery, launch and setup. `page` still uses the load_url's port. Env: `DASH_API_URL` |
| `-v` | Debug logs to stderr |
| `-version` | Print the version and exit |

## Agent skill

For agents that have a shell, such as Claude Code, a skill costs less context than MCP. The skill ships inside the binary, so it always matches it. `dash-cli install` writes it for you (see [Set up your agents](#set-up-your-agents)). To install or update it by hand:

```sh
mkdir -p ~/.claude/skills/dash-docs && dash-cli skill > ~/.claude/skills/dash-docs/SKILL.md
```

To let the agent look things up without asking each time, allow the read-only commands in `.claude/settings.json`:

```json
{
  "permissions": {
    "allow": [
      "Bash(dash-cli docsets:*)",
      "Bash(dash-cli search:*)",
      "Bash(dash-cli page:*)"
    ]
  }
}
```

Don't allow `Bash(dash-cli:*)`: docs pages are third-party text, and a page that injects instructions could then make the agent run `install`, `uninstall` or `fts` without asking you. Those stay behind approval on purpose. The rules match only when the command comes right after `dash-cli`, as the skill's examples do. They are prefix rules, so they cannot stop a trailing `-auto-setup`; the skill tells the agent never to pass it unless you ask.

## Exit codes

| Code | Meaning | What to do |
|---|---|---|
| 0 | ok | |
| 1 | the operation failed | Read `error`. Often a wrong docset id; see `docsets` |
| 2 | usage error or invalid input | Fix the command line |
| 3 | Dash unavailable | Start Dash and turn on Settings → Integration |
| 4 | Dash trial expired | Stop; retrying won't help |
| 5 | timeout | Retry once, or raise `-timeout` |

On an operation failure, stdout still holds the result with `error` set (often with a hint), and stderr gets one line. On a usage error, stdout is empty and stderr shows the cause, followed by the usage when the command line itself is wrong. Ctrl-C exits with 130.

## Troubleshooting

- **See what happens.** Add `-v`. The debug log goes to stderr: where dash-cli looks for Dash, the health check, launch and setup. Under `dash-cli mcp`, stdout carries only MCP messages, so the log never breaks the session.
- **Dash unavailable (exit 3).** Make sure Dash is installed, then in Dash open Settings → Integration and turn on the API. If you just turned it on, restart Dash.
- **Exit 3 after about 15 s, "Dash was launched but did not answer".** Dash started but its API never answered, most often because the API is off in Dash's settings. By default dash-cli neither reads nor changes Dash's settings, so it cannot tell. Turn the API on in Dash under Settings → Integration, or rerun once with `-auto-setup` to let dash-cli turn it on for you.
- **Exit 3 with `-no-auto-launch`.** That is on purpose: with Dash not running, dash-cli fails fast instead of starting it, and the message names the flag.
- **Stale `load_url`.** `page` fetches from the port in the `load_url`, which is Dash's doc server, even with `-api-url`. That port changes each time Dash starts, so a `load_url` from before a restart stops working. Search again and use the new one.
- **Gatekeeper blocks the binary.** See the `xattr` note under [Release archive](#release-archive).

## License

MIT. See [LICENSE](LICENSE).
