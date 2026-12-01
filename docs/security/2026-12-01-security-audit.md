# dash-cli security audit, 2026-12-01 (A-102)

Pre-release security audit of dash-cli, done before the first public release. This report covers what was reviewed, how, what was found, and what was fixed or accepted.

- **Code audited:** branch `antavik/a-102-security-check`, starting from `d666082`, which includes the A-100 install/uninstall and A-101 performance work.
- **Fixes:** commits `c540002`..`e38c2e1` on the same branch.
- **Toolchain:** Go 1.27.4, macOS (Apple silicon).
- **Real Dash:** never contacted. Every reproduction ran against a fake Dash on loopback, in a scratch copy of the repository.

## Summary

There are no Critical or High findings. Five Medium findings were found and all five are fixed:

1. **Quadratic page conversion.** A hostile page could pin a CPU for hours.
2. **Table-conversion memory blow-up.** A 60-byte table could allocate gigabytes.
3. **Release build cache poisoning.** The release build could pick up a cache written by third-party code.
4. **No build provenance.** Releases carried no signed provenance.
5. **Nested-quote and nested-list amplification, and a section-root bypass of the conversion guard.** Both were found in the final review of the fixes.

Most Low findings are fixed. The rest are accepted, each with a reason, or are listed as actions for the maintainer. `make lint test` passes with total coverage 95.9% (95.4% before), and govulncheck reports no vulnerabilities.

## Scope and threat model

dash-cli is a local, single-user tool. It never listens on a socket. It talks to Dash's HTTP API on loopback, and it serves MCP over stdio to an agent the user runs. The trust boundaries considered were:

| Boundary | Attacker | What they control |
|---|---|---|
| Dash data | Author of a third-party, user-contributed or compromised docset | Page HTML, docset names, search results (including `load_url`), error text |
| MCP client and the agent | A prompt-injected LLM, steered by docset content | Every tool argument: `load_url`, query, identifier, format |
| Local files | Another process running as the same user, or the user's own mistakes | Dash's status file and the agents' config files |
| Running under sudo | The user running `sudo dash-cli install` | Root-owned writes into the user's home |
| Release pipeline | A compromised dependency or tool used in CI, or a moved tag | The cache, the build inputs, the Homebrew formula |

Out of scope: Dash itself, the agents (Claude Code, opencode, Claude Desktop), and GitHub's own infrastructure.

## Method

1. **Automated checks:**
   - govulncheck v1.8.0: no known vulnerabilities in reachable code, in the modules or in the go1.27.4 standard library.
   - golangci-lint v2.14 with gosec: 0 issues. The 8 existing `//nolint:gosec` suppressions (G304 file reads, G204 exec with fixed argv) were each reviewed and are justified.
   - FuzzCheck on the load_url policy: 60 s, about 2.1M executions, no failures.
   - `go test -race`.
   - actionlint on the workflows.
2. **Manual review:** four independent reviews, one per area, each reproducing its findings:
   - network and the load_url policy;
   - install and uninstall;
   - the MCP server, CLI and rendering;
   - supply chain and CI.
3. **Plan and fix review:** an adversarial plan review over three cycles, which found the table-plugin issue (N6) and two bypasses of the first conversion guard. Then a final review of the implementation over up to three cycles, which found N7, a section-root bypass of the guard, a false positive in the table bound, alternating-joiner smuggling and a release-check gap.
4. **Verification:** every fix is test-first (RED, then GREEN), and every reproduced denial-of-service payload was re-run against the fixed code.

## Findings

Severity follows the usual CVSS-style reading for a local tool: who the attacker is, what they need first, and what they get. Status is one of: Fixed (with commit), Accepted (with reason), or User action.

### Medium

