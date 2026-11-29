// Package render turns the dash Out types into the text both front ends
// print: compact JSON or Markdown (design §8.5). format.go holds the format
// parser, the JSON encoder, the Markdown dispatcher and the helpers every
// Markdown file shares; each other file renders one Out type. The package is
// pure: no I/O and no globals.
package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/antavik/dash-cli/src/internal/dash"
)

// Format is an output format. The zero value is FormatJSON.
type Format int

// The two output formats.
const (
	FormatJSON Format = iota
	FormatMarkdown
)

// String returns the canonical name of f.
func (f Format) String() string {
	switch f {
	case FormatJSON:
		return "json"
	case FormatMarkdown:
		return "markdown"
	default:
		return fmt.Sprintf("Format(%d)", int(f))
	}
}

// ParseFormat parses a format name: json, markdown or md, case-insensitive.
// An empty s is not an error: it returns set == false, and the caller falls
// back to its default.
func ParseFormat(s string) (f Format, set bool, err error) {
	switch strings.ToLower(s) {
	case "":
		return FormatJSON, false, nil
	case "json":
		return FormatJSON, true, nil
	case "markdown", "md":
		return FormatMarkdown, true, nil
	default:
		return FormatJSON, false, fmt.Errorf("invalid format %q: want json, markdown or md", s)
	}
}

// JSON returns out as compact JSON with HTML escaping off and no trailing
// newline. The Out types always encode; a value that does not gets a fixed
// error object instead.
func JSON(out any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return `{"error":"internal error: the result could not be encoded"}`
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
}

// Markdown renders out, one of the four dash Out types, as Markdown with no
// trailing newline of its own. When err is
// non-nil, or out carries an error, it renders the error block instead.
// Any other type falls back to JSON(out).
func Markdown(out any, err error) string {
	if err != nil {
		return errorBlock(err)
	}
	switch o := out.(type) {
	case dash.DocsetResults:
		return docsets(o)
	case dash.SearchResults:
		return search(o)
	case dash.DocumentationPage:
		return page(o)
	case dash.FTSResult:
		return fts(o)
	default:
		return JSON(out)
	}
}

// single makes s safe for a one-line Markdown context: line breaks collapse
// as in oneLine, and backslashes, backticks and the characters that open
// emphasis, links or raw HTML (* _ [ ] < >) are backslash-escaped, so the
// value can neither open a code span, emphasis, a link or an HTML tag nor
// eat the next character. CommonMark allows a backslash before any ASCII
// punctuation, so the escapes render as the literal characters.
func single(s string) string {
	s = oneLine(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\\', '`', '*', '_', '[', ']', '<', '>':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// oneLine collapses every run of line breaks in s to one space and leaves
// everything else as is. The error block uses it on Msg and Hint, whose
// backticks are inline code on purpose.
func oneLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inBreak := false
	for _, r := range s {
		if r == '\n' || r == '\r' {
			if !inBreak {
				b.WriteByte(' ')
				inBreak = true
			}
			continue
		}
		inBreak = false
		b.WriteRune(r)
	}
	return b.String()
}

// code returns s as one inline code span whose content, as CommonMark reads
// it, is byte-equal to s: the fence is one backtick longer than the longest
// run in s, and a space pads each side when s starts or ends with a backtick
// or would otherwise lose a space of its own to the stripping rule.
func code(s string) string {
	longest, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	pad := ""
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") ||
		(len(s) >= 2 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.Trim(s, " ") != "") {
		pad = " "
	}
	return fence + pad + s + pad + fence
}

// fields joins the non-empty label: value pairs with " · ", each value
// through single. kv alternates labels and values.
func fields(kv ...string) string {
	parts := make([]string, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			continue
		}
		parts = append(parts, kv[i]+": "+single(kv[i+1]))
	}
	return strings.Join(parts, " · ")
}

// header returns the list header: "N results" ("1 result"), plus
// " (truncated)".
func header(n int, truncated bool) string {
	h := fmt.Sprintf("%d results", n)
	if n == 1 {
		h = "1 result"
	}
	if truncated {
		h += " (truncated)"
	}
	return h
}

// deref returns *p, or "" for nil.
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
