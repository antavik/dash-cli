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
)

// Client talks to Dash's local HTTP API. It is safe to call from several
// goroutines at once.
type Client struct {
	base url.URL
	hc   *http.Client
}

// NewTransport returns a clone of http.DefaultTransport with no proxy: Dash
// is on loopback, and a proxy from the environment would see every query and
// page. Each call makes a new transport with its own idle connections, so a
// caller that builds several clients should make one and pass it to each New.
func NewTransport() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	return tr
}

// New returns a client for the Dash API at base, e.g. http://127.0.0.1:50001.
// Only the scheme and host of base are used. A nil rt means a new
// NewTransport. rt is always wrapped in the policy client: redirects are
// never followed.
func New(base url.URL, rt http.RoundTripper) *Client {
	if rt == nil {
		rt = NewTransport()
	}
	return &Client{
		base: base,
		hc: &http.Client{
			Transport: rt,
			// A followed redirect would send the request to wherever Dash, or
			// a process on its stale port, points it. A 3xx is a Failed.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// get sends GET base+path?rawQuery and returns the body of a 200. Any other
// outcome is classify's *Error, or the caller's context.Canceled as is.
func (c *Client) get(ctx context.Context, op, path, rawQuery string, limit int64) ([]byte, error) {
	return c.do(ctx, op, url.URL{Scheme: c.base.Scheme, Host: c.base.Host, Path: path, RawQuery: rawQuery}, limit)
}

// do is the only sender. It sends GET u and returns the body of a 200 that
// fits in limit bytes. Any other outcome is classify's *Error, or the
// caller's context.Canceled as is.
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

// readBody reads at most limit+1 bytes of resp.Body, so the caller can tell
// a body over limit. When Content-Length promises a body that fits, the
// buffer is grown once up front: io.ReadAll would regrow it on the way and
// allocate about twice the body. The read still stops at limit+1, so a
// Content-Length that lies small cannot slip a larger body past the limit.
// An unknown, zero or over-limit length keeps io.ReadAll, which beats an
// unsized bytes.Buffer.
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

// transportError maps an error from sending a request or reading its body.
// The caller's cancellation comes back as is. A deadline counts as Timeout
// even when the transport reports it in its own words.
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
// §7.2). op is one of health, docsets_list, enable_fts, search and page; it
// picks the row, because a status means different things per endpoint. Rows
// naming an op win over general rows. err is a transport error (status 0) or
// a decode error on a 200.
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

// excerpt returns the first maxExcerpt bytes of body, through Printable.
func excerpt(body []byte) string {
	if len(body) > maxExcerpt {
		body = body[:maxExcerpt]
	}
	return Printable(strings.TrimSpace(string(body)))
}

// Printable replaces control runes (C0 and C1, except '\n' and '\t') and bidi
// controls in s with '?', so text from Dash cannot inject terminal escapes or
// reorder what the reader sees. Invalid UTF-8 becomes U+FFFD. CJK text, emoji
// (with their joiners and variation selectors) and U+3000 are kept.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || isBidiControl(r) {
			return '?'
		}
		return r
	}, s)
}

// isBidiControl reports whether r is an explicit bidi formatting character:
// the embeddings and overrides, the isolates, and the three marks.
func isBidiControl(r rune) bool {
	switch {
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	case r == 0x200e, r == 0x200f, r == 0x061c:
		return true
	}
	return false
}
