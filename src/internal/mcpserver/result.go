package mcpserver

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"runtime/debug"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/render"
)

// msgInternal is the error text of a panicked call. The panic value goes
// only to the log since it may carry internal detail.
const msgInternal = "internal error"

// maxArguments caps the wire arguments in bytes; no real call comes near it.
const maxArguments = 64 << 10

// withError constrains the Out types: WithError returns a copy carrying the
// error, so a failure keeps the full shape.
type withError[O any] interface{ WithError(*dashapi.Error) O }

// handle builds the tool handler for call (design §8.3). The result has one
// text block in the resolved format, structuredContent equal to
// render.JSON(out), and IsError exactly when call failed. A bad argument or
// format fails before call runs, with the zero O carrying the error.
// context.Canceled is returned as a Go error. A panic becomes a generic error
// result and is logged with its stack.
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

// decode parses the wire arguments with encoding/json/v2, once for format and
// once into In. Missing or null means {}. Oversized input fails before
// parsing. Member names match exactly (no case folding), repeated names and
// invalid UTF-8 fail, and unknown names are ignored. On failure the returned
// format is the one to render the error in: JSON if the arguments or format
// are bad, otherwise the resolved format.
func decode[In any](args json.RawMessage, def render.Format) (In, render.Format, *dashapi.Error) {
	var in In
	if len(args) > maxArguments {
		return in, render.FormatJSON, &dashapi.Error{Kind: dashapi.InvalidInput, Msg: "Invalid arguments: larger than 64 KiB."}
	}
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	var f struct {
		Format string `json:"format"`
	}
	if err := jsonv2.Unmarshal(args, &f); err != nil {
		return in, render.FormatJSON, argumentError(err)
	}
	format, set, err := render.ParseFormat(f.Format)
	if err != nil {
		return in, render.FormatJSON, &dashapi.Error{Kind: dashapi.InvalidInput, Msg: fmt.Sprintf("Invalid format %q: use json, markdown or md.", dashapi.Printable(f.Format))}
	}
	if !set {
		format = def
	}
	if err := jsonv2.Unmarshal(args, &in); err != nil {
		var zero In // in may be partly filled
		return zero, format, argumentError(err)
	}
	return in, format, nil
}

// argumentError turns a decode failure into InvalidInput, phrased in JSON
// terms rather than Go's. A type mismatch names the member and both types;
// other failures carry the decoder's text.
func argumentError(err error) *dashapi.Error {
	msg := "Invalid arguments: " + dashapi.Printable(err.Error()) + "."
	var se *jsonv2.SemanticError
	if errors.As(err, &se) {
		if got := jsonKind(se); got != "" {
			if se.JSONPointer == "" {
				msg = "Arguments must be a JSON object."
			} else {
				field := strings.TrimPrefix(string(se.JSONPointer), "/")
				msg = fmt.Sprintf("Invalid argument %q: got %s, want %s.", dashapi.Printable(field), dashapi.Printable(got), jsonType(se.GoType))
			}
		}
	}
	return &dashapi.Error{Kind: dashapi.InvalidInput, Msg: msg, Err: err}
}

// jsonKind names the undecodable JSON value as v1's
// UnmarshalTypeError.Value did, e.g. "number 1.5". It returns "" for an
// unknown kind.
func jsonKind(se *jsonv2.SemanticError) string {
	switch se.JSONKind {
	case jsontext.KindString:
		return "string"
	case jsontext.KindNumber:
		if len(se.JSONValue) > 0 {
			return "number " + string(se.JSONValue)
		}
		return "number"
	case jsontext.KindTrue, jsontext.KindFalse:
		return "bool"
	case jsontext.KindBeginObject:
		return "object"
	case jsontext.KindBeginArray:
		return "array"
	default:
		return ""
	}
}

// jsonType names the JSON type t decodes from. It covers only the kinds the
// In fields use.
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

// failure is the result for an error with no Out of its own: the zero O
// carrying e.
func failure[O withError[O]](e *dashapi.Error, f render.Format) *mcp.CallToolResult {
	var zero O
	return result(zero.WithError(e), e, f)
}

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
