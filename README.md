# dash-cli

Search and read the documentation in [Dash](https://kapeli.com/dash) from your AI agents. dash-cli is a single Go binary that serves Dash's documentation API as an MCP server (`dash-cli mcp`) and as CLI commands with JSON or Markdown output.

It replaces the Python [`dash-mcp-server`](https://github.com/Kapeli/dash-mcp-server). To switch, see [Migrating from dash-mcp-server](docs/migrating-from-dash-mcp-server.md).

## Quick start

You need Dash on your Mac. If you use Claude Desktop, quit it first.

```sh
brew install antavik/apps/dash-cli
dash-cli install                        # add the MCP server and skill to your agents
dash-cli docsets -f md                  # list your docsets and their identifiers
dash-cli search WithTimeout -d <identifier> -f md
```

Restart running agent sessions so they pick up the server and skill. More in [Set up your agents](#set-up-your-agents).

## How it works

- dash-cli talks to the API that Dash runs on your Mac. It never listens on a socket and needs no Python, uv or Node.
- When Dash is not running, dash-cli starts it in the background. `-no-auto-launch` turns that off.
- dash-cli never reads or changes Dash's settings on its own. With `-auto-setup`, it turns the API on in Dash's preferences when it is off (see the [global flags](#cli-usage)).
- `fts <identifier>` and the MCP tool `enable_docset_fts` turn on full-text search for the one docset you name, when you ask.

## Install

The easiest way is Homebrew: `brew install antavik/apps/dash-cli`.

### Release archive

Download the archive for your platform from the [releases page](https://github.com/antavik/dash-cli/releases), check it against `checksums.txt`, unpack it and put `dash-cli` on your `PATH`.

To check that an archive was built from this repository by its release workflow, verify its build provenance attestation with the [GitHub CLI](https://cli.github.com):

```sh
gh attestation verify dash-cli_<version>_<os>_<arch>.tar.gz --repo antavik/dash-cli
```

The binaries are not signed or notarized by Apple. If you downloaded the archive with a browser, macOS blocks the binary the first time. Remove the quarantine flag once (Homebrew and `curl` don't set it):

```sh
xattr -d com.apple.quarantine dash-cli
```

Dash runs only on macOS. The Linux builds work only with `-api-url` pointing at a forwarded Dash API, and `page` also needs Dash's doc server port, which changes each time Dash starts.

### From source

With Go (the version in `go.mod`), run `make build`. It builds `./dash-cli`. Don't use `go install`: the main package lives in `src/`, so the binary would be named `src`.

## Set up your agents

`dash-cli install` adds the MCP server `dash-api` and the agent skill `dash-docs` to the agents it finds: Claude Code, Claude Desktop and opencode.

```sh
dash-cli install       # list the agents it found, ask which ones to set up
dash-cli install -y    # set up every agent it found without asking
dash-cli uninstall     # take it all back out (-y skips the question)
```

- Restart running agent sessions afterwards.
- Quit Claude Desktop before you run `install` or `uninstall`, and open it again afterwards. Claude Desktop gets the MCP server only; you [upload the skill](docs/agent-setup.md#add-the-skill-to-claude-desktop) yourself.
- Run `dash-cli install` again after you upgrade dash-cli, so the installed skill matches the new binary.

[Agent setup details](docs/agent-setup.md) covers what each agent gets, where files go, what `uninstall` removes and leaves alone, and edge cases such as `sudo`. To set things up by hand, follow the next two sections.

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

Results are JSON by default. For Markdown, add `-format markdown`: `claude mcp add dash-api -- dash-cli mcp -format markdown`, or `"args": ["mcp", "-format", "markdown"]` in the JSON config. A client can still pick the format per call with the `format` parameter (`json` or `markdown`). `structuredContent` is always JSON.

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

```sh
dash-cli docsets -f md
dash-cli search WithTimeout -d ezfkjafw -f md
dash-cli search sort_by -d jeibrnfh,mumpkvmm -limit 5
dash-cli page 'http://127.0.0.1:50001/Dash/ezfkjafw/pkg.go.dev/context@go1.27.html' -f md
dash-cli fts ezfkjafw
```

- A docset identifier is an opaque id such as `ezfkjafw`. Get it from `dash-cli docsets`.
- Search for a symbol name, not a sentence.
- Pass `page` a `load_url` exactly as `search` returned it. Quote it in the shell.
- A long page comes in chunks. When `truncated` is true, pass `next_offset` back with `-offset`.
- Flags and arguments can come in any order. `dash-cli help <command>` shows a command's flags.

Global flags work before or after the command:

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

> [!WARNING]
> Don't allow `Bash(dash-cli:*)`. Docs pages are third-party text. A page that injects instructions could then make the agent run `install`, `uninstall` or `fts` without asking you, so those stay behind approval on purpose.

The rules match only when the command comes right after `dash-cli`, as the skill's examples do. They are prefix rules, so they cannot stop a trailing `-auto-setup`; the skill tells the agent never to pass it unless you ask.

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
- **Exit 3 after about 15 s, "Dash was launched but did not answer".** Dash started but its API never answered, most often because the API is off in Dash's settings. dash-cli doesn't read Dash's settings by default, so it cannot tell. Turn the API on under Settings → Integration, or rerun once with `-auto-setup` to let dash-cli do it.
- **Exit 3 with `-no-auto-launch`.** That is on purpose: with Dash not running, dash-cli fails fast instead of starting it, and the message names the flag.
- **Stale `load_url`.** `page` fetches from the port in the `load_url`, which is Dash's doc server, even with `-api-url`. That port changes each time Dash starts, so a `load_url` from before a restart stops working. Search again and use the new one.
- **Gatekeeper blocks the binary.** See the `xattr` note under [Release archive](#release-archive).
- **`dash-api` is missing from Claude Desktop, or it ignores `DASH_API_URL`.** See the Claude Desktop notes in [Agent setup details](docs/agent-setup.md#claude-desktop).

## License

MIT. See [LICENSE](LICENSE).
