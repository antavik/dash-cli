package dashapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// opRoutes maps each op to the fake's route key and the request path get
// sends for it. The fake serves API routes and pages on one port.
var opRoutes = map[string]struct{ route, path string }{
	"health":       {"GET /health", "/health"},
	"docsets_list": {"GET /docsets/list", "/docsets/list"},
	"enable_fts":   {"GET /docsets/enable_fts", "/docsets/enable_fts"},
	"search":       {"GET /search", "/search"},
	"page":         {"GET /Dash/", "/Dash/abcd/index.html"},
}

// opLimit is the body limit the endpoint files pass for op (design §7.1).
func opLimit(op string) int64 {
	if op == "page" {
		return htmlLimit
	}
	return jsonLimit
}

func TestNewDefaultTransportHasNoProxy(t *testing.T) {
	c := New(mustParseURL(t, "http://127.0.0.1:1"), nil)

	tr, ok := c.hc.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("New(base, nil) transport = %T, want *http.Transport", c.hc.Transport)
	}
	if tr == http.DefaultTransport {
		t.Error("New(base, nil) uses http.DefaultTransport itself, want a clone")
	}
	if tr.Proxy != nil {
		t.Error("New(base, nil) transport Proxy != nil, want nil")
	}
	if def, ok := http.DefaultTransport.(*http.Transport); ok && def.Proxy == nil {
		t.Error("http.DefaultTransport.Proxy was cleared; New must change only its clone")
	}
}

func TestNewUsesInjectedTransport(t *testing.T) {
	tr := dashapitest.NewTransport(t, dashapitest.DefaultHandlers())
	c := New(mustParseURL(t, "http://127.0.0.1:50001"), tr)

	body, err := c.get(t.Context(), "health", "/health", "", jsonLimit)
	if err != nil {
		t.Fatalf("get(health) error = %v, want nil", err)
	}
	if !bytes.Contains(body, []byte(`"status":"ok"`)) {
		t.Errorf("get(health) body = %q, want the health_200 body", body)
	}
	if got := tr.Requests(); len(got) != 1 || got[0].Port != 50001 {
		t.Errorf("transport requests = %+v, want one request to port 50001", got)
	}
}

func TestGetSendsPathAndRawQueryVerbatim(t *testing.T) {
	c, srv := newFakeClient(t, nil)
	const rawQuery = "query=a%20b%2Bc&docset_identifiers=x,y&search_snippets=true&max_results=3"

	if _, err := c.get(t.Context(), "search", "/search", rawQuery, jsonLimit); err != nil {
		t.Fatalf("get(search) error = %v, want nil", err)
	}
	checkOneRequest(t, srv, "/search", rawQuery)
}

func TestDoSendsToTargetNotBase(t *testing.T) {
	c, api := newFakeClient(t, nil)
	docs := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	target := mustParseURL(t, docs.URL+"/Dash/abcd/index.html?x=1&a=2")

	body, err := c.do(t.Context(), "page", target, htmlLimit)
	if err != nil {
		t.Fatalf("do(page) error = %v, want nil", err)
	}
	if len(body) == 0 {
		t.Error("do(page) body is empty, want the page_docset body")
	}
	if got := api.Requests(); len(got) != 0 {
		t.Errorf("base server got %+v, want no requests", got)
	}
	checkOneRequest(t, docs, "/Dash/abcd/index.html", "x=1&a=2")
}

// redirectTransport answers every request to /start with a 302 to /target
// and counts the requests to /target.
type redirectTransport struct{ targetHits atomic.Int32 }

func (rt *redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path == "/target" {
		rt.targetHits.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}")), Request: req}, nil
	}
	loc := *req.URL
	loc.Path = "/target"
	return &http.Response{
		StatusCode: http.StatusFound,
		Header:     http.Header{"Location": {loc.String()}},
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    req,
	}, nil
}

