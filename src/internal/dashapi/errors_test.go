package dashapi

import (
	"errors"
	"fmt"
	"io"
	"testing"
)

func TestKindExitCode(t *testing.T) {
	tests := []struct {
		name string
		kind Kind
		want int
	}{
		{"InvalidInput", InvalidInput, 2},
		{"Unavailable", Unavailable, 3},
		{"TrialExpired", TrialExpired, 4},
		{"Timeout", Timeout, 5},
		{"Failed", Failed, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.kind.ExitCode(); got != tt.want {
				t.Errorf("%s.ExitCode() = %d, want %d", tt.name, got, tt.want)
			}
		})
	}
}

// The zero Kind is not a valid kind: a zero-valued Error must not pass for
// one of the five real kinds.
func TestKindZeroValueIsNotAValidKind(t *testing.T) {
	for _, k := range []Kind{InvalidInput, Unavailable, TrialExpired, Timeout, Failed} {
		if k == 0 {
			t.Errorf("kind %d is the zero value", k)
		}
	}
}

func TestErrorText(t *testing.T) {
	tests := []struct {
		name string
		err  *Error
		want string
	}{
		{
			name: "no hint",
			err:  &Error{Kind: InvalidInput, Msg: "query must not be blank"},
			want: "query must not be blank",
		},
		{
			name: "with hint",
			err:  &Error{Kind: Failed, Msg: "docset `rubyy` not found.", Hint: HintListDocsets},
			want: "docset `rubyy` not found. " + HintListDocsets,
		},
		{
			name: "hint with wrapped cause does not leak the cause",
			err:  &Error{Kind: Timeout, Msg: "search timed out", Hint: HintRetry, Err: io.ErrUnexpectedEOF},
			want: "search timed out " + HintRetry,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Text(); got != tt.want {
				t.Errorf("Text() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestErrorErrorIsMsgOnly(t *testing.T) {
	e := &Error{Kind: Unavailable, Msg: "Dash API not reachable", Hint: HintEnableDash, Err: io.EOF}
	if got := e.Error(); got != "Dash API not reachable" {
		t.Errorf("Error() = %q, want %q (Msg only, no hint, no cause)", got, "Dash API not reachable")
	}
}

func TestErrorAsThroughWrappedChain(t *testing.T) {
	cause := errors.New("dial tcp 127.0.0.1:1: connection refused")
	orig := &Error{Kind: Unavailable, Msg: "Dash API not reachable", Hint: HintEnableDash, Err: cause}
	wrapped := fmt.Errorf("list docsets: %w", fmt.Errorf("resolve: %w", orig))

	var got *Error
	if !errors.As(wrapped, &got) {
		t.Fatalf("errors.As(%v, *Error) = false, want true", wrapped)
	}
	if got != orig {
		t.Errorf("errors.As found %p, want the original %p", got, orig)
	}
	if got.Kind != Unavailable || got.Kind.ExitCode() != 3 {
		t.Errorf("found Kind %d (exit %d), want Unavailable (exit 3)", got.Kind, got.Kind.ExitCode())
	}
}

func TestErrorUnwrapExposesErr(t *testing.T) {
	cause := errors.New("boom")
	e := &Error{Kind: Failed, Msg: "internal error", Err: cause}

	if got := e.Unwrap(); got != cause { //nolint:errorlint // Unwrap must return the exact cause
		t.Errorf("Unwrap() = %v, want %v", got, cause)
	}
	if !errors.Is(e, cause) {
		t.Error("errors.Is(e, cause) = false, want true")
	}
	if !errors.Is(fmt.Errorf("op: %w", e), cause) {
		t.Error("errors.Is through a wrapped *Error = false, want true")
	}

	bare := &Error{Kind: Failed, Msg: "no cause"}
	if got := bare.Unwrap(); got != nil {
		t.Errorf("Unwrap() without Err = %v, want nil", got)
	}
}

// Hint texts are the ones in design §7.2, verbatim (backticks and arrows are
// part of the text; render.Markdown prints them as is).
func TestHintTexts(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"HintUseSearchURL", HintUseSearchURL,
			"Use a load_url returned by a search (`search_documentation` / `dash-cli search`)."},
		{"HintEnableDash", HintEnableDash,
			"Enable Dash → Settings → Integration (restart Dash if just enabled). Is Dash installed? Run with `-v` to see discovery steps."},
		{"HintSetAPIURL", HintSetAPIURL,
			"Set -api-url / DASH_API_URL to a reachable Dash API."},
		{"HintTrialExpired", HintTrialExpired,
			"Dash trial expired; purchase at kapeli.com/dash. Do not retry."},
		{"HintRetry", HintRetry,
			"Dash may be busy or indexing; retry."},
		{"HintListDocsets", HintListDocsets,
			"List installed docsets (`list_installed_docsets` / `dash-cli docsets`) and use the exact identifier."},
		{"HintSelectDocsets", HintSelectDocsets,
			"Pass valid docset identifiers, or enable snippet search (`search_snippets=true` / omit `-no-snippets`)."},
		{"HintInstallDocsets", HintInstallDocsets,
			"Ask the user to install docsets in Dash → Settings → Downloads."},
		{"HintStaleURL", HintStaleURL,
			"The load_url is stale; search again."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
			}
		})
	}
}
