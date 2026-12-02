# dash-cli — implementation plan

Status: **Draft v2.2** (T4.4: auto-setup opt-in; see §9) · Date: 2026-11-29 · Design: [`2026-11-29-dash-cli-go-design.md`](2026-11-29-dash-cli-go-design.md), Draft v7.5

This plan turns the design into tasks that the `test` and `make` agents can run one at a time. The design says *what* to build and *why*; this file says *in which order*, *in which files*, and *how each task is checked*. Unit, regression and integration test cases are part of each task.

Where this plan and the design disagree, the design wins and this plan gets fixed.

## 1. How the work runs

### 1.1 Roles

| Who | Does | May not |
|---|---|---|
| **main agent** | worktrees, git, `go.mod`/`go.sum`, fixture capture, dispatching tasks, merging review findings | — |
| **`test`** | writes failing tests: `**/*_test.go` and `**/testdata/**` (testscript harness and txtar scripts included) | touch non-test files |
| **`make`** | implements until the tests pass; everything else in the task's file list | edit `_test.go` files, `go.mod`, `go.sum`; rename or delete files; run git |
| **`check`**, **`simplify`** | review each finished task (in parallel) | edit files |
| **user** | approves each milestone start, takes part in the real-Dash steps (T0.3, T4.3), approves merges to `main` | — |

### 1.2 The cycle for a TDD task

1. Main agent sends `test` the task spec plus the contracts it names (§2). `test` writes the tests and confirms they fail for the right reason (RED).
2. Main agent sends `make` the same spec. `make` implements until the tests pass (GREEN) and runs the baseline.
3. `check` and `simplify` review the diff in parallel. `check` findings are binding; `simplify` findings are applied when they don't conflict.
4. Main agent commits the task (Conventional Commits), then moves on.

The routing rules for `NOT_TESTABLE`, `BLOCKED` and test-quality escalations are in `~/.claude/docs/multi-agent-workflow.md` (Decision Table).

### 1.3 Rules that apply to every task

- **Worktree:** one feature worktree per milestone, created from the repo root: `git worktree add -b feat/<name> feat-<name> main`. Subagents get the absolute worktree path and work only inside it.
- **Baseline** (the "verify" of every TDD task), scoped to the task's package:
  `go test -race ./src/<pkg>/... && go vet ./src/<pkg>/... && gofmt -l src/<pkg> && golangci-lint run ./src/<pkg>/...`
  `gofmt -l` must print nothing.
- **Milestone exit** always includes `make check` (lint, tests with the coverage floor, vulnerability scan).
- **Dependencies** are added by the main agent, never by `make`: at the start of the milestone that first imports them (M1, M3), before any task of that milestone runs. The one exception is testscript in M0, added at the start of T0.4b, because `make check` already runs in T0.2e and `go mod tidy -diff` rejects an unused requirement. The main agent runs `go mod tidy` before each milestone's `make check`.
- **Parallel work:** only the two pairs marked ∥ may run at the same time: T1.2 ∥ T1.3a–b, and T3.1–T3.2 ∥ T3.3. Everything else runs in the order listed.
- **Goldens:** `test` writes the test that reads them and its `-update` flag, but not the golden files. `make` creates and updates the files only with `go test ./src/internal/<pkg> -update`. `check` reviews the golden diff.
- **Real Dash:** no automated test ever runs `/usr/bin/open` or `/usr/bin/defaults`. Unit tests use `FakeRunner`; regression scripts always run with `DASH_API_URL` set. **No test under `src/cmd`, `src/internal/mcpserver` or `src` runs an action with an empty API URL**, because that would start real discovery. Steps that touch the user's Dash (T0.3, T4.2, T4.3) run only with the user present. **Page tests build `load_url`s only from the fake's address**, never from a captured port (a live Dash or another process may listen on 50810 or 51090); captured search fixtures carry the placeholder `{{DASH_ADDR}}`, which the fake replaces with its own address.
- **Style:** standard `testing`, table-driven with `t.Run`, no testify. Code follows `~/Repos/glinet-cli/main/src` (the house style). Module path is `github.com/antavik/dash-cli`; packages live under `src/`.
- **Merging:** at milestone exit the main agent reports the result and asks the user before merging the branch into `main`. Nothing is pushed until a remote exists and the user asks.

### 1.4 Task list

| Task | What | Mode | Depends on | Design |
|---|---|---|---|---|
| **M0** | **skeleton, real-Dash spike, fake Dash** | | | |
| T0.1 | Worktree, module, tooling files | main | — | §14.3 |
| T0.2a | `config` | TDD | T0.1 | §9 |
| T0.2b | `cmd`: Command registry, `ParseArgs`, `StringList` | TDD | T0.2a | §9 |
| T0.2c | `dashapi`: errors and public types | TDD | T0.1 | §5.1 |
| T0.2d | `dash`: Out types and Runner | TDD | T0.2c | §5.2 |
| T0.2e | `main.go`, `skills` stub | TDD | T0.2b, T0.2c | §9 |
| T0.3 | Real-Dash spike and fixtures | main + user | T0.1 | §15 |
| T0.4a | `dashapitest`: the fake Dash | TDD | T0.3 | §14.2 |
| T0.4b | testscript harness and `help.txtar` | test | T0.2e, T0.4a | §14.2 |
| **M1** | **client and pure packages** | | | |
| T1.1 | `dashapi/client.go` | TDD | M0 | §7 |
| T1.2 ∥ | `dashapi` endpoint files | TDD | T1.1 | §7.1 |
| T1.3a ∥ | `page`: fragment and section | TDD | M0 | §10.1 |
| T1.3b ∥ | `page`: markdown and paginate | TDD | T1.3a | §10.1 |
| T1.4a | `dash/urlpolicy.go` | TDD | T1.2, T1.3b | §10.2 |
| T1.4b | `dash/budget.go` | TDD | T1.4a | §11 |
| T1.5 | `render` | TDD | T1.4b | §8.5 |
| **M2** | **Service** | | | |
| T2.1a | `service.go`: `New`, override mode, deadlines, error contract; basic probe | TDD | M1 | §5.2, §6 |
| T2.1b | `resolver.go`: setup, launch and poll | TDD | T2.1a | §6.1 |
| T2.1c | `resolver.go`: semaphore, latch, deadlines | TDD | T2.1b | §6.1, §6.2 |
| T2.1d | Health cache and the one re-run | TDD | T2.1c | §6.2 |
| T2.2 | The four operation files | TDD | T2.1d | §5.2 |
| **M3** | **front ends** | | | |
| T3.1 ∥ | `mcpserver`: `server.go`, `result.go` | TDD | M2 | §8.1, §8.3 |
| T3.2 ∥ | `mcpserver`: the four tool files | TDD | T3.1 | §8.2 |
| T3.3 ∥ | `cmd`: `emit.go`, `service.go` | TDD | M2 | §9 |
| T3.4a | Commands `docsets`, `search`, `page`, `fts` | TDD | T3.3 | §9 |
| T3.4b | Commands `skill`, `mcp` | TDD | T3.2, T3.4a | §9 |
| T3.5 | Regression scripts and `mcpcall` | TDD | T3.4b | §14.2 |
| T3.6 | SKILL.md and the drift test | TDD | T3.4b | §14.5 |
| **M4** | **release and live checks** | | | |
| T4.1 | Release targets, README, migration guide | make | M3 | §14.4 |
| T4.2 | Integration tests against a real Dash | test + user | M3 | §14.1 |
| T4.3 | Manual live checklist | main + user | T4.1, T4.2 | — |

## 2. Shared contracts

These are the signatures several tasks depend on. The main agent pastes the ones a task names into the subagent's prompt. They come from design §5; a task may add unexported helpers but must not change these without updating the design first.

**C1 — `dashapi` errors** (`src/internal/dashapi/errors.go`)
```go
type Kind int
const ( InvalidInput Kind = iota + 1; Unavailable; TrialExpired; Timeout; Failed )
func (k Kind) ExitCode() int // InvalidInput 2, Unavailable 3, TrialExpired 4, Timeout 5, Failed 1
type Error struct { Kind Kind; Msg, Hint string; Err error }
func (e *Error) Error() string { return e.Msg }
func (e *Error) Unwrap() error { return e.Err }
func (e *Error) Text() string  // Msg, plus " " + Hint when Hint != ""
// Hint constants (texts in design §7.2):
// HintUseSearchURL, HintEnableDash, HintSetAPIURL, HintTrialExpired, HintRetry,
// HintListDocsets, HintSelectDocsets, HintInstallDocsets, HintStaleURL
// HintFTSUnsupported (added in T1.1 with its test row, because classify needs it; design §7.2)
```

**C2 — `dashapi` public types** (`docsets_list.go`, `search.go`)
```go
type Docset struct {
    Name           string  `json:"name"`
    Identifier     string  `json:"identifier"`
    Platform       string  `json:"platform"`
    FullTextSearch string  `json:"full_text_search"`
    Notice         *string `json:"notice"`
}
type SearchQuery struct { Query, DocsetIdentifiers string; Snippets bool; MaxResults int }
type SearchResult struct {
    Name        string  `json:"name"`
    Type        string  `json:"type"`
    Platform    *string `json:"platform"`
    LoadURL     string  `json:"load_url"`
    Docset      *string `json:"docset"`
    Description *string `json:"description"`
    Language    *string `json:"language"`
    Tags        *string `json:"tags"`
}
type SearchResponse struct { Results []SearchResult; Message *string }
```
Field order follows the Python models; T0.2c checks it against `server.py`.

**C3 — `dashapi` client** (`client.go` and endpoint files)
```go
type Client struct{ /* base url.URL; hc *http.Client */ }
func New(base url.URL, rt http.RoundTripper) *Client // rt nil → NewTransport(); always wrapped in the policy client
func NewTransport() *http.Transport                  // clone of http.DefaultTransport, Proxy = nil (added in T1.1)
func Printable(s string) string
func (c *Client) Health(ctx context.Context) error
func (c *Client) ListDocsets(ctx context.Context) ([]Docset, error)
func (c *Client) EnableFTS(ctx context.Context, identifier string) error
func (c *Client) Search(ctx context.Context, q SearchQuery) (SearchResponse, error)
func (c *Client) Page(ctx context.Context, target url.URL) ([]byte, error) // target from dash.Check; refuses a non-loopback host
```
Every error is a `*dashapi.Error`, or the caller's `context.Canceled` returned as is.

**C4 — `dash` Out types** (`src/internal/dash/types.go`)
```go
type DocsetResults     struct { Docsets []dashapi.Docset `json:"docsets"`; Truncated bool `json:"truncated"`; Total int `json:"total"`; Error *string `json:"error"` }
type SearchResults     struct { Results []dashapi.SearchResult `json:"results"`; Truncated bool `json:"truncated"`; Warning *string `json:"warning"`; Error *string `json:"error"` }
type DocumentationPage struct { Content string `json:"content"`; LoadURL string `json:"load_url"`; Truncated bool `json:"truncated"`; NextOffset *int `json:"next_offset"`; Error *string `json:"error"` }
type FTSResult         struct { Result bool `json:"result"`; Identifier string `json:"identifier"`; Error *string `json:"error"` }
// On each type, with a value receiver. Returns a copy with non-nil slices and Error = e.Text():
func (r DocsetResults) WithError(e *dashapi.Error) DocsetResults
```

**C5 — `dash` Service** (`service.go`, operation files, `runner.go`)
```go
type Options struct {
    BaseURL    string            // "" = discover
    StatusFile string
    AutoLaunch, AutoSetup bool
    SetappApps []string          // Setapp Dash installed when os.Stat of any succeeds; nil = not installed
    OpTimeout  time.Duration
    Runner     Runner
    Transport  http.RoundTripper // nil → default
    Logger     *slog.Logger      // nil → discard
}
func New(opts Options) (*Service, error) // error only for an invalid BaseURL
func (s *Service) ListDocsets(ctx context.Context) (DocsetResults, error)
func (s *Service) Search(ctx context.Context, in SearchInput) (SearchResults, error)
func (s *Service) LoadPage(ctx context.Context, loadURL string, offset int) (DocumentationPage, error)
func (s *Service) EnableFTS(ctx context.Context, identifier string) (FTSResult, error)
type SearchInput struct { Query, DocsetIdentifiers string; SearchSnippets *bool; MaxResults *int }

type Runner interface { Run(ctx context.Context, name string, args ...string) ([]byte, error) }
type ExecRunner struct{ Open, Defaults string }
type UnsupportedRunner struct{}
```
Error contract of every operation: nil on success; a `*dashapi.Error` with `out.WithError(err)` on an expected failure; `context.Canceled` as is with `Out.Error` nil; anything else wrapped as `Failed` "internal error".

