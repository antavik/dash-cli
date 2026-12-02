# dash-cli — Go design

Status: **Draft v7.7** (A-102 security audit fixes; see §17 and docs/security/2026-12-01-security-audit.md) · Date: 2026-11-29 · Repo: `~/Repos/dash-cli` · Scope: design only, no implementation yet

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

It is **not a web server** and never listens on a socket. Its only network traffic is outbound HTTP on loopback: to Dash's API, and to the doc-server port that a `load_url` names (§7.1).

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
    MAIN["src/main.go<br/>global flags · parseCommandLine · help · run<br/>blank-imports src/cmd/*"] --> CMDS["src/cmd/&lt;name&gt;/<br/>docsets · search · page · fts · install · mcp · skill<br/>(self-register via cmd.Register)"]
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
    CL -->|"page GET, load_url port"| DDOC[("Dash doc server")]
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
│   │   ├── fts/fts.go                # "dash-cli fts <identifier>"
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
│   │   │   ├── list_docsets.go  search.go  load_page.go  enable_fts.go  pagecache.go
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
- `cmd/<name>` imports `cmd`, `config`, `dash` and `render`. `cmd/mcp` also imports `mcpserver` and the SDK. `cmd/skill` also imports `skills`.
- `main` imports `cmd`, `config`, `dashapi` and the command packages for their side effects.
- **`dashapitest` may be imported only from `_test.go` files.** `make lint` checks it: `test -z "$(go list -deps ./src | grep dashapitest)"`.

**Runtime dependencies:** go-sdk (with `google/jsonschema-go`, which it already requires), x/net, html-to-markdown/v2 (with the table plugin).
**Test dependency:** `rogpeppe/go-internal/testscript`.
**The main agent adds each one in the milestone that first imports it** (see the implementation plan), so `go mod tidy -diff` in `make lint` stays clean.

## 5. Core types

### 5.1 `internal/dashapi`: client, errors, and one file per endpoint

```go
// client.go: transport only, the counterpart of glinet's client.go.
// Package dashapi is a client for Dash's local HTTP API. client.go holds the transport.
// Every other file covers one endpoint and is named after its path, e.g. docsets_list.go for GET /docsets/list.
type Client struct{ base url.URL; hc *http.Client }
func New(base url.URL, rt http.RoundTripper) *Client // always wraps rt in the policy client (§7.1)
func (c *Client) do(ctx context.Context, op string, u url.URL, limit int64) ([]byte, error) // the only sender: c.hc, LimitReader, classify; body of a 200
func (c *Client) get(ctx context.Context, op, path, rawQuery string, limit int64) ([]byte, error) // do on c.base + path + rawQuery
func Printable(s string) string // controls and bidi runes → '?'; other invisible format runes deleted; keeps '\n' and '\t' (§12)
func IsUnprintable(r rune) bool  // the rune rule Printable and the load_url policy share
func NewTransport() *http.Transport // clone of http.DefaultTransport with Proxy = nil; the Service builds one and shares it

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
func (c *Client) Page(ctx context.Context, target url.URL) ([]byte, error) // target built by dash.Check: loopback literal host, the load_url's own port (§10.2)
```

Every endpoint method follows the same shape: decode into a wire struct (search decodes each entry straight into `SearchResult`), run `Printable` on text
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
type Service struct { /* options, health cache, page cache, semaphore, latch */ }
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
    SetappApps []string          // where Setapp Dash may be; installed when os.Stat of any succeeds; nil = not installed
    OpTimeout  time.Duration     // per-operation deadline incl. discovery (default 30s)
    Runner     Runner            // ExecRunner on darwin, UnsupportedRunner elsewhere (chosen in cmd.WithService)
    Transport  http.RoundTripper // nil → DefaultTransport clone with Proxy=nil; dashapi.New always wraps it in the policy client
    Logger     *slog.Logger
}

// runner.go: stdlib-only signature
type Runner interface { Run(ctx context.Context, name string, args ...string) (combinedOutput []byte, err error) }
type ExecRunner struct{ Open, Defaults string } // absolute paths, /usr/bin/open and /usr/bin/defaults; name must be "open" or "defaults"
type UnsupportedRunner struct{}                 // every Run → *dashapi.Error{Kind: Unavailable, Hint: dashapi.HintSetAPIURL}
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

Every operation runs through `s.withDash(ctx, fn)`. It derives `opCtx` from `ctx` with the `OpTimeout` deadline, finds Dash, and calls `fn` with an immutable `*dashapi.Client` bound to the base URL it found (`Client.Page` uses its own target instead, §10.2). The port is never cached: Dash rewrites `status.json` whenever it starts, so reading it each time always gives the current port. Only the result of the health check is remembered, for 60 s (§6.2).

### 6.1 Resolution

