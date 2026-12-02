// Package render formats the dash Out types as compact JSON or Markdown for
// both front ends (design §8.5). It is pure: no I/O and no globals.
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

// ParseFormat parses json, markdown or md, case-insensitively. An empty s
// returns set == false so the caller can apply its default.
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
// newline. A value that fails to encode yields a fixed error object.
func JSON(out any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return `{"error":"internal error: the result could not be encoded"}`
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
}

// Markdown renders a dash Out type as Markdown with no trailing newline, or
// the error block when err is non-nil or out carries an error. Any other type
// falls back to JSON(out).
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

// single makes s safe for a one-line Markdown context: line breaks
// collapse and \ ` * _ [ ] < > are backslash-escaped, so s cannot open a code
// span, emphasis, link or HTML tag, or eat the next character. CommonMark
// renders a backslash-escaped ASCII punctuation character literally.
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

// oneLine collapses each run of line breaks to one space and changes nothing
// else. The error block uses it because Msg and Hint use backticks as inline
// code on purpose.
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

// code returns s as one inline code span whose CommonMark content is
// byte-equal to s. The fence is one backtick longer than the longest run in s.
// Spaces pad both sides when s starts or ends with a backtick or would
// otherwise lose its own spaces to the stripping rule.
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

// fields joins the non-empty "label: value" pairs of kv with " · ",
// escaping each value with single.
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

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