func TestRedirectIsNotFollowed(t *testing.T) {
	t.Run("real socket", func(t *testing.T) {
		var targetHits atomic.Int32
		mux := http.NewServeMux()
		mux.HandleFunc("/target", func(w http.ResponseWriter, _ *http.Request) {
			targetHits.Add(1)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		})
		mux.HandleFunc("/docsets/list", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/target", http.StatusFound)
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		c := New(mustParseURL(t, srv.URL), nil)

		_, err := c.get(t.Context(), "docsets_list", "/docsets/list", "", jsonLimit)
		msg := checkErr(t, err, Failed, "")
		if !strings.Contains(msg, "302") {
			t.Errorf("Msg = %q, want it to hold the status 302", msg)
		}
		if n := targetHits.Load(); n != 0 {
			t.Errorf("redirect target hit %d times, want 0", n)
		}
	})

	t.Run("injected transport", func(t *testing.T) {
		rt := &redirectTransport{}
		c := New(mustParseURL(t, "http://127.0.0.1:50001"), rt)

		_, err := c.get(t.Context(), "docsets_list", "/start", "", jsonLimit)
		checkErr(t, err, Failed, "")
		if n := rt.targetHits.Load(); n != 0 {
			t.Errorf("redirect target hit %d times, want 0", n)
		}
	})
}

func TestBodyLimit(t *testing.T) {
	c, _ := newFakeClient(t, nil)
	full, err := c.get(t.Context(), "health", "/health", "", jsonLimit)
	if err != nil {
		t.Fatalf("get(health) error = %v, want nil", err)
	}
	n := int64(len(full))

	t.Run("body of exactly limit is returned", func(t *testing.T) {
		got, err := c.get(t.Context(), "health", "/health", "", n)
		if err != nil {
			t.Fatalf("get(limit=%d) error = %v, want nil", n, err)
		}
		if !bytes.Equal(got, full) {
			t.Errorf("get(limit=%d) body = %q, want %q", n, got, full)
		}
	})

	t.Run("body of limit+1 is Failed", func(t *testing.T) {
		got, err := c.get(t.Context(), "health", "/health", "", n-1)
		checkErr(t, err, Failed, "")
		if got != nil {
			t.Errorf("body = %q, want nil on error", got)
		}
	})
}

// dialWant is the Kind and Hint of a dial error on op: Dash being down for
// an API op, a stale load_url for a page.
func dialWant(op string) (Kind, string) {
	if op == "page" {
		return Failed, HintStaleURL
	}
	return Unavailable, HintEnableDash
}

func TestDialError(t *testing.T) {
	t.Run("API ops are Unavailable", func(t *testing.T) {
		for _, op := range []string{"health", "docsets_list", "enable_fts", "search"} {
			t.Run(op, func(t *testing.T) {
				raw := closedServerURL(t)
				c := New(mustParseURL(t, raw), nil)

				_, err := c.get(t.Context(), op, opRoutes[op].path, "", jsonLimit)
				msg := checkErr(t, err, Unavailable, HintEnableDash)
				if want := raw + opRoutes[op].path; !strings.Contains(msg, want) {
					t.Errorf("Msg = %q, want it to contain the request URL %q", msg, want)
				}
			})
		}
	})

	t.Run("page is Failed with HintStaleURL", func(t *testing.T) {
		c, _ := newFakeClient(t, nil)
		target := mustParseURL(t, closedServerURL(t)+"/Dash/abcd/index.html")

		_, err := c.do(t.Context(), "page", target, htmlLimit)
		msg := checkErr(t, err, Failed, HintStaleURL)
		if !strings.Contains(msg, target.String()) {
			t.Errorf("Msg = %q, want it to contain the target URL %q", msg, target.String())
		}
	})

	// The in-memory fake with no port open refuses every dial, as Dash does
	// when it is down. Service tests rely on this mapping.
	t.Run("in-memory refused dial", func(t *testing.T) {
		for _, op := range []string{"health", "docsets_list", "enable_fts", "search", "page"} {
			t.Run(op, func(t *testing.T) {
				tr := dashapitest.NewTransport(t, dashapitest.DefaultHandlers())
				tr.SetPort()
				c := New(mustParseURL(t, "http://127.0.0.1:50001"), tr)

				_, err := c.get(t.Context(), op, opRoutes[op].path, "", opLimit(op))
				kind, hint := dialWant(op)
				checkErr(t, err, kind, hint)
			})
		}
	})

	// A transport error that is not a dial (the connection dropped) is a
	// generic Failed on every op: Dash was reachable, and the load_url is
	// not known to be stale.
	t.Run("non-dial transport error is Failed with no hint", func(t *testing.T) {
		for _, op := range []string{"search", "page"} {
			t.Run(op, func(t *testing.T) {
				c := New(mustParseURL(t, "http://127.0.0.1:50001"), errTransport{io.ErrUnexpectedEOF})

				_, err := c.get(t.Context(), op, opRoutes[op].path, "", opLimit(op))
				checkErr(t, err, Failed, "")
			})
		}
	})
}

// errTransport fails every request with err, before any response.
type errTransport struct{ err error }

func (rt errTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, rt.err }

// TestClassifyRows runs every HTTP row of design §7.2 through get against
// the fake, with the fixture bodies captured from Dash 8.2.0. Rows naming an
// op win over general rows; a body that matches no row of its op is a
// generic Failed with no hint.
func TestClassifyRows(t *testing.T) {
	tests := []struct {
		name    string
		op      string
		fixture string
		kind    Kind
		hint    string
	}{
		// 403 + trial text: a general row, so it applies to every op, page too.
		{"trial on search", "search", "trial_403", TrialExpired, HintTrialExpired},
		{"trial on docsets_list", "docsets_list", "trial_403", TrialExpired, HintTrialExpired},
		{"trial on health", "health", "trial_403", TrialExpired, HintTrialExpired},
		{"trial on enable_fts", "enable_fts", "trial_403", TrialExpired, HintTrialExpired},
		{"trial on page", "page", "trial_403", TrialExpired, HintTrialExpired},

		// search rows.
		{"search docset not found", "search", "search_400_docset", Failed, HintListDocsets},
		{"search no docsets found", "search", "search_400_nodocsets", Failed, HintSelectDocsets},

		// enable_fts rows.
		{"enable_fts docset not found", "enable_fts", "enable_fts_404", Failed, HintListDocsets},
		{"enable_fts not supported", "enable_fts", "enable_fts_unsupported", Failed, HintFTSUnsupported},
		{"enable_fts 400 without not supported", "enable_fts", "search_400_docset", Failed, HintListDocsets},
		{"enable_fts other 400 without not supported", "enable_fts", "search_400_nodocsets", Failed, HintListDocsets},

		// docsets_list row.
		{"list no docsets installed", "docsets_list", "docsets_list_404", Failed, HintInstallDocsets},

		// page rows: any 404 is stale, a 501 means the API port.
		{"page 404", "page", "page_404", Failed, HintStaleURL},
		{"page 404 with another body", "page", "enable_fts_404", Failed, HintStaleURL},
		{"page 501", "page", "page_501", Failed, HintUseSearchURL},

		// Generic Failed: no hint.
		{"403 without trial text on search", "search", "forbidden_403", Failed, ""},
		{"403 without trial text on docsets_list", "docsets_list", "forbidden_403", Failed, ""},
		{"500 on search", "search", "error_500", Failed, ""},
		{"500 on page", "page", "error_500", Failed, ""},
		{"404 Not Found as list", "docsets_list", "page_404", Failed, ""},
		{"404 Not Found as enable_fts", "enable_fts", "page_404", Failed, ""},
		{"list 404 body on search", "search", "docsets_list_404", Failed, ""},
		{"enable_fts 404 body on docsets_list", "docsets_list", "enable_fts_404", Failed, ""},
		{"unsupported 400 on search", "search", "enable_fts_unsupported", Failed, ""},
		{"search docset 400 on docsets_list", "docsets_list", "search_400_docset", Failed, ""},
		{"501 on an API op", "search", "page_501", Failed, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := opRoutes[tt.op]
			c, _ := newFakeClient(t, dashapitest.Handlers{r.route: tt.fixture})

			_, err := c.get(t.Context(), tt.op, r.path, "", opLimit(tt.op))
			if msg := checkErr(t, err, tt.kind, tt.hint); msg == "" {
				t.Error("Msg is empty")
			}
		})
	}
}