| ID | Finding | CWE | Status |
|---|---|---|---|
| N1 | **Quadratic HTML-to-Markdown conversion.** html-to-markdown v2.5.2's unescaper (`escape.isImageOrLinkStartBracket`) scans from every escaped `[` to the next `]` or newline across the whole rendered page. 128 KiB of `[` took 4.3 s; a 16 MiB page would take about 20 h. Conversion ran outside `-timeout`, and the CLI ignored a second Ctrl-C. | CWE-407, CWE-400 | Fixed, `46ed913` and `a1697c2` |
| N6 | **Table plugin amplification.** colspan and rowspan are not clamped, short rows are padded to the widest row, and cells are padded to their column's width. A 60-byte `<td colspan=2000 rowspan=2000>` produced 16 MB of output and 1.4 GB of allocations; a 160 KB page allocated 5.4 GB; a colspan of 100000 means an out-of-memory crash. Plan review also found span integer overflow, table elements nesting inside `<svg>`/`<math>`, rendered `<template>` content, and quadratic `slices.Insert` on span cells. | CWE-400, CWE-770, CWE-190 | Fixed, `46ed913` |
| N7 | **Nested-quote and nested-list amplification.** Each `<blockquote>` level prefixes every output line with `> `, and each list level indents every line by its marker width (up to 21 columns for `<ol start=1000000000000000000>`). 200 nested blockquotes turned 18 KB into 1.6 MB in 1.1 s; 100 nested big-start lists turned 23 KB into 8.4 MB in 2.4 s. Separately, a load_url fragment could make a `<script>` or `<template>` the section root: the guard skipped it, but the converter rendered its children unguarded. | CWE-400, CWE-407 | Fixed, `e38c2e1` |
| S1 | **Release cache poisoning.** setup-go's cache was on by default. It was saved by the `checks` job, which runs third-party linters and tests, and restored into the `release` build. | CWE-494, CWE-829 | Fixed, `6c9c557` |
| S2 | **No build provenance.** Releases had no attestation, and `checksums.txt` was unsigned and stored next to the archives. | Scorecard Signed-Releases | Fixed, `6c9c557` (needs a public repo) |

**Fixes:**
- **N1 and N6.** `page.ToMarkdown` now makes one O(n) pass over the DOM before converting. The pass estimates, on the high side, the cost of the bracket scan and of the table work (cells, and span inserts), using saturating arithmetic, and returns `ErrTooComplex` above fixed caps (2^30, 2^20 and 2^26).
  - colspan and rowspan above 1000 are clamped. Table elements inside svg/math are refused. `<template>` is dropped. Table cells use minimal padding.
  - The pass adds about 1% to conversion time. The real fixture pages are thousands of times under the caps.
  - The pass also models the per-line prefix of nested quotes and lists (output and work), and refuses nesting deeper than 64. A removed element never matches a section anchor, and nothing is rendered for one. The table bound uses the widest row plus the largest concurrent rowspan cover, so long legitimate tables are not refused.
  - LoadPage reports `Failed`, "The page is too complex to convert to Markdown.". A second SIGINT or SIGTERM now ends the process.
  - Measured after the fix:

    | Payload | Before | After |
    |---|---|---|
    | Colspan bomb | 1.4 GB allocated | rejected in 40 µs |
    | Padding page | 5.4 GB allocated | 6 MB allocated |
    | 128 KiB of `[` | 4.3 s | rejected in 1 ms |
    | Inline-code bypass of the first guard | — | rejected |
    | `<svg>` nesting | — | rejected |
    | 200 nested blockquotes | 1.6 MB in 1.1 s | rejected in µs |
    | 100 nested `<ol start=1e18>` | 8.4 MB in 2.4 s | rejected in µs |
    | `<script id=x>` section root | converted unguarded | renders nothing |
    | Span overflow | — | clamped |

- **S1.** `cache: false` and `check-latest: true` on both jobs in release.yml.
- **S2.** `actions/attest-build-provenance` signs SLSA provenance for every archive listed in `checksums.txt`. README and SECURITY.md say how to check it with `gh attestation verify`.

### Low

