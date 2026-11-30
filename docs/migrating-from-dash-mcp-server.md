# Migrating from dash-mcp-server

`dash-cli mcp` replaces the Python [`dash-mcp-server`](https://github.com/Kapeli/dash-mcp-server). It keeps the server name, the four tool names, their parameters, the required set, the defaults and the output keys. Most clients only need a config edit. This page lists that edit and every behavior that changed.

## 1. Change the config

Install `dash-cli` first (see the [README](../README.md#install)). Then replace the `uvx` command. Keep the key `dash-api`: the tool permission names (`mcp__dash-api__list_installed_docsets` and so on) come from it, so your existing permissions keep working.

Before:

```json
{
  "mcpServers": {
    "dash-api": {
      "command": "uvx",
      "args": [
        "--from",
        "git+https://github.com/Kapeli/dash-mcp-server.git",
        "dash-mcp-server"
      ]
    }
  }
}
```

After:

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

In Claude Code, remove the old server and add the new one:

```sh
claude mcp remove dash-api
claude mcp add dash-api -- dash-cli mcp
```

If you added the old server with `-s user` (or `-s project`), pass the same scope to both commands; without it, `add` registers the server for the current project only.

You no longer need `uv` or Python for this server.

## 2. What is new

These additions don't break existing clients:

- A `format` parameter on every tool (`json` or `markdown`). `dash-cli mcp -format markdown` sets the default for the session.
- An `offset` parameter on `load_documentation_page`, for long pages.
- New output keys: `truncated`, `total`, `warning`, `next_offset`, and `identifier` and `error` in the FTS result.
- Tool descriptions keep the Python text and add a short note about the new parameters. Each parameter now has a description.

## 3. What changed

### The text block is compact JSON

**Before:** the text block was JSON indented by 2 spaces. `enable_docset_fts` returned the bare text `true` or `false`.

**Now:** the text block is compact JSON of the same object. `enable_docset_fts` returns an object: `{"result": true, "identifier": "…", "error": null}`.

**What to do:** read `structuredContent` instead of parsing the text block. It holds the same data in both versions. If you compared text byte by byte, or checked the FTS text for `true`, switch to `structuredContent.result`.

### Dash messages and "Nothing found" move to `warning`

**Before:** a message from Dash, and the "Nothing found…" note for a search with no results, came back in `error`.

**Now:** they come back in `warning`. `error` is set only when the call failed.

**What to do:** if you treated any non-null `error` as "no results", also check `warning`. A search with a `warning` and no `error` succeeded; it just found little or nothing.

### Argument types are strict

**Before:** pydantic in lax mode converted many values. `"10"` worked for `max_results`, `"false"` for `search_snippets`, and `10.0` for an integer.

**Now:** arguments must have the JSON type the schema says. A string-encoded number (`"10"`), a string-encoded boolean (`"false"`) and a float for an integer (`10.0`, `50.5`) are all rejected. The call fails with `isError: true` and the reason in `error`. Unknown keys are still ignored.

**What to do:** send numbers as numbers and booleans as booleans: `"max_results": 10`, `"search_snippets": false`. Models usually do this already. If a hand-written client sends strings, fix it.

### `load_documentation_page` accepts fewer URLs

**Before:** any URL starting with `http://127.0.0.1` was accepted, with any path.

**Now:** the host must be exactly `127.0.0.1`, `::1` or `localhost`, and the path must be a Dash page (`/Dash/…`). Paths with `..`, encoded slashes or dots, backslashes or `//` are rejected. Dash's API endpoints are refused. This is a security fix: the old check let a crafted URL reach any path of any service on `127.0.0.1`, Dash's own API included.

**What to do:** pass a `load_url` exactly as `search_documentation` returned it. Those always pass. To jump to a section, you may change only the part after `#`.

### Loading a page may launch Dash

**Before:** `load_documentation_page` fetched the URL directly. It never checked Dash first.

**Now:** it finds Dash first, like every other tool. If Dash is not running, it starts Dash. If Dash's API is off, the call fails (see [Dash's API is no longer turned on silently](#dashs-api-is-no-longer-turned-on-silently)), even though Dash could still serve the page.

**What to do:** nothing, if that is fine with you. To stop it from starting Dash, start the server with `-no-auto-launch`, for example `"args": ["mcp", "-no-auto-launch"]`.

### Dash's API is no longer turned on silently

**Before:** when Dash's API was off in Dash's settings, the server turned it on by writing `DHAPIServerEnabled YES` to Dash's preferences, without asking.

**Now:** dash-cli never reads or changes Dash's settings unless you ask it to. When the API is off, Dash is launched as before (unless `-no-auto-launch` is set), but its API never answers: after about 15 seconds the call fails as "Dash unavailable" (exit 3 on the CLI) with a message that tells you to turn the API on. With `-auto-setup`, dash-cli turns it on for you, like the Python server, with three differences:

- It reads the preference of each Dash edition first and writes `DHAPIServerEnabled YES` only to the editions where it is off. The Python server wrote both every time.
- It touches the Setapp edition's preference (`com.kapeli.dash-setapp`) only when Setapp Dash is installed, in `/Applications/Setapp/Dash.app` or `~/Applications/Setapp/Dash.app`.
- It writes before it launches Dash, so a Dash it starts has the API on from the start. The Python server wrote after the launch.

**What to do:** turn the API on once in Dash under Settings → Integration. If you prefer the old behavior, add `-auto-setup`, for example `"args": ["mcp", "-auto-setup"]`.

### Long pages come in chunks

**Before:** a page came back whole.

**Now:** each call returns about 50 KB of the page. When there is more, `truncated` is `true` and `next_offset` says where the next chunk starts. Call `load_documentation_page` again with the same `load_url` and `offset` set to `next_offset`. Stop when `next_offset` is `null`.

**What to do:** a client that ignores `truncated` only sees the first part of a long page. Models follow the hint in the tool description; a hand-written client should loop on `next_offset`.

### List results are cut sooner

**Before:** docset and search lists were cut at about 25,000 tokens.

**Now:** they are cut at about 12,500 tokens. An MCP result carries the data twice (text block and `structuredContent`), so each copy gets half the budget. When a list is cut, `truncated` is `true`. For docsets, `total` gives the full count; for a search, `warning` says the results were cut.

**What to do:** if a search is cut, narrow it: search fewer docsets or lower `max_results`. This limit may be raised later.

### Other changes (no action needed)

- **Failures set `isError`.** Python set only `error`, and a failed `enable_docset_fts` returned `false`. Now every failure sets `error` and `isError: true`, and the FTS result carries `error` like the others.
- **`max_results` is exact.** Dash returns one result more than `max_results`, and Python passed it through. Now you get at most `max_results`.
- **Page Markdown looks different.** Pages are converted with html-to-markdown v2 instead of `html2text`. A `#section` in the `load_url` still returns just that section, found by `id`, `<a name>` or heading. Prose escapes more Markdown characters (`requires\_grad`), and `<` and `>` in prose become `&lt;` and `&gt;`. Code is unchanged. Don't compare pages against saved output from the Python server.
- **Control characters are replaced.** Control characters in text from Dash become `?`; newlines and tabs are kept. This is a security fix: docset text can no longer hide terminal escapes or invisible text.

## 4. Troubleshooting

- Add `-v` to `args` (`"args": ["mcp", "-v"]`). The debug log goes to stderr, which your client usually keeps in its MCP log.
- A bad flag in `args` makes the server exit at startup with code 2, and the client reports that it failed to start. Check the client's MCP log for the message.

For everything else, see the [README](../README.md#troubleshooting).
