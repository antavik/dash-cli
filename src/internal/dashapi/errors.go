// Package dashapi is a client for Dash's local HTTP API. client.go holds the
// transport. Every other file covers one endpoint and is named after its
// path, e.g. docsets_list.go for GET /docsets/list; errors.go holds the error
// model shared by all of them.
package dashapi

// Kind classifies an Error and decides the process exit code. The zero value
// is not a valid kind.
type Kind int

// The five error kinds (design §7.2).
const (
	InvalidInput Kind = iota + 1
	Unavailable
	TrialExpired
	Timeout
	Failed
)

// ExitCode returns the exit code for k. Unknown kinds exit like Failed.
func (k Kind) ExitCode() int {
	switch k {
	case InvalidInput:
		return 2
	case Unavailable:
		return 3
	case TrialExpired:
		return 4
	case Timeout:
		return 5
	default:
		return 1
	}
}

// Hints tell the caller what to do next. They are set where the error is
// created; facts about the situation go in Error.Msg.
const (
	HintUseSearchURL   = "Use a load_url returned by a search (`search_documentation` / `dash-cli search`)."
	HintEnableDash     = "Enable Dash → Settings → Integration (restart Dash if just enabled). Is Dash installed? Run with `-v` to see discovery steps."
	HintSetAPIURL      = "Set -api-url / DASH_API_URL to a reachable Dash API."
	HintTrialExpired   = "Dash trial expired; purchase at kapeli.com/dash. Do not retry."
	HintRetry          = "Dash may be busy or indexing; retry."
	HintListDocsets    = "List installed docsets (`list_installed_docsets` / `dash-cli docsets`) and use the exact identifier."
	HintSelectDocsets  = "Pass valid docset identifiers, or enable snippet search (`search_snippets=true` / omit `-no-snippets`)."
	HintInstallDocsets = "Ask the user to install docsets in Dash → Settings → Downloads."
	HintStaleURL       = "The load_url is stale; search again."
	HintFTSUnsupported = "This docset does not support full-text search; its `full_text_search` is \"not supported\"."
)

// Error is the only error type the client returns, apart from the caller's
// context.Canceled.
type Error struct {
	Kind Kind
	Msg  string
	Hint string
	Err  error
}

// Error returns Msg only; the hint and the cause stay out of it.
func (e *Error) Error() string { return e.Msg }

// Unwrap returns the underlying cause, if any.
func (e *Error) Unwrap() error { return e.Err }

// Text returns Msg, plus " " + Hint when Hint is set. This is the value of
// the Error field of the dash Out types.
func (e *Error) Text() string {
	if e.Hint == "" {
		return e.Msg
	}
	return e.Msg + " " + e.Hint
}
