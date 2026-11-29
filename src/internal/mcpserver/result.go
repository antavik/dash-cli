package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"runtime/debug"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/render"
)

// msgInternal is the error text of a call that panicked. The panic value
// goes to the log only: it may carry internal detail.
const msgInternal = "internal error"

// withError is the constraint on every Out type: WithError returns a copy
// carrying the error, so that a failure keeps the full shape.
type withError[O any] interface{ WithError(*dashapi.Error) O }

// handle builds the tool handler for call (design §8.3). It decodes the
// arguments into In, resolves the format, runs call and shapes the result:
// one text block, render.JSON(out) or render.Markdown(out, err), and
// structuredContent equal to render.JSON(out), with IsError set exactly when
// call failed. A bad argument or format fails before call runs, with the
// zero O carrying the error: a bad format renders as JSON, a bad argument
// in the resolved format. context.Canceled is returned
// as a Go error. A panic in call becomes a generic error result, logged with
// its stack.
func handle[In any, O withError[O]](cfg Config, call func(context.Context, In) (O, error)) mcp.ToolHandler {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return func(ctx context.Context, req *mcp.CallToolRequest) (res *mcp.CallToolResult, err error) {
		var tool string
		var args json.RawMessage
		if req != nil && req.Params != nil {
			tool, args = req.Params.Name, req.Params.Arguments
		}
		defer func() {
			if r := recover(); r != nil {
				logger.Error("tool call panicked", "tool", tool, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
				res, err = failure[O](&dashapi.Error{Kind: dashapi.Failed, Msg: msgInternal}, render.FormatJSON), nil
			}
		}()

		in, format, de := decode[In](args, cfg.DefaultFormat)
		if de != nil {
			return failure[O](de, format), nil
		}
		out, err := call(ctx, in)
		if errors.Is(err, context.Canceled) {
			return nil, err
		}
		if err != nil {
			var callErr *dashapi.Error
			if !errors.As(err, &callErr) {
				// Outside the Service's error contract: shape it as Failed.
				callErr = &dashapi.Error{Kind: dashapi.Failed, Msg: "internal error: " + dashapi.Printable(err.Error()), Err: err}
				out = out.WithError(callErr)
			}
			err = callErr
		}
		return result(out, err, format), nil
	}
}

// decode reads the wire arguments: missing or null means {}. It decodes
// them once for format and once into In, ignoring unknown keys, and
// resolves the format against def. On failure the format is the one to
// render the error in: JSON when format itself is bad, else the resolved
// format.
func decode[In any](args json.RawMessage, def render.Format) (In, render.Format, *dashapi.Error) {
	var in In
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	var f struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(args, &f); err != nil {
		return in, render.FormatJSON, argumentError(err)
	}
	format, set, err := render.ParseFormat(f.Format)
	if err != nil {
		return in, render.FormatJSON, &dashapi.Error{Kind: dashapi.InvalidInput, Msg: fmt.Sprintf("Invalid format %q: use json, markdown or md.", dashapi.Printable(f.Format))}
	}
	if !set {
		format = def
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return in, format, argumentError(err)
	}
	return in, format, nil
}

// argumentError turns a decode failure into InvalidInput with a message in
// JSON terms rather than Go's.
func argumentError(err error) *dashapi.Error {
	msg := "Invalid arguments: " + dashapi.Printable(err.Error()) + "."
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		if te.Field == "" {
			msg = "Arguments must be a JSON object."
		} else {
			msg = fmt.Sprintf("Invalid argument %q: got %s, want %s.", dashapi.Printable(te.Field), dashapi.Printable(te.Value), jsonType(te.Type))
		}
	}
	return &dashapi.Error{Kind: dashapi.InvalidInput, Msg: msg, Err: err}
}

// jsonType names the JSON type a Go type decodes from. It covers the kinds
// the In fields have: string, bool and int, or pointers to them.
func jsonType(t reflect.Type) string {
	if t == nil {
		return "a different type"
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int:
		return "integer"
	default:
		return t.String()
	}
}

// failure is the result of a call that failed before or inside call
// without an Out of its own: the zero O with e applied, in format f.
func failure[O withError[O]](e *dashapi.Error, f render.Format) *mcp.CallToolResult {
	var zero O
	return result(zero.WithError(e), e, f)
}

// result builds the envelope for out and err in format f.
func result(out any, err error, f render.Format) *mcp.CallToolResult {
	structured := render.JSON(out)
	text := structured
	if f == render.FormatMarkdown {
		text = render.Markdown(out, err)
	}
	return &mcp.CallToolResult{
		IsError:           err != nil,
		Content:           []mcp.Content{&mcp.TextContent{Text: text}},
		StructuredContent: json.RawMessage(structured),
	}
}