// TestClassifyGenericFailedHoldsBody checks the body excerpt in Msg. The
// fixture bodies hold their own status digits, so the status itself is
// asserted by TestClassifyGenericFailedTruncatesAndSanitizesBody (418).
func TestClassifyGenericFailedHoldsBody(t *testing.T) {
	tests := []struct {
		name     string
		op       string
		fixture  string
		bodyText string
	}{
		{"403 without trial text", "search", "forbidden_403", "HTTP Error 403: Forbidden"},
		{"500", "docsets_list", "error_500", "HTTP Error 500: Internal Server Error"},
		{"404 Not Found as list", "docsets_list", "page_404", "HTTP Error 404: Not Found"},
		{"404 Not Found as enable_fts", "enable_fts", "page_404", "HTTP Error 404: Not Found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := opRoutes[tt.op]
			c, _ := newFakeClient(t, dashapitest.Handlers{r.route: tt.fixture})

			_, err := c.get(t.Context(), tt.op, r.path, "", opLimit(tt.op))
			if msg := checkErr(t, err, Failed, ""); !strings.Contains(msg, tt.bodyText) {
				t.Errorf("Msg = %q, want it to hold the body text %q", msg, tt.bodyText)
			}
		})
	}
}

func TestClassifyGenericFailedTruncatesAndSanitizesBody(t *testing.T) {
	// The first 512 bytes: an escape sequence, then filler. The tail starts at
	// byte 512 and must not reach the message.
	head := "\x1b[2J" + strings.Repeat("x", 508)
	body := head + "TAIL-MARKER" + strings.Repeat("y", 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c := New(mustParseURL(t, srv.URL), nil)

	_, err := c.get(t.Context(), "search", "/search", "", jsonLimit)
	msg := checkErr(t, err, Failed, "")
	if !strings.Contains(msg, "418") {
		t.Errorf("Msg = %q, want it to hold the status 418", msg)
	}
	if want := "?[2J" + strings.Repeat("x", 508); !strings.Contains(msg, want) {
		t.Errorf("Msg = %q, want it to hold the first 512 body bytes through Printable", msg)
	}
	if strings.Contains(msg, "\x1b") {
		t.Errorf("Msg = %q, want no ESC byte", msg)
	}
	if strings.Contains(msg, "TAIL") {
		t.Errorf("Msg = %q, want at most 512 bytes of the body", msg)
	}
}

func TestClassifyDecodeErrorIsFailed(t *testing.T) {
	decodeErr := errors.New("unexpected end of JSON input")
	e := classify("docsets_list", http.StatusOK, []byte(`{"docsets":[`), decodeErr)
	if e == nil {
		t.Fatal("classify(200, decode error) = nil, want *Error")
	}
	if msg := checkErr(t, e, Failed, ""); msg == "" {
		t.Error("Msg is empty")
	}
}

// stallBodyTransport answers 200 with a body that sends a first chunk, then
// blocks until the request context ends and fails with its error, as
// net/http's body does when the context ends mid-read.
type stallBodyTransport struct{ reading atomic.Bool }

func (rt *stallBodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(&stallBody{ctx: req.Context(), reading: &rt.reading}),
		Request:    req,
	}, nil
}

