package dashapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Client struct {
	base url.URL
	hc   *http.Client
}

func NewTransport() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	return tr
}

// New returns a client for the Dash API at base, e.g. http://127.0.0.1:50001;
// only its scheme and host are used. A nil rt means NewTransport(). Whatever
// rt is, redirects are never followed.
func New(base url.URL, rt http.RoundTripper) *Client {
	if rt == nil {
		rt = NewTransport()
	}
	return &Client{
		base: base,
		hc: &http.Client{
			Transport: rt,
			// The target would be chosen by Dash or by a process on its stale
			// port, so a 3xx is a Failed.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// get sends GET base+path?rawQuery through do.
func (c *Client) get(ctx context.Context, op, path, rawQuery string, limit int64) ([]byte, error) {
	return c.do(ctx, op, url.URL{Scheme: c.base.Scheme, Host: c.base.Host, Path: path, RawQuery: rawQuery}, limit)
}

// do is the only sender. It returns the body of a 200 within limit bytes;
// anything else is a classify *Error, or the caller's context.Canceled as is.
func (c *Client) do(ctx context.Context, op string, u url.URL, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, classify(op, 0, nil, err)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, transportError(ctx, op, err)
	}
	defer resp.Body.Close()

	body, err := readBody(resp, limit)
	if err != nil {
		return nil, transportError(ctx, op, err)
	}
	if int64(len(body)) > limit {
		return nil, &Error{Kind: Failed, Msg: fmt.Sprintf("Dash %s response from %s is over %d bytes.", op, Printable(u.Redacted()), limit)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, classify(op, resp.StatusCode, body, nil)
	}
	return body, nil
}

// readBody reads at most limit+1 bytes, so the caller can detect a body over
// limit. A Content-Length that fits presizes the buffer, since io.ReadAll's
// regrowth allocates about twice the body; a Content-Length that lies small
// still cannot get more than limit+1 bytes through.
func readBody(resp *http.Response, limit int64) ([]byte, error) {
	r := io.LimitReader(resp.Body, limit+1)
	if resp.ContentLength <= 0 || resp.ContentLength > limit {
		return io.ReadAll(r)
	}
	var buf bytes.Buffer
	buf.Grow(int(resp.ContentLength) + bytes.MinRead)
	_, err := buf.ReadFrom(r)
	return buf.Bytes(), err
}

// transportError maps a send or body-read error. Cancellation is returned as
// is; a deadline counts as Timeout even when the transport words it otherwise.
func transportError(ctx context.Context, op string, err error) error {
	switch ctxErr := ctx.Err(); {
	case errors.Is(ctxErr, context.Canceled):
		return ctxErr
	case ctxErr != nil && !errors.Is(err, ctxErr):
		err = fmt.Errorf("%w: %w", ctxErr, err)
	}
	return classify(op, 0, nil, err)
}

// maxExcerpt caps how much of an unexpected body goes into an error message.
const maxExcerpt = 512

// classify is the only place that matches status codes or body text (design
// §7.2). op picks the row, as a status means different things per endpoint;
// op-specific rows win over general ones. err is a transport error (status 0)
// or a decode error on a 200.
func classify(op string, status int, body []byte, err error) *Error {
	if err != nil {
		return classifyErr(op, status, body, err)
	}
	text := string(body)

	switch {
	case op == "search" && status == http.StatusBadRequest &&
		strings.Contains(text, "Docset with identifier") && strings.Contains(text, "not found"):
		return &Error{Kind: Failed, Msg: "Invalid docset identifier.", Hint: HintListDocsets}
	case op == "search" && status == http.StatusBadRequest && strings.Contains(text, "No docsets found"):
		return &Error{Kind: Failed, Msg: "No valid docsets found for the search.", Hint: HintSelectDocsets}
	case op == "enable_fts" && status == http.StatusBadRequest && strings.Contains(text, "not supported"):
		return &Error{Kind: Failed, Msg: "Full-text search is not supported for this docset.", Hint: HintFTSUnsupported}
	case op == "enable_fts" && status == http.StatusBadRequest:
		return &Error{Kind: Failed, Msg: fmt.Sprintf("Dash rejected the docset identifier: HTTP %d: %s", status, excerpt(body)), Hint: HintListDocsets}
	case op == "enable_fts" && status == http.StatusNotFound && strings.Contains(text, "Docset not found"):
		return &Error{Kind: Failed, Msg: "Docset not found.", Hint: HintListDocsets}
	case op == "docsets_list" && status == http.StatusNotFound && strings.Contains(text, "No docsets installed"):
		return &Error{Kind: Failed, Msg: "No docsets installed.", Hint: HintInstallDocsets}
	case op == "page" && status == http.StatusNotFound:
		return &Error{Kind: Failed, Msg: "Documentation page not found (HTTP 404).", Hint: HintStaleURL}
	case op == "page" && status == http.StatusNotImplemented:
		return &Error{Kind: Failed, Msg: "The load_url names the Dash API port, not the documentation server (HTTP 501).", Hint: HintUseSearchURL}
	case status == http.StatusForbidden && strings.Contains(text, "trial expiration"):
		return &Error{Kind: TrialExpired, Msg: "Dash API access is blocked: the Dash trial has expired.", Hint: HintTrialExpired}
	}
	return &Error{Kind: Failed, Msg: fmt.Sprintf("Dash %s request failed: HTTP %d: %s", op, status, excerpt(body))}
}

// classifyErr maps a transport error or a decode error.
func classifyErr(op string, status int, body []byte, err error) *Error {
	where, cause := "", err
	var ue *url.Error
	if errors.As(err, &ue) {
		where, cause = " to "+Printable(ue.URL), ue.Err
	}
	causeText := Printable(cause.Error())

	var oe *net.OpError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return &Error{Kind: Timeout, Msg: fmt.Sprintf("Dash %s request%s timed out.", op, where), Hint: HintRetry, Err: err}
	case errors.As(err, &oe) && oe.Op == "dial" && op == "page":
		return &Error{Kind: Failed, Msg: fmt.Sprintf("Documentation server not reachable: request%s: %s", where, causeText), Hint: HintStaleURL, Err: err}
	case errors.As(err, &oe) && oe.Op == "dial":
		return &Error{Kind: Unavailable, Msg: fmt.Sprintf("Dash API not reachable: request%s: %s", where, causeText), Hint: HintEnableDash, Err: err}
	case status == http.StatusOK:
		return &Error{Kind: Failed, Msg: fmt.Sprintf("Dash %s returned a response that could not be decoded: %s: %s", op, causeText, excerpt(body)), Err: err}
	}
	return &Error{Kind: Failed, Msg: fmt.Sprintf("Dash %s request%s failed: %s", op, where, causeText), Err: err}
}

func excerpt(body []byte) string {
	if len(body) > maxExcerpt {
		body = body[:maxExcerpt]
	}
	return Printable(strings.TrimSpace(string(body)))
}

// Printable makes text from Dash safe to show a human or hand to an agent:
//   - control runes (C0 and C1, except '\n' and '\t') and bidi controls
//     become '?', so text cannot inject terminal escapes or reorder itself;
//   - U+2028 and U+2029 become ' ';
//   - every other rune IsUnprintable reports is deleted, so it cannot hide text;
//   - runs of variation selectors and joiners are cut short (see repeats), so
//     they cannot encode hidden data, while emoji and Indic text keep theirs;
//   - invalid UTF-8 becomes U+FFFD.
//
// Runs are judged on the output, so deleted runes between two selectors do
// not keep them apart. Everything else, including CJK, emoji and U+3000, is
// kept. Unchanged input is returned without allocating.
func Printable(s string) string {
	i := firstChange(s)
	if i < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(s[:i])
	prev, _ := utf8.DecodeLastRuneInString(s[:i]) // last rune written
	for _, r := range s[i:] {
		// range yields RuneError per invalid byte; WriteRune writes U+FFFD.
		switch {
		case r == '\n', r == '\t':
		case r == 0x2028, r == 0x2029:
			r = ' '
		case unicode.IsControl(r), isBidiControl(r):
			r = '?'
		case IsUnprintable(r), repeats(prev, r):
			continue
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

// firstChange returns the offset of the first rune Printable would change, or -1.
func firstChange(s string) int {
	var prev rune
	for i := 0; i < len(s); {
		if c := s[i]; c < utf8.RuneSelf {
			if (c < 0x20 && c != '\n' && c != '\t') || c == 0x7f {
				return i
			}
			prev = rune(c)
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && size == 1) || IsUnprintable(r) || repeats(prev, r) {
			return i
		}
		prev = r
		i += size
	}
	return -1
}

// repeats reports whether r continues a run Printable cuts short: a selector
// or joiner after a joiner, or a selector after a selector. Valid text has a
// visible base after a joiner and at most one selector per base; only a
// joiner may follow a selector (❤️‍🔥 is U+2764 U+FE0F U+200D U+1F525).
func repeats(prev, r rune) bool {
	switch {
	case isJoiner(prev):
		return isJoiner(r) || isVariationSelector(r)
	case isVariationSelector(prev):
		return isVariationSelector(r)
	}
	return false
}

// isVariationSelector reports whether r is an invisible mark that modifies the
// rune before it: a variation selector, the combining grapheme joiner or a
// Mongolian free variation selector.
func isVariationSelector(r rune) bool {
	return (r >= 0xfe00 && r <= 0xfe0f) || r == 0x034f || (r >= 0x180b && r <= 0x180f)
}

func isJoiner(r rune) bool { return r == 0x200c || r == 0x200d }

// IsUnprintable reports whether r is invisible or control text: a control
// rune ('\n' and '\t' included), a format character (Cf) other than the
// joiners, a line or paragraph separator, a supplement variation selector or
// a Hangul filler. Such runes can drive a terminal or hide text from a human,
// e.g. prompt injection smuggled to an LLM in Unicode tags.
func IsUnprintable(r rune) bool {
	switch {
	case r < utf8.RuneSelf:
		return r < 0x20 || r == 0x7f
	case isJoiner(r):
		return false
	case r == 0x115f, r == 0x1160, r == 0x3164, r == 0xffa0:
		return true
	case r >= 0xe0100 && r <= 0xe01ef:
		return true
	}
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
}

// isBidiControl reports whether r is a bidi embedding, override, isolate or mark.
func isBidiControl(r rune) bool {
	switch {
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	case r == 0x200e, r == 0x200f, r == 0x061c:
		return true
	}
	return false
}
