# dash-cli — Go design

Status: **Draft v7.1** (review round 3 applied, plus a 60 s health-check cache; see §17) · Date: 2026-11-29 · Repo: `~/Repos/dash-cli` · Scope: design only, no implementation yet

## 1. Context

`dash-mcp-server` is a Python MCP server (about 640 lines in one module) that wraps the local HTTP API of
[Dash](https://kapeli.com/dash), the macOS documentation browser. It is installed with `uvx`, so a Python
toolchain is needed at runtime.

The analysis found these problems:
- blocking I/O inside async handlers
- a `load_url` check that can be bypassed
- copied error and truncation logic
- `enable_docset_fts` returns a bare `bool`
- warnings are returned in `error`
- no CI and no tool-level tests

This document designs **`dash-cli`**. It is a single static Go binary that:
1. runs an **MCP server over stdio** (`dash-cli mcp`), the main way agents use it;
2. exposes the same operations as **CLI commands** that print JSON (the default) or Markdown, for agents that work through a shell and for humans debugging.

It is **not a web server** and never listens on a socket. Its only network traffic is outbound HTTP to Dash's API on loopback.

**House style.** The code layout and conventions follow **`~/Repos/glinet-cli`**, the user's existing Go CLI:
- one file per remote API call
- one package per command, self-registered
- stdlib `flag` with `ParseArgs`
- a stdlib-only fake server sub-package
- testscript regression scripts
- a Makefile with a coverage floor, `dist` and `publish` targets
- code under `src/`

§3 D11 lists where we deviate and why.

## 2. Goals and non-goals

| # | Goal | Measure |
|---|------|---------|
| G1 | Zero runtime dependencies | One binary. No Python, uv or Node |
| G2 | Drop-in MCP compatibility | Same server name, tool names, params, required set, defaults and output keys as the Python server. Tool descriptions keep the Python text and only gain additions (§8.2, §8.4) |
| G3 | One core, two front ends | MCP and CLI call the same `dash.Service` methods and render through the same `render` functions. For the same request and format, the MCP text block and CLI stdout carry the same text (the CLI adds one trailing newline) |
| G4 | Secure by default | Loopback only. Two-phase `load_url` policy on the decoded path. No shell. Bounded responses. Text from Dash is sanitized |
| G5 | Agent-friendly | Every error says what to do next. Stable exit codes. JSON or Markdown, chosen per request. Pages are paginated |
| G6 | Fast | Cold start under 30 ms. Each operation is a status-file read, a health check and one request, the same as the Python server. A successful health check is remembered for 60 s, so within an MCP session most calls are a status-file read plus one request. A CLI run is a new process and always does all three |
| G7 | Testable and consistent with glinet-cli | The full suite runs without Dash, on Linux CI and on a Mac. Coverage stays at or above 85%. Fits the `test`/`make` agent file rules (§14.2) |

**Non-goals:**
- MCP transports other than stdio
- MCP resources and prompts
- reading docset files directly
- running Dash anywhere but macOS (builds work everywhere; elsewhere only the `-api-url` mode is useful)

## 3. Key decisions

| ID | Decision | Rejected | Why |
|----|----------|----------|-----|
| D1 | **Go 1.27.x** (same toolchain line as glinet-cli), one module `github.com/antavik/dash-cli`, code under `src/` | Rust; keep Python | Static binary and a strong stdlib. Same module and path style as glinet-cli |
| D2 | **Official MCP Go SDK** `modelcontextprotocol/go-sdk`, tools registered with the **raw `Server.AddTool`** | the typed `mcp.AddTool[In,Out]`; `mark3labs/mcp-go` | Maintained by the spec owners. With the raw handler we decode arguments and set `Content`, `StructuredContent` and `IsError` ourselves. The typed path was rejected: v1.8 puts structured output on error results and v1.9 removes it, so relying on it would block SDK upgrades |
| D3 | **Layers: `dashapi` (one file per Dash endpoint) → `dash` (one file per operation) → front ends (one package per CLI command, one file per MCP tool).** The only interface is `dash.Runner`. HTTP is injected as an `http.RoundTripper` | merged `dash` package; 8-package hexagonal design | Mirrors glinet-cli's `internal/glinet` (one file per API module) and `cmd/<name>` split. Each Dash endpoint, each operation and each tool can be found and changed in one place |
| D4 | **stdlib `flag` + `cmd.ParseArgs`** (flags and positional args interleaved), self-registering commands, our own help printer | cobra | glinet-cli's proven pattern. One fewer dependency |
| D5 | **`golang.org/x/net/html`** for extraction + **html-to-markdown v2** `ConvertNode` with the table plugin | goquery | Plain node traversal is enough |
| D6 | **`log/slog` text output to stderr only** | MCP log notifications | stdout carries JSON-RPC. MCP logging is deprecated in protocol 2026-07-28 (SEP-2577) |
| D7 | **Two formats, `json` (default) and `markdown`**. CLI: `-format` per invocation. MCP: an optional `format` param per call, with `dash-cli mcp -format` as the session default. `structuredContent` is always JSON | JSON only; TTY auto-detection; a format env var | JSON gives parity and works with `jq`. Markdown is cheaper for agents to read |
| D8 | Auto-launch and auto-enabling the API are **on by default**, with opt-out flags | explicit setup tool only | Parity with the Python server. Annotations stay honest (§8.2) |
| D9 | An expected failure returns `IsError: true` **and** `Out.Error = message + " " + hint`, filled **by the Service**. Argument decoding and every value check are ours; the SDK validates nothing | per-surface hints; constraints in the schema; SDK validation | One error text for both surfaces. Every bad argument gets the same shape, which also removes a break against Python (§8.4) |
| D10 | **Hand-written input schemas**, one literal per tool file: type, description, `required`, `additionalProperties: true`, and `default` only where Python had one. Output schemas come from `jsonschema.For[Out]()` | inferred input schemas plus patching | Four small schemas frozen for parity |
| D11 | **Deviations from glinet-cli:** (a) exit codes 0–5 and 130, not 0/1/2, because agents branch on them; (b) a `dash.Service` layer between commands and client, because two front ends share validation, budgets and error text; (c) no keychain or auth, because Dash's API is unauthenticated loopback; (d) `-timeout` is a per-operation deadline inside the Service, not a deadline on the whole action, because `dash-cli mcp` is long-running | copy glinet-cli verbatim | Each deviation comes from a requirement glinet-cli doesn't have |

**Settled:**
- Registry packaging (MCPB/OCI), signing and notarization wait until after v1.
- `docset_identifiers` stays a comma-separated string in v1.
- The response budget is a constant (25,000 tokens, as in Python), not a flag.
- **Q1:** a new local repo, `~/Repos/dash-cli`, with a bare clone and worktrees (§15).

## 4. Architecture

```mermaid
flowchart LR
    MAIN["src/main.go<br/>global flags · parseCommandLine · help · run<br/>blank-imports src/cmd/*"] --> CMDS["src/cmd/&lt;name&gt;/<br/>docsets · search · page · fts · mcp · skill<br/>(self-register via cmd.Register)"]
    CMDS --> CMD["src/cmd<br/>Command · Register · IO · Action<br/>ParseArgs · WithService · Emit"]
    CMDS -->|mcp| MCPS["internal/mcpserver<br/>one file per tool"]
    CMD --> SVC
    MCPS --> SVC
    CMD --> REND["internal/render (pure)<br/>one file per Out type"]
    MCPS --> REND
    subgraph DASH["internal/dash: one file per operation"]
        SVC["Service<br/>list_docsets · search · load_page · enable_fts"]
        RES["resolver<br/>probe · health cache · semaphore · latch"]
        POL["urlpolicy (pure)"]
        RUN["Runner (exec seam)"]
        SVC --> RES & POL
        RES --> RUN
    end
    SVC --> API
    RES --> API
    subgraph API["internal/dashapi: one file per Dash endpoint"]
        CL["client.go<br/>transport · policy · classify · Printable"]
        EP["health · docsets_list · docsets_enable_fts · search · page"]
        EP --> CL
    end
    SVC --> PAGE["internal/page (pure)<br/>fragment · section · markdown · paginate"]
    CL -->|"loopback HTTP"| DAPI[("Dash API")]
    RUN -->|"/usr/bin/open · /usr/bin/defaults"| OS[("macOS")]
```

```
~/Repos/dash-cli/<worktree>/
├── src/
│   ├── main.go                       # package main: global flags, parseCommandLine, help, run, exitCode; blank-imports commands
│   ├── main_test.go                  # testscript.Main + TestScript (Setup starts dashapitest per script), parse table, skill drift
│   ├── testdata/script/*.txtar       # regression scripts
│   ├── cmd/
│   │   ├── cmd.go                    # Command{Name, Usage, Parse}, Register, Lookup, All, IO, Action
│   │   ├── args.go                   # ParseArgs: flags anywhere among positionals
│   │   ├── service.go                # WithService: validates config, builds dash.Service
│   │   ├── emit.go                   # Emit(io, format, out, err): JSON or Markdown to stdout
│   │   ├── docsets/docsets.go        # "dash-cli docsets"
│   │   ├── search/search.go          # "dash-cli search <query> -d id[,id]"
│   │   ├── page/page.go              # "dash-cli page <load_url> [-offset n]"
│   │   ├── fts/fts.go                # "dash-cli fts enable <identifier>"
│   │   ├── mcp/mcp.go                # "dash-cli mcp": mcpserver.Run over stdio
│   │   └── skill/skill.go            # "dash-cli skill": print embedded SKILL.md
│   ├── internal/
│   │   ├── config/config.go          # Config + RegisterFlags (env defaults via envOr, glinet style)
│   │   ├── dashapi/                  # Dash HTTP API client: client.go + ONE FILE PER ENDPOINT
│   │   │   ├── client.go             #   transport, policy client, get(), LimitReader, Printable, classify
│   │   │   ├── errors.go             #   Kind, Error, ExitCode, hint constants
│   │   │   ├── health.go             #   GET /health
│   │   │   ├── docsets_list.go       #   GET /docsets/list
│   │   │   ├── docsets_enable_fts.go #   GET /docsets/enable_fts
│   │   │   ├── search.go             #   GET /search
│   │   │   ├── page.go               #   GET <documentation page>
│   │   │   └── dashapitest/          #   fake Dash (stdlib only): server.go, transport.go, fixtures.go, testdata/
│   │   ├── dash/                     # Service: ONE FILE PER OPERATION
│   │   │   ├── service.go            #   Service, Options, New, withDash
│   │   │   ├── resolver.go  runner.go  urlpolicy.go  budget.go  types.go (Out types)
│   │   │   ├── list_docsets.go  search.go  load_page.go  enable_fts.go
│   │   ├── page/                     # fragment.go section.go markdown.go paginate.go
│   │   ├── render/                   # format.go docsets.go search.go page.go fts.go error.go
│   │   └── mcpserver/                # server.go result.go + ONE FILE PER TOOL (schema literal + description + handler)
│   │       ├── list_installed_docsets.go  search_documentation.go
│   │       ├── load_documentation_page.go enable_docset_fts.go
│   └── skills/                       # embed.go (package skills) · dash-docs/SKILL.md
├── docs/plans/                       # this document
├── .github/workflows/  .golangci.yml  Makefile  go.mod  README.md  LICENSE
```

**Dependency rule:**
- `page`, `config`, `skills` and **`dashapitest`** (stdlib only) import nothing internal.
- `dashapi` imports nothing internal.
- `dash` imports `dashapi` and `page`.
- `render` imports `dash` and `dashapi` (types only).
- `mcpserver` imports `dash`, `dashapi`, `render` and the SDK.
- `cmd` imports `config`, `dash`, `dashapi` and `render`.
- `cmd/<name>` imports `cmd`, `config` and `dash`. `cmd/mcp` also imports `mcpserver`, `render` and the SDK. `cmd/skill` also imports `skills`.
- `main` imports `cmd`, `config`, `dashapi` and the command packages for their side effects.
- **`dashapitest` may be imported only from `_test.go` files.** `make lint` checks it: `test -z "$(go list -deps ./src | grep dashapitest)"`.

**Runtime dependencies:** go-sdk (with `google/jsonschema-go`, which it already requires), x/net, html-to-markdown/v2 (with the table plugin).
**Test dependency:** `rogpeppe/go-internal/testscript`.
**The main agent adds each one at the start of the milestone that first imports it** (§16), so `go mod tidy -diff` in `make lint` stays clean.

## 5. Core types

### 5.1 `internal/dashapi`: client, errors, and one file per endpoint

```go
// client.go: transport only, the counterpart of glinet's client.go.
// Package dashapi is a client for Dash's local HTTP API. client.go holds the transport.
// Every other file covers one endpoint and is named after its path, e.g. docsets_list.go for GET /docsets/list.
type Client struct{ base url.URL; hc *http.Client }
func New(base url.URL, rt http.RoundTripper) *Client // always wraps rt in the policy client (§7.1)
func (c *Client) get(ctx context.Context, path string, q url.Values, limit int64) (*http.Response, []byte, error)
func Printable(s string) string // replaces control and bidi runes with '?'; keeps '\n' and '\t' (§12)

// health.go
func (c *Client) Health(ctx context.Context) error // 200 + identity rule (§6.1)

// docsets_list.go
type Docset struct { Name, Identifier, Platform, FullTextSearch string; Notice *string }
func (c *Client) ListDocsets(ctx context.Context) ([]Docset, error)

// docsets_enable_fts.go
func (c *Client) EnableFTS(ctx context.Context, identifier string) error

// search.go
type SearchQuery struct { Query, DocsetIdentifiers string; Snippets bool; MaxResults int }
type SearchResult struct {
    Name, Type, LoadURL string
    Platform, Docset, Description, Language, Tags *string
}
type SearchResponse struct { Results []SearchResult; Message *string } // [{}] entries dropped on the raw JSON
func (c *Client) Search(ctx context.Context, q SearchQuery) (SearchResponse, error)

// page.go
func (c *Client) Page(ctx context.Context, path, rawQuery string) ([]byte, error) // path already checked by dash/urlpolicy
```

Every endpoint method follows the same shape: decode into an anonymous wire struct, run `Printable` on text
fields (names, descriptions, notices, messages), and return the public type. An error returned from an endpoint
file is always a `*dashapi.Error` built by `classify` (§7.2), or the caller's `context.Canceled`.

```go
// errors.go
type Kind int
const ( InvalidInput Kind = iota + 1; Unavailable; TrialExpired; Timeout; Failed ) // zero value is not a valid kind
func (k Kind) ExitCode() int // 2, 3, 4, 5, 1
type Error struct { Kind Kind; Msg, Hint string; Err error }
func (e *Error) Error() string { return e.Msg }
func (e *Error) Text() string  // Msg, plus " " + Hint when Hint is set. This is the value of Out.Error
```

The kind decides the exit code. The hint is set where the error is created, from the constants in `errors.go`
(§7.2 lists them). Facts about the situation (which opt-out applied, which URL was tried) go in `Msg`.

### 5.2 `internal/dash`: Service, one file per operation

```go
// types.go: Out types, serialized as MCP structuredContent and as the `json` format.
// Optional fields have no omitempty, so they serialize as null. Slices are never nil.
type DocsetResults     struct { Docsets []dashapi.Docset `json:"docsets"`; Truncated bool `json:"truncated"`; Total int `json:"total"`; Error *string `json:"error"` }
type SearchResults     struct { Results []dashapi.SearchResult `json:"results"`; Truncated bool `json:"truncated"`; Warning *string `json:"warning"`; Error *string `json:"error"` }
type DocumentationPage struct { Content string `json:"content"`; LoadURL string `json:"load_url"`; Truncated bool `json:"truncated"`; NextOffset *int `json:"next_offset"`; Error *string `json:"error"` }
type FTSResult         struct { Result bool `json:"result"`; Identifier string `json:"identifier"`; Error *string `json:"error"` }
// The JSON tags for dashapi.Docset and dashapi.SearchResult match the Python field names
// (name, identifier, platform, full_text_search, notice, type, load_url, docset, description, language, tags).

// Each Out type has a value-receiver method that returns a full-shape copy with non-nil slices and Error set:
func (r SearchResults) WithError(e *dashapi.Error) SearchResults // same for the other three types
```

```go
// service.go
type Service struct { /* options, health cache, semaphore, latch */ }
func New(opts Options) (*Service, error) // an error only for an invalid BaseURL

// list_docsets.go · search.go · load_page.go · enable_fts.go — one operation per file:
func (s *Service) ListDocsets(ctx context.Context) (DocsetResults, error)
func (s *Service) Search(ctx context.Context, in SearchInput) (SearchResults, error)
func (s *Service) LoadPage(ctx context.Context, loadURL string, offset int) (DocumentationPage, error)
func (s *Service) EnableFTS(ctx context.Context, identifier string) (FTSResult, error)

type SearchInput struct { Query, DocsetIdentifiers string; SearchSnippets *bool /* nil→true */; MaxResults *int /* nil→100, 1..1000 */ }

type Options struct {
    BaseURL    string            // -api-url / DASH_API_URL; "" = discover. Loopback http, numeric port, empty path
    StatusFile string            // default ~/Library/Application Support/Dash/.dash_api_server/status.json
    AutoLaunch, AutoSetup bool
    OpTimeout  time.Duration     // per-operation deadline incl. discovery (default 30s)
    Runner     Runner            // ExecRunner on darwin, UnsupportedRunner elsewhere (chosen in cmd.WithService)
    Transport  http.RoundTripper // nil → DefaultTransport clone with Proxy=nil; dashapi.New always wraps it in the policy client
    Logger     *slog.Logger
}

// runner.go: stdlib-only signature
type Runner interface { Run(ctx context.Context, name string, args ...string) (combinedOutput []byte, err error) }
type ExecRunner struct{ Open, Defaults string } // absolute paths, /usr/bin/open and /usr/bin/defaults; name must be "open" or "defaults"
type UnsupportedRunner struct{}                 // every Run → *dashapi.Error{Kind: Unavailable, Hint: hintSetAPIURL}
```

**Error contract of every operation:**
- Success: the error is an untyped nil.
- Expected failure: the error is a `*dashapi.Error`, and the returned Out is `out.WithError(err)`. Front ends serialize Out as it is and never touch `Out.Error`.
- `context.Canceled` from the caller is returned as is, with `Out.Error` left null. The CLI exits 130; in MCP the SDK drops the response.
- Any other error is a bug. The Service wraps it as `Failed` ("internal error") so the contract holds.

The Service applies defaults and validates every input value:
- blank strings, after `TrimSpace`
- the `max_results` range
- `offset < 0`
- the `load_url` policy

Constants, not options: discovery wait 15 s, poll interval 200 ms, latch 30 s, health timeout 2 s, health cache 60 s, response budget 25,000 tokens (§11).

## 6. Discovery (`dash/resolver.go`)

Every operation runs through `s.withDash(ctx, fn)`. It derives `opCtx` from `ctx` with the `OpTimeout` deadline, finds Dash, and calls `fn` with an immutable `*dashapi.Client` bound to the base URL it found. The port is never cached: Dash rewrites `status.json` whenever it starts, so reading it each time always gives the current port. Only the result of the health check is remembered, for 60 s (§6.2).

### 6.1 Resolution

**Explicit override** (`-api-url`, env `DASH_API_URL`):
- It must be `http`, a loopback host, a numeric port and an empty path. `localhost` is normalized to `127.0.0.1`. `dash.New` rejects anything else, and `cmd.WithService` reports that as a usage error (exit 2) for every command, `mcp` included.
- The request goes straight to that URL: no status file, no health check, no Runner call.
- A dial error becomes `Unavailable`, and the message names the URL.

**Discovery** (no override):

```mermaid
flowchart TD
    A["probe: read status.json → port,<br/>GET /health unless this port passed it in the last 60 s"] -- "healthy" --> OK[run the request]
    A -- fails --> SEM["acquire semaphore (or give up when ctx ends)"]
    SEM --> A2[probe again] -- ok --> OK
    A2 -- fails --> L{latch tripped<br/>within 30s?}
    L -- yes --> FAIL[Unavailable, fast]
    L -- no --> S{AutoSetup?}
    S -- yes --> R["defaults read com.kapeli.dashdoc / com.kapeli.dash-setapp DHAPIServerEnabled"]
    R --> W{enabled in either?}
    W -- no --> WR["defaults write … DHAPIServerEnabled YES<br/>(both bundles, as Python; WARN log)"]
    W -- yes --> LA
    WR --> LA
    S -- no --> LA{AutoLaunch?}
    LA -- yes --> O["open -g -j -b com.kapeli.dashdoc<br/>|| open -g -j -b com.kapeli.dash-setapp"]
    O -- "one exited 0" --> P["poll every 200ms, up to 15s: probe"]
    O -- "both failed" --> T
    LA -- no --> T[trip latch] --> FAIL
    P -- healthy --> OK
    P -- "15s passed" --> T
```

- **Probe on every operation:** read the status file, then `GET /health` with a 2 s timeout. The Python server does both on every call; we skip the health request when the same port passed it less than 60 s ago (§6.2).
- **Poll only if an `open` exited 0.** If Dash isn't installed, or `-no-auto-launch` is set, the call fails at once, even when this cycle wrote prefs. In that case the message says the API was enabled in Dash's preferences and Dash must be started or restarted.
- Prefs are written **before** `open`, so a Dash launched by this cycle starts with the API on. On a Mac without Dash this leaves one small preference entry per bundle ID; the latch keeps it from repeating.
- `defaults read`: a non-zero exit means disabled. Output `YES`, `1` or `true` (case-insensitive, trimmed) means enabled. Confirmed in M0.
- The write uses exactly Python's argv: the string `YES`, with no type flag.
- **Health identity:** status 200 and a JSON object that contains the key or marker captured in M0. Extra keys are allowed, so a Dash update that adds a field doesn't break discovery. This is a robustness check against a stale port, not a security boundary.
- **Latch:** every failed cycle trips it. For the next 30 s, calls still probe (so a Dash the user starts by hand works at once) but never run `open` or `defaults`.
- **Runner errors:** a `*dashapi.Error` from the Runner (the `UnsupportedRunner` off darwin) ends the cycle with that error.
- **Platform:** `dash` has no GOOS checks. `cmd.WithService` injects `UnsupportedRunner` off darwin.

### 6.2 Concurrency and deadlines

- **One discovery cycle at a time:** the slow path is guarded by a semaphore, `chan struct{}` with capacity 1, taken with `select` on the channel and on `opCtx.Done()`. Each caller runs under its own context. If the caller holding the semaphore is cancelled, it releases it and the next caller probes again and carries on.
- The latch is read and written only while holding the semaphore, so it needs no mutex.
- **Health cache (60 s).** The Service remembers the last port that passed the health check and when. A small mutex guards these two fields and is never held across I/O.
  - The probe skips `GET /health` when the port from `status.json` equals the remembered port and the check is less than 60 s old. The status file is still read on every operation, so a new port is always health-checked.
  - Every successful health check, on the fast path or in the poll, refreshes the entry.
  - **Any failed request clears the entry**, so the next operation checks health again.
  - **One re-run after a stale skip.** If the health request was skipped and the request then fails with a dial error (Dash quit within the last minute), the Service clears the entry and runs the operation once more from the probe. That run does a real health check and, if needed, the discovery cycle. It happens at most once per operation.
  - The cache lives in the process. It helps `dash-cli mcp`; a CLI command is a new process and always checks health.
- **No other retry.** If Dash dies between a real health check and the request, the dial error becomes `Unavailable` and the next call rediscovers it.
- **Deadline:** `opCtx` covers the probe, the discovery cycle and the request. When it expires, the result is `Timeout`. The poll stops at 15 s or at the deadline, whichever is first; only the 15 s case trips the latch.

## 7. Dash HTTP client (`internal/dashapi`)

### 7.1 Endpoints: one file each

| File | Request | Notes |
|---|---|---|
| `health.go` | `GET /health` | 2 s timeout. Identity rule (§6.1) |
| `docsets_list.go` | `GET /docsets/list` | 404 → "no docsets installed" |
| `docsets_enable_fts.go` | `GET /docsets/enable_fts?identifier` | 404/400 → "docset not found" (unless M0 shows otherwise) |
| `search.go` | `GET /search?query&docset_identifiers&search_snippets=true\|false&max_results` | Drop `{}` entries **in the raw JSON**. A top-level `message` becomes `Message` |
| `page.go` | `GET <rebuilt URL>` (§10.2) | 16 MiB limit. 404 → "page not found" |

Adding a Dash endpoint means adding one file here, one fixture in `dashapitest/testdata`, and one row in this table.

**Policy client** (`client.go`, built by `New` around the injected RoundTripper):
- `CheckRedirect` returns `http.ErrUseLastResponse`, and a 3xx becomes `Failed`. glinet-cli does the same.
- `Proxy = nil` on the default transport.
- `io.LimitReader(limit+1)`: 8 MiB for JSON, 16 MiB for HTML. Overflow becomes `Failed`.

### 7.2 Error table (`classify` in `client.go`)

`classify(op, resp, err)` is the only place that matches status codes or body text. It is table-tested against fixtures **captured from a real Dash** in M0. The trial-expired body is synthetic: Python's literal "API access blocked due to Dash trial expiration".

| Trigger | Kind | Exit | Hint |
|---|---|---|---|
| blank query or identifier, `max_results` ∉ [1,1000], offset < 0, arguments that don't decode, invalid `format` param | InvalidInput | 2 | none; the message states the rule |
| `load_url` rejected by the policy | InvalidInput | 2 | "Use a load_url returned by a search (`search_documentation` / `dash-cli search`)." |
| discovery failed, latch tripped, dial error, `open` failed, opt-outs prevented setup | Unavailable | 3 | "Enable Dash → Settings → Integration (restart Dash if just enabled). Is Dash installed? Run with `-v` to see discovery steps." |
| `UnsupportedRunner` (not macOS) | Unavailable | 3 | "Set -api-url / DASH_API_URL to a reachable Dash API." |
| 403 + "trial expiration" | TrialExpired | 4 | "Dash trial expired; purchase at kapeli.com/dash. Do not retry." |
| `OpTimeout` exceeded | Timeout | 5 | "Dash may be busy or indexing; retry." |
| search 400 "Docset with identifier … not found"; enable_fts 404 (and 400) | Failed | 1 | "List installed docsets (`list_installed_docsets` / `dash-cli docsets`) and use the exact identifier." |
| search 400 "No docsets found" | Failed | 1 | "Pass valid docset identifiers, or enable snippet search (`search_snippets=true` / omit `-no-snippets`)." |
| list 404 | Failed | 1 | "Ask the user to install docsets in Dash → Settings → Downloads." |
| page 404 | Failed | 1 | "The load_url is stale; search again." |
| any other status (including 403 without the trial text), decode error, oversized body, 3xx | Failed | 1 | none; the message holds the status and the first 512 bytes of the body, through `Printable` |

All rows set IsError in MCP. An invalid `-api-url`, `-format` or `-timeout` is a usage error at startup (exit 2), not a row here.

**Not errors** (go into `warning`, no IsError):
- Dash's `message`
- *"Nothing found. Try to search for fewer terms."* (no results and the query has a space, as in Python)
- search truncation notices

## 8. MCP surface (`dash-cli mcp` → `internal/mcpserver`)

### 8.1 Server

```go
// internal/mcpserver/server.go
type Config struct { DefaultFormat render.Format; ReadOnly bool; Version string }
func Run(ctx context.Context, svc *dash.Service, cfg Config, t mcp.Transport) error // registers the four tools, srv.Run(ctx, t)

// src/cmd/mcp/mcp.go: the Action
t := &mcp.IOTransport{Reader: io.NopCloser(stdio.In), Writer: nopWriteCloser{stdio.Out}}
return mcpserver.Run(ctx, svc, mcpserver.Config{…, Version: cfg.Version}, t)
```

`IOTransport` over `cmd.IO` means the server never touches `os.Stdin` or `os.Stdout` itself. `main.run` is the only place that passes the real streams, the same way glinet-cli does. `ctx` comes from `signal.NotifyContext` in `main.run` and has **no deadline** (D11 d).

**stdout hygiene:**
- `forbidigo` bans `fmt.Print*`, `os.Stdout` and `os.Stdin` everywhere except `src/main.go` and `_test.go` files.
- `ExecRunner` uses `CombinedOutput()` with absolute paths, and its output goes to slog.
- Every handler runs under `recover`.

### 8.2 Tools: one file each

Each tool file (`list_installed_docsets.go`, …) holds five things:
1. the **input schema literal** (D10)
2. the **description**
3. the **annotations**
4. the **In struct** with `json` tags
5. the **call function**, a few lines that map In to one Service method

`server.go` registers them through `handle` (§8.3). Adding a tool means adding one file.

Tool names, params, the `required` set and defaults are unchanged from Python. **Descriptions** are the Python tool text from the M0 capture of Python's `tools/list`, followed by an **additive suffix** that documents the new params and the real truncation limit. Python params have no descriptions; ours add short ones.

| File / tool | Params | Output | Annotations |
|---|---|---|---|
| `list_installed_docsets.go` | `format?` | `DocsetResults` | readOnly\*, idempotent, closed-world, non-destructive |
| `search_documentation.go` | `query`, `docset_identifiers`, `search_snippets` (default true), `max_results` (default 100), `format?` | `SearchResults` | readOnly\*, idempotent, closed-world, non-destructive |
| `load_documentation_page.go` | `load_url`, `offset?` (default 0), `format?` | `DocumentationPage` | readOnly\*, idempotent, closed-world, non-destructive |
| `enable_docset_fts.go` | `identifier`, `format?` | `FTSResult` | idempotent, closed-world, non-destructive |

**Annotations:**
- `DestructiveHint=false`, set explicitly.
- \* `readOnlyHint = !AutoSetup || BaseURL != ""`, computed once in `cmd/mcp` and passed as `Config.ReadOnly`.

**Schemas:**
- Input: `type`, `description`, `required` and `additionalProperties: true`. `default` only on `search_snippets`, `max_results` and `offset`. No `minimum`, `maximum`, `minLength` or `enum`; ranges are stated in the descriptions. `format` has no `enum` and no `default`.
- Output: `jsonschema.For[Out]()`, set as `Tool.OutputSchema`.
- The schemas are documentation for the client. The server does not validate against them (D9).

### 8.3 Result shaping (`mcpserver/result.go`)

```go
// One generic wrapper builds every tool handler.
func handle[In any, O interface{ WithError(*dashapi.Error) O }](cfg Config, call func(context.Context, In) (O, error)) mcp.ToolHandler
```

`handle` does the same steps for every tool:
1. Treat missing or `null` arguments as `{}`.
2. Decode the arguments with `encoding/json`, once for `format` and once into `In`. Unknown keys are ignored. A decode failure (wrong type, `50.5` for an int, non-object arguments) is `InvalidInput`.
3. Resolve the format: the `format` param if set (`json`, `markdown` or `md`, case-insensitive; `""` means unset), else `cfg.DefaultFormat`. An invalid value is `InvalidInput`, rendered as JSON, with no Service call.
4. Call the Service. Missing required params arrive as zero values and fail the Service's blank checks.
5. Build the result explicitly:
   - `IsError = err != nil`
   - one text block: `render.JSON(out)` or `render.Markdown(out, err)`
   - `StructuredContent = json.RawMessage(render.JSON(out))`, on success and on error
6. `context.Canceled` is returned as a Go error. A panic becomes a generic IsError result, and the stack goes to stderr.

For a failure in steps 2 or 3, `out` is the zero value of `O` with `WithError` applied, so every error has the full shape.

### 8.4 Compatibility with the Python server

| Aspect | Python | Go | Status |
|---|---|---|---|
| `serverInfo.name` | "Dash Documentation API" | same | ✅ |
| Config key in docs | `dash-api` | `dash-api` (keeps the `mcp__dash-api__*` permission names) | ✅ |
| Tool names, params, required set, defaults | — | identical | ✅ |
| Tool descriptions | raw `__doc__` | the same text plus an additive suffix (new params, real limit) | ✅ additive |
| Param descriptions | none | short descriptions | ✅ additive |
| Optional fields | explicit `null`, lists `[]` | same | ✅ |
| `structuredContent` keys | model fields | same, plus additive keys | ✅ |
| Text block, default format | JSON with `indent=2`; FTS text `true`/`false` | compact JSON of the same object; FTS as an object | ⚠️ same data, different bytes; read `structuredContent` |
| FTS structured output | `{"result": bool}` | `{"result", "identifier", "error"}` | ✅ additive |
| New params and keys | — | `format`, `offset`; `truncated`, `total`, `warning`, `next_offset` | ✅ additive |
| Dash `message` and "Nothing found…" | in `error` | in `warning` | ⚠️ semantic change (approved) |
| Failures | `error` field, `isError` never set, FTS returns `false` | `error` field **and** `isError: true` on every failure | ⚠️ stricter signal |
| Bad argument types | pydantic validation error | `InvalidInput` with the `error` key | ✅ same class, different text |
| `load_url` accepted | any string starting with `http://127.0.0.1`; that URL's port is dialed | literal loopback hosts and the `/Dash/` allowlist only; the port is ignored and the discovered port is used | ⚠️ stricter (security fix) |
| Page size | whole page | paginated at about 50 KB per call; follow `next_offset` | ⚠️ a client that ignores `truncated` gets part of the page |
| Page content | html2text | html-to-markdown v2, plus the heading and `<a name>` rules | ⚠️ same intent, different Markdown |
| List truncation | 25k tokens | 12.5k tokens per copy (§11) | ⚠️ may loosen after Q8 |
| Control characters in Dash text | passed through | replaced with `?`, except `\n` and `\t` | ⚠️ security fix |
| Install | `uvx --from git+… dash-mcp-server` | `dash-cli mcp` | config edit |

### 8.5 Response formats (shared by MCP and CLI)

| Surface | Order | Invalid value |
|---|---|---|
| MCP | `format` param (`""` = unset) → `dash-cli mcp -format` → `json` | Param: `InvalidInput`, rendered as JSON. Flag: usage error at startup (exit 2) |
| CLI | `-format` / `-f` → `json` | usage error: nothing on stdout, message on stderr, exit 2 |

`render.ParseFormat` is the one parser: it accepts `json`, `markdown` and `md`, case-insensitive. A bad flag or a bad `DASH_API_URL` fails at startup, because the user edits the client config and the client reports the failed start.

```json
{ "mcpServers": { "dash-api": { "command": "dash-cli", "args": ["mcp", "-format", "markdown"] } } }
```

| | `json` | `markdown` |
|---|---|---|
| MCP `structuredContent` | JSON | JSON (unchanged) |
| MCP text block / CLI stdout | `render.JSON(out)`: compact, `SetEscapeHTML(false)` | `render.Markdown(out, err)` |
| Errors | `out` with `error` = message + hint | Markdown error block |
| IsError, exit codes, stderr | same | same |

`cmd.Emit` and `mcpserver/result.go` both call `render.JSON` and `render.Markdown`, which is what makes the two surfaces agree (G3).

**Markdown rules** (`internal/render`, one file per Out type, pure, golden-tested):
- **`Markdown(out any, err error) string`** dispatches on the type. The error block uses `Msg` and `Hint`.
- **Lists:** compact list items, not tables. Null and empty fields are omitted. The header reads `N results`, plus `(truncated)` when truncated.
- **`load_url`:** inline code on its own line, verbatim. The backtick fence is one longer than the longest backtick run, with space padding when needed (CommonMark). Byte equality with the JSON value is tested.
- **Single-line fields:** newlines are collapsed to one space and backticks escaped. Dash text has already been through `Printable`.
- **Pages:** `content` as is. When truncated, the footer is `_Truncated. next_offset: N._`
- **Warnings:** an italic first line.
- **Error block:**
  ```markdown
  **Error:** docset `rubyy` not found.
  **Hint:** List installed docsets (`list_installed_docsets` / `dash-cli docsets`) and use the exact identifier.
  ```

## 9. CLI surface (glinet-cli conventions)

```
Usage: dash-cli [flags] <command>

Commands:
  docsets                                     list installed docsets
  fts enable <identifier>                     enable full-text search for a docset
  mcp                                         run the MCP server on stdio
  page <load_url> [-offset n]                 load a documentation page as Markdown content
  search <query> -d id[,id] [-d id] [-no-snippets] [-limit n]
                                              search docsets and snippets
  skill                                       print the agent skill (SKILL.md)

Environment:
  DASH_API_URL   Dash API base URL; skips discovery (loopback only)

Flags:
  -f, -format json|markdown   output format (default json)
  -timeout 30s                deadline for each operation
  -no-auto-launch             never launch Dash
  -no-auto-setup              never write Dash preferences
  -api-url URL                Dash API base URL (env DASH_API_URL)
  -v                          debug logs to stderr
  -version                    print version and exit

Run "dash-cli help <command>" for command details.
```

**Structure** (as in glinet-cli):
- `src/cmd/cmd.go`:
  - `Command{Name, Usage []string, Parse func(fs *flag.FlagSet, args []string) (Action, error)}`
  - `Register`, `Lookup`, `All`
  - `IO{In, Out, Err}`
  - `Action func(context.Context, config.Config, IO) error`
- **`cmd.WithService(fn func(ctx context.Context, svc *dash.Service, f render.Format, io IO) error) Action`** is our counterpart of `WithClient`. It:
  - checks `-timeout > 0` and parses `-format`;
  - builds `dash.Options` from `config.Config`, choosing the Runner per GOOS, and calls `dash.New`;
  - reports any of those failures as a usage error (exit 2, nothing on stdout);
  - passes `cfg.Timeout` only as `Options.OpTimeout`. **It never puts a deadline on `ctx`** (glinet's `WithClient` does, which would end an MCP session after 30 s).
- **Each command package registers itself in `init()`.** `main.go` blank-imports `src/cmd/{docsets,fts,mcp,page,search,skill}`.
- `src/cmd/args.go` `ParseArgs` lets flags and positional args come in any order, e.g. `search sort_by -d ruby -limit 5`. `-d` is a repeatable `flag.Value` that also splits commas.
- `src/main.go`:
  - `parseCommandLine` handles global flags, `help [command]`, `-h` and `-version`
  - each command gets a copy of the global flags, so its own flags stay out of the top-level help
  - `printUsage` and `printCommandUsage` use tabwriter
  - `run()` creates the signal context and calls the action with the real streams
  - `exitCode(err) int` maps the action's error to the table below
  - `var version = "dev"` is set via `-ldflags "-X main.version=…"`
- `src/internal/config/config.go`: `Config{Format, Timeout, NoAutoLaunch, NoAutoSetup, APIURL, Verbose, Version}` plus `RegisterFlags(fs)`, with env defaults via `envOr` (only `DASH_API_URL`). No validation here.

**Output and exits:**
- `cmd.Emit` writes the result in the chosen format to stdout, followed by one newline. Error results are written too.
- On failure, `main` prints one line to stderr (`dash-cli: <error text>`) and exits with `exitCode(err)`.

| Code | Meaning |
|---|---|
| 0 | ok |
| 1 | operation failed (`Failed`) |
| 2 | usage error (stdout empty) or `InvalidInput` (error result on stdout) |
| 3 | Dash unavailable |
| 4 | trial expired |
| 5 | timeout (retryable) |
| 130 | interrupted (`context.Canceled`; nothing on stdout) |

## 10. Page pipeline

### 10.1 `internal/page` (pure)

1. **`ParseFragment(u)`:** `//dash_ref_{id}/…` → the percent-decoded id. `#x` → `x`. An empty fragment means no anchor.
2. **`ExtractSection(doc, anchor)`** tries these rules in order:
   1. find by `id`, or by `<a name>`;
   2. **heading** → the heading plus following siblings up to the next heading of the same or higher level;
   3. **thin** element (`a`, `span`): if a heading follows it, apply rule 2 to that heading; otherwise walk up to the nearest `div|section|article|li`;
   4. **block** → the element itself;
   5. **fallback** → remove `nav, aside, header, footer` and return `body`.
3. **`ToMarkdown(node)`:** html-to-markdown v2 `ConvertNode` with the table plugin. Images are dropped and links kept.
4. **`Paginate(md, offset, maxBytes)`:**
   - Offsets are rune indexes into the full converted Markdown.
   - Take runes from `offset` while their UTF-8 length stays within `maxBytes`. If the rest of the text fits, it is the last chunk: `next_offset` is null.
   - Otherwise cut at the last blank line in the chunk, else at the last newline, else at the rune boundary. A blank-line or newline cut is used only if it keeps at least half of the chunk.
   - `next_offset > offset` always. Joining all chunks gives back the source exactly.
   - `offset ≥ len` → empty content and `truncated=false`. A negative offset is rejected earlier by the Service; `Paginate` itself returns a plain error for it.

   A chunk may end inside a code block. The reader is an agent that reads consecutive chunks, so that is acceptable; the function knows nothing about Markdown structure. Each page call re-fetches and re-converts the page; the server keeps no paging state.

### 10.2 `load_url` policy (`dash/urlpolicy.go`, security-critical)

**Phase 1: static check, before any discovery or side effect.** `Check(raw) (checkedPath, error)`. All path rules apply to the **decoded** `u.Path`.

The URL itself:
- `url.Parse` succeeds; scheme is `http`; `User == nil`; `Opaque == ""`.
- The hostname is literally `127.0.0.1`, `::1` or `localhost`. This fails closed on `127.1`, `0x7f.1`, `2130706433`, a trailing dot, `[::ffff:127.0.0.1]` and zone IDs.
- The port is numeric.

The decoded path:
- is valid UTF-8 (this rejects overlong `%c0%ae`);
- contains no `\` and no `//`;
- has no `.` or `..` segment;
- has no leftover `%2e`, `%2f` or `%5c` (case-insensitive), which catches double encoding;
- matches the **page allowlist** (candidate: the `/Dash/` prefix, confirmed in M0) and is not an API endpoint (`/health`, `/search`, `/docsets/…`).

A trailing `/` is allowed.

**Phase 2: rebuild, after discovery.** `dashapi.Client.Page(checkedPath, u.RawQuery)` sends the request to the **resolved base** from the decoded path. Go re-escapes it. The caller's host and port are never dialed.

**`FuzzCheck`:**
- Seeds: every case above, plus `/Dash/../docsets/enable_fts`, `/Dash/%2e%2e/…`, `/Dash/..%2F…`, `/Dash/%252e%252e/…`, `/Dash/%c0%ae%c0%ae/…` and backslash variants.
- Invariant: for an accepted URL, the rebuilt path, after decoding and dot-segment removal, equals `checkedPath` and keeps the allowlist prefix. The host and port equal the base's.

**M0 gate:** every captured `load_url` passes the path rules, and Dash serves the URL after Go has re-escaped it (0.3 step 9). This covers docsets, Apple API Reference, snippets, cheat sheets, user-contributed docsets, a trailing slash and encoded characters.

## 11. Response budgets (`dash/budget.go`)

- **Budget:** a constant, `maxTokens = 25000`, the same number Python uses. `estimate(v) = len(render-style JSON of v) / 4`. It is an estimate, not a guarantee.
- **Two copies per result.** An MCP result carries the payload twice (text block and `structuredContent`), so **each copy gets `maxTokens/2`**. The CLI uses the same limit, so both surfaces truncate at the same point. Q8 may loosen this later.
- **Lists:** `Truncate[T](items, perCopyBudget − envelope)`.
  - Docsets report truncation through `truncated` and `total`.
  - Search also adds a `warning`.
- **Pages:** `Paginate(content, offset, (perCopyBudget − envelope) * 4)`, measured in raw bytes of content.
- **The format doesn't change the budget.** Truncation is decided on the data, before rendering.

## 12. Cross-cutting

- **Config:** global flags live in `config.Config` (glinet style). Each command copies them into its own FlagSet. There are no other globals, and `init()` does nothing but register commands.
- **Logging:** slog text output to stderr, with fields `op`, `duration`, `status` and `discovery_step`. `-v` turns on debug level.
- **Sanitizing:** `dashapi.Printable` runs on all Dash-provided text before it reaches JSON, Markdown or stderr. It replaces control characters (except `\n` and `\t`) and bidi controls with `?`, which blocks terminal-escape and bidi injection. glinet-cli's version also replaces newlines; ours keeps them because Dash text and page content can be multi-line. The Service runs the converted page Markdown through the same function.
- **Versioning:** `main.version` is set via ldflags and passed through `config.Config.Version` to `mcpserver`. SemVer.

## 13. Security summary

| Threat | Mitigation |
|---|---|
| Prompt-injected `load_url` to another host | literal-host check, rebuild from the resolved base, no redirects, `Proxy=nil` |
| Prompt-injected `load_url` to a state-changing endpoint (dot segments, encoded or double-encoded separators, overlong UTF-8) | decoded-path rules, allowlist and denylist, rebuild from the decoded path, fuzz invariant, M0 gate on real URLs |
| Injected URL that triggers launch or pref writes | phase 1 runs before discovery |
| Command injection, PATH hijack | fixed argv, absolute binary paths, no shell |
| Terminal or bidi injection from Dash text | `Printable` |
| Another process on a stale port | health identity check, at most 60 s old; any failed request clears it (robustness only; any local process could fake it) |
| Memory exhaustion | `LimitReader(limit+1)`, pagination, fixed budget |
| stdio stream corruption | forbidigo, IOTransport over `cmd.IO`, captured Runner output, `recover`, the `mcp.txtar` session |
| Unexpected pref writes | at most once per latch window, WARN log, `-no-auto-setup`, honest annotations |
| Supply chain | small dependency set, pinned versions, `govulncheck`, release checksums |

## 14. Quality and delivery

### 14.1 Test levels

The test cases themselves are listed per step in §16. Each behaviour has **one owning level**; other levels only check their own wiring.

| Level | Owns | How |
|---|---|---|
| Unit: `dashapi` | status and body classification, wire decoding, policy client | `dashapitest` fake, M0 fixtures |
| Unit: pure packages (`page`, `render`, `urlpolicy`, `budget`) | parsing, extraction, pagination, rendering, URL rules | table-driven, goldens, `FuzzCheck` |
| Service (`dash`) | input validation, defaults, discovery, latch, deadlines, error text | in-memory transport via `Options.Transport`, `FakeRunner`, `testing/synctest` |
| MCP (`mcpserver`) | argument decoding, format selection, the result envelope, Python parity | `mcp.NewInMemoryTransports()` + `mcp.Client` |
| CLI (`cmd`, `main`) | flag parsing, `Emit`, `WithService`, exit codes | parse table in `main_test.go`, one action test per command |
| Regression (testscript) | the built binary as a black box, both surfaces | `src/testdata/script/*.txtar` |
| Live (opt-in) | real Dash | `//go:build integration` tests and a manual checklist (§16.5) |

### 14.2 Test infrastructure and the TDD workflow

- **`internal/dashapi/dashapitest`** follows glinet's `glinettest`. It is stdlib only (`testing` allowed) and imported only from tests. Both entry points use the same handler map.
  - `NewServer(t, handlers) *Server` starts a real `httptest` listener. `Server.URL` is used by command, MCP and regression tests.
  - `NewTransport(t, handlers) *Transport` is an in-memory `http.RoundTripper` for synctest Service tests. `Transport.SetPort(n)` sets the one port that answers; requests to any other port get a dial error (`&net.OpError{Op: "dial", …ECONNREFUSED}`). It must be created inside the synctest bubble.
  - Handlers are keyed by `"GET /docsets/list"`, the counterpart of glinet's `"module.function"`. A handler is a fixture name or `Block` (waits for the request context).
  - Both record the requests they receive (`Requests()`), so tests can assert which calls were made and how many.
  - `DefaultHandlers()` returns the captured fixtures, embedded from `dashapitest/testdata`. It also serves one synthetic page of about 120 KB, generated in code, for pagination tests.
  - **Fixture file format:** line 1 is `<status> <content-type>`, the rest is the body. The main agent converts the curl captures to this format, so scrubbing a body can't break a `Content-Length`.
- **testscript harness** (`src/main_test.go`, written by `test`):
  - `TestMain` registers `dash-cli` → `main()`.
  - `Setup` starts a `dashapitest` server per script and sets `DASH_API_URL` (glinet's `GLINET_URL` pattern). **Every script therefore runs in override mode and can never exec `open` or `defaults`.**
  - An optional `handlers.json` in the script's files overrides routes: `{"GET /docsets/list": "trial_403", "GET /search": "block"}`.
  - Custom commands: `exits <code> <command…>` (from glinet-cli) and `mcpcall [-format f] <tool> <json-args>`. `mcpcall` starts `dash-cli mcp` from the script's PATH with pipes, connects the SDK's `mcp.Client` over `mcp.CommandTransport`, calls the tool, prints the text block plus a newline to the script's stdout, closes the session and requires exit code 0. It fails if the result is an error, unless negated with `!`.
  - Why not feed stdin from a file: the SDK drops pending responses as soon as stdin reaches EOF, so such a script would see no output.
- **Goldens** are per package, each with its own `-update` flag in its `_test.go`: `go test ./src/internal/render -update`. **`make` may regenerate goldens only via `-update`**, never edit them by hand. `check` reviews the golden diff.
- **RED phase:** snapshot-style output (`page`, `render`) starts with behavioural asserts. Regression scripts are written by `test`, using `cmp stdout` against expected files in the txtar.
- **synctest constraints:**
  - `t.Run`, `t.Parallel` and `t.Deadline` stay outside `synctest.Test`;
  - the Service and the transport are built inside the bubble;
  - the transport `select`s on `req.Context().Done()`.
- **Style:** standard `testing`, table-driven with `t.Run`, fakes in test files or `dashapitest`, no testify.
- **Ownership:**

  | Agent | Owns |
  |---|---|
  | `test` | `**/*_test.go` (including the testscript harness), `**/testdata/**` (including txtar scripts) |
  | `make` | everything else in a task's file list |
  | main agent | `go.mod`/`go.sum`, file moves, git, fixture capture and conversion |
- **Task parallelism:** two tasks run in parallel only when neither package imports the other. That gives two pairs, marked ∥ in §16: `dashapi` endpoints ∥ `page`, and `mcpserver` ∥ `cmd`. Everything else runs in order.

### 14.3 Tooling and CI (as in glinet-cli)

- **`.golangci.yml` v2:** the standard linters plus bodyclose, errorlint, gosec, misspell, nolintlint (glinet's set), plus **forbidigo** (not applied to `_test.go`). Formatter `gofmt`. Exclusion preset `std-error-handling`.
- **`Makefile`** (glinet-cli targets):
  - `all`, `check`, `build`, `release`, `test` (`-race -coverpkg=./...` with a **coverage floor of 85%**, only ever raised), `regression`, `regression-report`, `lint`, `vuln`, `fmt`, `dist`, `publish`, `clean`, `help`;
  - `lint` also runs the `dashapitest` import check (§4);
  - `fuzz` runs `FuzzCheck` for 60 s, for local use before a release;
  - golangci-lint and govulncheck pinned via `go run …@version`;
  - `PKG := ./src`, `LDFLAGS := -X main.version=$(VERSION)`.
- **GitHub Actions:** glinet-cli's `ci.yml` (`make check` on ubuntu) and `pr-title.yml` (Conventional Commits). They take effect once the repo has a GitHub remote; until then `make check` on the Mac is the gate.

### 14.4 Release

Copied from glinet-cli: the `dist` and `publish` Makefile targets and `release.yml`.
- `PLATFORMS := darwin/arm64 darwin/amd64 linux/arm64 linux/amd64`, archives plus `checksums.txt`.
- Distribution: GitHub Releases and the Homebrew tap. Building from source is `make build`.
- Binaries are not signed with a Developer ID and not notarized. Homebrew and `curl` don't set the quarantine attribute, so they run as they are. A browser download needs `xattr -d com.apple.quarantine dash-cli`; the README says so.
- `go install …/src@latest` is **not** a channel: it would name the binary `src`.
- A release needs a GitHub remote, which the user creates before M4.

```json
{ "mcpServers": { "dash-api": { "command": "dash-cli", "args": ["mcp"] } } }
```
`claude mcp add dash-api -- dash-cli mcp` (append `-format markdown` for a Markdown session default)

### 14.5 Skill distribution

For local agents with a shell, a skill on top of `dash-cli` costs the least context:
- only its name and description are loaded until it is used;
- the agent trims results itself (`| jq`, `> file`);
- the same URL policy and budgets apply.

Clients without a shell use MCP.

**Source and install:**
- The skill lives in `src/skills/dash-docs/SKILL.md`, embedded by `src/skills/embed.go`.
- `dash-cli skill` prints it. That is the only distribution channel, so the skill always matches the binary.
- Install with `mkdir -p ~/.claude/skills/dash-docs && dash-cli skill > ~/.claude/skills/dash-docs/SKILL.md`.

**Content:**
- Frontmatter `name: dash-docs`, with a description that says when to use it.
- The body stays under about 1k tokens and covers:
  - the workflow: `docsets -f json` → `search Q -d ID -f md` → `page URL -f md`;
  - format choice;
  - `-offset`;
  - exit codes 3, 4 and 5;
  - "only use returned `load_url`s".
- Every example passes `-f`.
- Recommended permission: `Bash(dash-cli:*)`.

**Drift guard** (parse-only, in `src/main_test.go`, where every command is registered):
- The ` ```sh ` blocks hold only plain `dash-cli …` lines.
- Each line goes through `strings.Fields` and then `parseCommandLine` with a fresh FlagSet and Config, the same call `main` makes. Global flags such as `-f` are therefore known.
- Any error fails the test.

## 15. Open questions

| # | Item | Resolution path |
|---|---|---|
| Q3 | Dash errors have no machine-readable codes | fixtures in M0; ask Kapeli for an `error_code` |
| Q4 | SDK facts the design relies on: a raw `AddTool` result passes `StructuredContent` and `IsError` through unchanged; `jsonschema.For` output for pointer and slice fields; the SDK client fails on a non-JSON stdout line | M0 spike (0.3 step 13) |
| Q5 | Does a running Dash pick up `defaults write` live? | M0; the message covers the restart case |
| Q8 | Which result copy the client counts toward its output limit | not blocking: the halved budget is safe either way. Check with Claude Code and Claude Desktop in M4; it can only loosen the budget |
| Q9 | Does Dash resolve `..`, `%2e%2e`, `%252e%252e`, `%c0%ae`? | M0 curl probes (phase 1 rejects them all regardless) |
| Q10 | `enable_fts` response for an "FTS not supported" docset | M0; may need its own hint |

**Q1, resolved: a new local repo, `~/Repos/dash-cli`, in bare-clone and worktree layout** (the same layout as glinet-cli and dash-mcp-server).
- `.bare/` holds the repository, and `.git` contains `gitdir: ./.bare`.
- The `main/` worktree tracks `main`.
- Feature worktrees are siblings, with `/` replaced by `-` in the directory name.
- Worktree commands run from the repo root.
- The Python `dash-mcp-server` is the parity reference (captured `tools/list`, tests to port) and is never changed by this work.

## 16. Implementation plan

### 16.0 Overview

| M | Deliverable | Deps added (main agent) | Exit criteria |
|---|---|---|---|
| **M0** | Skeleton, real-Dash spike, fixtures, fake Dash, test harness | testscript | fixtures committed; Q4, Q5, Q9, Q10 answered; URL gate passed; `make check` green |
| M1 | `dashapi`, `page`, `dash/urlpolicy` + `budget`, `render` | x/net, html-to-markdown/v2 | unit tests green, goldens reviewed, a fixture test for every §7.2 row |
| M2 | `dash` Service and resolver | — | Service and synctest suites pass with `-race` |
| M3 | `mcpserver`, `cmd`, commands, regression scripts, skill | go-sdk | all suites and scripts pass; coverage ≥ 85% |
| M4 | Release, README, migration guide, live integration | — | integration tests and the manual checklist pass on the Mac; release published |

The order is strict: M0 → M1 → M2 → M3 → M4.

**How to read the steps:**

- **Owner:** `main` is the main agent, `test` and `make` are the subagents. A **TDD step** works like this:
  1. `test` writes the listed cases and confirms they fail (RED, with failure codes).
  2. `make` implements until they pass (GREEN).
  3. `check` and `simplify` review the result.
- A step that covers several files of one package (endpoints, operations, tools, commands) is **one task**. The files stay separate; `make` writes the first file, runs its tests, then follows the same pattern for the rest.
- **Baseline** (the "Verify" line of every TDD step) is scoped to the step's package:
  `go test -race ./src/<pkg>/... && go vet ./src/<pkg>/... && gofmt -l src/<pkg> && golangci-lint run ./src/<pkg>/...`
- **∥** marks the two pairs of steps that may run in parallel (§14.2).
- **Coverage:** `make test` enforces the 85% floor from M0 onward.

### 16.1 M0: skeleton, real-Dash spike, fixtures

**0.1 Setup** (main)
- Make the initial commit on `main` (the design doc only), after the user approves it.
- From `~/Repos/dash-cli`, run `git worktree add -b feat/m0-skeleton feat-m0-skeleton main`.
- `go mod init github.com/antavik/dash-cli`, then add `rogpeppe/go-internal` (testscript). Nothing else yet.

**0.2 Skeleton** (TDD)
- Files:
  - `src/main.go` (no command imports yet; `exitCode`)
  - `src/cmd/cmd.go`, `src/cmd/args.go`
  - `src/internal/config/config.go`
  - `src/internal/dashapi/errors.go`
  - `src/internal/dashapi/docsets_list.go` and `search.go`, **public types only** (`Docset`, `SearchQuery`, `SearchResult`, `SearchResponse`); the methods come in 1.2
  - `src/internal/dash/{types.go,runner.go}`
  - `src/skills/embed.go` and a stub `src/skills/dash-docs/SKILL.md`
  - `Makefile`, `.golangci.yml`, `.github/workflows/{ci.yml,pr-title.yml}`
- Unit tests:
  - `cmd/args_test.go`:
    - flags before, after and between positional args;
    - `--` ends flag parsing;
    - an unknown flag is an error;
    - `-d a,b -d c` gives `[a b c]`.
  - `cmd/cmd_test.go`:
    - `Register` panics on a duplicate name and on an empty name or a nil Parse;
    - `All()` is sorted by name.
  - `config/config_test.go`:
    - `-api-url` defaults to `DASH_API_URL`;
    - the flag overrides the env var;
    - default values match §9.
  - `dashapi/errors_test.go`:
    - `ExitCode()` for each kind matches §9;
    - `Text()` is `Msg` alone without a hint, and `Msg + " " + Hint` with one.
  - `dash/types_test.go`:
    - each Out type marshals optional fields as `null` and empty slices as `[]`;
    - the JSON keys match the Python field names;
    - `WithError` on a zero value gives non-nil slices and `Error` set to `Text()`.
  - `dash/runner_test.go`:
    - `ExecRunner{Open: "/bin/echo"}.Run(ctx, "open", "hi")` returns `hi\n` (output captured, nothing printed);
    - a non-zero exit (`/usr/bin/false`) returns an error;
    - an unknown name is rejected without running anything;
    - `UnsupportedRunner` returns `Unavailable` with the `-api-url` hint.
  - `src/main_test.go` (the tests register a fake command):
    - `-version` prints the version;
    - `help` lists every registered command;
    - an unknown command, or no command at all, exits 2 with usage on stderr;
    - `help <command>` and `<command> -h` print that command's usage and its own flags, but not other commands' flags;
    - `exitCode` table: nil → 0; a usage error → 2; each `Kind` → its code; `context.Canceled` → 130; any other error → 1.
- Verify: `make check` passes.

**0.3 Real-Dash spike** (main, with the user present)
- Some of these steps quit Dash, toggle its API setting, or enable full-text search on one docset (which starts indexing). They are only run with the user's consent, and every setting that can be restored is restored at the end.
- **Preconditions:**
  - macOS with Dash 8, either the direct download or Setapp (record which one);
  - at least 2 docsets: one that supports FTS and one that doesn't;
  - at least 1 snippet;
  - the API server enabled.
- **Steps.** Each `curl -sS -D -` result is saved, then converted to the fixture format (§14.2) under `src/internal/dashapi/dashapitest/testdata/`.
  1. Record the environment:
     - the Dash version;
     - `defaults read com.kapeli.dashdoc DHAPIServerEnabled` (and the same for `com.kapeli.dash-setapp`): output and exit code;
     - `defaults read com.kapeli.nonexistent X` and `open -g -j -b com.kapeli.nonexistent`: exit codes (the "Dash not installed" path, without changing anything).
  2. `PORT=$(jq .port ~/Library/Application\ Support/Dash/.dash_api_server/status.json)`
  3. `GET /health` → `health_200`. Settle the identity rule: which key or marker to require.
  4. `GET /docsets/list` → `docsets_list_200`.
  5. `GET /search` cases:

     | Case | Fixture |
     |---|---|
     | a hit | `search_200` |
     | a single-word miss (expect `[{}]`) | `search_empty` |
     | a multi-word miss | `search_empty_multi` |
     | an unknown identifier | `search_400_docset` |
     | no docsets and `search_snippets=false` | `search_400_nodocsets` |
     | any response that carries `message` | `search_message` |

  6. `GET /docsets/enable_fts` cases:

     | Case | Fixture |
     |---|---|
     | a valid docset (user picks which one) | `enable_fts_200` |
     | an unknown docset | `enable_fts_404` (or 400) |
     | an unsupported docset | `enable_fts_unsupported` (Q10) |

  7. Take a `load_url` from search results for each page kind: a docset page, Apple API Reference, a snippet, a cheat sheet and a user-contributed docset.
     - Save each page as `page_<kind>`.
     - Save every URL in `load_urls.txt`.
     - Request a missing page and save it as `page_404`.
     - Note whether any Dash text field (notice, description, snippet) contains a newline.
  8. Q9 probes: `/Dash/../health`, `/Dash/%2e%2e/health`, `/Dash/%252e%252e/health`, `/Dash/%c0%ae%c0%ae/health`. Record the status codes.
  9. **URL gate.** For every URL in `load_urls.txt`, a few lines of Go in a scratch module (not in the repo) parse it, rebuild it from the decoded path the way §10.2 phase 2 does, and GET it. Each must return 200 with the same body as the original URL.
  10. Quit and relaunch Dash.
      - Record the new port, and whether `status.json` was removed while Dash was down.
      - Check that the old `load_url` paths load against the new port (the rebuild assumption).
      - Run `open -g -j -b com.kapeli.dashdoc` while Dash is running and record what happens.
  11. Turn the API off in the Dash UI.
      - Capture `status.json` (is it missing or stale?) and `/health`.
      - Q5: run `defaults write com.kapeli.dashdoc DHAPIServerEnabled YES`, wait 5 s, check `/health`, and record whether Dash picked up the change live.
      - Re-enable the API in the UI.
  12. `trial_403` and `error_500` are synthetic. The first is built from Python's literal message.
  13. **Python golden.** In a `dash-mcp-server` worktree at `origin/main` (record the commit SHA next to the golden):
      - send `initialize`, `notifications/initialized` and `tools/list` to `uv run dash-mcp-server`, keeping stdin open until the answers arrive: `(cat rpc.jsonl; sleep 3) | uv run dash-mcp-server`;
      - save the `tools/list` result to `src/internal/mcpserver/testdata/python_tools_list.json`.
  14. **SDK spike (Q4)** in the scratch module:
      - a raw `Server.AddTool` handler that returns IsError plus `StructuredContent` as `json.RawMessage` → the client receives both unchanged;
      - `jsonschema.For` on an Out type → how pointer and slice fields appear;
      - a server that prints one non-JSON line to stdout → the SDK client reports an error;
      - which protocol version the SDK negotiates with Claude Code.
- **Before committing:**
  - Scrub personal data from the fixtures (user paths, private docset names).
  - Write the answers to Q4, Q5, Q9 and Q10 into §15.
  - Update the §7.2 triggers, the §6.1 identity rule and the §10.2 allowlist from what was found.

**0.4 Fake Dash and test harness** (TDD)
- Files:
  - `make`: `dashapitest/{server.go,transport.go,fixtures.go}`
  - `test`: the testscript harness in `src/main_test.go` (`TestMain`, `Setup` with `handlers.json`, `exits`; `mcpcall` is added in 3.5)
- Unit tests in `dashapitest/dashapitest_test.go`:
  - each fixture is served under its `"GET /path"` key, by the server and by the transport;
  - an unknown route returns 404;
  - a route overridden with another fixture serves that fixture;
  - `Block` returns when the request context ends;
  - `Requests()` lists the received requests in order;
  - after `SetPort`, the transport answers on the new port and returns a dial error on the old one.
- Regression script `src/testdata/script/help.txtar`:
  - `help` and `-version`;
  - `exits 2 dash-cli bogus`.
- Verify: `make check` passes, including the `dashapitest` import check.

**M0 exit:**
- Fixtures committed.
- The URL gate (0.3 step 9) passed for every captured URL.
- `make check` passes on the Mac.

### 16.2 M1: `dashapi` client and pure packages

Main agent first: add x/net and html-to-markdown/v2.

**1.1 `dashapi/client.go`** (TDD)
- Tests in `client_test.go`:
  - a 302 → `Failed`, and the redirect is not followed;
  - a body of limit+1 → `Failed`;
  - the default transport has `Proxy == nil`;
  - a **real socket**: a closed `httptest.Server` → `Unavailable` (through the `*url.Error` that `net/http` wraps around the dial error);
  - a context deadline → `Timeout`; `context.Canceled` is returned as is;
  - **`classify` table:** one row per HTTP row in §7.2, using the M0 fixture bodies, checking kind and hint;
  - the `Failed` message: status plus the body cut to 512 bytes, through `Printable`;
  - `Printable`: C0/C1 controls and U+202E become `?`; `\n`, `\t`, CJK text and U+3000 are kept.

**1.2 ∥ `dashapi` endpoint files** (TDD, one task; `health.go` first)

| File | Test cases (`<file>_test.go`) |
|---|---|
| `health.go` | 200 with the expected key → ok. 200 with an extra key → ok. 200 without the key → not Dash. 500 → error |
| `docsets_list.go` | 200 → parsed, names passed through `Printable`, `notice` null or a string. 404 → `Failed` with the "install docsets" hint. Malformed JSON → `Failed` |
| `docsets_enable_fts.go` | 200 → ok. 404 and 400 → `Failed` with the "list docsets" hint. Unsupported docset → the Q10 result. The identifier is URL-encoded |
| `search.go` | Exact query string (`search_snippets=true\|false`, identifiers passed verbatim). `[{}]` → `[]`. `message` → `Message`. Both 400 variants. Optional fields keep `null` |
| `page.go` | Path and query sent to the base URL. 404 → `Failed` with the "stale" hint. 16 MiB limit |

**1.3 ∥ `internal/page`** (TDD)
- **`fragment`:** the 4 Python `TestParseFragment` cases ported (dash_ref, plain, none, empty), plus percent-decoding and a bad escape.
- **`section`:**
  - the 6 tests ported from Python;
  - the heading rule (#32);
  - a thin element just before a heading;
  - `<a name>`;
  - the fallback that strips nav, aside, header and footer.
- **`markdown`:** tables kept, images dropped, links kept. Behavioural asserts first; `make` then creates the goldens with `-update`.
- **`paginate`:**
  - fits with no truncation;
  - cuts at a blank line, then at a newline, then at a rune;
  - a soft cut that would keep less than half the chunk is skipped;
  - never splits a multibyte rune (CJK, emoji);
  - `offset < 0` → error; `offset ≥ len` → empty;
  - **round trip:** for three sample documents and three budgets (including the smallest, 4 bytes), paging until `next_offset` is null gives chunks that join back to the source, and every `next_offset` is greater than its `offset`.

**1.4 `dash/urlpolicy.go` and `dash/budget.go`** (TDD)
- **URL policy:**
  - an accept/reject table, one row per §10.2 bullet;
  - every URL in `load_urls.txt` is accepted;
  - `FuzzCheck` with the §10.2 seeds and invariant.
- **Budget:**
  - `estimate`;
  - `Truncate` with an exact fit, one item over, zero items, and an envelope larger than the budget (nothing kept, `truncated` set).

**1.5 `internal/render`** (TDD)
- One file per Out type, with behavioural asserts first and goldens after.
- `ParseFormat`: `json`, `markdown`, `md`, `MD` and `Markdown` are accepted; `""` means unset; `yaml` is an error.
- `render.JSON(out)`: compact, and `<T>` and `&` stay literal (`SetEscapeHTML(false)`).
- `load_url` is byte-equal to the JSON value. Backtick fence length and padding.
- Single-line fields: embedded newlines collapse to one space, and backticks are escaped.
- Truncation header and footer. Warning line.
- The error block, with and without a hint.

**M1 exit:**
- `go test -race ./src/internal/...` passes.
- `make fuzz` (60 s of `FuzzCheck`) finds nothing.

### 16.3 M2: Service

**2.1 `dash/service.go` and `resolver.go`** (TDD)
- `resolver_test.go` runs under `testing/synctest` with `dashapitest.NewTransport`. `FakeRunner` and `writeStatus` are helpers in the test file. Run with `-race`.
- **Override:**
  - a valid override works; `localhost` is normalized to `127.0.0.1`;
  - invalid, non-loopback, and with a path → `New` returns an error;
  - with an override there is no status read, no health request and no Runner call;
  - a dial error → `Unavailable`, and the message names the URL.
- **Probe:**
  - status file + health ok → the request runs, with zero Runner calls;
  - the port in `status.json` changes between two calls → the second call uses the new port, with zero Runner calls;
  - a missing or corrupt status file, or a 200 without the identity key → the discovery cycle starts.
- **Health cache:**
  - two calls 10 s apart → one `/health` request;
  - a third call 61 s after the health check → a second `/health` request;
  - the port in `status.json` changes within the 60 s → the new port is health-checked;
  - a request that fails (for example a search 400) clears the entry → the next call checks health again;
  - **stale skip:** health cached, Dash goes away, the request gets a dial error → the entry is cleared and the operation runs once more: real health check, discovery cycle, success on the new port;
  - the re-run happens only once: a second dial error → `Unavailable`;
  - with an override the cache is never used (no health requests at all).
- **`defaults read` parsing:** `YES`, `1`, `true` and `True\n` → enabled; `NO`, `0` and exit 1 (missing key) → disabled.
- **Setup flow:**
  - `defaults read` says disabled → `defaults write` on both bundles → `open` → poll → ok;
  - `defaults read` says enabled → no write.
- **Fail fast** (elapsed time in the bubble is 0):
  - both opt-outs set;
  - AutoSetup on, defaults say disabled, both `open` calls fail → prefs written, no poll;
  - `-no-auto-launch` with prefs written → no poll, and the message says to start Dash;
  - `UnsupportedRunner` → its error is returned.
- **Latch:**
  - the poll runs out at 15 s → `Unavailable`, latch tripped;
  - a fail-fast failure also trips it;
  - within 30 s: no Runner calls, but a Dash that appears (status file + health) is found;
  - after 30 s the full cycle runs again.
- **Deadlines:**
  - `OpTimeout` shorter than the poll → `Timeout`, latch not tripped;
  - a blocked request → `Timeout`;
  - a real (not skipped) health check passes, then a dial error on the request → `Unavailable`, with no re-run;
  - the caller cancels → `context.Canceled` is returned as is.
- **Concurrency:**
  - 10 concurrent calls with Dash down → `open` is called exactly once and every call succeeds;
  - 10 concurrent calls with Dash up and no cache entry → every call succeeds (the cache has no data race under `-race`);
  - cancelling the first caller during the poll doesn't fail the others.

**2.2 The four operation files** (TDD, one task; `list_docsets.go` first)

| File | Test cases (`<file>_test.go`) |
|---|---|
| `list_docsets.go` | `Total` and `truncated`. Slices never nil. On failure, `Error` = `Text()` and the shape is full |
| `search.go` | Defaults (`true`, `100`). Blank query or identifiers and range errors → `InvalidInput`, with no HTTP request. Dash `message` → `warning`. "Nothing found…" only for a multi-word query with no results. Truncation warning |
| `load_page.go` | **Invalid URL → `InvalidInput`, with no Runner calls and no HTTP requests.** Rebuilt to the resolved port. Section extraction. `offset` paging over the 120 KB fixture until `next_offset` is null. Negative offset → `InvalidInput`. Content passed through `Printable` |
| `enable_fts.go` | `Result=true`. `Identifier` echoed. Blank identifier → `InvalidInput`. Error mapping |

**M2 exit:** `go test -race ./src/internal/dash/...` passes.

### 16.4 M3: front ends, regression suite, skill

Main agent first: add go-sdk.

**3.1 ∥ `mcpserver/server.go` and `result.go`** (TDD)
- Tests in `server_test.go`, using a test-only tool where no real tool is needed:
  - **argument decoding table:**
    - absent arguments and `null` arguments → the call runs with a zero-value In;
    - an unknown extra key is ignored;
    - a wrong JSON type, non-object arguments, `50.5` and `1e3` for an int → IsError, `InvalidInput`, full-shape `structuredContent` with `error` set, and no call;
  - **format:** the `format` param wins over the session default; `""` falls back to it; an invalid value → `InvalidInput` rendered as JSON, with no call;
  - **envelope:** the text block equals `render.JSON(out)` or `render.Markdown(out, err)`; `structuredContent` equals `render.JSON(out)` on success and on error; `IsError` matches;
  - **recover:** a call function that panics → a generic IsError result, the stack on stderr, and the next call still works;
  - `Instructions` and `serverInfo.name` are set.

**3.2 The four tool files** (TDD, one task; `list_installed_docsets.go` first)
- `server_test.go`, **against the Python golden** (whitespace-normalized on both sides): tool names, params, required set, defaults and types, and the Python text as a description prefix.
- Annotations follow the readOnly formula, and `DestructiveHint` is `false`.
- Schema property names match the In struct's `json` tags, and schema defaults match the Service defaults.
- Each Out type, as a success and as an error, validates against its output schema.
- Per tool (`<file>_test.go`), against a Service on a `dashapitest` server:
  - a call with only the required params succeeds and gets the Python defaults;
  - one failing call → IsError, and `structuredContent.error` equals the Service's text.

**3.3 ∥ `cmd/emit.go` and `cmd/service.go`** (TDD)
- `Emit`: JSON and Markdown to `IO.Out` with one trailing newline; an error result is written and the error returned; `context.Canceled` writes nothing.
- `WithService`:
  - `-timeout 0` and negative, an invalid `-format`, an invalid `-api-url` → usage errors, and `fn` is not called;
  - `ExecRunner` on darwin, `UnsupportedRunner` elsewhere;
  - **the `ctx` passed to `fn` has no deadline**, whatever `-timeout` is.

**3.4 The six command packages** (TDD, one task, after 3.2 and 3.3; `docsets` first, `mcp` last)
- `make` also adds the six blank imports to `src/main.go`.
- `src/main_test.go` **parse table** (`TestParseCommandLine`, glinet's pattern): for each command, valid argv, a missing argument, an extra argument and an unknown flag.
- Per command (`<name>_test.go`): the action against `dashapitest.NewServer` via `cfg.APIURL`, with a buffer `IO`, one happy path.
- `cmd/mcp`: over an `io.Pipe` with `-timeout 100ms`, two `tools/call` requests 300 ms apart both succeed.

**3.5 Regression scripts** (`test` writes them and adds `mcpcall` to the harness; `make` fixes whatever fails)

| Script | Scenarios |
|---|---|
| `help.txtar` | (from M0) plus `help search` and `search -h` |
| `docsets.txtar` | JSON output matches the expected file. With `-v`, stdout is byte-identical and stderr gains log lines |
| `search.txtar` | `-d` repeated and comma-separated, `-limit`, `-no-snippets`, flags placed between positional args |
| `page.txtar` | The 120 KB page: follow `-offset` until `next_offset` is `null` |
| `fts.txtar` | `enable` ok. Unknown identifier (`handlers.json` → the 404 fixture) → exit 1 |
| `errors.txtar` | Exit 2 (bad usage, bad `-api-url`, `-timeout 0`). Exit 2 with an error result on stdout (blank query). Exit 3 (`-api-url http://127.0.0.1:1`). Exit 4 (`trial_403`). Exit 5 (`block` + `-timeout 1s`). Exit 1 (`error_500`). Each failure prints exactly one `dash-cli: …` line on stderr |
| `formats.txtar` | `json` vs `md` output. `-f MD` is accepted. Invalid `-format` → exit 2 with empty stdout. JSON keeps `<` and `&` literal |
| `mcp.txtar` | `mcpcall search_documentation …` → stdout equals the stdout of the same `dash-cli search` (G3), in `json` and with `-format markdown`. `! mcpcall` for a failing call. `exits 2 dash-cli mcp -format yaml` |
| `skill.txtar` | Prints SKILL.md frontmatter |

**3.6 SKILL.md and drift test** (TDD): the real SKILL.md replaces the stub; the drift test in `src/main_test.go` (§14.5).

**M3 exit:** `make check` passes, with coverage at or above 85% and every regression script passing.

### 16.5 M4: release and live integration

**4.1 Release and docs** (make)
- `dist` and `publish` Makefile targets and `.github/workflows/release.yml`, copied from glinet-cli and adapted (§14.4). README. Migration guide from `uvx dash-mcp-server`, built from the §8.4 table.
- Verify: `make dist` builds the four archives and `checksums.txt`.

**4.2 Automated integration tests** (test + make)
- `//go:build integration`, run with `go test -tags integration ./src/...` on a Mac with Dash running and the API on. They use the real `status.json`, with auto-launch and auto-setup off, so they never change Dash's settings.
- Tests:
  - `ListDocsets` returns at least 1 docset;
  - searching a known symbol in a known docset returns `load_url`s that pass `urlpolicy.Check`;
  - `LoadPage` on every result of that search succeeds, the first page contains the symbol name, and paging ends with `next_offset == null`;
  - `EnableFTS` runs only on a docset whose `full_text_search` is already `"enabled"` (a no-op); otherwise the test is skipped;
  - an MCP session through the built binary (`mcp.CommandTransport`) returns `structuredContent` that decodes to the same value as the CLI JSON for the same search.

**4.3 Manual live checklist** (main, with the user; record results in the release PR)

| # | Step | Expected |
|---|---|---|
| a | Quit Dash, run `dash-cli docsets` | Dash launches in the background. Results arrive in under 15 s |
| b | Turn the API off in Dash Settings, run `dash-cli docsets` | Prefs written (WARN log), then results, or the Q5 "restart Dash" message |
| c | Quit Dash, run `dash-cli -no-auto-launch -no-auto-setup docsets` | Exit 3 in under 1 s. The message names the opt-outs |
| d | `dash-cli mcp` session in a client; restart Dash between calls | The next call succeeds on the new port, and an old `load_url` still loads |
| e | Claude Code: `claude mcp add dash-api -- dash-cli mcp -format markdown`, ask it to look up a symbol | Tools show up as `mcp__dash-api__*`. Markdown results. Paging works |
| f | Claude Desktop with the same config | Same as (e). Note which result copy it shows and counts (Q8) |
| g | Skill: `dash-cli skill > ~/.claude/skills/dash-docs/SKILL.md`, ask Claude Code a docs question | The agent uses `dash-cli … -f md` and respects the exit codes |
| h | Install the released archive through Homebrew, run `dash-cli -version` | It runs without a Gatekeeper prompt. The version equals the tag |

**M4 exit:**
- Integration tests pass.
- The checklist is complete.
- Release published.

## 17. Review log

### Decided in earlier rounds (v1 → v6.1) and kept
- Two-phase `load_url` policy on the decoded path, with a fuzz invariant and a real-URL gate.
- `defaults read` before `defaults write`; prefs written before `open`.
- The Service fills `Out.Error`; one error text for both surfaces.
- Hand-written input schemas; no `format` default in the schema.
- A stdlib-only fake package (avoids an import cycle); per-package goldens with `-update`.
- glinet-cli conventions: one file per endpoint, operation and tool; one package per command; stdlib `flag`; testscript; Makefile with a coverage floor.
- Test steps live in §16, not in a separate file.
- Q9 probes stay in M0.

### v6.1 → v7 (round 3: `review` skill → check + simplify, plus the author's own pass)

**Mistakes fixed (check):**
- **Discovery:** without Dash installed, the old flow wrote prefs and then polled for 15 s. Now the poll runs only after an `open` succeeds.
- **MCP session lifetime:** `WithService` no longer puts `-timeout` on the context; the Service applies it per operation.
- **MCP regression script:** a stdin file can't work, because the SDK drops responses at EOF. Replaced by the `mcpcall` harness command, which keeps the session open.
- **Build order in §16:** dashapi types before the Out types that use them; `emit.go` and `WithService` get their own step; command imports and `help search` moved to M3; go-sdk added in M3; runner tests moved to M0; a stub SKILL.md for the embed.
- **Ownership and parallelism:** the testscript harness belongs to `test`; only two parallel pairs remain.
- **Tests that couldn't work:** `interrupt.txtar` (can't assert 130, timing-dependent) became an `exitCode` unit test; the `HTTP_PROXY` test (can't fail) became a `Proxy == nil` assert; `verbose.txtar` no longer expects discovery logs; the skill drift test moved to `main_test.go`; `handlers.json` can select fixtures; fixtures use a format that survives scrubbing.
- **Real-Dash safety:** scripts always run in override mode; the integration `EnableFTS` test is a no-op or skipped; the spike says which steps change Dash.
- **Discovery rules:** health identity allows extra keys; a Runner error ends the cycle; situational facts go in the message.
- **§8.4:** added the rows for `load_url` acceptance, pagination, page content, IsError and control characters.
- **Release:** `go install …/src` removed (it names the binary `src`).
- **Small ones:** dial errors only (no "reset before headers"); `context.Canceled` has a defined path; `Kind` starts at 1; the CI import check; forbidigo skips tests; the dependency rule lists the missing imports.

**Machinery cut (simplify, where it didn't conflict with check):**
- **Resolver cache, singleflight, generation counter, retry and invalidation** → a probe on every operation (as Python does) and a semaphore around the discovery cycle. x/sync is gone.
- **Typed SDK path** → raw `Server.AddTool`. No reliance on v1.8-only behaviour, and no "shape error" break against Python.
- **11 error kinds** → 5 kinds plus a hint per error. `Config` and `UnsupportedPlatform` are gone; a bad `-api-url` is a usage error at startup.
- **Fence-aware pagination and `FuzzPaginate`** → cut at a blank line, a newline or a rune, with a round-trip test.
- **`-max-tokens` flag and the Q8 client spike** → a constant; Q8 moved to M4.
- **goreleaser, universal binary, signing and notarization** → glinet-cli's `dist`, `publish` and `release.yml`.
- **`debug.ReadBuildInfo` fallback, depguard, CI fuzzing, macOS CI, the `jsonrpc` command** → removed.
- **Plan size:** about 30 steps → 17, by making each multi-file package one task. Duplicated tests removed: each behaviour has one owning level (§14.1).
- **Document:** the coverage map and the long history are gone; format rules are stated once.

**Kept against simplify:** `ExecRunner` path fields and its test (check wanted the runner tested in M0); one action test per command (keeps coverage independent of testscript); the automated integration tests in 4.2.

### v7 → v7.1 (user request: cache health checks for one minute)
- The probe skips `GET /health` when the same port passed it less than 60 s ago (§6.2). The status file is still read on every operation.
- Because a skipped check can be stale, any failed request clears the entry, and a dial error after a skipped check re-runs the operation once from the probe. Without that re-run, the first call after Dash quits would fail instead of relaunching it.
- Tests: the "Health cache" block in step 2.1; request recording in `dashapitest` (§14.2, step 0.4).