type stallBody struct {
	ctx     context.Context //nolint:containedctx // models net/http's body, bound to its request
	reading *atomic.Bool
	sent    bool
}

func (b *stallBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, `{"docsets":[`), nil
	}
	b.reading.Store(true)
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func TestContext(t *testing.T) {
	t.Run("deadline is Timeout with HintRetry", func(t *testing.T) {
		for _, op := range []string{"search", "page"} {
			t.Run(op, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					tr := dashapitest.NewTransport(t, dashapitest.Handlers{opRoutes[op].route: dashapitest.Block})
					c := New(mustParseURL(t, "http://127.0.0.1:50001"), tr)
					ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
					defer cancel()

					_, err := c.get(ctx, op, opRoutes[op].path, "", opLimit(op))
					checkErr(t, err, Timeout, HintRetry)
				})
			})
		}
	})

	t.Run("canceled before the request is returned as is", func(t *testing.T) {
		c, _ := newFakeClient(t, nil)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := c.get(ctx, "search", "/search", "", jsonLimit)
		if err != context.Canceled { //nolint:errorlint // the caller's context.Canceled must come back as is
			t.Errorf("error = %T %v, want context.Canceled as is", err, err)
		}
	})

	t.Run("canceled in flight is returned as is", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tr := dashapitest.NewTransport(t, dashapitest.Handlers{"GET /search": dashapitest.Block})
			c := New(mustParseURL(t, "http://127.0.0.1:50001"), tr)
			ctx, cancel := context.WithCancel(t.Context())

			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, err = c.get(ctx, "search", "/search", "", jsonLimit)
			}()
			synctest.Wait()
			if n := len(tr.Requests()); n != 1 {
				t.Fatalf("requests before cancel = %d, want 1", n)
			}
			cancel()
			<-done

			if err != context.Canceled { //nolint:errorlint // the caller's context.Canceled must come back as is
				t.Errorf("error = %T %v, want context.Canceled as is", err, err)
			}
		})
	})

	t.Run("deadline while reading the body is Timeout with HintRetry", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := New(mustParseURL(t, "http://127.0.0.1:50001"), &stallBodyTransport{})
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()

			_, err := c.get(ctx, "docsets_list", "/docsets/list", "", jsonLimit)
			checkErr(t, err, Timeout, HintRetry)
		})
	})

	t.Run("canceled while reading the body is returned as is", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rt := &stallBodyTransport{}
			c := New(mustParseURL(t, "http://127.0.0.1:50001"), rt)
			ctx, cancel := context.WithCancel(t.Context())

			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, err = c.get(ctx, "docsets_list", "/docsets/list", "", jsonLimit)
			}()
			synctest.Wait()
			if !rt.reading.Load() {
				t.Fatal("body read not started before cancel")
			}
			cancel()
			<-done

			if err != context.Canceled { //nolint:errorlint // the caller's context.Canceled must come back as is
				t.Errorf("error = %T %v, want context.Canceled as is", err, err)
			}
		})
	})
}

