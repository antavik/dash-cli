package cmd

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/render"
)

// bufIO returns an IO over fresh buffers and the two output buffers.
func bufIO() (IO, *bytes.Buffer, *bytes.Buffer) {
	var out, errOut bytes.Buffer
	return IO{In: bytes.NewReader(nil), Out: &out, Err: &errOut}, &out, &errOut
}

func TestEmitWritesResult(t *testing.T) {
	ok := dash.FTSResult{Result: true, Identifier: "go"}
	tests := []struct {
		name   string
		format render.Format
		out    any
		want   string
	}{
		{"json", render.FormatJSON, ok, render.JSON(ok) + "\n"},
		{"markdown", render.FormatMarkdown, ok, render.Markdown(ok, nil) + "\n"},
		{"json docsets", render.FormatJSON, dash.DocsetResults{Docsets: []dashapi.Docset{}, Total: 0},
			render.JSON(dash.DocsetResults{Docsets: []dashapi.Docset{}, Total: 0}) + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdio, out, _ := bufIO()
			if err := Emit(stdio, tt.format, tt.out, nil); err != nil {
				t.Fatalf("Emit() error = %v, want nil", err)
			}
			if got := out.String(); got != tt.want {
				t.Errorf("Emit() wrote %q, want %q", got, tt.want)
			}
		})
	}
}

// An expected failure still prints its error result on stdout, and Emit hands
// the same error back so main can pick the exit code.
func TestEmitWritesErrorResult(t *testing.T) {
	de := &dashapi.Error{Kind: dashapi.InvalidInput, Msg: "query must not be empty", Hint: dashapi.HintListDocsets}
	failed := dash.SearchResults{}.WithError(de)
	tests := []struct {
		name   string
		format render.Format
		want   string
	}{
		{"json", render.FormatJSON, render.JSON(failed) + "\n"},
		{"markdown", render.FormatMarkdown, render.Markdown(failed, de) + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdio, out, _ := bufIO()
			err := Emit(stdio, tt.format, failed, de)
			if got, ok := errors.AsType[*dashapi.Error](err); !ok || got != de {
				t.Errorf("Emit() error = %v, want the same *dashapi.Error %p", err, de)
			}
			if got := out.String(); got != tt.want {
				t.Errorf("Emit() wrote %q, want %q", got, tt.want)
			}
		})
	}
}

// An interrupted operation prints nothing: main exits 130 with stdout empty.
func TestEmitCanceledWritesNothing(t *testing.T) {
	for _, f := range []render.Format{render.FormatJSON, render.FormatMarkdown} {
		t.Run(f.String(), func(t *testing.T) {
			stdio, out, _ := bufIO()
			err := Emit(stdio, f, dash.DocsetResults{}, context.Canceled)
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Emit() error = %v, want context.Canceled", err)
			}
			if out.Len() != 0 {
				t.Errorf("Emit() wrote %q, want nothing", out.String())
			}
		})
	}
}

// failWriter fails every write.
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errWrite }

var errWrite = errors.New("stdout closed")

// A failed write is returned only when the operation succeeded; otherwise
// the operation's error wins, so the exit code follows the operation.
func TestEmitWriteFailure(t *testing.T) {
	opErr := &dashapi.Error{Kind: dashapi.Unavailable, Msg: "Dash API not found."}
	tests := []struct {
		name  string
		opErr error
		want  error
	}{
		{"operation ok", nil, errWrite},
		{"operation failed", opErr, opErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdio := IO{In: bytes.NewReader(nil), Out: failWriter{}, Err: &bytes.Buffer{}}
			if err := Emit(stdio, render.FormatJSON, dash.FTSResult{}, tt.opErr); !errors.Is(err, tt.want) {
				t.Errorf("Emit() error = %v, want %v", err, tt.want)
			}
		})
	}
}
