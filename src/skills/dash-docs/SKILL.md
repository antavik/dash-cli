---
name: dash-docs
description: Look up API and library documentation offline in the Dash docsets installed on this Mac with dash-cli. Use when you need the exact signature, behavior or examples of a symbol from a language, framework or library, before guessing or searching the web.
---

# dash-docs

`dash-cli` searches the documentation installed in Dash (Kapeli's offline
docs browser) and returns pages as Markdown. It launches Dash when needed.

## Workflow

1. List the installed docsets once and note their `identifier`s. An
   identifier is an opaque id such as `ezfkjafw`, not the docset's name:

   ```sh
   dash-cli docsets -f json
   ```

2. Search one or more docsets by identifier. Repeat `-d` or comma-separate
   the ids. `-limit n` caps the results; `-no-snippets` leaves out the
   user's snippets.

   ```sh
   dash-cli search WithTimeout -d ezfkjafw -f md
   dash-cli search sort_by -d jeibrnfh,mumpkvmm -limit 5 -f json
   ```

3. Load a result's page by its `load_url`. Single-quote the URL in your
   shell whenever it has more than letters, digits and `/.:@_-`: load_urls
   can hold `?`, `&`, `#`, `(`, `)` and spaces, which zsh and bash expand.
   A load_url never holds a `'` (dash-cli encodes it as `%27`), so single
   quotes are always safe:

   ```sh
   dash-cli page http://127.0.0.1:50001/Dash/ezfkjafw/pkg.go.dev/context@go1.27.html -f md
   ```

Search for the symbol name (`sort_by`, `URLSession`), not a sentence: it is a
name search. No results usually means the wrong docset or a misspelling.

## Format choice

- `-f json` when you read fields: `identifier`, `full_text_search`,
  `load_url`, `truncated`, `next_offset`, `error`.
- `-f md` when you read the text, above all for `page`. It is shorter.
- Always pass `-f`. The default is json.

## Long pages: `-offset`

A large page comes back in chunks. When `truncated` is true, `next_offset`
is where the next chunk starts; in Markdown the chunk ends with
`_Truncated. next_offset: N._`. Pass it back with `-offset` and the same URL:

```sh
dash-cli page http://127.0.0.1:50001/Dash/ezfkjafw/pkg.go.dev/context@go1.27.html -offset 48000 -f md
```

Stop when `next_offset` is null. Read only as far as you need.

## Only use returned `load_url`s

Pass `page` a `load_url` exactly as `search` returned it. Never build or
guess one, and never pass another URL: anything that is not Dash's local doc
server is refused. Never edit one either, with one exception: to load one
section, replace everything from `#` on (or add it when there is none) with
`#id` taken from a link on that page; change nothing else. A stale
`load_url` means: search again.

## Errors and exit codes

An operation failure (exit 1, 3, 4, 5, or 2 for invalid input) still writes
the result to stdout with `error` set, often with a hint on what to do next,
and one line to stderr. A usage error (exit 2) leaves stdout empty and prints
the cause to stderr.

| Code | Meaning | What to do |
|---|---|---|
| 0 | ok | |
| 1 | failed | read `error`; often a wrong docset id, see `docsets` |
| 2 | usage or invalid input | fix the command line |
| 3 | Dash unavailable | do not retry; ask the user to start Dash and enable Settings, Integration |
| 4 | Dash trial expired | stop; tell the user, do not retry |
| 5 | timeout | retry once, or raise `-timeout 60s` |

Never pass `-auto-setup` unless the user asks for it: it changes Dash's settings.

## Full-text search

A docset whose `full_text_search` is `disabled` only matches names. Enable
full-text search only when the user wants it, since it changes Dash's
settings:

```sh
dash-cli fts ezfkjafw -f json
```

## Install

Install or update this skill from the binary, so it always matches it:

```bash
mkdir -p ~/.claude/skills/dash-docs && dash-cli skill > ~/.claude/skills/dash-docs/SKILL.md
```

Recommended permissions, so lookups need no approval: allow
`Bash(dash-cli docsets:*)`, `Bash(dash-cli search:*)` and
`Bash(dash-cli page:*)` in `.claude/settings.json`. Put the command right
after `dash-cli`, as above, so they match. `install`, `uninstall` and `fts`
stay behind approval on purpose: they change files or Dash's settings.