func TestPrintable(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"plain ASCII", "Home/WG ok", "Home/WG ok"},
		{"newline and tab kept", "a\tb\nc", "a\tb\nc"},
		{"CJK and ideographic space kept", "東京\u3000ドキュメント", "東京\u3000ドキュメント"},
		{"emoji kept", "🦀 ok 👍🏽", "🦀 ok 👍🏽"},
		{"emoji with variation selector kept", "❤\ufe0f go", "❤\ufe0f go"},
		{"emoji ZWJ sequence kept", "👨\u200d👩\u200d👧", "👨\u200d👩\u200d👧"},
		{"NUL", "a\x00b", "a?b"},
		{"BEL", "a\ab", "a?b"},
		{"CR", "a\rb", "a?b"},
		{"ESC sequence", "a\x1b[2Jb", "a?[2Jb"},
		{"unit separator", "a\x1fb", "a?b"},
		{"DEL", "a\x7fb", "a?b"},
		{"C1 NEL", "a\u0085b", "a?b"},
		{"C1 CSI", "a\u009b2Jb", "a?2Jb"},
		{"C1 first, U+0080", "a\u0080b", "a?b"},
		{"C1 last, U+009F", "a\u009fb", "a?b"},
		{"each control rune is one ?", "a\x1b\x1b\u009bb", "a???b"},
		// A raw 0x9B byte is the 8-bit CSI but not valid UTF-8; it must not
		// pass through. It decodes to U+FFFD, which is kept.
		{"raw 0x9B byte (invalid UTF-8)", "a\x9b[2Jb", "a\ufffd[2Jb"},
		{"NBSP kept", "a\u00a0b", "a\u00a0b"},
		{"narrow NBSP next to the bidi range kept", "10\u202f%", "10\u202f%"},
		{"LRE", "a\u202ab", "a?b"},
		{"RLE", "a\u202bb", "a?b"},
		{"PDF", "a\u202cb", "a?b"},
		{"LRO", "a\u202db", "a?b"},
		{"RLO", "a\u202eb", "a?b"},
		{"LRI", "a\u2066b", "a?b"},
		{"RLI", "a\u2067b", "a?b"},
		{"FSI", "a\u2068b", "a?b"},
		{"PDI", "a\u2069b", "a?b"},
		{"LRM", "a\u200eb", "a?b"},
		{"RLM", "a\u200fb", "a?b"},
		{"ALM", "a\u061cb", "a?b"},
		{"mixed", "名前\u202e\x1b[0m\n", "名前??[0m\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Printable(tt.in); got != tt.want {
				t.Errorf("Printable(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// bodyTransport answers every request with status, a Content-Length header
// of contentLength (-1 for unknown, as with chunked encoding) whatever the
// body really holds, and the body read from body.
type bodyTransport struct {
	status        int
	contentLength int64
	body          func() io.Reader
}

func (rt bodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode:    rt.status,
		Header:        http.Header{},
		ContentLength: rt.contentLength,
		Body:          io.NopCloser(rt.body()),
		Request:       req,
	}, nil
}

// patterned returns n bytes of a counting sequence ("0,1,2,..."), so a
// dropped, repeated or reordered chunk shows up in a byte comparison.
func patterned(n int) []byte {
	b := make([]byte, 0, n+24)
	for i := int64(0); len(b) < n; i++ {
		b = strconv.AppendInt(b, i, 10)
		b = append(b, ',')
	}
	return b[:n]
}

// The body limit holds whatever Content-Length says: the length decides only
// how the body is read, never whether it fits.
func TestBodyLimitWithContentLength(t *testing.T) {
	const limit = 64 << 10
	tests := []struct {
		name          string
		contentLength int64
		size          int
		wantOver      bool
	}{
		{"truthful length under limit", 40 << 10, 40 << 10, false},
		{"truthful length of exactly limit", limit, limit, false},
		{"truthful length over limit", limit + 1, limit + 1, true},
		{"truthful length far over limit", 4 * limit, 4 * limit, true},
		{"length lying small, body over limit", 10, limit + 1, true},
		{"length lying small, body far over limit", 10, 4 * limit, true},
		{"length of limit, body one byte over", limit, limit + 1, true},
		{"length lying small, body within limit", 10, 50 << 10, false},
		{"length lying large, body within limit", 4 * limit, 1000, false},
		{"unknown length (chunked), body within limit", -1, 50 << 10, false},
		{"unknown length (chunked), body of exactly limit", -1, limit, false},
		{"unknown length (chunked), body over limit", -1, limit + 1, true},
		{"zero length, body present", 0, 3000, false},
		{"truthful zero length, empty body", 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := patterned(tt.size)
			c := New(mustParseURL(t, "http://127.0.0.1:50001"), bodyTransport{
				status:        http.StatusOK,
				contentLength: tt.contentLength,
				// HalfReader returns short reads, as a socket does.
				body: func() io.Reader { return iotest.HalfReader(bytes.NewReader(want)) },
			})

			got, err := c.get(t.Context(), "search", "/search", "", limit)
			if tt.wantOver {
				msg := checkErr(t, err, Failed, "")
				if w := fmt.Sprintf("is over %d bytes", limit); !strings.Contains(msg, w) {
					t.Errorf("Msg = %q, want it to contain %q", msg, w)
				}
				if got != nil {
					t.Errorf("body = %d bytes, want nil on error", len(got))
				}
				return
			}
			if err != nil {
				t.Fatalf("get() error = %v, want nil", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("body = %d bytes, want the %d sent bytes exactly", len(got), len(want))
			}
		})
	}
}

// Over a real socket: net/http sets Content-Length from the header for a
// fixed body and -1 for a chunked one. Both are returned byte-exact within
// the limit and Failed over it.
func TestBodyLimitRealSocket(t *testing.T) {
	const limit = 64 << 10
	tests := []struct {
		name     string
		chunked  bool
		size     int
		wantOver bool
	}{
		{"fixed length within limit", false, 50 << 10, false},
		{"fixed length over limit", false, limit + 1, true},
		{"chunked within limit", true, 50 << 10, false},
		{"chunked over limit", true, limit + 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := patterned(tt.size)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if !tt.chunked {
					w.Header().Set("Content-Length", strconv.Itoa(len(want)))
				}
				for chunk := range slices.Chunk(want, 4096) {
					_, _ = w.Write(chunk)
					if tt.chunked {
						w.(http.Flusher).Flush()
					}
				}
			}))
			t.Cleanup(srv.Close)
			c := New(mustParseURL(t, srv.URL), nil)

			got, err := c.get(t.Context(), "search", "/search", "", limit)
			if tt.wantOver {
				msg := checkErr(t, err, Failed, "")
				if w := fmt.Sprintf("is over %d bytes", limit); !strings.Contains(msg, w) {
					t.Errorf("Msg = %q, want it to contain %q", msg, w)
				}
				return
			}
			if err != nil {
				t.Fatalf("get() error = %v, want nil", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("body = %d bytes, want the %d sent bytes exactly", len(got), len(want))
			}
		})
	}
}