**Explicit override** (`-api-url`, env `DASH_API_URL`):
- It must be `http`, a loopback host, a numeric port and an empty path. `localhost` is normalized to `127.0.0.1`. `dash.New` rejects anything else, and `cmd.WithService` reports that as a usage error (exit 2) for every command, `mcp` included.
- The request goes straight to that URL: no status file, no health check, no Runner call.
- A dial error becomes `Unavailable`, and the message names the URL. (A page request's dial error is `Failed` with the stale-URL hint instead; §10.2.)

**Discovery** (no override):

```mermaid
flowchart TD
    A["probe: read status.json → port,<br/>GET /health unless this port passed it in the last 60 s"] -- "healthy" --> OK[run the request]
    A -- fails --> SEM["acquire semaphore (or give up when ctx ends)"]
    SEM --> A2[probe again] -- ok --> OK
    A2 -- fails --> L{latch tripped<br/>within 30s?}
    L -- yes --> FAIL[Unavailable, fast]
    L -- no --> S{AutoSetup?}
    S -- no --> LA{AutoLaunch?}
    S -- yes --> R["defaults read … DHAPIServerEnabled<br/>com.kapeli.dashdoc, and com.kapeli.dash-setapp<br/>only if Setapp Dash is installed"]
    R --> W{any bundle<br/>not enabled?}
    W -- no --> LA
    W -- yes --> WR["defaults write … DHAPIServerEnabled YES<br/>(each bundle not enabled, in order; WARN log)"]
    WR --> LA
    LA -- yes --> O["open -g -j -b com.kapeli.dashdoc<br/>|| open -g -j -b com.kapeli.dash-setapp"]
    O -- "one exited 0" --> P["poll every 200ms, up to 15s: probe"]
    O -- "both failed" --> T
    LA -- no --> T[trip latch] --> FAIL
    P -- healthy --> OK
    P -- "15s passed" --> T
```

- **Probe on every operation:** read the status file, then `GET /health` with a 2 s timeout. The Python server does both on every call; we skip the health request when the same port passed it less than 60 s ago (§6.2).
- **Auto-setup is opt-in (v7.4, v7.5).** dash-cli touches Dash's preferences only with `-auto-setup`, never by default: changing another app's settings needs the user's consent. The Python server always wrote them (§8.4).
  - **Without `-auto-setup`** there is no `defaults` call at all, read or write, as in the Python server minus its write. An API that is off shows as a launch whose poll times out; that message (and the one for no launch) adds "If Dash's API is off, -auto-setup lets dash-cli turn it on." The standard `HintEnableDash` after it already says to enable Settings → Integration.
  - **With `-auto-setup`**, the bundles are `com.kapeli.dashdoc`, plus `com.kapeli.dash-setapp` only when Setapp Dash is installed: `os.Stat` succeeds for one of `Options.SetappApps`. `cmd` sets `/Applications/Setapp/Dash.app` and `~/Applications/Setapp/Dash.app`, the folders Setapp installs apps into for admin and standard accounts. Each bundle is read, then each one whose read is not enabled is written, in the same order. The decision is per bundle because `open` may launch either edition: an enabled pref in one bundle must not hide an off pref in the other (T4.3 b2 showed a stale `YES` doing that). The end state matches Python's: every bundle setup uses has the pref on.
  - **Differences from Python**, which writes both IDs unconditionally after a launch: (1) no `defaults` call without `-auto-setup`; (2) `com.kapeli.dash-setapp` only when Setapp Dash is installed, so a Mac without it gets no stray entry (the one T4.3 b left); (3) each pref is read first and written only when not enabled, so an enabled Dash gets no write and no WARN log; (4) prefs are written before `open`, not after (below).
  - **Launch** keeps Python's fallback: `open -b com.kapeli.dashdoc`, then `com.kapeli.dash-setapp`. A failed `open` changes nothing.
  - **Logs:** the poll logs one step when it starts and one with its result, not one per probe.
- **Poll only if an `open` exited 0.** If Dash isn't installed, or `-no-auto-launch` is set, the call fails at once, even when this cycle wrote prefs. In that case the message says the API was enabled in Dash's preferences and Dash must be started or restarted.
- Prefs are written **before** `open`, so a Dash launched by this cycle starts with the API on. With `-auto-setup` on a Mac without Dash this leaves one small `com.kapeli.dashdoc` preference entry; the latch keeps it from repeating.
- `defaults read`: a non-zero exit means disabled. Output `YES`, `1` or `true` (case-insensitive, trimmed) means enabled. Confirmed in M0: Dash's own toggle stores a boolean (`1` on, `0` off), and a missing key exits 1.
- **The write takes effect live (Q5).** After `defaults write com.kapeli.dashdoc DHAPIServerEnabled YES`, a running Dash with the API off answered `/health` within 1 s. The "restart Dash" wording stays in the message for older Dash versions.
- **`status.json` outlives Dash.** It keeps the last port while Dash is down, so the health check, not the file, tells whether Dash is up. In M0 the API port stayed the same across a relaunch.
- **`open` exit codes:** 0 when it starts Dash and also when Dash is already running; 1 for a bundle ID that is not installed. Dash answered `/health` about 1 s after `open`.
- The write uses exactly Python's argv: the string `YES`, with no type flag.
- **Health identity:** status 200 and a JSON object whose `status` is `"ok"`. Dash 8.2 sends `{"status":"ok","timestamp":…}`. Extra keys are allowed, so a Dash update that adds a field doesn't break discovery. This is a robustness check against a stale port, not a security boundary.
- **Latch:** every failed cycle trips it, except one a Runner error ends (next bullet). For the next 30 s, calls still probe (so a Dash the user starts by hand works at once) but never run `open` or `defaults`; they return the error of the cycle that tripped it.
- **Runner errors:** a `*dashapi.Error` from the Runner (the `UnsupportedRunner` off darwin) ends the cycle with that error and does not trip the latch (a latched call would replace its `HintSetAPIURL` with `HintEnableDash`).
- **Platform:** `dash` has no GOOS checks. `cmd.WithService` injects `UnsupportedRunner` off darwin.

### 6.2 Concurrency and deadlines

- **One discovery cycle at a time:** the slow path is guarded by a semaphore, `chan struct{}` with capacity 1, taken with `select` on the channel and on `opCtx.Done()`. Each caller runs under its own context. If the caller holding the semaphore is cancelled, it releases it and the next caller probes again and carries on.
- The latch is read and written only while holding the semaphore, so it needs no mutex.
- **Health cache (60 s).** The Service remembers the last port that passed the health check and when. A small mutex guards these two fields and is never held across I/O.
  - The probe skips `GET /health` when the port from `status.json` equals the remembered port and the check is less than 60 s old. The status file is still read on every operation, so a new port is always health-checked.
  - Every successful health check, on the fast path or in the poll, refreshes the entry.
  - **Any failed request clears the entry**, page requests included, so the next operation checks health again.
  - **One re-run after a stale skip.** If the health request was skipped and `fn` returns a `*dashapi.Error` with `Kind == Unavailable` (Dash quit within the last minute), the Service clears the entry and runs the operation once more from the probe. Only API requests produce that kind for a dial error; `classify` maps a dial error on op `page` to `Failed` (§7.2), so a page never triggers the re-run. The Service never inspects `*net.OpError` itself. That run does a real health check and, if needed, the discovery cycle. It happens at most once per operation.
  - The cache lives in the process. It helps `dash-cli mcp`; a CLI command is a new process and always checks health.
- **No other retry.** If Dash dies between a real health check and the request, the dial error becomes `Unavailable` (for a page: `Failed` with the stale hint) and the next call rediscovers it.
- **Deadline:** `opCtx` covers the probe, the discovery cycle and the request. When it expires, the result is `Timeout`. The poll stops at 15 s or at the deadline, whichever is first; only the 15 s case trips the latch.

## 7. Dash HTTP client (`internal/dashapi`)

### 7.1 Endpoints: one file each

| File | Request | Notes |
|---|---|---|
| `health.go` | `GET /health` | 2 s timeout. Identity rule (§6.1) |
| `docsets_list.go` | `GET /docsets/list` | 404 → "no docsets installed" |
| `docsets_enable_fts.go` | `GET /docsets/enable_fts?identifier` | 200 `{"message","identifier"}`. 404 → "docset not found". 400 "Full-text search is not supported for this docset" → not supported (Q10) |
| `search.go` | `GET /search?query&docset_identifiers&search_snippets=true\|false&max_results` | Drop `{}` entries **in the raw JSON**. A top-level `message` becomes `Message`. Dash returns up to `max_results + 1` entries, the extra one possibly `{}`: drop `{}` first, then keep the first `max_results` |
| `page.go` | `GET <checked target>` (§10.2): the doc server, on the `load_url`'s own port | 16 MiB limit. 404 or a dial error → stale `load_url` |

**Two servers (found in M0).** Dash serves its API on the port in `status.json` and documentation pages from a second loopback server, on both `127.0.0.1` and `::1`. That server's port appears only in `load_url`s. In M0 it started on the first search after Dash launched and got a new port after a relaunch (50810 → 51090), while page paths stayed valid and the API port stayed the same. The API port answers 501 for every `/Dash/…` path; in M0 the doc server answered 404 for the API endpoints and for `/`. It also stayed up while the API was turned off. Whether it is ready by the time the first `/search` response arrives is checked live in plan T4.3.

Adding a Dash endpoint means adding one file here, one fixture in `dashapitest/testdata`, and one row in this table.

**Policy client** (`client.go`, built by `New` around the injected RoundTripper):
- `CheckRedirect` returns `http.ErrUseLastResponse`, and a 3xx becomes `Failed`. glinet-cli does the same.
- `Proxy = nil` on the default transport.
- `io.LimitReader(limit+1)`: 8 MiB for JSON, 16 MiB for HTML. Overflow becomes `Failed`.

### 7.2 Error table (`classify` in `client.go`)

`classify(op, status, body, err)` is the only place that matches status codes or body text. Rows are matched op first: a row naming an op wins over a general row. It is table-tested against fixtures **captured from a real Dash** in M0. The trial-expired body is synthetic: Python's literal "API access blocked due to Dash trial expiration".

| Trigger | Kind | Exit | Hint |
|---|---|---|---|
| blank query or identifier, `max_results` ∉ [1,1000], offset < 0, arguments over 64 KiB or that don't decode, invalid `format` param | InvalidInput | 2 | none; the message states the rule |
| `load_url` rejected by the policy | InvalidInput | 2 | "Use a load_url returned by a search (`search_documentation` / `dash-cli search`)." |
| discovery failed, latch tripped, dial error on an API request (every op except `page`), `open` failed, opt-outs prevented setup | Unavailable | 3 | "Enable Dash → Settings → Integration (restart Dash if just enabled). Is Dash installed? Run with `-v` to see discovery steps." |
| `UnsupportedRunner` (not macOS) | Unavailable | 3 | "Set -api-url / DASH_API_URL to a reachable Dash API." |
| 403 + "trial expiration" | TrialExpired | 4 | "Dash trial expired; purchase at kapeli.com/dash. Do not retry." |
| `OpTimeout` exceeded | Timeout | 5 | "Dash may be busy or indexing; retry." |
| search 400 "Docset with identifier … not found"; enable_fts 404 "Docset not found", or 400 without "not supported" | Failed | 1 | "List installed docsets (`list_installed_docsets` / `dash-cli docsets`) and use the exact identifier." |
| enable_fts 400 "Full-text search is not supported for this docset" | Failed | 1 | "This docset does not support full-text search; its `full_text_search` is \"not supported\"." |
| search 400 "No docsets found" | Failed | 1 | "Pass valid docset identifiers, or enable snippet search (`search_snippets=true` / omit `-no-snippets`)." |
| list 404 with "No docsets installed" | Failed | 1 | "Ask the user to install docsets in Dash → Settings → Downloads." |
| page 404, or a dial error on the page's port (Dash relaunched; §7.1) | Failed | 1 | "The load_url is stale; search again." |
| page 501 (the `load_url` names the API port, not the doc server) | Failed | 1 | the `load_url` policy hint above |
| any other status (including 403 without the trial text, and a 404 whose body matches none of the rows above, e.g. `-api-url` pointing at the doc server), decode error, oversized body, 3xx | Failed | 1 | none; the message holds the status and the first 512 bytes of the body, through `Printable` |

All rows set IsError in MCP. An invalid `-api-url`, `-format` or `-timeout` is a usage error at startup (exit 2), not a row here.

**Not errors** (go into `warning`, no IsError):
- Dash's `message`
- *"Nothing found. Try to search for fewer terms."* (no results and the query has a space, as in Python)
- search truncation notices

## 8. MCP surface (`dash-cli mcp` → `internal/mcpserver`)

### 8.1 Server

```go
// internal/mcpserver/server.go
type Config struct { DefaultFormat render.Format; ReadOnly bool; Version string; Logger *slog.Logger }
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
- \* `readOnlyHint = !AutoSetup || BaseURL != ""` (true by default, since auto-setup is opt-in), computed once in `cmd/mcp` and passed as `Config.ReadOnly`.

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
2. Reject arguments over 64 KiB before parsing, then decode them with `encoding/json/v2`, once for `format` and once into `In`. Keys match exactly (no case folding), a repeated key and invalid UTF-8 are rejected, and unknown keys are ignored (A-102: v1's case-insensitive, last-duplicate-wins decoding let `{"identifier":"a","IDENTIFIER":"b"}` act on `b`). A decode failure (oversized, wrong type, `50.5` for an int, non-object arguments, duplicate key) is `InvalidInput`.
3. Resolve the format: the `format` param if set (`json`, `markdown` or `md`, case-insensitive; `""` means unset), else `cfg.DefaultFormat`. An invalid value is `InvalidInput`, rendered as JSON, with no Service call.
4. Call the Service. Missing required params arrive as zero values and fail the Service's blank checks.
5. Build the result explicitly:
   - `IsError = err != nil`
   - one text block: `render.JSON(out)` or `render.Markdown(out, err)`
   - `StructuredContent = json.RawMessage(render.JSON(out))`, on success and on error
6. `context.Canceled` is returned as a Go error. A panic becomes a generic IsError result, and the stack goes to `Config.Logger` (stderr under `dash-cli mcp`; nil discards).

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
| Bad argument types | pydantic validation error; lax mode accepts `"10"`, `"false"` and `10.0` | `InvalidInput` with the `error` key; strict JSON types, so string-encoded numbers and booleans and floats for ints are rejected | ⚠️ stricter (migration guide, T4.1) |
| `load_url` accepted | any string starting with `http://127.0.0.1`; that URL's port is dialed | literal loopback hosts and the `/Dash/` allowlist only; that URL's port is dialed too, because only `load_url`s carry the doc server's port (§7.1) | ⚠️ stricter than Python (security fix); wider than v7.2 (§10.2) |
| Page fetch | no discovery: the `load_url` is fetched directly | discovery (and, if needed, launch and setup) runs first | ⚠️ more side effects; user's choice (§10.2) |
| `max_results` | passes Dash's `max_results + 1` entries through | at most `max_results` | ⚠️ fix |
| Page size | whole page | paginated at about 50 KB per call; follow `next_offset` | ⚠️ a client that ignores `truncated` gets part of the page |
| Page content | html2text | html-to-markdown v2, plus the heading and `<a name>` rules | ⚠️ same intent, different Markdown |
| List truncation | 25k tokens | 12.5k tokens per copy (§11) | ⚠️ may loosen after Q8 |
| Control characters in Dash text | passed through | replaced with `?`, except `\n` and `\t` | ⚠️ security fix |
| Install | `uvx --from git+… dash-mcp-server` | `dash-cli mcp` | config edit |
| Dash API off in settings | writes `DHAPIServerEnabled YES` without asking | fails `Unavailable` with a hint; writes only with `-auto-setup` | ⚠️ opt-in (user's choice, v7.4) |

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
- **Single-line fields:** newlines are collapsed to one space, and `\`, backticks, `*`, `_`, `[`, `]`, `<` and `>` are backslash-escaped (CommonMark allows a backslash before any ASCII punctuation). Names, descriptions, notices and tags come from docset indexes, including third-party ones, and MCP clients may render Markdown as HTML, so a value can open neither a code span, emphasis, a link nor an HTML tag; `__init__` stays `__init__`. Dash text has already been through `Printable`.
- **Pages:** `content` as is. When truncated, the footer is `_Truncated. next_offset: N._`
- **Warnings:** an italic first line.
- **Error block:** `Msg` and `Hint` keep their backticks (inline code), but each run of line breaks collapses to one space: a page-request `Msg` carries a body excerpt from whatever process holds the port (§10.2), and it must not add a fake `Hint` line or a Markdown block.
  ```markdown
  **Error:** docset `rubyy` not found.
  **Hint:** List installed docsets (`list_installed_docsets` / `dash-cli docsets`) and use the exact identifier.
  ```

## 9. CLI surface (glinet-cli conventions)

```
Usage: dash-cli [flags] <command>

Commands:
  docsets                                     list installed docsets
  fts <identifier>                            enable full-text search for a docset
  install [-y]                                add the MCP server and skill to local agents
  mcp                                         run the MCP server on stdio
  page <load_url> [-offset n]                 load a documentation page as Markdown content
  search <query> -d id[,id] [-d id] [-no-snippets] [-limit n]
                                              search docsets and snippets
  skill                                       print the agent skill (SKILL.md)
  uninstall [-y]                              remove the MCP server and skill from local agents

Environment:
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
```

**Structure** (as in glinet-cli):
- `src/cmd/cmd.go`:
  - `Command{Name, Usage []string, Parse func(fs *flag.FlagSet, args []string) (Action, error)}`
  - `Register`, `Lookup`, `All`
  - `IO{In, Out, Err}`
  - `Action func(context.Context, config.Config, IO) error`
- **`cmd.WithService(fn func(ctx context.Context, svc *dash.Service, f render.Format, stdio IO) error) Action`** is our counterpart of `WithClient`. It:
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
- `src/internal/config/config.go`: `Config{Format, Timeout, NoAutoLaunch, AutoSetup, APIURL, Verbose, Version}` plus `RegisterFlags(fs)`, with env defaults via `envOr` (only `DASH_API_URL`). No validation here.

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

1. **`ParseFragment(u)`:** `//dash_ref_{id}/…` → the percent-decoded id. `#x` → `x`. An empty fragment means no anchor. The whole fragment is decoded first, then split on `/` (Python parity), so an encoded `%2F` ends the id. A bad escape means no anchor.
2. **`ExtractSection(doc, anchor)`** tries these rules in order:
   1. find by `id` anywhere in the document first, then by `<a name>` (an `id` wins, as in a browser's fragment lookup);
   2. **heading** → the heading plus following siblings up to the next heading of the same or higher level;
   3. **thin** element (`a`, `span`): if the first sibling after it that is not whitespace, a comment or an empty thin element (a run of `dashAnchor`s) is a heading, apply rule 2 to that heading; otherwise walk up to the nearest `div|section|article|li`, and fall back to rule 5 if there is none;
   4. **any other element** (not a heading, not thin) → the element itself, e.g. `div`, `section`, `p`, `dl`, `details` (Python parity);
   5. **fallback** → remove `nav, aside, header, footer` and return `body`.
3. **`ToMarkdown(node)`:** html-to-markdown v2 `ConvertNode` with the table plugin. Images are dropped and links kept. Choices made on purpose, each pinned by a `TestToMarkdown` row:
   - **Empty links are not rendered.** The commonmark plugin is built with `LinkEmptyHrefBehavior` and `LinkEmptyContentBehavior` set to `Skip`. An `<a>` with no `href` (the `dashAnchor` that Dash docset generators put before every entry, or `<a name>`) renders as its text only, and a link left empty once its image is dropped disappears. The library default renders both as `[]()` (or `[](big.png)`). Python's html2text writes nothing for them either.
   - **Smart escaping stays on.** Prose gets backslashes before Markdown characters, so `requires_grad` comes out as `requires\_grad` (html2text escapes fewer characters). `EscapeModeDisabled` is not used: the table plugin escapes a `|` inside a cell only through the escaping pass, so turning it off breaks every table whose cells contain `|` (union types, bitwise operators). Code blocks and inline code are verbatim.
   - **`<` and `>` in prose become `&lt;` and `&gt;`.** The base plugin always does this (`Vec<T>` → `Vec&lt;T&gt;`); it is not configurable and it is the safer choice for MCP clients that render the Markdown as HTML. Code is not affected.
   - **In-page `#id` links are kept** (html2text's default drops them). `ParseFragment` resolves a plain `#id`, so an agent can join the page's `load_url` with the fragment and load just that section. The cost is some noise, e.g. a `[¶](#pkg-overview "Go to Overview")` on every pkg.go.dev heading.
4. **`Paginate(md, offset, maxBytes)`:**
   - Offsets are rune indexes into the full converted Markdown.
   - Take runes from `offset` while their UTF-8 length stays within `maxBytes`. If the rest of the text fits, it is the last chunk: `next_offset` is null.
   - Otherwise cut at the last blank line in the chunk, else at the last newline, else at the rune boundary. A blank-line or newline cut is used only if it keeps at least half of the chunk.
   - `next_offset > offset` always. Joining all chunks gives back the source exactly.
   - `offset ≥ len` → empty content and `truncated=false`. A negative offset is rejected earlier by the Service; `Paginate` itself returns a plain error for it.
   - `maxBytes < 1` is a plain error too. The Service never passes one: `LoadPage` rejects a `load_url` whose envelope uses up the page budget (§11).

   A chunk may end inside a code block. The reader is an agent that reads consecutive chunks, so that is acceptable; the function knows nothing about Markdown structure. Each page call still re-fetches the page, after discovery (the user's discovery-first decision); the fetched body is the freshness check. To spare an agent paging through a long page one full conversion per chunk, the Service keeps a single-entry cache of the converted Markdown (`dash/pagecache.go`), keyed by the checked URL plus the anchor and validated by a `maphash` digest and the length of the fetched body, so a changed page is converted again. The entry is set only when more chunks follow and cleared after the last chunk; a failed conversion caches nothing, and a failed fetch never serves the entry and clears it. At worst it holds one page's Markdown. There is no other paging state.

### 10.2 `load_url` policy (`dash/urlpolicy.go`, security-critical)

**Phase 1: static check, before any discovery or side effect.** `Check(raw) (target url.URL, err error)`. All path rules apply to the **decoded** `u.Path`.

The URL itself:
- `url.Parse` succeeds; scheme is `http`; `User == nil`; `Opaque == ""`.
- The hostname is literally `127.0.0.1`, `::1` or `localhost`. This fails closed on `127.1`, `0x7f.1`, `2130706433`, a trailing dot, `[::ffff:127.0.0.1]` and zone IDs. `localhost` is normalized to `127.0.0.1`, so no name from the input ever reaches the resolver.
- The port is present, decimal, 1–65535, with no leading zero. It is the doc server's port and is kept (§7.1).

The decoded path:
- is valid UTF-8 (this rejects overlong `%c0%ae`);
- contains no `\` and no `//`;
- has no `.` or `..` segment;
- has no leftover `%2e`, `%2f` or `%5c` (case-insensitive), which catches double encoding;
- matches the **page allowlist** (candidate: the `/Dash/` prefix, confirmed in M0) and is not an API endpoint (`/health`, `/search`, `/docsets/…`).

A trailing `/` is allowed.

**Output of phase 1.** `Check` returns the target rebuilt from its checked parts: `url.URL{Scheme: "http", Host: "127.0.0.1:<port>" or "[::1]:<port>", Path: <decoded path>, RawQuery: escapeQuery(u.RawQuery)}`, without the fragment. It never copies `u.Host`.

**Phase 2: send, after discovery.** Discovery still runs first (the user's choice; Python does not), so Dash is up, and launched if needed. `dashapi.Client.Page(ctx, target)` refuses a host other than the two IP literals, then sends the `GET` through the same `do` path as every API call (§5.1). Go re-escapes the path.

**Failures.** A dial error on the page's port means Dash relaunched and the doc server moved. `classify` makes it `Failed` with the stale-URL hint (§7.2). Like any failed request it clears the health entry, and it never triggers the §6.2 re-run, which keys on `Unavailable`. Consequences:
- Within 60 s of Dash quitting, `LoadPage` reports a stale `load_url` and does not relaunch Dash; the next search relaunches it through the re-run.
- When Dash is down, `LoadPage` launches it (a side effect), but the new Dash has no doc server until a search, so an old `load_url` still ends with the stale hint.
- When the API is off but Dash runs, the doc server still serves pages, yet `LoadPage` goes through discovery: by default it fails `Unavailable` after the poll, and with `-auto-setup` it writes the API pref first.

**What this still allows (residual risk).** A `load_url` that passes phase 1 makes dash-cli send one `GET` for a `/Dash/…` path, with any query string, to any port on `127.0.0.1` or `::1`, and return the result: a 200 body as Markdown, any other status with the first 512 bytes of its body in the error. The outcome also tells an open port from a closed one. There is no identity check on that port: after a relaunch, the old doc port may belong to another process, whose response would be shown as documentation. Python allowed the same with any path on any `127.0.0.1` port, so this is stricter than Python but wider than v7.2, which only dialed the API port. On Dash 8.2 the API port answers 501 to `/Dash/` paths, and phase 1 keeps API endpoint paths out regardless. `url.Parse` rejects ASCII control characters in the query; since A-102 every other query byte outside RFC 3986's query characters (space, non-ASCII, `"<>\^`{|}`) is percent-encoded, so the request line stays clean, and a decoded path holding a control or invisible character is refused. Dash's own pages ignore unknown parameters. Every URL that ends up in an error message goes through `Printable`.

**`FuzzCheck`:**
- Seeds: every case above, plus `/Dash/../docsets/enable_fts`, `/Dash/%2e%2e/…`, `/Dash/..%2F…`, `/Dash/%252e%252e/…`, `/Dash/%c0%ae%c0%ae/…` and backslash variants.
- Invariant: for an accepted URL, the target's path, after decoding and dot-segment removal, equals the checked path and keeps the allowlist prefix. The target's host is the checked loopback literal and its port is the input's.

**M0 gate:** every captured `load_url` passes the path rules, and Dash serves the URL after Go has re-escaped it (plan task T0.3, step 9). This covers docsets, Apple API Reference, snippets, cheat sheets, user-contributed docsets, a trailing slash and encoded characters.

## 11. Response budgets (`dash/budget.go`)

- **Budget:** a constant, `maxTokens = 25000`, the same number Python uses. `estimate(v) = len(render-style JSON of v) / 4`. It is an estimate, not a guarantee.
- **Two copies per result.** An MCP result carries the payload twice (text block and `structuredContent`), so **each copy gets `maxTokens/2`**. The CLI uses the same limit, so both surfaces truncate at the same point. Q8 may loosen this later.
- **Lists:** `Truncate[T](items, perCopyBudget − envelope)`.
  - Docsets report truncation through `truncated` and `total`.
  - Search also adds a `warning`.
- **Pages:** `Paginate(content, offset, (perCopyBudget − envelope) * 4)`, measured in raw bytes of content. The envelope echoes the `load_url`, and phase 1 accepts any query string (§10.2), so a very long `load_url` can leave no room for content. When `(perCopyBudget − envelope) * 4 < 1`, `LoadPage` returns `InvalidInput` with `HintUseSearchURL` before discovery, with no request, instead of letting `Paginate` fail as an internal error.
- **The format doesn't change the budget.** Truncation is decided on the data, before rendering.

## 12. Cross-cutting

- **Config:** global flags live in `config.Config` (glinet style). Each command copies them into its own FlagSet. There are no other globals, and `init()` does nothing but register commands.
- **Logging:** slog text output to stderr, with fields `op`, `duration`, `status` and `discovery_step`. `-v` turns on debug level.
- **Sanitizing:** `dashapi.Printable` runs on all Dash-provided text before it reaches JSON, Markdown or stderr. It replaces control characters (C0, DEL and C1, i.e. `unicode.IsControl`, except `\n` and `\t`) and bidi controls with `?`, and an invalid UTF-8 byte with U+FFFD, which blocks terminal-escape and bidi injection. Since A-102 it also deletes the other invisible format runes (Unicode tag characters, zero-width space, BOM, word joiners, the variation-selector supplement, Hangul fillers; ZWJ and ZWNJ are kept), maps U+2028/U+2029 to a space and collapses runs of variation selectors and of joiners, so docset text can't hide instructions from the reader that an agent still reads. A search result's `load_url` carries `'` as `%27`. glinet-cli's version also replaces newlines; ours keeps them because Dash text and page content can be multi-line. The Service runs the converted page Markdown through the same function.
- **Versioning:** `main.version` is set via ldflags and passed through `config.Config.Version` to `mcpserver`. SemVer.

## 13. Security summary

| Threat | Mitigation |
|---|---|
| Prompt-injected `load_url` to another host | literal loopback host check (`localhost` normalized, never resolved), target rebuilt from checked parts, no redirects, `Proxy=nil`. Residual: one `/Dash/…` GET with any query to any loopback port, whose response is returned; open and closed ports can be told apart (§10.2) |
| Prompt-injected `load_url` to a state-changing endpoint (dot segments, encoded or double-encoded separators, overlong UTF-8) | decoded-path rules, allowlist and denylist, rebuild from the decoded path, fuzz invariant, M0 gate on real URLs |
| Injected URL that triggers launch or pref writes | phase 1 runs before discovery |
| Command injection, PATH hijack | fixed argv, absolute binary paths, no shell |
| Terminal or bidi injection from Dash text | `Printable` |
| Another process on a stale port | API port: health identity check, at most 60 s old; any failed request clears it (robustness only; any local process could fake it). Doc port: none; the `load_url`'s port is trusted, as in Python (§10.2) |
| Memory exhaustion | `LimitReader(limit+1)`, pagination, fixed budget |
| stdio stream corruption | forbidigo, IOTransport over `cmd.IO`, captured Runner output, `recover`, the `mcp.txtar` session |
| Unexpected pref writes | opt-in `-auto-setup`, at most once per latch window, WARN log, honest annotations |
| Supply chain | small dependency set, pinned versions, `govulncheck`, release checksums |

## 14. Quality and delivery

### 14.1 Test levels

The test cases themselves are listed per task in the implementation plan. Each behaviour has **one owning level**; other levels only check their own wiring.

| Level | Owns | How |
|---|---|---|
| Unit: `dashapi` | status and body classification, wire decoding, policy client | `dashapitest` fake, M0 fixtures |
| Unit: pure packages (`page`, `render`, `urlpolicy`, `budget`) | parsing, extraction, pagination, rendering, URL rules | table-driven, goldens, `FuzzCheck` |
| Service (`dash`) | input validation, defaults, discovery, latch, deadlines, error text | in-memory transport via `Options.Transport`, `FakeRunner`, `testing/synctest` |
| MCP (`mcpserver`) | argument decoding, format selection, the result envelope, Python parity | `mcp.NewInMemoryTransports()` + `mcp.Client` |
| CLI (`cmd`, `main`) | flag parsing, `Emit`, `WithService`, exit codes | parse table in `main_test.go`, one action test per command |
| Regression (testscript) | the built binary as a black box, both surfaces | `src/testdata/script/*.txtar` |
| Live (opt-in) | real Dash | `//go:build integration` tests and a manual checklist (plan tasks T4.2, T4.3) |

### 14.2 Test infrastructure and the TDD workflow

- **`internal/dashapi/dashapitest`** follows glinet's `glinettest`. It is stdlib only (`testing` allowed) and imported only from tests. Both entry points use the same handler map.
  - `NewServer(t, handlers) *Server` starts a real `httptest` listener. `Server.URL` is used by command, MCP and regression tests.
  - `NewTransport(t, handlers) *Transport` is an in-memory `http.RoundTripper` for synctest Service tests. `Transport.SetPort(ports ...int)` sets the ports that answer, replacing any earlier set: before the first call every port answers, and `SetPort()` with no ports means Dash is down. Requests to any other port get a dial error (`&net.OpError{Op: "dial", …ECONNREFUSED}`). It must be created inside the synctest bubble.
  - Handlers are keyed by `"GET /docsets/list"`, the counterpart of glinet's `"module.function"`. A handler is a fixture name or `Block` (waits for the request context).
  - Both record the requests they receive (`Requests()`), so tests can assert which calls were made and how many.
  - `DefaultHandlers()` returns the captured fixtures, embedded from `dashapitest/testdata`. It also serves one synthetic page of about 120 KB, generated in code, for pagination tests.
  - **One port for both servers.** The fake serves API routes and `/Dash/` pages on the same port; real Dash splits them (§7.1). Page tests build `load_url`s with the fake's port. The integration tests (plan T4.2) cover the real split.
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
- **Task parallelism:** two tasks run in parallel only when neither package imports the other. That gives two pairs, marked ∥ in the plan: `dashapi` endpoints ∥ `page`, and `mcpserver` ∥ `cmd`. Everything else runs in order.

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
- `dash-cli skill` prints it, and `dash-cli install` writes it. Both take the text from the binary, so a freshly written skill matches it. An installed copy goes stale after an upgrade: re-run `dash-cli install`.
- Install by hand with `mkdir -p ~/.claude/skills/dash-docs && dash-cli skill > ~/.claude/skills/dash-docs/SKILL.md`.

**`dash-cli install`** (Linear A-100; code in `src/internal/install`, command in `src/cmd/install`):
- Looks for `claude` and `opencode` on `PATH`, and for Claude Desktop's settings folder. Any opencode older than v2, or of unknown version, gets the skill only: v1's MCP config shape differs and its `mcp add` is interactive.
- Lists the agents it found, then asks `[Y/n or numbers]` (`-y` skips the question). It reads the answer in a goroutine, so Ctrl-C at the prompt installs nothing. During install, Ctrl-C stops before the next agent. Either way the exit code is 130.
- MCP server `dash-api`, added through each agent's own CLI rather than by editing its config file. The exception is Claude Desktop, which has no CLI (see below):
  - Claude Code: `claude mcp remove -s user dash-api` (its error is ignored), then `claude mcp add-json -s user dash-api '{"type":"stdio","command":<dash-cli>,"args":["mcp"]}'`.
  - opencode v2: `opencode mcp add dash-api --global -- <dash-cli> mcp`, which replaces an existing entry and keeps JSONC comments.
  - Each subprocess has `-timeout` as its deadline.
- The registered `<dash-cli>` path is the `PATH` entry when it is the same file as `os.Executable()` (a stable Homebrew symlink), and otherwise `os.Executable()`. Temporary paths (`$TMPDIR`, `/tmp`, `go-build`) are refused.
- The skill is written to `$CLAUDE_CONFIG_DIR|~/.claude/skills/dash-docs/SKILL.md` and `$XDG_CONFIG_HOME|~/.config/opencode/skills/dash-docs/SKILL.md`. opencode also reads `~/.claude/skills`.
- Each agent's two steps run independently. If any step fails, the command exits 1.
- **Claude Desktop** has no CLI. It is detected by its settings folder: `~/Library/Application Support/Claude` on macOS, `$XDG_CONFIG_HOME|~/.config/Claude` on Linux, and on no other OS (`Env.GOOS`). `Agent.Path` is its `claude_desktop_config.json`.
  - It gets the MCP server only. The user chose this: Desktop chat loads skills only from the claude.ai account, so the skill step prints an upload hint (`Agent.NoSkill`).
  - `install` and `uninstall` edit only `mcpServers.dash-api`, through hujson, so the app's own keys (`globalShortcut`, `preferences`, …) and their layout are kept.
  - Strict checks before writing: the file must be valid JSON, an object, with at most one `mcpServers`, and that an object. A missing file is created with O_EXCL and mode 0600. Writes go through `replaceFile`, and the file is re-read first; if the app changed it meanwhile, the command fails.
  - The app rewrites the file from memory, so the list tells the user to quit Claude Desktop first (`Agent.Note`).
- **`dash-cli uninstall`** reverses `install`. It is registered from the same package, `src/cmd/install`, so both commands share the prompt and the loop that runs over the agents. It never needs the dash-cli path.
  - Only entries dash-cli added are removed (audit A-102): the command's base name is `dash-cli` and its first argument is `mcp` (only the first, since users may add flags such as `-format markdown`). Any other `dash-api` entry stays byte-for-byte, and its file is reported in `UninstallResult.MCPForeign`; that alone is not a failure. For Claude Code, a foreign entry in `.claude.json` means `claude mcp remove` is not run. A file with more than 10 `dash-api` entries is left for the user to fix by hand.
  - `install` and `uninstall` refuse to run as root on behalf of a user (exit 2): when `SUDO_UID` is set, or when the home directory is not owned by root. Root in its own home (a container) may run them.
  - Claude Code: `claude mcp remove -s user dash-api`. It is skipped when `.claude.json` (only read, never written) parses and has no `dash-api` entry. `claude mcp get`/`list` are not used, because they health-check the servers, which would start `dash-cli mcp`.
  - opencode has no `mcp remove`. dash-cli removes `/mcp/servers/dash-api` from both `opencode.json` and `opencode.jsonc` itself, using `github.com/tailscale/hujson` so comments are kept. It writes through a temp file and a rename onto the symlink-resolved target, keeping the file's mode. Each file is handled on its own, so the result can be a partial success.
  - Skill: removes `SKILL.md`, then its directory only if that is a real, empty directory.
- Tests never run the real agent CLIs: every side effect goes through `install.Env`, and test `TestMain`s and `setupScript` limit `PATH`, `HOME` and the config directories to temporary locations.

**Content:**
- Frontmatter `name: dash-docs`, with a description that says when to use it.
- The body stays under about 1k tokens and covers:
  - the workflow: `docsets -f json` → `search Q -d ID -f md` → `page URL -f md`;
  - format choice;
  - `-offset`;
  - exit codes 3, 4 and 5;
  - "only use returned `load_url`s".
- Every example passes `-f`.
- Every example puts the command right after `dash-cli`, so prefix rules match it, and a `load_url` is safe to single-quote: dash-cli encodes `'` as `%27`.
- Recommended permissions: `Bash(dash-cli docsets:*)`, `Bash(dash-cli search:*)`, `Bash(dash-cli page:*)`. Not `Bash(dash-cli:*)`: docs content is third-party, so a prompt-injected agent could then run `install -y`, `uninstall -y` or `fts` without approval (audit A-102). Residual: flags may follow the command, so these prefix rules cannot stop a trailing `-auto-setup`; the skill tells the agent never to pass it unasked.

**Drift guard** (parse-only, in `src/main_test.go`, where every command is registered):
- The ` ```sh ` blocks hold only plain `dash-cli …` lines.
- Each line goes through `strings.Fields` and then `parseCommandLine` with a fresh FlagSet and Config, the same call `main` makes. Global flags such as `-f` are therefore known.
- Any error fails the test.

## 15. Open questions

| # | Item | Resolution path |
|---|---|---|
| Q3 | Dash errors have no machine-readable codes | fixtures in M0; ask Kapeli for an `error_code` |
| Q4 | SDK facts the design relies on | **Resolved in M0** (go-sdk v1.8.0): raw `AddTool` passes `IsError` and a `json.RawMessage` `StructuredContent` through unchanged. `jsonschema.For` gives `["null","string"]` / `["null","integer"]` / `["null","array"]` for `*string`, `*int` and slices, marks **every** field required and sets `additionalProperties: false`; that's why input schemas are hand-written literals. A non-JSON stdout line fails the client's `initialize` ("invalid character …"). `Server.Run` returns nil when stdin closes. The SDK negotiates `2026-07-28` and supports back to `2024-11-05`; what Claude Code sends is checked in plan T4.3 (e). The plan's SDK names (`mcp.ToolHandler`, `CallToolRequest.Params.Arguments`, `IOTransport`, `CommandTransport`, `NewInMemoryTransports`) are correct |
| Q5 | Does a running Dash pick up `defaults write` live? | **Resolved in M0:** yes, within 1 s (§6.1) |
| Q8 | Which result copy the client counts toward its output limit | not blocking: the halved budget is safe either way. Check with Claude Code and Claude Desktop in M4; it can only loosen the budget |
| Q9 | Does Dash resolve `..`, `%2e%2e`, `%252e%252e`, `%c0%ae`? | **Resolved in M0:** no. Against a real page on the doc server, `/Dash/<id>/x/../<page>`, `x/%2e%2e/`, `x/%252e%252e/` and `./` all answer 404 while `<page>` answers 200; `%c0%ae` answers 500. The API port answers 501 for all of them. Phase 1 rejects them regardless |
| Q10 | `enable_fts` response for an "FTS not supported" docset | **Resolved in M0:** 400 "Full-text search is not supported for this docset"; it gets its own hint (§7.2) |

**Q1, resolved: a new local repo, `~/Repos/dash-cli`, in bare-clone and worktree layout** (the same layout as glinet-cli and dash-mcp-server).
- `.bare/` holds the repository, and `.git` contains `gitdir: ./.bare`.
- The `main/` worktree tracks `main`.
- Feature worktrees are siblings, with `/` replaced by `-` in the directory name.
- Worktree commands run from the repo root.
- The Python `dash-mcp-server` is the parity reference (captured `tools/list`, tests to port) and is never changed by this work.

## 16. Implementation plan

The step-by-step plan lives in its own file: [`2026-11-29-dash-cli-implementation-plan.md`](2026-11-29-dash-cli-implementation-plan.md). It splits the work into tasks for the `test` and `make` agents. Each task lists its files, acceptance criteria and test cases (unit, regression and integration), and the contracts it shares with other tasks. Task IDs such as T0.3 and T2.1c refer to that file.

| M | Deliverable | Deps added (main agent) | Exit criteria |
|---|---|---|---|
| **M0** | Skeleton, real-Dash spike, fixtures, fake Dash, test harness | testscript | fixtures committed; Q4, Q5, Q9, Q10 answered; URL gate passed; `make check` green |
| M1 | `dashapi`, `page`, `dash/urlpolicy` + `budget`, `render` | x/net, html-to-markdown/v2 | unit tests green, goldens reviewed, a fixture test for every §7.2 row |
| M2 | `dash` Service and resolver | — | Service and synctest suites pass with `-race` |
| M3 | `mcpserver`, `cmd`, commands, regression scripts, skill | go-sdk | all suites and scripts pass; coverage ≥ 85% |
| M4 | Release, README, migration guide, live integration | — | integration tests and the manual checklist pass on the Mac; release published |

The order is strict: M0 → M1 → M2 → M3 → M4. If a spike result or a review changes the design, this document is updated first and the plan follows.

## 17. Review log

### Decided in earlier rounds (v1 → v6.1) and kept
- Two-phase `load_url` policy on the decoded path, with a fuzz invariant and a real-URL gate.
- `defaults read` before `defaults write`; prefs written before `open`.
- The Service fills `Out.Error`; one error text for both surfaces.
- Hand-written input schemas; no `format` default in the schema.
- A stdlib-only fake package (avoids an import cycle); per-package goldens with `-update`.
- glinet-cli conventions: one file per endpoint, operation and tool; one package per command; stdlib `flag`; testscript; Makefile with a coverage floor.
- Test steps are part of the implementation plan, not a separate test-plan file.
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
- Tests: plan task T2.1d; request recording in `dashapitest` (§14.2, plan task T0.4).

### v7.1 → v7.2 (user request: prepare the implementation plan)
- §16 now holds only the milestone table. The steps moved to `2026-11-29-dash-cli-implementation-plan.md`, rewritten as task specs (files, acceptance criteria, test cases, shared contracts) for the `test` and `make` agents.
- The plan splits two large steps so each task fits one sitting: the M0 skeleton became five package tasks, and the Service-plus-resolver step became four (override and probe; setup and launch; semaphore and latch; health cache).
- One detail fixed while writing the tasks: `budget.go` uses its own JSON encoder, because `render` imports `dash` and `dash` can't import it back.
- `check` reviewed the task split. Its findings changed four lines here so the design and the plan agree: the unexported `get` and `classify` signatures (§5.1, §7.2), `Check` returning the raw query (§10.2), `mcpserver.Config.Logger` (§8.1), and `render` in the command packages' imports (§4).

### v7.2 → v7.3 (M0 spike against Dash 8.2.0)
- **Pages come from a second server.** Dash serves documentation pages from a doc server whose port appears only in `load_url`s and changes on every launch; the API port answers 501 for `/Dash/` paths (§7.1). The page request therefore goes to the `load_url`'s own loopback port, as in Python, after the same static checks. `Check` now returns the target URL and `Client.Page` takes it (§5.1, §10.2). A dial error on that port means the `load_url` is stale (§7.2). The user chose this over learning the doc port with an extra search.
- **Smaller findings:** the health identity is `status == "ok"` (§6.1); Dash picks up the prefs write live (Q5); `status.json` outlives Dash; Dash returns one result more than `max_results`, so the client clips (§7.1, §8.4); `enable_fts` on an unsupported docset is a 400 with its own hint (Q10, §7.2); Dash resolves no dot segments (Q9); the SDK facts hold (Q4).
- **Test fake:** serves API and pages on one port (§14.2).
- **`check` review of v7.3 (NEEDS WORK, all applied):** the §6.2 re-run now keys on `Kind == Unavailable`, and a page dial error is `Failed`, so it can't trigger it; page failures clear the health entry like any other. `Client.do` is the one sender, so pages keep the body limit and `classify`. `Check` normalizes `localhost`, never copies `u.Host`, and range-checks the port. §10.2 and §13 state the residual risk in full (query string, response returned, port probing, no identity on the doc port). 404 rows match on body text; a page 501 gets the policy hint. Q9 re-probed against a real page. The user kept discovery before page fetches after seeing that Python skips it; §8.4 and §10.2 record the consequences.

### v7.5 → v7.6 (M4: page conversion cache)
- **Reading a page in chunks converted it once per chunk.** `LoadPage` re-parsed and re-converted the whole page on every call and kept only the requested chunk: 5 chunks of the benchmark page cost about 80 ms, 100 MB and 1.9M allocations.
- **A single-entry cache of the converted Markdown (§10.1).** The key is the checked URL plus the anchor, so two sections of one page don't share an entry; a `maphash` digest and the length of the fetched body validate it. It is set only when more chunks follow and cleared after the last one, so it holds at most one page's Markdown and nothing once a read is done. The same 5 chunks now cost about 17 ms, 21 MB and 0.37M allocations.
- **Every call still runs discovery and fetches the page** (the user's discovery-first decision). The cache saves the conversion, never the request: a page that changed is converted again, and a page that is gone fails with the stale-URL hint instead of being served from the cache.

### v7.6 → v7.7 (A-102 security audit)
The full report, with every finding, its severity and status, is docs/security/2026-12-01-security-audit.md. Design changes:
- **Page conversion is bounded (§10.1).** `page.ToMarkdown` detaches the section root and runs an O(n) pass before converting, and again on the DOM the converter's pre-render passes produce, that over-estimates html-to-markdown's bracket scan (quadratic in unmatched `[`) and the table plugin's work (cells, span inserts) and returns `ErrTooComplex` above fixed caps. It also models the per-line prefixes of nested quotes, lists and emphasis and caps element depth at 256. Spans above 1000 are clamped, table elements in svg/math are refused, `<template>` is dropped and table cells use minimal padding. `LoadPage` reports Failed "The page is too complex to convert to Markdown."; a second SIGINT/SIGTERM ends the process.
- **Sanitizing (§12)** deletes invisible format runes; the load_url policy (§10.2) refuses them in the path and percent-encodes the query; the echoed load_url and identifier go through `Printable`.
- **MCP arguments (§8.3)** are decoded with encoding/json/v2 (exact keys, duplicates refused) after a 64 KiB cap; the server instructions say tool output is third-party data.
- **Install (§14.5):** uninstall removes only entries dash-cli added; install and uninstall refuse to run under sudo; the skill recommends read-only Bash rules.