**C6 — `render`** (`src/internal/render`)
```go
type Format int // FormatJSON (zero value), FormatMarkdown
func ParseFormat(s string) (f Format, set bool, err error) // "" → set=false
func JSON(out any) string                // compact, SetEscapeHTML(false), no trailing newline
func Markdown(out any, err error) string // dispatches on the four Out types
```

**C7 — `cmd`** (`src/cmd`)
```go
type Command struct { Name string; Usage []string; Parse func(fs *flag.FlagSet, args []string) (Action, error) }
func Register(c Command); func Lookup(name string) (Command, bool); func All() []Command
type IO struct { In io.Reader; Out, Err io.Writer }
type Action func(context.Context, config.Config, IO) error
type Args struct { Sub string; Pos []string }
func ParseArgs(fs *flag.FlagSet, args []string) (Args, error)
type StringList []string // flag.Value: repeatable, splits commas
var ErrUsage = errors.New("usage") // wrapped by errors that mean bad usage found after parsing
func WithService(fn func(ctx context.Context, svc *dash.Service, f render.Format, stdio IO) error) Action // T3.3
func Emit(stdio IO, f render.Format, out any, err error) error                                             // T3.3
func NewLogger(cfg config.Config, w io.Writer) *slog.Logger // T3.3: text handler on w; debug level with -v, warn without
```

**C8 — `config`** (`src/internal/config/config.go`)
```go
type Config struct {
    Format       string        // -format, -f (default "json")
    Timeout      time.Duration // -timeout (default 30s)
    NoAutoLaunch bool          // -no-auto-launch
    AutoSetup    bool          // -auto-setup (T4.4b; was -no-auto-setup)
    APIURL       string        // -api-url (default: env DASH_API_URL)
    Verbose      bool          // -v
    Version      string        // set by main, not a flag
}
func (cfg *Config) RegisterFlags(fs *flag.FlagSet)
```

**C9 — `dashapitest`** (`src/internal/dashapi/dashapitest`)
```go
type Handlers map[string]string // "GET /docsets/list" → fixture name, or Block
const Block = "block"
func DefaultHandlers() Handlers
type Request struct { Method, Path, RawQuery string; Port int }
func NewServer(t testing.TB, h Handlers) *Server       // Server.URL; Server.Requests() []Request
func NewTransport(t testing.TB, h Handlers) *Transport // http.RoundTripper; SetPort(ports ...int); Requests() []Request
```
Route lookup: exact `"METHOD /path"` first, then the longest key that ends in `/` and is a prefix of the path (for pages under `/Dash/`). No match → 404. The fake serves API routes and pages on one port (design §14.2); `{{DASH_ADDR}}` in a fixture body is replaced with the address the request was sent to (`host:port`). `Transport.SetPort(ports ...int)` sets the ports that answer; a refused request is **not** recorded in `Requests()`, as with a real socket.

## 3. M0 — skeleton, real-Dash spike, fake Dash

Worktree: `feat-m0-skeleton` (branch `feat/m0-skeleton`).

### T0.1 Worktree, module and tooling files (main agent)

**Task.** Create the worktree and the files that have no behaviour to test.

**Steps**
1. From `~/Repos/dash-cli`: `git worktree add -b feat/m0-skeleton feat-m0-skeleton main`.
2. `go mod init github.com/antavik/dash-cli` with `go 1.27` (the local toolchain is 1.27.4). Add no dependencies yet.
3. Copy from `~/Repos/glinet-cli/main` and adapt:
   - `Makefile`: `BINARY := dash-cli`; keep `COVERAGE_MIN := 85`, the pinned lint and vuln tools, `regression`, `regression-report`. Leave `dist` and `publish` for T4.1. Add to `lint`: `test -z "$$(go list -deps ./src | grep dashapitest)"`. Add `fuzz`: `go test ./src/internal/dash -run '^$$' -fuzz FuzzCheck -fuzztime 60s`.
   - `.golangci.yml`: glinet's file plus `forbidigo`, forbidding `^fmt\.Print.*$`, `^os\.Stdout$`, `^os\.Stdin$`, with exclusions for `src/main.go` and `_test.go` files.
   - `.github/workflows/ci.yml` and `pr-title.yml`: unchanged apart from names.
   - `.gitignore` (`/dash-cli`, `/dist`, `coverage.out`), `LICENSE` (same licence as glinet-cli), a three-line `README.md`.

**Acceptance criteria**
- [ ] `go build ./...` succeeds on the empty module.
- [ ] `make help` lists the targets.
- [ ] `golangci-lint config verify` accepts `.golangci.yml`.

**Note.** `make test` fails on an empty module because there is nothing to cover. The coverage floor is first enforced at the end of T0.2e.

### T0.2a `config`

**Task.** The global flags, glinet style.

**Files to modify:** `src/internal/config/config.go` (create) · **Test file:** `src/internal/config/config_test.go` (create) · **Contracts:** C8

**Acceptance criteria**
- [ ] `RegisterFlags` defines `-format`, `-f` (same variable), `-timeout`, `-no-auto-launch`, `-no-auto-setup` (replaced by `-auto-setup` in T4.4b), `-api-url`, `-v`.
- [ ] Defaults: format `json`, timeout `30s`, booleans false, `-api-url` = `$DASH_API_URL` (empty when unset).
- [ ] `-api-url X` on the command line overrides the environment variable.
- [ ] `-f markdown` and `-format markdown` set the same field.
- [ ] The package imports nothing internal and does no validation.

**Code context.** Mirror `~/Repos/glinet-cli/main/src/internal/config/config.go`:
```go
func (cfg *Config) RegisterFlags(fs *flag.FlagSet) {
    fs.StringVar(&cfg.URL, "url", envOr("GLINET_URL", "http://192.168.8.1"), "router URL (env GLINET_URL)")
    …
}
func envOr(key, fallback string) string { if v := os.Getenv(key); v != "" { return v }; return fallback }
```

**Test design.** Use `t.Setenv` and a fresh `flag.NewFlagSet` per case. Do not test `flag`'s own parsing of durations.

### T0.2b `cmd`: registry, `ParseArgs`, `StringList`

**Task.** The shared command plumbing, without `WithService` and `Emit` (those need the Service and come in T3.3).

**Files to modify:** `src/cmd/cmd.go` (create), `src/cmd/args.go` (create) · **Test files:** `src/cmd/cmd_test.go`, `src/cmd/args_test.go` (create) · **Contracts:** C7 (not `WithService`, `Emit`)