// A body that fails mid-read is a Failed with no hint, whether its length
// was announced or not.
func TestBodyReadErrorWithContentLength(t *testing.T) {
	for _, cl := range []int64{-1, 100, 1 << 20} {
		t.Run(strconv.FormatInt(cl, 10), func(t *testing.T) {
			c := New(mustParseURL(t, "http://127.0.0.1:50001"), bodyTransport{
				status:        http.StatusOK,
				contentLength: cl,
				body: func() io.Reader {
					return io.MultiReader(strings.NewReader(`{"results":[`), iotest.ErrReader(io.ErrUnexpectedEOF))
				},
			})

			got, err := c.get(t.Context(), "search", "/search", "", jsonLimit)
			checkErr(t, err, Failed, "")
			if got != nil {
				t.Errorf("body = %q, want nil on error", got)
			}
		})
	}
}

// A non-200 with a known length still goes through classify with its body.
func TestNon200WithContentLengthIsClassified(t *testing.T) {
	const body = `{"error":"Docset with identifier nosuchid not found"}`
	c := New(mustParseURL(t, "http://127.0.0.1:50001"), bodyTransport{
		status:        http.StatusBadRequest,
		contentLength: int64(len(body)),
		body:          func() io.Reader { return strings.NewReader(body) },
	})

	_, err := c.get(t.Context(), "search", "/search", "", jsonLimit)
	checkErr(t, err, Failed, HintListDocsets)
}