| ID | Finding | CWE | Status |
|---|---|---|---|
| M1 | `Printable` let invisible format characters through: Unicode tag characters (the "ASCII smuggling" channel), zero-width characters, BOM, word joiners, U+2028/2029, the variation-selector supplement and the Hangul fillers. A docset could hide instructions from the human reader that the LLM still reads. | CWE-116, CWE-1427 | Fixed, `e148785` |
| M1b | Runs alternating variation selectors and joiners, and stacked U+034F or Mongolian free variation selectors, survived `Printable`. | CWE-1427 | Fixed (emoji such as ❤️‍🔥 kept), `5b154ee` |
| M2 | MCP arguments were decoded with encoding/json v1, which matches keys case-insensitively and lets the last duplicate win. `{"identifier":"safe","IDENTIFIER":"evil"}` turned on full-text search for `evil`. | CWE-436 | Fixed, `0c4faa1` |
| M3 | The echoed `load_url` and identifier were not passed through `Printable`. url.Parse accepts C1 and bidi characters in a path. | CWE-150 | Fixed, `2e19163` |
| M4 | There was no size cap on MCP arguments. | CWE-770 | Fixed (64 KiB cap), `0c4faa1` |
| N2 | The load_url query was copied as is, so raw spaces and non-ASCII bytes reached the HTTP request line (`GET /Dash/x?a b HTTP/1.1`). | CWE-116, CWE-444 | Fixed (query percent-encoded), `2e19163` |
| N3 | The policy accepted decoded control and invisible characters in the path (`/Dash/%00`). | CWE-20 | Fixed, `2e19163` |
| MCP-S1 | A `load_url` holding `'` could break out of the single quotes the skill tells agents to use in a shell. | CWE-78 | Fixed (`'` becomes `%27`), `e148785` |
| I-F1 | Nothing stopped `sudo dash-cli install`, which then wrote root-owned files into the user's home and followed symlinks there as root. | CWE-59, CWE-250 | Fixed (refuses sudo; root in its own home, e.g. a container, still works), `4687b34` |
| I-F2 | Uninstall removed any `dash-api` entry, including another server's entry and its tokens. | CWE-283 | Fixed (only entries dash-cli added: command `dash-cli`, args starting with `mcp`), `4687b34` |
| I-F3 | The skill recommended `Bash(dash-cli:*)`, which let a prompt-injected agent run `install -y`, `uninstall -y` or `fts` without approval. | CWE-250 | Fixed (read-only rules), `27c9d58` |
| I-F4 | With more than 10 duplicate opencode entries, uninstall reported success but left entries behind. | CWE-754 | Fixed, `4687b34` |
| S3 | Actions were pinned to mutable tags while holding write tokens and the tap PAT. | Scorecard Pinned-Dependencies | Fixed (full SHAs, Node 24), `6c9c557` |
| S4 | The Homebrew formula took sha256 text from `checksums.txt` without checking it, so Ruby could be injected. | CWE-94 | Fixed (hashes computed from the archives, hex only), `6c9c557` |
| S6 | The release could build with a stale cached Go patch release. | CWE-1104 | Fixed (`check-latest`), `6c9c557` |
| S7 | Archives recorded the builder's user and group names. | Privacy | Fixed (`tar --numeric-owner`), `6c9c557` |
| S8 | A re-run release `--clobber`ed published assets. | Release integrity | Fixed (an existing release skips build, attestation and upload; any `gh` error other than "release not found" stops the job), `6c9c557` and `22c2030` |
| S9 | There was no SECURITY.md. | Scorecard Security-Policy | Fixed, `6c9c557` |
| S10 | There were no dependency updates; go-sdk v1.9.0 fixes the frame-size cap of IOTransport. | Scorecard Dependency-Update-Tool | Fixed (dependabot, go-sdk v1.9.0), `c540002` and `6c9c557` |
| S11 | ci.yml persisted the checkout token. | zizmor artipacked | Fixed, `6c9c557` |
| S13 | The release job built from the tag name, which could move between jobs. | SLSA | Fixed (builds `github.sha`), `6c9c557` |
| A1 | `-auto-setup` is also accepted after the subcommand, so a prefix rule such as `Bash(dash-cli search:*)` cannot stop it. | CWE-250 | Accepted (see below) |