**Acceptance criteria**
- [ ] `Register` panics on an empty name, a nil `Parse`, and a duplicate name.
- [ ] `Lookup` finds a registered command; `All()` is sorted by name.
- [ ] `ParseArgs` accepts flags before, after and between positional args; an unknown flag is an error.
- [ ] `--` makes the next argument positional even when it starts with `-`: `search -- -webkit-transform -d css` gives the query `-webkit-transform` and the flag `-d css`. (This is what glinet's loop does: only the argument right after `--` is protected.)
- [ ] `ParseArgs` returns the first positional as `Sub` and the rest as `Pos`.
- [ ] `StringList`: `-d a,b -d c` gives `[a b c]`; empty items are dropped; `String()` joins with commas.
- [ ] `ErrUsage` exists and works with `errors.Is` through `fmt.Errorf("%w: …")`.

**Code context.** Copy `Command`, `Register`, `Lookup`, `All`, `IO`, `Action` and `ParseArgs` from `~/Repos/glinet-cli/main/src/cmd/{cmd.go,args.go}`. Leave out `WithClient`.

**Test design.** The registry is a package variable: tests that register commands use unique names. Do not test `flag` itself.

**Integration contract.** `main.go` (T0.2e) and every command package (T3.4a, T3.4b) depend on these signatures.

### T0.2c `dashapi`: errors and public types

**Task.** The error model and the data types that other packages need before the client exists.

**Files to modify:** `src/internal/dashapi/errors.go`, `docsets_list.go`, `search.go` (create; the last two hold **types only**, methods come in T1.2) · **Test file:** `src/internal/dashapi/errors_test.go`, `types_test.go` (create) · **Contracts:** C1, C2

**Acceptance criteria**
- [ ] `ExitCode()` returns 2, 3, 4, 5, 1 for the five kinds.
- [ ] `Text()` is `Msg` when there is no hint and `Msg + " " + Hint` when there is.
- [ ] `errors.As` finds an `*Error` through a wrapped chain, and `Unwrap` exposes `Err`.
- [ ] Each hint constant equals its text in design §7.2 (a table in the test).
- [ ] `Docset` and `SearchResult` marshal with exactly the Python key names; `nil` pointer fields marshal as `null`.

**Code context.** Python models (`dash-mcp-server`, `server.py`): `DocsetResult(name, identifier, platform, full_text_search, notice)` and `SearchResult(name, type, platform, load_url, docset, description, language, tags)`. Hint texts: design §7.2.

**Test design.** Compare marshalled keys with a literal expected JSON string. Do not test `encoding/json`.

### T0.2d `dash`: Out types and Runner

**Task.** The result types both front ends serialize, and the one interface seam.

**Files to modify:** `src/internal/dash/types.go`, `runner.go` (create) · **Test files:** `src/internal/dash/types_test.go`, `runner_test.go` (create) · **Contracts:** C4, C5 (Runner part)

**Acceptance criteria**
- [ ] Each Out type marshals optional fields as `null` and empty slices as `[]`; key names match the design.
- [ ] `WithError` on a zero value returns non-nil slices and `Error` equal to `e.Text()`.
- [ ] `ExecRunner{Open: "/bin/echo"}.Run(ctx, "open", "hi")` returns `hi\n` (the output is captured, not inherited).
- [ ] `ExecRunner{Open: "/usr/bin/false"}.Run(ctx, "open")` returns an error.
- [ ] `ExecRunner.Run` with a name other than `open` or `defaults` returns an error and runs nothing.
- [ ] `UnsupportedRunner.Run` returns a `*dashapi.Error` with `Kind == Unavailable` and `Hint == HintSetAPIURL`.

**Test design.** `/bin/echo` and `/usr/bin/false` exist on macOS and on the ubuntu runner. Do not run the real `open` or `defaults`.

**Constraints.** `ExecRunner` uses `exec.CommandContext(...).CombinedOutput()`. No shell. gosec flags the variable command path (G204): silence it with a `//nolint:gosec` whose comment says the path is a fixed absolute path set at start-up. The default paths (`/usr/bin/open`, `/usr/bin/defaults`) are applied in `cmd.WithService` (T3.3), not here.

### T0.2e `main.go` and the `skills` stub

**Task.** The entry point: global flags, command dispatch, help, version, exit codes. No commands are imported yet.

**Files to modify:** `src/main.go` (create), `src/skills/embed.go` (create), `src/skills/dash-docs/SKILL.md` (create, one-line stub) · **Test file:** `src/main_test.go` (create; unit tests only, the testscript harness comes in T0.4b) · **Contracts:** C1, C7, C8

**Acceptance criteria**
- [ ] `parseCommandLine(fs, &cfg, argv)` handles global flags before and after the command, `help`, `help <command>`, `-h`, `<command> -h` and `-version`, the same way glinet-cli does.
- [ ] `parseCommandLine` returns an error for an unknown command and `errNoCommand` for a missing one. (That `main` then prints the usage and exits 2 needs a subprocess; `help.txtar` checks it in T0.4b.)
- [ ] `help` lists every registered command; `help <command>` prints that command's usage lines and its own flags but not other commands' flags.
- [ ] `-version` prints `dash-cli <version>`.
- [ ] `exitCode(err)`: nil → 0; `context.Canceled` → 130; `*dashapi.Error` → `Kind.ExitCode()`; an error wrapping `cmd.ErrUsage` → 2; anything else → 1.
- [ ] `errorLine(err)` returns `dash-cli: <text>`, where text is `Text()` for a `*dashapi.Error` and `Error()` otherwise. `main` prints exactly that line when an action fails.
- [ ] `run` builds the context with `signal.NotifyContext` (SIGINT, SIGTERM) and no deadline.
- [ ] `skills.SKILL` (a `string` via `//go:embed dash-docs/SKILL.md`) is non-empty.

**Code context.** Port `~/Repos/glinet-cli/main/src/main.go` (`newFlagSet`, `parseCommandLine`, `printUsage`, `parseHelp`, `helpAction`, `printCommandUsage`, `run`). Differences:
- glinet checks `cfg.Timeout <= 0` in `parseCommandLine`; **we don't** (design §9 puts every config check in `WithService`).
- glinet's `main` exits 1 on any action error; ours calls `os.Exit(exitCode(err))`.
- The usage text is the block in design §9, including the `Environment:` section.
- `cfg.Version = version` before the action runs.

**Test design.** Tests register a fake command with one flag of its own. They register it inside the test, guarded by `sync.Once`, not in `init`: that keeps it out of the real binary's help and stops `-count=2` from panicking on a duplicate name. Capture help output through the `io.Writer` parameters; do not capture `os.Stdout`. `exitCode` is a table test. Do not test `signal.NotifyContext`.

**Verify.** `make check` now passes for the whole module, with the 85% coverage floor.

### T0.3 Real-Dash spike and fixtures (main agent, with the user)

**Task.** Capture real responses from the user's Dash, answer the open questions, and commit fixtures.

**Consent.** Step 6 enables full-text search on one docset the user picks (this starts indexing). Steps 10 and 11 quit Dash and toggle its API setting. Each of these is confirmed with the user before it runs, and the API setting is restored at the end.

**Preconditions**
- macOS with Dash 8, direct download or Setapp (record which).
- At least 2 docsets (one that supports FTS, one that doesn't) and at least 1 snippet.
- The API server is enabled (Dash → Settings → Integration).

**Steps.** Save each `curl -sS -D -` capture, then convert it to the fixture format (first line `<status> <content-type>`, the rest is the body) under `src/internal/dashapi/dashapitest/testdata/`. That directory holds fixtures only.

1. Record the environment: Dash version; `defaults read com.kapeli.dashdoc DHAPIServerEnabled` and the same for `com.kapeli.dash-setapp` (output and exit code); `defaults read com.kapeli.nonexistent X` and `open -g -j -b com.kapeli.nonexistent` (exit codes for the "not installed" path).
2. `PORT=$(jq .port ~/Library/Application\ Support/Dash/.dash_api_server/status.json)`; record the exact shape of `status.json` in design §6.1 (the M2 test helper `writeStatus` reproduces it).
3. `GET /health` → `health_200`. Decide the identity rule: which key or marker to require.
4. `GET /docsets/list` → `docsets_list_200`.
5. `GET /search`:

   | Case | Fixture |
   |---|---|
   | a hit | `search_200` |
   | a single-word miss (expect `[{}]`) | `search_empty` |
   | a multi-word miss | `search_empty_multi` |
   | an unknown identifier | `search_400_docset` |
   | no docsets and `search_snippets=false` | `search_400_nodocsets` |
   | any response that carries `message` | `search_message` |

6. `GET /docsets/enable_fts`: a valid docset → `enable_fts_200`; an unknown one → `enable_fts_404` (or 400); an unsupported one → `enable_fts_unsupported` (Q10).
7. Take a `load_url` for each page kind (docset page, Apple API Reference, snippet, cheat sheet, user-contributed docset). Save each page as `page_<kind>`, every URL in `src/internal/dash/testdata/load_urls.txt`, a missing page as `page_404`. Note whether any `load_url` has a query string. Note whether any Dash text field contains a newline.
8. Q9 probes: `/Dash/../health`, `/Dash/%2e%2e/health`, `/Dash/%252e%252e/health`, `/Dash/%c0%ae%c0%ae/health`. Record the status codes.
9. **URL gate.** In a scratch module outside the repo, a few lines of Go parse each URL in `load_urls.txt`, rebuild it from the decoded path (`url.URL{Scheme, Host, Path: decoded, RawQuery}`) and GET it. Each must return 200 with the same body as the original.
10. Quit and relaunch Dash: record the new port and whether `status.json` disappeared while Dash was down; check an old `load_url` path against the new port; run `open -g -j -b com.kapeli.dashdoc` while Dash is running and record the result.
11. Turn the API off in the Dash UI: capture `status.json` and `/health`; Q5: `defaults write com.kapeli.dashdoc DHAPIServerEnabled YES`, wait 5 s, check `/health`; turn the API back on in the UI.
12. Write the synthetic fixtures that can't be captured:

    | Fixture | Content |
    |---|---|
    | `trial_403` | 403 with Python's literal "API access blocked due to Dash trial expiration" |
    | `forbidden_403` | 403 without the trial text |
    | `error_500` | 500 with a short body |
    | `docsets_list_404` | the "no docsets installed" 404 (capture it instead if possible) |
    | `health_no_key`, `health_extra_key`, `health_not_json`, `health_not_ok` | 200 bodies for the identity rule |
    | `malformed_json` | 200 with a cut-off JSON body |
    | the `enable_fts` status not captured in step 6 | 404 or 400 |
    | `search_special_chars` | a search hit whose name and description contain `<`, `&`, a backtick and a newline |
13. **Python golden.** Create a read-only worktree of `dash-mcp-server` at `origin/main` (record its SHA). Run `(cat rpc.jsonl; sleep 3) | uv run dash-mcp-server` with `initialize`, `notifications/initialized`, `tools/list`. Save the `tools/list` result as `src/internal/mcpserver/testdata/python_tools_list.json`. Copy `server.py` and `tests/test_server.py` from that SHA to the scratchpad: the main agent pastes the relevant Python functions and the ten ported tests into the prompts for T1.2 and T1.3a. Remove the worktree afterwards.
14. **SDK spike (Q4)** in the scratch module, go-sdk at the latest v1.8.x:
    - a raw `Server.AddTool` handler returns `IsError: true` and `StructuredContent: json.RawMessage(…)` → the client receives both unchanged;
    - `jsonschema.For` on a struct with `*string`, `*int` and slice fields → record the schema;
    - a server that prints one non-JSON line → the SDK client reports an error;
    - what `Server.Run` returns when the client closes stdin (T3.4b needs the `mcp` action to return nil then);
    - which protocol version the SDK negotiates with Claude Code;
    - record the exact names used in this plan's T3.1 (`mcp.ToolHandler`, `CallToolRequest.Params.Arguments`, `IOTransport`, `CommandTransport`, `NewInMemoryTransports`) and fix the plan if any differ.

**Acceptance criteria**
- [ ] Every fixture in the tables above exists in the fixture format, with personal data removed (user paths, private docset names).
- [ ] `src/internal/dash/testdata/load_urls.txt` is committed and the URL gate passed for every line.
- [ ] Q4, Q5, Q9 and Q10 are answered in design §15; the §6.1 identity rule, the §7.2 triggers and the §10.2 allowlist are updated from the findings.
- [ ] `python_tools_list.json` is committed with its source SHA noted beside it.
- [ ] Dash's API setting is back to what it was.

**If the spike contradicts the design** (for example pages are not under `/Dash/`, or raw `AddTool` does not pass `StructuredContent` through): stop, update the design, and have `check` review the change before M1 starts.

### T0.4a `dashapitest`: the fake Dash

**Task.** The fake Dash that every later test uses: a real HTTP server and an in-memory transport over the same handlers.

**Files to modify:** `src/internal/dashapi/dashapitest/{server.go,transport.go,fixtures.go}` (create) · **Test file:** `src/internal/dashapi/dashapitest/dashapitest_test.go` (create) · **Contracts:** C9

**Acceptance criteria**
- [ ] `fixtures.go` embeds `testdata/` and parses a fixture by name into status, content type and body.
- [ ] `DefaultHandlers()` maps each route to its happy-path fixture, and maps `GET /Dash/big/page.html` to a page of about 120 KB generated in code: numbered sections, each a heading with `id="sN"` followed by paragraphs.
- [ ] `NewServer` serves the handlers on a real `httptest` listener and closes with the test.
- [ ] `NewTransport` serves the same handlers in memory. Before `SetPort` any port answers. After `SetPort(a, b, …)` only those ports answer; any other port returns `&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}` and is not recorded in `Requests()`.
- [ ] `{{DASH_ADDR}}` in a served body is replaced with the request's `host:port`, on both entry points.
- [ ] `Block` waits until the request context ends, then returns the context's error.
- [ ] An unknown route returns 404. A route mapped to another fixture serves that fixture. Prefix routes work for `/Dash/…`.
- [ ] `Requests()` returns the received requests in order and is safe for concurrent use.
- [ ] The package imports only the standard library.

**Test design.** The `Block` test for the transport runs inside `synctest.Test`, to prove the wait is durably blocking. Do not test `httptest` itself.

**Integration contract.** Every test from T1.1 on depends on C9 and on the fixture names from T0.3. Renaming a fixture later means updating its users.

### T0.4b Testscript harness and `help.txtar` (test only)

**Task.** The black-box harness for the built binary. This is test code only; `make` is called only if the script exposes a bug in `main.go`.

Main agent first: `go get github.com/rogpeppe/go-internal`.

**Test files:** `src/main_test.go` (extend with `TestMain`, `TestScript`, `Setup`, `exits`), `src/testdata/script/help.txtar` (create)

**Acceptance criteria**
- [ ] `TestMain` registers `dash-cli` → `main`.
- [ ] `Setup` starts `dashapitest.NewServer` with `DefaultHandlers()` plus the overrides from an optional `handlers.json`, and sets `DASH_API_URL`.
- [ ] `exits <code> <command…>` checks an exact exit code.
- [ ] `help.txtar`: `exec dash-cli help` prints the usage header on stdout; `exec dash-cli -version`; `exits 2 dash-cli bogus` with `dash-cli: unknown command "bogus"` and the usage on stderr; `exits 2 dash-cli` with the usage on stderr and nothing on stdout.
- [ ] `make check` passes, including the `dashapitest` import check in `make lint`.

**Code context.** Port the harness from `~/Repos/glinet-cli/main/src/main_test.go`:
```go
func TestMain(m *testing.M) { testscript.Main(m, map[string]func(){"dash-cli": main}) }
// Setup: read optional handlers.json from env.WorkDir, start the fake with env.T().(testing.TB), env.Setenv("DASH_API_URL", srv.URL)
// Cmds: map[string]func(*testscript.TestScript, bool, []string){"exits": exits}
```
`handlers.json` here is a JSON object of route → fixture name or `"block"`, for example `{"GET /docsets/list": "trial_403"}`.

### M0 exit

- [ ] `make check` passes on the Mac.
- [ ] Fixtures, `load_urls.txt` and the Python golden are committed; the design is updated with the spike's answers.
- [ ] Coverage is at or above 85%. If it isn't, add unit tests for the uncovered code; the floor is not lowered.
- [ ] The user approves merging `feat/m0-skeleton` into `main`.

## 4. M1 — client and pure packages

Worktree: `feat-m1-client`. Main agent first, before any task starts: `go get golang.org/x/net github.com/JohannesKaufmann/html-to-markdown/v2`.

### T1.1 `dashapi/client.go`

**Task.** The transport: policy client, body limits, error classification, sanitizing.

**Files to modify:** `src/internal/dashapi/client.go` (create), `errors.go` (add `HintFTSUnsupported`) · **Test file:** `src/internal/dashapi/client_test.go` (create), `errors_test.go` (add the hint row) · **Contracts:** C1, C3 (`New`, `Printable`), C9

**Acceptance criteria**
- [ ] `New(base, nil)` uses a clone of `http.DefaultTransport` with `Proxy == nil`.
- [ ] A 302 is not followed and becomes `Failed`.
- [ ] A body of `limit+1` bytes becomes `Failed` (8 MiB for JSON, 16 MiB for HTML).
- [ ] A request to a closed `httptest.Server` (real socket) becomes `Unavailable` with `HintEnableDash`; the message contains the request URL.
- [ ] The same dial error on op `page` becomes `Failed` with `HintStaleURL` (design §7.2 rows are matched op first).
- [ ] A page 501 becomes `Failed` with `HintUseSearchURL`. A 404 whose body matches no row (`page_404` served as the list or enable_fts response) becomes a generic `Failed` with status and body, no hint.
- [ ] A 403 without the trial text (`forbidden_403`) becomes `Failed`, not `TrialExpired`.
- [ ] A context deadline becomes `Timeout` with `HintRetry`; `context.Canceled` is returned as is.
- [ ] `classify` maps every HTTP row of design §7.2 to the listed kind and hint, using the T0.3 fixture bodies.
- [ ] A `Failed` message for an unexpected status holds the status code and at most 512 bytes of the body, passed through `Printable`.
- [ ] `Printable`: C0, DEL and C1 controls (`unicode.IsControl`, except `\n`, `\t`) and bidi controls (U+202A–202E, U+2066–2069, U+200E, U+200F, U+061C) become `?`; CJK text, emoji and U+3000 are unchanged.

**Code context**
```go
// unexported, shared by the endpoint files.
// do is the only sender: c.hc, LimitReader(limit+1), classify. Body of a 200, else classify's *Error.
func (c *Client) do(ctx context.Context, op string, u url.URL, limit int64) ([]byte, error)
// get sends GET base+path?rawQuery and returns the body of a 200. Any other outcome
// is classify's *Error, or the caller's context.Canceled as is.
func (c *Client) get(ctx context.Context, op, path, rawQuery string, limit int64) ([]byte, error)
func classify(op string, status int, body []byte, err error) *Error
```
`get` is `do` on `url.URL{Scheme, Host: c.base.Host, Path: path, RawQuery: rawQuery}`; no code concatenates URL strings. `Page` (T1.2) calls `do` with its own target. Endpoint files call `classify(op, 200, body, decodeErr)` themselves only for a decode error. `op` is one of `health`, `docsets_list`, `enable_fts`, `search`, `page`; `classify` uses it to pick the row (a 404 means different things per endpoint). Dial errors: `var oe *net.OpError; errors.As(err, &oe) && oe.Op == "dial"`.

**Test design.** One table of (op, fixture) → (kind, hint), run through `get` against `dashapitest.NewServer`. The redirect case uses a raw `httptest.Server` that answers 302 **with a `Location` header** pointing at a second handler, and asserts the second handler is never hit (a 302 without `Location` would pass even with redirects on). The size case calls `get` with a small `limit`. Do not test `net/http` itself.

**Integration contract.** T1.2 calls `get`, `do` and `classify`. The Service (T2.1a) relies on `Unavailable` for API dial errors, and the §6.2 re-run (T2.1d) keys on `Kind == Unavailable`, never on `*net.OpError`. It also relies on `Timeout` vs `context.Canceled`.

### T1.2 ∥ `dashapi` endpoint files

**Task.** One file per endpoint: build the request, decode the wire JSON, sanitize, return the public type. `health.go` first; run its tests before writing the others.

**Files to modify:** `src/internal/dashapi/{health.go,docsets_list.go,docsets_enable_fts.go,search.go,page.go}` (two exist with types only) · **Test files:** one `<file>_test.go` per file (create) · **Contracts:** C2, C3

**Acceptance criteria**

| File | Criteria |
|---|---|
| `health.go` | - [ ] 200 with `status` `"ok"` (`health_200`) → nil. - [ ] Same with an extra key (`health_extra_key`) → nil. - [ ] 200 without the key (`health_no_key`), with `status` ≠ `"ok"` (`health_not_ok`), or not JSON → error. - [ ] 500 → error. - [ ] Uses a 2 s timeout of its own inside the caller's context |
| `docsets_list.go` | - [ ] 200 → parsed docsets; text fields passed through `Printable`; `notice` is null or a string. - [ ] 404 → `Failed` + `HintInstallDocsets`. - [ ] Malformed JSON → `Failed` |
| `docsets_enable_fts.go` | - [ ] 200 (`enable_fts_200`) → nil. - [ ] 404 (`enable_fts_404`), and a 400 without "not supported" → `Failed` + `HintListDocsets`. - [ ] `enable_fts_unsupported` (400 "Full-text search is not supported for this docset") → `Failed` + `HintFTSUnsupported` (added in T1.1). - [ ] The identifier is URL-encoded in the query |
| `search.go` | - [ ] The query string is exactly `query`, `docset_identifiers` (verbatim), `search_snippets=true\|false`, `max_results`. - [ ] Text fields of every result, and `message`, pass through `Printable` (use `search_special_chars` plus a control character). - [ ] `[{}]` → empty results. - [ ] More than `MaxResults` entries from Dash (it sends `max_results + 1`) → `{}` entries dropped first, then the first `MaxResults` kept. - [ ] A top-level `message` → `Message`. - [ ] 400 "Docset with identifier … not found" → `Failed` + `HintListDocsets`. - [ ] 400 "No docsets found" → `Failed` + `HintSelectDocsets`. - [ ] 403 trial fixture → `TrialExpired`. - [ ] Optional fields stay `nil` when absent |
| `page.go` | - [ ] The request goes to `target`'s host and port, not the client's base, with the path re-escaped by Go and the raw query unchanged: same order, same escaping. - [ ] A target whose host is not the IP literal `127.0.0.1` or `[::1]` (`localhost` included; `dash.Check` has already normalized it) → `InvalidInput` + `HintUseSearchURL`, no request. - [ ] 404 → `Failed` + `HintStaleURL`. - [ ] A dial error on the target's port → `Failed` + `HintStaleURL` (not `Unavailable`). - [ ] A body over 16 MiB → `Failed` |

**Code context.** The Python request code (`list_installed_docsets`, `search_documentation`, `enable_docset_fts`, `load_documentation_page` in `server.py`), pasted by the main agent from the copy kept in T0.3 step 13. Endpoints build their query with `url.Values` and pass `q.Encode()` to `get`; `page.go` calls `do(ctx, "page", target, 16<<20)` after the loopback check, so the raw query goes out as it is.

**Test design.** Each test builds a `Client` on `dashapitest.NewServer` with one route overridden and asserts on `Requests()` for the query string. Do not re-test `classify` rows already covered in T1.1 beyond one wiring assert per endpoint.

### T1.3a ∥ `page`: fragment and section

**Task.** Find the anchor in a `load_url` and cut the matching section out of the HTML.

**Files to modify:** `src/internal/page/{fragment.go,section.go}` (create) · **Test files:** `fragment_test.go`, `section_test.go`, `testdata/*.html` (create)

**Acceptance criteria**
- [ ] `ParseFragment`: the four Python `TestParseFragment` cases (dash_ref form, plain `#id`, no fragment, empty fragment); a percent-encoded id is decoded; a bad escape yields no anchor, not a panic.
- [ ] `ExtractSection`: the six Python `extract_section` cases ported from `tests/test_server.py`.
- [ ] Heading anchor → the heading plus following siblings up to the next heading of the same or a higher level.
- [ ] A thin element (`a`, `span`) just before a heading → that heading's section.
- [ ] A thin element with no following heading → the nearest `div`, `section`, `article` or `li` ancestor.
- [ ] `<a name="x">` is found like an `id`.
- [ ] An `id` on a block element (`div`, `section`, `p`, `dl`) → that element itself.
- [ ] No anchor, or anchor not found → `body` without `nav`, `aside`, `header`, `footer`.

**Code context**
```go
func ParseFragment(loadURL string) (anchor string, ok bool)
func ExtractSection(doc *html.Node, anchor string) *html.Node // anchor "" → fallback
```
Python source: `parse_fragment`, `extract_section` and their ten tests, pasted by the main agent from the copy kept in T0.3 step 13.

**Test design.** Assert on the text content and element names of the returned node, not on serialized HTML. The package imports nothing internal.

### T1.3b ∥ `page`: markdown and paginate

**Task.** Convert a node to Markdown and cut Markdown into chunks.

**Files to modify:** `src/internal/page/{markdown.go,paginate.go}` (create) · **Test files:** `markdown_test.go`, `paginate_test.go` (create); `make` generates `testdata/*.golden` with `-update`

**Acceptance criteria**
- [ ] `ToMarkdown`: tables are kept as Markdown tables; images are dropped; links are kept; code blocks stay fenced.
- [ ] `Paginate` returns the whole text with `next == nil` when it fits.
- [ ] Otherwise it cuts at the last blank line in the chunk, else at the last newline, else at a rune boundary.
- [ ] A blank-line or newline cut that would keep less than half the chunk is skipped in favour of the next rule.
- [ ] A multibyte rune (CJK, emoji) is never split.
- [ ] `offset` is a rune index; `offset >= len` → empty chunk, `next == nil`; `offset < 0` → error.
- [ ] `next > offset` whenever `next != nil`.
- [ ] Round trip: for three sample documents and budgets of 4, 64 and 4096 bytes, paging from 0 until `next == nil` yields chunks that join to the source exactly.

**Code context**
```go
func ToMarkdown(n *html.Node) (string, error) // html-to-markdown v2 ConvertNode + table plugin
func Paginate(md string, offset, maxBytes int) (chunk string, next *int, err error)
```

**Test design.** Markdown: behavioural asserts first (contains a table row, no `![`), goldens after via `-update`. Paginate is pure: table tests plus the round-trip loop. No fuzz test.

**Constraints.** `Paginate` knows nothing about Markdown structure (design §10.1): no fence handling.

### T1.4a `dash/urlpolicy.go`

**Task.** The security-critical static check of `load_url`.

**Files to modify:** `src/internal/dash/urlpolicy.go` (create) · **Test file:** `src/internal/dash/urlpolicy_test.go` (create); `testdata/load_urls.txt` exists from T0.3

**Acceptance criteria**
- [ ] One accept or reject row per bullet of design §10.2: scheme, userinfo, opaque, host literals (`127.0.0.1`, `::1`, `localhost` accepted; `127.1`, `0x7f.1`, `2130706433`, trailing dot, `[::ffff:127.0.0.1]`, zone IDs rejected), a missing, non-numeric, zero, above-65535 or leading-zero (`080`) port, `localhost` → target host `127.0.0.1`, invalid UTF-8, `\`, `//`, `.` and `..` segments, leftover `%2e` / `%2f` / `%5c` in any case, outside the allowlist, API endpoints.
- [ ] A trailing `/` is accepted.
- [ ] Every URL in `load_urls.txt` is accepted.
- [ ] A rejection is a `*dashapi.Error` with `InvalidInput` and `HintUseSearchURL`. Its `Msg` is Printable-clean (design §10.2): nothing from the input reaches it unsanitized.
- [ ] The returned target has scheme `http`, host `127.0.0.1:<port>` or `[::1]:<port>` (never `u.Host` copied), the decoded path, the input's raw query, and no fragment.
- [ ] `FuzzCheck` with the §10.2 seeds: for every accepted input, the target's path after decoding and dot-segment removal equals the checked path and keeps the allowlist prefix; and `target.String()` parses back to the input's loopback host and port.

**Code context**
```go
// Check runs before any discovery or side effect. target is rebuilt from the checked parts:
// url.URL{Scheme: "http", Host: "127.0.0.1:<port>" or "[::1]:<port>", Path: <decoded u.Path>, RawQuery: escapeQuery(u.RawQuery)}.
func Check(raw string) (target url.URL, err error)
```

**Test design.** The table is the spec; name each row after the rule it proves. `go test` runs the fuzz seeds as ordinary cases.

**Integration contract.** `LoadPage` (T2.2) calls `Check` first and passes the target to `Client.Page`. Nothing else may build a page URL.

### T1.4b `dash/budget.go`

**Task.** Token estimate and list truncation.

**Files to modify:** `src/internal/dash/budget.go` (create) · **Test file:** `src/internal/dash/budget_test.go` (create)

**Acceptance criteria**
- [ ] `maxTokens = 25000`; the per-copy budget is half of it.
- [ ] `estimate(v)` is the length of `v`'s compact JSON (HTML escaping off) divided by 4.
- [ ] `Truncate` returns `items[:k]` for the largest `k` whose **sum of per-item estimates** is within the budget (the way Python counts), and reports whether it dropped any.
- [ ] Cases: exact fit, one item over, zero items, a budget smaller than the first item, and a budget of zero or less (nothing kept, truncated).

**Code context**
```go
const maxTokens = 25000
func estimate(v any) int
func Truncate[T any](items []T, budget int) (kept []T, truncated bool)
```
`budget.go` marshals with its own three-line encoder; it does not import `render` (which imports `dash`).

**Test design.** Build items of known JSON length. The Service field that tests use to shrink the budget is added in T2.1a.

### T1.5 `render`

**Task.** The one place that turns an Out value into text, for both surfaces.

**Files to modify:** `src/internal/render/{format.go,docsets.go,search.go,page.go,fts.go,error.go}` (create) · **Test files:** one `_test.go` per file (create); `make` generates `testdata/*.golden` with `-update` · **Contracts:** C4, C6

**Acceptance criteria**
- [ ] `ParseFormat`: `json`, `markdown`, `md`, `MD`, `Markdown` are accepted; `""` → not set; `yaml` → error.
- [ ] `JSON(out)` is compact, has no trailing newline, and keeps `<`, `>` and `&` literal.
- [ ] Lists render as compact list items, not tables; null and empty fields are omitted; the header reads `N results` and adds `(truncated)` when truncated.
- [ ] `load_url` is inline code on its own line, byte-equal to the JSON value; the backtick fence is one longer than the longest run inside, with space padding when the value starts or ends with a backtick.
- [ ] Single-line fields: embedded newlines collapse to one space; backticks are escaped.
- [ ] A page renders `content` as is, with the footer `_Truncated. next_offset: N._` when truncated.
- [ ] A warning renders as an italic first line.
- [ ] `Markdown(out, err)` with a `*dashapi.Error` renders the error block: `**Error:** <Msg>` and, when there is a hint, `**Hint:** <Hint>`.
- [ ] The package is pure: no I/O, no globals.

**Test design.** Behavioural asserts first, then goldens per Out type (success, truncated, warning, error with hint, error without hint). Include one fixture with hostile strings (backticks, newlines, `<script>`).

**Integration contract.** `cmd.Emit` (T3.3) and `mcpserver/result.go` (T3.1) call only `JSON`, `Markdown` and `ParseFormat`. Text equality between the two surfaces depends on that.

### M1 exit

- [ ] `go test -race ./src/internal/...` passes; `make check` passes.
- [ ] `make fuzz` (60 s of `FuzzCheck`) finds nothing.
- [ ] Goldens reviewed by `check`.
- [ ] The user approves merging `feat/m1-client` into `main`.

## 5. M2 — Service

Worktree: `feat-m2-service`. No new dependencies.

All resolver tests run under `testing/synctest` with `dashapitest.NewTransport`, created **inside** the bubble. Test helpers live in `src/internal/dash/helpers_test.go`:
```go
type FakeRunner struct { /* scripted results per "name arg…" key; Calls() []string */ }
func writeStatus(t testing.TB, dir string, port int) string // writes status.json, returns its path
```
`t.Run` stays outside `synctest.Test`.

**Tests call `withDash` and the exported operations only, never `probe` or `discover`.** Later tasks reshape those internals, and `make` may not edit test files. Log assertions use a capturing `slog.Handler` and check level and attrs, never message text.

### T2.1a `service.go`: `New`, override mode, deadlines, error contract, basic probe

**Task.** The Service shell and `withDash` for the simple cases: an explicit base URL, and a healthy Dash found through the status file. No launch or setup yet: when the probe fails, return `Unavailable`.

**Files to modify:** `src/internal/dash/service.go`, `resolver.go` (create) · **Test files:** `src/internal/dash/service_test.go`, `helpers_test.go` (create) · **Contracts:** C3, C5, C9

**Acceptance criteria**
- [ ] `New` accepts `http://127.0.0.1:PORT` and `http://localhost:PORT` (normalized to `127.0.0.1`) and `http://[::1]:PORT`; rejects other schemes, non-loopback hosts, a missing or non-numeric port, a path, a query, userinfo.
- [ ] `New` fills defaults: `OpTimeout` 30 s when zero, a discard logger when nil.
- [ ] Override mode: the request goes to the override; there is no status-file read, no `/health` request and no Runner call (assert with `Requests()` and `FakeRunner.Calls()`).
- [ ] Override mode, dial error → `Unavailable`; the message names the URL.
- [ ] Discovery mode, status file + healthy → the request runs on that port with zero Runner calls.
- [ ] The port in `status.json` changes between two calls → the second call uses the new port, with zero Runner calls.
- [ ] With `AutoLaunch` and `AutoSetup` both false: a missing or corrupt status file, or a failing health check → `Unavailable` with `HintEnableDash`. (This stays true after T2.1b.)
- [ ] `OpTimeout` covers the whole operation: a blocked request → `Timeout` with `HintRetry`.
- [ ] `New` builds the HTTP transport once (`dashapi.NewTransport()` when `Options.Transport` is nil) and passes it to every `dashapi.New`; all operations share it.
- [ ] Each operation emits one Debug log record with attrs `op`, `duration` and `status`.
- [ ] The caller's cancellation is returned as `context.Canceled`, not as a `*dashapi.Error`.
- [ ] A non-`dashapi` error from `fn` is wrapped as `Failed` "internal error".

**Code context**
```go
type Service struct { opts Options; budget int /* tokens per copy; tests may lower it */ ; … }
// withDash finds Dash and runs fn with a client bound to it, under the OpTimeout deadline. op names the operation in logs.
func (s *Service) withDash(ctx context.Context, op string, fn func(context.Context, *dashapi.Client) error) error
// probe reads the status file and checks health. ok=false means "start the discovery cycle".
// skipped reports that the health check was skipped; it is always false until T2.1d.
func (s *Service) probe(ctx context.Context) (c *dashapi.Client, skipped, ok bool)
```
`status.json` shape: taken from the T0.3 fixture (the `port` field).

**Test design.** Tests call `withDash` with an `fn` that does `c.ListDocsets`. Time is the bubble's fake clock, so the 30 s deadline costs nothing.

**Integration contract.** Every operation (T2.2) goes through `withDash`. T2.1b, T2.1c and T2.1d extend `withDash` and `probe` without changing these signatures.

### T2.1b `resolver.go`: setup, launch and poll

**Task.** What happens when the probe fails: enable the API if needed, launch Dash, and wait for it. One caller at a time is assumed here; T2.1c adds the guard.

**Files to modify:** `src/internal/dash/resolver.go`, `service.go` · **Test files:** `src/internal/dash/resolver_test.go` (create), `helpers_test.go` (extend `FakeRunner`) · **Contracts:** C5

**Acceptance criteria**

*What starts the cycle*
- [ ] A missing status file, a corrupt status file, and a 200 without the identity key each start the discovery cycle (with `AutoLaunch` on).

*`defaults read` parsing*
- [ ] `YES`, `1`, `true`, `True\n` → enabled; `NO`, `0`, and exit 1 (missing key) → disabled.

*Setup and launch*
- [ ] Probe fails, defaults say disabled → `defaults write <bundle> DHAPIServerEnabled YES` for both bundle IDs (argv exactly as Python), then `open -g -j -b com.kapeli.dashdoc`; when that fails, `open -g -j -b com.kapeli.dash-setapp`; then a probe every 200 ms; Dash appears → the request runs.
- [ ] Defaults say enabled in either bundle → no write.
- [ ] `AutoSetup` off → no `defaults` call at all. `AutoLaunch` off → no `open` call.
- [ ] A prefs write emits exactly one Warn log record. Each discovery step emits a Debug record with the attr `discovery_step`.

*Fail fast (elapsed bubble time is 0)*
- [ ] Both opt-outs set → `Unavailable` with `HintEnableDash`; the message names both flags.
- [ ] AutoSetup on, defaults disabled, both `open` calls fail → prefs written, no poll, `Unavailable`.
- [ ] `AutoLaunch` off and prefs written → no poll; the message says the API was enabled and Dash must be started or restarted.
- [ ] `UnsupportedRunner` → its error is returned unchanged (`Unavailable` with `HintSetAPIURL`).

*Poll*
- [ ] The poll runs out after 15 s → `Unavailable` with `HintEnableDash`.

**Code context**
```go
// discover enables, launches and waits. It returns a client once Dash answers.
// (T2.1d adds a skipped result, so the poll's cache use reaches the §6.2 re-run.)
func (s *Service) discover(ctx context.Context) (*dashapi.Client, error)
```
Flow: design §6.1 diagram, without the semaphore and latch nodes.

**Test design.** `FakeRunner` scripts each command's output and exit status, and can make Dash "start" by calling `writeStatus` and `Transport.SetPort` when `open` runs. Assert on `FakeRunner.Calls()` for order and count.

### T2.1c `resolver.go`: semaphore, latch, deadlines

**Task.** Run one discovery cycle at a time, and don't repeat a failed one too often.

**Files to modify:** `src/internal/dash/resolver.go`, `service.go` · **Test files:** `src/internal/dash/resolver_guard_test.go` (create), `helpers_test.go` (extend if needed) · **Contracts:** C5

**Acceptance criteria**

*Latch*
- [ ] A poll that runs out after 15 s trips the latch. A fail-fast failure trips it too, except a `*dashapi.Error` from the Runner, which ends the cycle unchanged without tripping it. Latched calls return the tripping cycle's error.
- [ ] Within 30 s of a trip: no Runner calls, and the error is `Unavailable`; a Dash that appears (status file + health) is still found by the probe.
- [ ] After 30 s the full cycle runs again.

*Deadlines*
- [ ] `OpTimeout` of 5 s during the poll → `Timeout` with `HintRetry`; the latch is **not** tripped.
- [ ] `OpTimeout` reached while waiting for the semaphore → `Timeout` with `HintRetry`.

*Concurrency* (also under `-race`)
- [ ] 10 concurrent calls with Dash down → `open` runs exactly once and all 10 succeed.
- [ ] After taking the semaphore a caller probes again before doing anything (the second caller makes no Runner call).
- [ ] Cancelling the first caller during its poll does not fail the others; one of them takes over.

**Code context**
```go
// semaphore: sem chan struct{} (cap 1), taken with select on sem and ctx.Done().
// latch: latchedUntil time.Time, read and written only while holding the semaphore.
```
Flow: the full design §6.1 diagram.

**Constraints.** No `sync.Mutex` held across a wait. No `x/sync`.

### T2.1d Health cache and the one re-run

**Task.** Skip `GET /health` when the same port passed it less than 60 s ago, and recover when that turns out to be stale.

**Files to modify:** `src/internal/dash/service.go`, `resolver.go` · **Test files:** `src/internal/dash/healthcache_test.go` (create), `helpers_test.go` (extend if needed)

**Acceptance criteria**
- [ ] Two calls 10 s apart → one `/health` request in `Requests()`.
- [ ] A call 61 s after the last health check → a second `/health` request.
- [ ] The port in `status.json` changes within the 60 s → the new port is health-checked before use.
- [ ] A successful health check during the discovery poll fills the cache.
- [ ] A request that fails (for example the search 400 fixture) clears the entry: the next call checks health.
- [ ] Stale skip: health cached, then the port stops answering → the request's `Unavailable` clears the entry and the operation runs once more from the probe; with Dash back on a new port (via `FakeRunner`) the call succeeds.
- [ ] Same-port relaunch (what real Dash does): health cached, Dash down then back on the same port within 60 s → the call succeeds with no re-run.
- [ ] Health skipped and `fn` returns `&dashapi.Error{Kind: Failed, Hint: HintStaleURL, Err: &net.OpError{Op: "dial"}}` → `fn` runs once, no new `/health`, the error is returned unchanged, and the entry is cleared.
- [ ] The re-run happens at most once per operation: `Unavailable` on the second attempt → `Unavailable`.
- [ ] A dial error after a **real** health check (not skipped) → `Unavailable`, no re-run.
- [ ] Override mode never sends `/health` and never touches the cache.
- [ ] 10 concurrent calls with Dash up and an empty cache all succeed with no data race.

**Code context**
```go
// guarded by s.mu (sync.Mutex), never held across I/O:
//   healthyPort int; healthyAt time.Time
// probe now sets skipped=true when it trusted the cache (its signature is unchanged since T2.1a).
```

**Test design.** `time.Sleep` inside the bubble advances the fake clock. Count `/health` entries in `Requests()`.

### T2.2 The four operation files

**Task.** The operations both front ends call: validate, apply defaults, call the client through `withDash`, apply budgets, fill the Out type. `list_docsets.go` first.

**Files to modify:** `src/internal/dash/{list_docsets.go,search.go,load_page.go,enable_fts.go}` (create) · **Test files:** one `<file>_test.go` per file (create) · **Contracts:** C3, C4, C5

**Acceptance criteria**

| File | Criteria |
|---|---|
| `list_docsets.go` | - [ ] Returns all docsets with `Total` set. - [ ] The list budget is the per-copy budget minus the estimate of the empty result (the envelope). - [ ] With a lowered budget: `Truncated` true, `Total` is the full count. - [ ] `Docsets` is never nil. - [ ] On failure: full-shape Out, `Error` = `Text()` |
| `search.go` | - [ ] `SearchSnippets` nil → true; `MaxResults` nil → 100. - [ ] Blank query, blank identifiers (after `TrimSpace`), `MaxResults` outside 1..1000 → `InvalidInput` with no hint, with **no** HTTP request and no Runner call. - [ ] Dash `message` → `Warning`, no error. - [ ] No results and a query containing a space → `Warning` "Nothing found. Try to search for fewer terms."; a single-word miss → no warning. - [ ] With a lowered budget: `Truncated` true and a warning that says how many were kept |
| `load_page.go` | - [ ] A URL rejected by `Check` → `InvalidInput` with `HintUseSearchURL`, with **no** Runner call and **no** HTTP request (not even `/health`). - [ ] Negative offset → `InvalidInput`, same guarantee. - [ ] A `load_url` so long that its envelope leaves a page size below one byte (`(s.budget − envelope) * 4 < 1`, design §11) → `InvalidInput` with `HintUseSearchURL`, same guarantee; `Paginate` never gets `maxBytes < 1`. - [ ] Discovery runs first (in override mode, nothing), then the page request goes to the `load_url`'s own port. - [ ] With the health check skipped (a call within 60 s filled the cache), a dial error on the page's port → `Failed` + `HintStaleURL`, no extra `/health` in that call, no re-run. - [ ] With a fragment → only the matching section is converted. - [ ] Content passes through `Printable`. - [ ] `/Dash/big/page.html`: following `NextOffset` from 0 until nil returns chunks that join to the full Markdown; `Truncated` is true on all but the last. - [ ] `LoadURL` echoes the input, on success and on every failure |
| `enable_fts.go` | - [ ] Success → `Result` true. - [ ] `Identifier` echoes the input, on success and on every failure. - [ ] Blank identifier → `InvalidInput`, no request. - [ ] Dash 404 → `Result` false, `Error` set |

**Code context.** Pipeline for `LoadPage`: `Check(raw)` → `page.ParseFragment(raw)` → `withDash(Client.Page(target))` → `html.Parse` → `page.ExtractSection` → `page.ToMarkdown` → `dashapi.Printable` → `page.Paginate(md, offset, (s.budget − envelope) * 4)`.

**Test design.** Tests lower `s.budget` to force truncation without huge fixtures. Validation tests assert `len(Requests()) == 0` and `len(FakeRunner.Calls()) == 0`. Do not re-test `Check`, `Paginate` or `classify` rows.

**Integration contract.** These four methods are the whole surface the front ends see (C5).

### M2 exit

- [ ] `go test -race ./src/internal/dash/...` passes; `make check` passes.
- [ ] The user approves merging `feat/m2-service` into `main`.

## 6. M3 — front ends

Worktree: `feat-m3-frontends`. Main agent first, before any task starts: `go get` go-sdk at the newest v1.8.x. After T3.2, `go mod tidy` makes `google/jsonschema-go` a direct requirement. SDK names below are as recorded in T0.3 step 14.

### T3.1 ∥ `mcpserver`: `server.go` and `result.go`

**Task.** The server shell and the one generic wrapper that turns a Service call into an MCP tool handler.

**Files to modify:** `src/internal/mcpserver/{server.go,result.go}` (create) · **Test file:** `src/internal/mcpserver/result_test.go`, `server_test.go` (create) · **Contracts:** C4, C6

**Acceptance criteria**

*Argument decoding*
- [ ] Absent arguments and `null` arguments → the call function runs with a zero-value In.
- [ ] An unknown extra key is ignored.
- [ ] A wrong JSON type, non-object arguments, `50.5` or `1e3` for an int field → `IsError`, `InvalidInput`, full-shape `structuredContent` with `error` set; the call function does not run.

*Format*
- [ ] The `format` argument wins over `Config.DefaultFormat`; `""` or absent falls back to it.
- [ ] An invalid `format` → `InvalidInput`, rendered as JSON; the call function does not run.

*Envelope*
- [ ] Exactly one text block, equal to `render.JSON(out)` or `render.Markdown(out, err)`.
- [ ] `structuredContent` decodes to the same value as `render.JSON(out)`, on success and on error.
- [ ] `IsError` is true exactly when the call returned an error.
- [ ] `context.Canceled` from the call is returned as a Go error, not a result.

*Robustness*
- [ ] A call function that panics → a generic `IsError` result; the stack goes to the logger; the next call on the same session works.
- [ ] A nil `Config.Logger` discards.
- [ ] `Run` sets `serverInfo.name` to `Dash Documentation API`, the version from `Config.Version`, and non-empty `Instructions`.

**Code context**
```go
type Config struct { DefaultFormat render.Format; ReadOnly bool; Version string; Logger *slog.Logger }
func Run(ctx context.Context, svc *dash.Service, cfg Config, t mcp.Transport) error
func handle[In any, O interface{ WithError(*dashapi.Error) O }](cfg Config, call func(context.Context, In) (O, error)) mcp.ToolHandler
// inside handle: args := req.Params.Arguments (json.RawMessage); empty or "null" → "{}"
//   decode once into struct{ Format string `json:"format"` }, once into In
//   result: &mcp.CallToolResult{IsError, Content: []mcp.Content{&mcp.TextContent{Text}}, StructuredContent: json.RawMessage(render.JSON(out))}
```

**Test design.** Use `mcp.NewInMemoryTransports()` and an `mcp.Client`. Register a test-only tool through `handle` with a small In struct (`Name string`, `Count *int`) so no Service is needed. Do not test the SDK's own protocol handling.

**Integration contract.** T3.2's tool files only supply a schema, a description, annotations, an In struct and a call function. All shaping lives here.

### T3.2 ∥ `mcpserver`: the four tool files

**Task.** One file per tool, each registering through `handle`. `list_installed_docsets.go` first.

**Files to modify:** `src/internal/mcpserver/{list_installed_docsets.go,search_documentation.go,load_documentation_page.go,enable_docset_fts.go}` (create), `server.go` (register them) · **Test files:** one `<file>_test.go` per tool, `parity_test.go` (create); `testdata/python_tools_list.json` exists from T0.3 · **Contracts:** C5

**Acceptance criteria**

*Parity with Python* (`parity_test.go`, both sides whitespace-normalized)
- [ ] Tool names and the `required` set equal the golden's.
- [ ] Every golden parameter exists with the same type and default.
- [ ] The only extra properties are `format` (all four tools) and `offset` (`load_documentation_page`).
- [ ] Every parameter has a non-empty description.
- [ ] Each description starts with the Python description; the rest is the additive suffix (new params, the 12.5k-token limit).
- [ ] No input schema has `enum`, `minimum`, `maximum` or `minLength`; `format` has no `default`; `additionalProperties` is true.

*Schemas and annotations*
- [ ] Schema property names equal the In struct's `json` tags.
- [ ] Schema defaults equal the Service defaults (`search_snippets` true, `max_results` 100, `offset` 0).
- [ ] Each Out type, as a success and as an error value, validates against its `OutputSchema`.
- [ ] `readOnlyHint` equals `Config.ReadOnly` on the three read tools and is false on `enable_docset_fts`; `idempotentHint` true, `openWorldHint` false, `destructiveHint` explicitly false on all four.

*Per tool, against a Service on `dashapitest.NewServer`*
- [ ] A call with only the required params succeeds and uses the Python defaults.
- [ ] One failing call (unknown docset, bad `load_url`, blank identifier) → `IsError`, and `structuredContent.error` equals the Service's error text.
- [ ] `load_documentation_page` with `offset` returns the next chunk.

**Code context.** Each file follows one shape:
```go
var searchDocumentationSchema = json.RawMessage(`{"type":"object","properties":{…},"required":["query","docset_identifiers"],"additionalProperties":true}`)
const searchDocumentationDescription = `…Python text…` + "\n\n" + `…suffix…`
type searchDocumentationIn struct { Query string `json:"query"`; DocsetIdentifiers string `json:"docset_identifiers"`; SearchSnippets *bool `json:"search_snippets"`; MaxResults *int `json:"max_results"` }
func searchDocumentation(svc *dash.Service) func(context.Context, searchDocumentationIn) (dash.SearchResults, error)
```
Python descriptions: copy from `testdata/python_tools_list.json`.

**Test design.** Value-rule coverage belongs to the Service tests (T2.2): here, one representative failure per tool is enough.

### T3.3 ∥ `cmd`: `emit.go` and `service.go`

**Task.** The helpers every Dash command shares.

**Files to modify:** `src/cmd/emit.go`, `src/cmd/service.go` (create) · **Test files:** `src/cmd/emit_test.go`, `src/cmd/service_test.go` (create) · **Contracts:** C5, C6, C7

**Acceptance criteria**

*`Emit`*
- [ ] Writes `render.JSON(out)` or `render.Markdown(out, err)` plus one `\n` to `stdio.Out`.
- [ ] With a `*dashapi.Error`: the error result is written and the same error is returned.
- [ ] With `context.Canceled`: nothing is written; the error is returned.

*`newOptions`* (pure; this is where the configuration rules are tested)
- [ ] `-timeout 0` or negative, and an invalid `-format`, → an error wrapping `cmd.ErrUsage`.
- [ ] `BaseURL` from `cfg.APIURL`; `AutoLaunch = !cfg.NoAutoLaunch`; `AutoSetup = !cfg.NoAutoSetup` (since T4.4b: `cfg.AutoSetup`); `OpTimeout = cfg.Timeout`; `StatusFile` is the default path under the user's home directory.
- [ ] Runner: `ExecRunner{Open: "/usr/bin/open", Defaults: "/usr/bin/defaults"}` for `goos == "darwin"`, `UnsupportedRunner{}` otherwise.

*`NewLogger`*
- [ ] Writes text records to the given writer; Debug records appear with `-v` and not without; Warn records appear in both.

*`WithService`*
- [ ] An error from `newOptions`, or an invalid `-api-url` rejected by `dash.New`, → an error wrapping `cmd.ErrUsage`; `fn` is not called; nothing is written to `stdio.Out`.
- [ ] `fn` receives a working Service (one call against the fake succeeds) and the parsed format.
- [ ] **The context passed to `fn` has no deadline**, whatever `-timeout` is.

**Code context**
```go
// newOptions turns the flags into Service options. goos is runtime.GOOS in production.
func newOptions(cfg config.Config, stdio IO, goos string) (dash.Options, render.Format, error)
// WithService = newOptions + dash.New + fn.
```
glinet's counterpart, which we must *not* copy as is:
```go
// ~/Repos/glinet-cli/main/src/cmd/cmd.go — WithClient puts the timeout on the whole action:
ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
```
Ours passes the timeout as `Options.OpTimeout` only, because `dash-cli mcp` runs for hours.

**Test design.** `newOptions` is tested by inspecting the returned `dash.Options`; nothing runs. `WithService` tests **always** set `cfg.APIURL` to a `dashapitest.NewServer` URL, so no test starts discovery or reaches the real Runner. The deadline test asserts `_, ok := ctx.Deadline(); !ok` inside `fn`.

### T3.4a Commands `docsets`, `search`, `page`, `fts`

**Task.** One package per command; each registers itself in `init()`. `docsets` first. `make` also adds the four blank imports to `src/main.go`.

**Files to modify:** `src/cmd/{docsets/docsets.go,search/search.go,page/page.go,fts/fts.go}` (create), `src/main.go` (imports) · **Test files:** one `<name>_test.go` per package (create), `src/main_test.go` (`TestParseCommandLine`) · **Contracts:** C5, C7

**Acceptance criteria**

*Parse table* (`TestParseCommandLine` in `src/main_test.go`, glinet's pattern)
- [ ] Valid: `docsets`; `search q -d a`; `search -d a,b q -limit 5 -no-snippets`; `search q -d a -d b`; `page URL`; `page URL -offset 100`; `fts enable ID`; global flags before and after each command.
- [ ] Invalid: `docsets extra`; `search` with no query; `search q` with no `-d`; `search q extra -d a` (the query is exactly one argument; a query with spaces must be quoted); `page` with no URL; `page a b`; `fts` with no subcommand; `fts enable`; `fts enable a b`; `fts disable x`; an unknown flag on each command; `-limit abc`; `-offset abc`.

*Per command, action against `dashapitest.NewServer` (via `cfg.APIURL`) with a buffer `IO`*
- [ ] `docsets` → `Emit` of `ListDocsets`.
- [ ] `search` → `Search` with the `-d` values joined by commas, `-limit` as `MaxResults` (nil when not given), `-no-snippets` as `SearchSnippets=false` (nil when not given).
- [ ] `page` → `LoadPage(url, offset)`.
- [ ] `fts enable` → `EnableFTS`.

**Code context.** Usage lines are in design §9. A command follows glinet's shape (`~/Repos/glinet-cli/main/src/cmd/status`):
```go
func init() { cmd.Register(cmd.Command{Name: "docsets", Usage: []string{"docsets\tlist installed docsets"}, Parse: parse}) }
func parse(fs *flag.FlagSet, args []string) (cmd.Action, error) {
    a, err := cmd.ParseArgs(fs, args) …
    return cmd.WithService(func(ctx context.Context, svc *dash.Service, f render.Format, stdio cmd.IO) error {
        out, err := svc.ListDocsets(ctx)
        return cmd.Emit(stdio, f, out, err)
    }), nil
}
```

**Test design.** One happy path per command at this level; error paths belong to the regression scripts (T3.5). Every action test sets `cfg.APIURL`.

### T3.4b Commands `skill` and `mcp`

**Task.** The two commands that are not plain Service calls. `make` adds their blank imports to `src/main.go`.

**Files to modify:** `src/cmd/{skill/skill.go,mcp/mcp.go}` (create), `src/main.go` (imports) · **Test files:** `src/cmd/skill/skill_test.go`, `src/cmd/mcp/mcp_test.go` (create), `src/main_test.go` (parse rows) · **Contracts:** C7

**Acceptance criteria**
- [ ] Parse table: `skill`, `mcp` and `mcp -format markdown` are valid; `skill x` and `mcp x` are usage errors.
- [ ] `skill` writes `skills.SKILL` to `stdio.Out` and needs no Service.
- [ ] `mcp` runs `mcpserver.Run` over `mcp.IOTransport` on `stdio.In` / `stdio.Out`, with `DefaultFormat` from `-format`, `ReadOnly = cfg.NoAutoSetup || cfg.APIURL != ""` (since T4.4b: `!cfg.AutoSetup || cfg.APIURL != ""`), `Version = cfg.Version` and `Logger = cmd.NewLogger(cfg, stdio.Err)`.
- [ ] With `-timeout 100ms`: over an `io.Pipe`, two `tools/call` requests 300 ms apart both succeed (the session outlives the timeout).
- [ ] When the client closes stdin, the action returns nil.
- [ ] Nothing but JSON-RPC is written to `stdio.Out`; logs go to `stdio.Err`.

**Code context**
```go
// src/cmd/mcp/mcp.go (package mcp; the SDK is imported under another name, e.g. sdk)
t := &sdk.IOTransport{Reader: io.NopCloser(stdio.In), Writer: nopWriteCloser{stdio.Out}}
```
What `Server.Run` returns at stdin EOF was recorded in T0.3 step 14; map that result to nil.

**Test design.** The pipe test uses an `mcp.Client` over the other ends of the pipes and sets `cfg.APIURL` to a fake.

### T3.5 Regression scripts and `mcpcall`

**Order.** Run after T3.6: `skill.txtar` checks the real SKILL.md frontmatter.

**Task.** Black-box scripts for the built binary on both surfaces. `test` writes the scripts and the `mcpcall` harness command; `make` fixes product code if a script exposes a bug.

**Files to modify:** none expected · **Test files:** `src/main_test.go` (`mcpcall`), `src/testdata/script/*.txtar` (create)

**Acceptance criteria**
- [ ] `mcpcall [-format f] <tool> <json-args>`: finds `dash-cli` on the script's PATH, starts `dash-cli mcp [-format f]` with the script's environment, connects an `mcp.Client` over `mcp.CommandTransport`, calls the tool, writes the text block plus `\n` to the script's stdout, closes the session, and fails unless the process exits 0. It fails when the result is an error; `! mcpcall` inverts that. If `*testscript.TestScript` doesn't expose the full script environment, `Setup` stores it in `env.Values` for `mcpcall` to read.

| Script | Scenarios |
|---|---|
| `help.txtar` | (from T0.4b) plus `help search` and `search -h` show the search usage and its flags |
| `docsets.txtar` | `cmp stdout` with the expected JSON; with `-v`, stdout is byte-identical and stderr is non-empty |
| `search.txtar` | `-d` repeated and comma-separated; `-limit`; `-no-snippets`; flags between positional args; `-f md` |
| `page.txtar` | `/Dash/big/page.html`: first call is truncated with a `next_offset`; a call with that `-offset` continues; the last call has `"next_offset":null` |
| `fts.txtar` | `fts enable` succeeds; with `handlers.json` mapping the route to `enable_fts_404` → `exits 1` |
| `errors.txtar` | `exits 2`: no command, unknown flag, bad `-api-url`, `-timeout 0`, bad `-format` (stdout empty). `exits 2` with an error result on stdout: a blank query, written `search ' ' -d x` (an empty `''` would be a usage error). `exits 3`: `-api-url http://127.0.0.1:1`. `exits 4`: `trial_403`. `exits 5`: `block` with `-timeout 1s`. `exits 1`: `error_500`. Each failure prints exactly one `dash-cli: …` line on stderr, except "no command", which prints only the usage |
| `formats.txtar` | `json` vs `md` output of the same command; `-f MD` accepted; with `handlers.json` mapping search to `search_special_chars`, JSON keeps `<` and `&` literal |
| `mcp.txtar` | `mcpcall search_documentation '{…}'` then `cmp stdout` with the stdout of the same `dash-cli search` (both formats); `! mcpcall` with an unknown docset; `exits 2 dash-cli mcp -format yaml` |
| `skill.txtar` | stdout starts with the SKILL.md frontmatter |

**Test design.** Expected outputs live inside each txtar and are compared with `cmp`, or with `cmpenv` where the output carries the fake's address (`Setup` exports it as `DASH_ADDR`; every `load_url` echoed by `page` and `search` does). Every script runs with `DASH_API_URL` set by `Setup`; none clears it.

### T3.6 SKILL.md and the drift test

**Task.** The agent skill that ships inside the binary, and a test that keeps its examples valid.

**Files to modify:** `src/skills/dash-docs/SKILL.md` (replace the stub) · **Test file:** `src/main_test.go` (`TestSkillExamples`)

**Acceptance criteria**
- [ ] Frontmatter: `name: dash-docs` and a description that says when to use the skill.
- [ ] The body is under about 1,000 tokens and covers: the workflow (`docsets -f json` → `search Q -d ID -f md` → `page URL -f md`), format choice, `-offset`, exit codes 3, 4 and 5, "only use returned `load_url`s", the install command, the recommended read-only permissions `Bash(dash-cli docsets:*)`, `Bash(dash-cli search:*)` and `Bash(dash-cli page:*)` (narrowed in A-102).
- [ ] Every example passes `-f`.
- [ ] `TestSkillExamples`: each `dash-cli …` line in the ` ```sh ` blocks is split with `strings.Fields` and passed to `parseCommandLine` with a fresh FlagSet and Config; any error fails the test. The test fails if it finds no examples.

**Test design.** Examples must be plain lines (no pipes, quotes or variables) so `strings.Fields` is a correct lexer; the test rejects a line that contains `|`, `"`, `'` or `$`.

### M3 exit

- [ ] `make check` passes with `COVERAGE_MIN := 85`.
- [ ] Every regression script passes (`make regression-report`).
- [ ] The user approves merging `feat/m3-frontends` into `main`.

## 7. M4 — release and live checks

Worktree: `feat-m4-release`.

### T4.1 Release targets, README, migration guide (make; no tests)

**Files to modify:** `Makefile` (`dist`, `publish`), `.github/workflows/release.yml` (create), `README.md`, `docs/migrating-from-dash-mcp-server.md` (create)

**Acceptance criteria**
- [ ] `dist` and `publish` copied from `~/Repos/glinet-cli/main/Makefile`, with `PLATFORMS := darwin/arm64 darwin/amd64 linux/arm64 linux/amd64`. There are no Windows targets, so the `*.zip` globs in glinet's checksum and upload lines are removed.
- [ ] `release.yml` copied from glinet-cli and adapted (binary name, formula `dash-cli.rb`).
- [ ] `make dist` builds four archives and `checksums.txt`.
- [ ] README: what it is, install (Homebrew, release archive with the `xattr` note, `make build`), MCP client config under the key `dash-api`, CLI usage, the skill, exit codes, troubleshooting (`-v`, Dash → Settings → Integration).
- [ ] Migration guide: the config change from `uvx … dash-mcp-server` to `dash-cli mcp`, and every ⚠️ row of design §8.4 in plain words.

**Needs from the user:** a GitHub remote for `dash-cli` and the Homebrew tap, before `publish` can run.

### T4.2 Integration tests against a real Dash

**Task.** A small suite that runs only on request, on the Mac, against the running Dash. `test` writes it; all product code already exists, so the tests are expected to pass on their first run against a healthy Dash. A failure means a product bug for `make`.

**Test file:** `src/integration_test.go` with `//go:build integration` (create) · **Run:** `go test -tags integration ./src -run Integration -count=1 -v`

**Acceptance criteria**
- [ ] The Service is built with `AutoLaunch` and `AutoSetup` off and the real status file, so the suite never changes Dash's settings; when Dash is not running the tests skip with a clear message.
- [ ] `ListDocsets` returns at least one docset.
- [ ] A search for a symbol given by `DASH_IT_QUERY` / `DASH_IT_DOCSET` returns results whose `load_url`s all pass `Check`.
- [ ] `LoadPage` succeeds for every result of that search; the first page contains the query; paging ends with `NextOffset == nil`.
- [ ] `EnableFTS` runs only on a docset whose `full_text_search` is already `"enabled"`; otherwise it skips.
- [ ] An MCP session through the built binary (`mcp.CommandTransport`) returns `structuredContent` that decodes to the same value as the CLI's JSON for the same search.
- [ ] Every `dash-cli` process the suite starts gets `-no-auto-launch` (auto-setup is off by default since T4.4).

**Test design.** The user supplies the query and docset; nothing about the user's docsets is hard-coded or committed.

### T4.3 Manual live checklist (main agent, with the user)

Record each result in the release notes.

| # | Step | Expected |
|---|---|---|
| a | Quit Dash, run `dash-cli docsets` | Dash launches in the background; results in under 15 s |
| b | Turn the API off in Dash Settings, run `dash-cli -auto-setup docsets` | Prefs written (WARN log) to `com.kapeli.dashdoc` only, then results (Q5: Dash picks the write up live) |
| b2 | API still off, run `dash-cli docsets` | No `defaults` call; `open` (no-op, Dash runs); exit 3 after the 15 s poll; the message names Settings → Integration and `-auto-setup` |
| c | Quit Dash, run `dash-cli -no-auto-launch docsets` | Exit 3 in under 1 s; the message names `-no-auto-launch` |
| d | `dash-cli mcp -v` in a client; quit Dash and leave it quit; make a second call within 60 s | Dash relaunches and the call succeeds; the log shows the skipped health check, the `Unavailable`, the re-run and discovery |
| d2 | Quit Dash; `dash-cli page <old load_url>`; then `search` and at once `page <first load_url>`; repeat after 3 relaunches | First: Dash launches, exit 1, stale hint. Then: success every time (the doc server is ready when the first `/search` returns) |
| e | Claude Code: `claude mcp add dash-api -- dash-cli mcp -format markdown`, ask for a symbol | Tools appear as `mcp__dash-api__*`; Markdown results; paging works |
| f | Claude Desktop with the same config | Same as (e); note which result copy it shows and counts (Q8) |
| g | `dash-cli skill > ~/.claude/skills/dash-docs/SKILL.md`, ask Claude Code a docs question | The agent runs `dash-cli … -f md` and reacts to the exit codes |
| h | Install the released archive through Homebrew, run `dash-cli -version` | Runs without a Gatekeeper prompt; the version equals the tag |

#### T4.3 results (2026-11-30, Dash 8.2, macOS 15, with the user)

| # | Result |
|---|---|
| integration (T4.2) | 5/5 pass (query `map_async`, Python 3.15.2 docset); a 4-chunk page paged to the end |
| a | ✅ quit Dash → results in 0.70 s; `open -g -j` then about 600 ms of polling |
| b | ✅ (run before T4.4, auto-setup then on by default) pref written, picked up live in 0.40 s (Q5). It also wrote `com.kapeli.dash-setapp` on a Mac without Setapp, which led to T4.4 and T4.4c |
| b2 | ✅ (after T4.4c) API off, no flag: no `defaults` call, `open` no-op, exit 3 after the 15 s poll with the `-auto-setup` hint; one `poll_start` and one `poll` log line. The first b2 run (v7.4) showed a stale Setapp `YES` hiding the off pref |
| c | ✅ Dash quit, `-no-auto-launch`: exit 3 in 0.06 s, nothing launched |
| d | ✅ MCP session: second call 55 s after the first; `health_cached` → refused → `rerun` → `open` → poll; success in 0.67 s |
| d2 | ✅ 3 relaunches: old `load_url` exit 1 with the stale hint each time (doc server port changed every launch); search then page at once succeeded each time |
| e | ✅ Claude Code, `claude mcp add dash-api -- <bin> mcp -format markdown`: 3 tool calls, correct Markdown answer; paging not triggered (single-chunk page) |
| f | ✅ Claude Desktop with the JSON config (absolute command path): tools load, list → search → page, correct answer. Q8 (which copy is shown) not checked |
| g | skipped by the user |
| h | deferred until a GitHub remote and the tap exist |

### T4.4 Auto-setup is opt-in (design v7.4, §6.1)

The user decided during T4.3 b that dash-cli must not change Dash's settings without consent. Two tasks, in order.

#### T4.4a Discovery: read always, write only with AutoSetup

**Files to modify:** `src/internal/dash/resolver.go` · **Tests:** `src/internal/dash/resolver_test.go` (existing discovery tests; adapt the ones that assert "AutoSetup off → no `defaults` call")

**Acceptance criteria**
- [ ] The `defaults read` of both bundles runs in every discovery cycle, whatever `AutoSetup` is. `defaults write` runs only with `AutoSetup`.
- [ ] `AutoSetup` off and at least one bundle's read exits 0 with an off value (anything `prefEnabled` rejects), and no bundle reads enabled: the cycle ends at once with `Unavailable`, `HintEnableDash`, message exactly "Dash API is off in Dash's settings: enable Settings → Integration in Dash, or rerun with -auto-setup to let dash-cli turn it on.", the latch tripped, and no `open` call (even with `AutoLaunch`).
- [ ] `AutoSetup` off and both reads fail (key missing): no write; the cycle goes on to launch exactly as before (poll, latch, messages).
- [ ] `AutoSetup` on, no bundle enabled: `defaults write` goes only to the bundles whose read exited 0; when neither did, to both, in `bundleIDs` order. The WARN log is unchanged.
- [ ] Messages: the case "no launch, AutoLaunch off" no longer names `-no-auto-setup` (the flag is gone): with `AutoLaunch` off and nothing written it is "Dash API not found, and -no-auto-launch is set: start Dash." whatever `AutoSetup` is. The "both flags" message is removed. Other messages are unchanged.
- [ ] Runner `*dashapi.Error` and ctx rules are unchanged (a `*dashapi.Error` from a read ends the cycle unchanged, no latch).

#### T4.4b Flags, MCP hint, docs

**Files to modify:** `src/internal/config/config.go`, `src/cmd/service.go`, `src/cmd/mcp/mcp.go`, `src/main.go` (usage), `src/testdata/script/*.txtar`, `src/integration_test.go`, `README.md`, `docs/migrating-from-dash-mcp-server.md`, `src/skills/dash-docs/SKILL.md` · **Tests:** `src/internal/config/config_test.go`, `src/cmd/service_test.go`, `src/cmd/mcp/mcp_test.go`, `src/main_test.go`, the txtar scripts

**Acceptance criteria**
- [ ] `Config.NoAutoSetup` and `-no-auto-setup` are removed; `Config.AutoSetup` with `-auto-setup` (default false, usage "let dash-cli turn on Dash's API in its preferences") is added. Passing `-no-auto-setup` is now a usage error (exit 2), like any unknown flag. No environment variable.
- [ ] `newOptions`: `AutoSetup = cfg.AutoSetup`. `mcp`: `ReadOnly = !cfg.AutoSetup || cfg.APIURL != ""`.
- [ ] `printUsage` lists `-auto-setup` in place of `-no-auto-setup`; `TestPrintUsageAlignsSummaries` and `help.txtar` still pass.
- [ ] Every txtar, test and the integration suite that passed `-no-auto-setup` drops it (or passes `-auto-setup` where a test needs the write). One txtar case: a fake Runner is not available end to end, so the opt-in default is covered by `service_test.go` / `mcp_test.go` asserting `AutoSetup == false` and `ReadOnly == true` without flags.
- [ ] README: the flags table, the intro ("When Dash's API is off, dash-cli tells you; with `-auto-setup` it turns it on"), troubleshooting. Migration guide: a ⚠️ section for the new §8.4 row "Dash API off in settings" (Python wrote the pref silently; dash-cli asks you to enable it or to pass `-auto-setup`), and the `-no-auto-setup` mentions removed. SKILL.md: one line, "Never pass `-auto-setup` unless the user asks for it: it changes Dash's settings." Body stays under the 4000-byte limit.

#### T4.4c Setapp handling as Python, no reads without -auto-setup (design v7.5)

The user chose Python's Setapp logic, without its stray write, after T4.3 b2 showed a stale `com.kapeli.dash-setapp` `YES` (written by T4.3 b) hiding an off pref.

**Files to modify:** `src/internal/dash/service.go` (`Options.SetappApps`), `src/internal/dash/resolver.go`, `src/cmd/service.go`, design-matching docs if wording changes (README troubleshooting, migration guide section on the API being off) · **Tests:** `src/internal/dash/resolver_test.go` and the other dash tests T4.4a touched, `src/cmd/service_test.go`

**Acceptance criteria**
- [ ] `Options.SetappApps []string`: the paths where the Setapp Dash app may be; Setapp Dash counts as installed when `os.Stat` of any of them succeeds. `nil` (or only `""`) means not installed. `cmd.newOptions` sets `/Applications/Setapp/Dash.app` (admin accounts) and `$HOME/Applications/Setapp/Dash.app` (standard accounts; dropped when the home directory is unknown).
- [ ] `AutoSetup` off: no `defaults` call of any kind in a discovery cycle. The fast-fail "API is off in Dash's settings" path (T4.4a) is removed.
- [ ] `AutoSetup` off: the "launched but did not answer within 15s." message and the "-no-auto-launch is set: start Dash." message both end with " If Dash's API is off, -auto-setup lets dash-cli turn it on." The open-failed message is unchanged.
- [ ] `AutoSetup` on: reads go to `com.kapeli.dashdoc`, then to `com.kapeli.dash-setapp` only when Setapp Dash is installed. Then writes go to each read bundle whose read is not enabled, in the same order (an enabled pref in one bundle does not skip the other's write). With Setapp not installed, no `com.kapeli.dash-setapp` call of any kind. WARN log when any write succeeded, unchanged otherwise.
- [ ] Launch unchanged: `open` dashdoc, then setapp.
- [ ] The poll logs one Debug step `poll_start` and one `poll` with the result; the probes inside the poll log nothing (the probes outside it still log as before).
- [ ] Runner `*dashapi.Error` and ctx rules unchanged.

### M4 exit

- [ ] Integration tests pass; the checklist is complete.
- [ ] The user approves the merge and the release.

## 8. Risks to watch

| Risk | Where it shows | What to do |
|---|---|---|
| The spike contradicts a design assumption (page prefix, SDK pass-through, health shape) | T0.3 | Stop; update the design; `check` reviews; then continue |
| SDK names in this plan are wrong for v1.8.x | T0.3 step 14, T3.1 | Fix the plan text before M3 |
| Coverage below 85% at the first `make check` | T0.2e | Check whether code run through testscript is counted (glinet-cli reaches 85% with the same harness). Add unit tests for what isn't. The floor is not lowered |
| synctest and the in-memory transport don't mix (goroutines outside the bubble) | T0.4a, T2.1a | Create the transport inside the bubble; if still blocked, run those cases with real short timeouts and note it |
| A task grows past about 30 minutes | T1.2, T1.5, T3.2, T3.5 | Split along its files or its criteria groups; keep the order |
| html-to-markdown output differs from expectations on real Dash pages | T1.3b, T4.2 | Goldens come from T0.3 page fixtures, so differences show in M1, not M4 |

## 9. Review log

### v1 → v2 (`check` review of the task split)

Verdict was NEEDS WORK. All findings applied:

- **Tests could reach the real Dash.** T3.3 now tests the option rules on a pure `newOptions` function, and no test may run an action without an API URL. T4.2 starts every `dash-cli` process with both opt-out flags.
- **A parity criterion that could never pass.** T3.2 now allows exactly the two new parameters, `format` and `offset`.
- **Contracts that disagreed.** `get` takes a raw query and returns only the body of a 200; `probe` and `withDash` have their final signatures from T2.1a; tests may not call `probe` or `discover`.
- **Logging had no owner.** T2.1a and T2.1b now have log criteria, `cmd.NewLogger` is in the contracts, and `cmd/mcp` passes the logger on.
- **Criteria that contradicted glinet-cli's code:** what `--` does in `ParseArgs`; `main`'s exit and stderr line moved to where a subprocess exists; "no command" prints no error line.
- **Missing criteria added:** `Printable` on search results, block-element anchors, hints on `Unavailable` and `Timeout`, the 403 without trial text, the fuzz host/port invariant, the list envelope, `load_url` and `identifier` echoed on failure, hint texts, extra-argument parse rows.
- **Fixtures:** the synthetic fixtures are listed in T0.3 step 12; the redirect test uses a real `Location` header; the generated page has section ids.
- **Task size:** T0.4, T2.1b and T3.4 were each split in two.
- **Small ones:** dependency timing, golden ownership, the `io` parameter name, the `*.zip` globs, the coverage floor stays at 85%.

### v2 → v2.1 (M0 spike, T0.3)
- Pages come from Dash's doc server on the `load_url`'s own port (design v7.3, §7.1 and §10.2). Changed: C3 `Page(ctx, target)`, T1.4a `Check` returns the target, T1.2 `page.go` and T2.2 `load_page.go` criteria, T4.3 (d).
- New hint `HintFTSUnsupported` for `enable_fts` on an unsupported docset (Q10), added in T1.2.
- `search.go` clips to `MaxResults`, since Dash sends one more.
- `check` review of the v7.3 changes, applied: `Client.do` is the one sender (T1.1); a page dial error is `Failed` and the T2.1d re-run keys on `Unavailable`; `Check` normalizes the host and range-checks the port (T1.4a); `errors.go` and `errors_test.go` added to T1.2; `health_not_ok` fixture; the fake replaces `{{DASH_ADDR}}` and takes several ports (C9, T0.4a); `cmpenv` in T3.5; T4.3 rows b, d, d2.

### v2.1 → v2.2 (T4.3 b, user decision)

- T4.4c (v7.5): the user chose Python's Setapp logic without stray writes. No `defaults` call without `-auto-setup`; with it, Setapp only when installed (in `/Applications/Setapp` or `~/Applications/Setapp`), and the write decided per bundle so an enabled pref in one edition cannot hide an off pref in the other. C5 gains `Options.SetappApps`.
- The user decided dash-cli must not change Dash's settings without consent: auto-setup became opt-in (`-auto-setup`; design v7.4 §6.1). Added T4.4a/b; T4.2 and T4.3 rows b, b2, c updated; C8 renamed the field. The write now goes only to bundles whose key exists, which removes the stray `com.kapeli.dash-setapp` entry T4.3 b left.