Also fixed: the MCP server instructions now tell clients to treat search results and page content as data, not instructions (I1). The README no longer says dash-cli never changes Dash's settings; `fts` changes one docset's setting (I2).

### Info and accepted

| ID | Item | Reason |
|---|---|---|
| A1 | A trailing `-auto-setup` gets past the read-only Bash rules. | It only turns on Dash's API preference, which dash-cli needs anyway, and it can be undone. The skill tells the agent never to pass it. Closing it would mean a CLI parsing change (accept the flag only before the subcommand). Candidate follow-up. |
| I-F5, N5 | Config files and Dash's status file are read with no size limit and no regular-file check (a FIFO would block). The status-file path appears in `-v` logs. | Only the same user can plant such a file. The path is printed only with `-v`, to the user's own stderr. |
| I-F6 | `replaceFile` checks the owner write bit and breaks hard links. | Edge case; root-owned files under sudo are now refused anyway. |
| I-F7 | A blank answer to the install/uninstall prompt counts as "yes", even when stdin is piped. | `-y` skips the prompt anyway. The real control is the agent's permission (I-F3). |
| I-F8 | Uninstall still runs `opencode --version` from PATH. | It is the same binary the user runs; Go's LookPath refuses `.` in PATH. |
| I-F2c | `.claude.json`'s `mcpServers` key was matched case-insensitively. | Fixed, `5b154ee`. |
| I-F2b | Uninstall still treats a SKILL.md in our `dash-docs` directory as ours. A legacy `.config.json`, when `.claude.json` has no entry, still forces `claude mcp remove`. | Our directory name; Claude's own CLI decides there. |
| Install | Install still replaces any existing `dash-api` entry. | By design: it takes over the entry of the Python server it replaces. The prompt says so. |
| I3 | One malformed JSON-RPC frame ends the MCP session. | SDK behaviour; only the client controls the stream. |
| I4 | Panics in dev builds print local paths to stderr. | Release builds use `-trimpath`; the client only ever sees "internal error". |
| Residual | Conversion still ignores `-timeout`, and other library hot spots may exist. | About 40 other escape patterns were measured and are linear. The guard bounds the known ones. An upstream fix to html-to-markdown is recommended (see below). |
| Residual | Dash's health check and the doc port can be imitated by another local process. | Already accepted in design §10.2 and §13. |
| S17 | Test fixtures contain third-party documentation HTML. | Licensing hygiene, not security. They are not in the binary (checked). |
| S18 | macOS binaries are not notarized. | Documented in the README; provenance (S2) is the cheap substitute. |
| Test flake | `TestScript` under `-coverpkg` sometimes fails when Go's coverage metadata rename races between test subprocesses ("coverage meta-data emit failed"). | Environmental and not from these changes; it passes on re-run. |

## Actions for the maintainer

These need repository settings or decisions that code cannot make:

1. **Make the repository public before the first release.** Artifact attestations need it (or GitHub Enterprise Cloud); otherwise the attest step fails.
2. **Turn on private vulnerability reporting** (Settings → Security). SECURITY.md links to it.
3. **Turn on immutable releases,** and add rulesets:
   - `main`: require PRs and the CI and PR-title checks, and block force-pushes.
   - `v*` tags: block updates and deletions.
4. **Homebrew tap token.** Use a fine-grained PAT that can only write Contents of `antavik/homebrew-apps`, with an expiry, or better a GitHub App token. Put the `brew` job in an `environment: release` that deploys only from `main`.
5. **Commit author email.** Every commit's author email becomes public on the first push. Rewrite to the GitHub noreply address before pushing if that is not intended.
6. **Upstream.** Report the quadratic `isImageOrLinkStartBracket` scan and the unclamped colspan/rowspan in the table plugin to html-to-markdown. dash-cli's guard can be relaxed once upstream fixes them.
7. **Optional follow-ups:**
   - Accept `-auto-setup` only before the subcommand (A1).
   - Check ownership in a legacy `.config.json` too.
   - Strip the `jsontext:` prefix from MCP syntax-error messages.
