package dashapitest_test

import (
	"context"
	"errors"
	"fmt"
	"go/build"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// transportBase is the address the in-memory tests send to. Any port answers
// before SetPort, so the value only has to be stable.
const transportBase = "http://127.0.0.1:50810"

// fake is one entry point of the fake Dash, seen from a client.
type fake struct {
	base     string // scheme://host:port the client sends to
	client   *http.Client
	requests func() []dashapitest.Request
}

// entryPoints are the two ways to reach the same handlers. Tests that hold
// for both run once per entry point.
var entryPoints = []struct {
	name  string
	start func(t *testing.T, h dashapitest.Handlers) fake
}{
	{"server", func(t *testing.T, h dashapitest.Handlers) fake {
		srv := dashapitest.NewServer(t, h)
		return fake{base: srv.URL, client: &http.Client{}, requests: srv.Requests}
	}},
	{"transport", func(t *testing.T, h dashapitest.Handlers) fake {
		tr := dashapitest.NewTransport(t, h)
		return fake{base: transportBase, client: &http.Client{Transport: tr}, requests: tr.Requests}
	}},
}

// response is what a client sees of one reply.
type response struct {
	status      int
	contentType string
	body        string
}

func get(t *testing.T, c *http.Client, rawURL string) response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return do(t, c, req)
}

func do(t *testing.T, c *http.Client, req *http.Request) response {
	t.Helper()
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body of %s %s: %v", req.Method, req.URL, err)
	}
	return response{status: resp.StatusCode, contentType: resp.Header.Get("Content-Type"), body: string(body)}
}

// readFixture parses testdata/<name> independently of the package: line 1 is
// "<status> <content-type>", the rest is the body, byte for byte.
func readFixture(t *testing.T, name string) response {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name)) //nolint:gosec // G304: names are fixture names chosen by the test
	if err != nil {
		t.Fatal(err)
	}
	head, body, ok := strings.Cut(string(data), "\n")
	if !ok {
		t.Fatalf("fixture %s has no header line", name)
	}
	code, ctype, ok := strings.Cut(head, " ")
	if !ok {
		t.Fatalf("fixture %s header %q is not \"<status> <content-type>\"", name, head)
	}
	status, err := strconv.Atoi(code)
	if err != nil {
		t.Fatalf("fixture %s status %q: %v", name, code, err)
	}
	return response{status: status, contentType: ctype, body: body}
}

// served is the response a fixture must produce for a request sent to addr.
func served(t *testing.T, name, addr string) response {
	t.Helper()
	r := readFixture(t, name)
	r.body = strings.ReplaceAll(r.body, "{{DASH_ADDR}}", addr)
	return r
}

// hostPort splits base, "scheme://host:port", into its host:port and port.
func hostPort(t *testing.T, base string) (addr string, port int) {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	port, err = strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("port of %s: %v", base, err)
	}
	return u.Host, port
}

func checkResponse(t *testing.T, what string, got, want response) {
	t.Helper()
	if got.status != want.status {
		t.Errorf("%s: status = %d, want %d", what, got.status, want.status)
	}
	if got.contentType != want.contentType {
		t.Errorf("%s: Content-Type = %q, want %q", what, got.contentType, want.contentType)
	}
	if got.body != want.body {
		t.Errorf("%s: body (%d bytes) differs from fixture (%d bytes)\ngot  %.200q\nwant %.200q",
			what, len(got.body), len(want.body), got.body, want.body)
	}
}

func TestDefaultHandlersServeFixtures(t *testing.T) {
	routes := []struct {
		name    string
		path    string
		fixture string
	}{
		{"health", "/health", "health_200"},
		{"docsets list", "/docsets/list", "docsets_list_200"},
		{"search", "/search?query=WithTimeout&docset_identifiers=qrwirqkv", "search_200"},
		{"enable fts", "/docsets/enable_fts?identifier=sowobjyd", "enable_fts_200"},
		{"page under /Dash/", "/Dash/qrwirqkv/pkg.go.dev/context@go1.27.html", "page_docset"},
	}
	for _, ep := range entryPoints {
		for _, rt := range routes {
			t.Run(ep.name+"/"+rt.name, func(t *testing.T) {
				f := ep.start(t, dashapitest.DefaultHandlers())
				addr, _ := hostPort(t, f.base)
				got := get(t, f.client, f.base+rt.path)
				checkResponse(t, "GET "+rt.path, got, served(t, rt.fixture, addr))
			})
		}
	}
}

// fixtureNames is the fixed set of fixtures later tests rely on: the captures
// and synthetic bodies from plan T0.3, plus health_not_ok, page_501 (real Dash
// sends an empty body with no Content-Type), page_man and search_snippet.
// Renaming one means updating its users.
var fixtureNames = []string{
	"docsets_list_200",
	"docsets_list_404",
	"enable_fts_200",
	"enable_fts_404",
	"enable_fts_unsupported",
	"error_500",
	"forbidden_403",
	"health_200",
	"health_extra_key",
	"health_no_key",
	"health_not_json",
	"health_not_ok",
	"malformed_json",
	"page_404",
	"page_501",
	"page_apple",
	"page_cheatsheet",
	"page_docset",
	"page_man",
	"page_snippet",
	"page_usercontrib",
	"search_200",
	"search_400_docset",
	"search_400_nodocsets",
	"search_empty",
	"search_empty_multi",
	"search_message",
	"search_snippet",
	"search_special_chars",
	"trial_403",
}

func TestFixtureSet(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		// //go:embed testdata skips these, so they are not fixtures.
		if strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "_") {
			continue
		}
		got = append(got, e.Name())
	}
	want := slices.Sorted(slices.Values(fixtureNames))
	if !slices.Equal(got, want) {
		t.Errorf("testdata holds\n%q\nwant\n%q", got, want)
	}
}

func TestEveryFixtureIsServable(t *testing.T) {
	for _, ep := range entryPoints {
		for _, name := range fixtureNames {
			t.Run(ep.name+"/"+name, func(t *testing.T) {
				f := ep.start(t, dashapitest.Handlers{"GET /route": name})
				addr, _ := hostPort(t, f.base)
				got := get(t, f.client, f.base+"/route")
				checkResponse(t, name, got, served(t, name, addr))
			})
		}
	}
}

func TestHandlerOverride(t *testing.T) {
	for _, ep := range entryPoints {
		t.Run(ep.name, func(t *testing.T) {
			h := dashapitest.DefaultHandlers()
			h["GET /docsets/list"] = "trial_403"
			f := ep.start(t, h)
			got := get(t, f.client, f.base+"/docsets/list")
			checkResponse(t, "GET /docsets/list", got, readFixture(t, "trial_403"))

			// Other routes keep their defaults.
			got = get(t, f.client, f.base+"/health")
			checkResponse(t, "GET /health", got, readFixture(t, "health_200"))
		})
	}
}

func TestRouting(t *testing.T) {
	h := dashapitest.Handlers{
		"GET /health":              "health_200",
		"GET /Dash/":               "page_docset",
		"GET /Dash/apple/":         "page_apple",
		"GET /Dash/apple/man.html": "page_man",
		"GET /Dash/snippet":        "page_snippet", // no trailing slash: exact only
	}
	tests := []struct {
		name    string
		method  string
		path    string
		fixture string // "" = 404
	}{
		{"exact route", "GET", "/health", "health_200"},
		{"prefix route", "GET", "/Dash/abcdefgh/index.html", "page_docset"},
		{"longest prefix wins", "GET", "/Dash/apple/documentation/cgfloat.html", "page_apple"},
		{"exact beats prefix", "GET", "/Dash/apple/man.html", "page_man"},
		{"key without slash is exact", "GET", "/Dash/snippet", "page_snippet"},
		{"key without slash is not a prefix", "GET", "/Dash/snippet/1", "page_docset"},
		{"prefix needs the slash", "GET", "/Dashboard", ""},
		{"prefix itself without slash", "GET", "/Dash", ""},
		{"unknown route", "GET", "/nosuch", ""},
		{"method is part of the key", "POST", "/health", ""},
		{"method is part of a prefix key", "POST", "/Dash/abcdefgh/index.html", ""},
	}
	for _, ep := range entryPoints {
		for _, tt := range tests {
			t.Run(ep.name+"/"+tt.name, func(t *testing.T) {
				f := ep.start(t, h)
				req, err := http.NewRequestWithContext(t.Context(), tt.method, f.base+tt.path, nil)
				if err != nil {
					t.Fatal(err)
				}
				got := do(t, f.client, req)
				what := tt.method + " " + tt.path
				if tt.fixture == "" {
					if got.status != http.StatusNotFound {
						t.Errorf("%s: status = %d, want 404", what, got.status)
					}
					return
				}
				checkResponse(t, what, got, readFixture(t, tt.fixture))
			})
		}
	}
}

func TestDashAddrReplaced(t *testing.T) {
	for _, ep := range entryPoints {
		for _, host := range []string{"127.0.0.1", "localhost"} {
			t.Run(ep.name+"/"+host, func(t *testing.T) {
				f := ep.start(t, dashapitest.DefaultHandlers())
				base := strings.Replace(f.base, "127.0.0.1", host, 1)
				addr, _ := hostPort(t, base)
				got := get(t, f.client, base+"/search?query=WithTimeout")
				if strings.Contains(got.body, "{{DASH_ADDR}}") {
					t.Fatalf("body still contains {{DASH_ADDR}}: %.200q", got.body)
				}
				want := `"load_url":"http:\/\/` + addr + `\/Dash\/`
				if n := strings.Count(got.body, want); n != 3 {
					t.Errorf("body has %d load_urls starting with %s, want 3: %.300q", n, want, got.body)
				}
			})
		}
	}
}

func TestTransportDashAddrFollowsPort(t *testing.T) {
	tr := dashapitest.NewTransport(t, dashapitest.DefaultHandlers())
	c := &http.Client{Transport: tr}
	for _, p := range []int{50810, 51090} {
		addr := fmt.Sprintf("127.0.0.1:%d", p)
		got := get(t, c, "http://"+addr+"/search?query=WithTimeout")
		checkResponse(t, "search on "+addr, got, served(t, "search_200", addr))
	}
}

// sectionRE matches a heading element that carries id="sN".
var sectionRE = regexp.MustCompile(`<h[1-6][^>]*\sid="s(\d+)"[^>]*>`)

func TestBigPage(t *testing.T) {
	for _, ep := range entryPoints {
		t.Run(ep.name, func(t *testing.T) {
			f := ep.start(t, dashapitest.DefaultHandlers())
			got := get(t, f.client, f.base+"/Dash/big/page.html")
			if got.status != http.StatusOK {
				t.Fatalf("status = %d, want 200", got.status)
			}
			if !strings.HasPrefix(got.contentType, "text/html") {
				t.Errorf("Content-Type = %q, want text/html", got.contentType)
			}
			if n := len(got.body); n < 100_000 || n > 150_000 {
				t.Errorf("page is %d bytes, want about 120 KB (100..150 KB)", n)
			}

			locs := sectionRE.FindAllStringSubmatchIndex(got.body, -1)
			if len(locs) < 10 {
				t.Fatalf("page has %d headings with id=\"sN\", want many numbered sections", len(locs))
			}
			first, _ := strconv.Atoi(got.body[locs[0][2]:locs[0][3]])
			for i, loc := range locs {
				n, _ := strconv.Atoi(got.body[loc[2]:loc[3]])
				if n != first+i {
					t.Fatalf("heading %d has id=\"s%d\", want s%d (sections numbered in order)", i, n, first+i)
				}
				end := len(got.body)
				if i+1 < len(locs) {
					end = locs[i+1][0]
				}
				if !strings.Contains(got.body[loc[1]:end], "<p") {
					t.Errorf("section s%d has no paragraph after its heading", n)
				}
			}

			// Pagination tests compare pages across requests: the page is stable.
			if again := get(t, f.client, f.base+"/Dash/big/page.html"); again.body != got.body {
				t.Error("second request returned a different page")
			}
		})
	}
}

func TestRequestsRecorded(t *testing.T) {
	for _, ep := range entryPoints {
		t.Run(ep.name, func(t *testing.T) {
			f := ep.start(t, dashapitest.DefaultHandlers())
			if got := f.requests(); len(got) != 0 {
				t.Fatalf("Requests() before any request = %+v, want none", got)
			}
			get(t, f.client, f.base+"/health")
			get(t, f.client, f.base+"/search?query=WithTimeout&docset_identifiers=qrwirqkv")
			get(t, f.client, f.base+"/nosuch")
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.base+"/docsets/list", nil)
			if err != nil {
				t.Fatal(err)
			}
			do(t, f.client, req)

			_, p := hostPort(t, f.base)
			want := []dashapitest.Request{
				{Method: "GET", Path: "/health", Port: p},
				{Method: "GET", Path: "/search", RawQuery: "query=WithTimeout&docset_identifiers=qrwirqkv", Port: p},
				{Method: "GET", Path: "/nosuch", Port: p},
				{Method: "POST", Path: "/docsets/list", Port: p},
			}
			if got := f.requests(); !slices.Equal(got, want) {
				t.Errorf("Requests() =\n%+v\nwant\n%+v", got, want)
			}
		})
	}
}

func TestRequestsConcurrent(t *testing.T) {
	const n = 40
	for _, ep := range entryPoints {
		t.Run(ep.name, func(t *testing.T) {
			f := ep.start(t, dashapitest.DefaultHandlers())
			var wg sync.WaitGroup
			for i := range n {
				wg.Go(func() {
					req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
						fmt.Sprintf("%s/search?query=q%d", f.base, i), nil)
					if err != nil {
						t.Error(err)
						return
					}
					resp, err := f.client.Do(req)
					if err != nil {
						t.Error(err)
						return
					}
					defer resp.Body.Close()
					_, _ = io.Copy(io.Discard, resp.Body)
				})
				wg.Go(func() { _ = f.requests() })
			}
			wg.Wait()

			got := f.requests()
			if len(got) != n {
				t.Fatalf("Requests() has %d entries, want %d", len(got), n)
			}
			seen := map[string]bool{}
			for _, r := range got {
				seen[r.RawQuery] = true
			}
			for i := range n {
				if q := fmt.Sprintf("query=q%d", i); !seen[q] {
					t.Errorf("Requests() has no request with RawQuery %q", q)
				}
			}
		})
	}
}

// roundTrip sends one GET straight to tr and returns the status, or 0 with the
// error when no response came back.
func roundTrip(t *testing.T, tr http.RoundTripper, rawURL string) (int, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		if resp != nil {
			t.Errorf("RoundTrip(%s) returned both a response and error %v", rawURL, err)
		}
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

func checkRefused(t *testing.T, err error, rawURL string) {
	t.Helper()
	if err == nil {
		t.Fatalf("RoundTrip(%s) succeeded, want connection refused", rawURL)
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) {
		t.Fatalf("RoundTrip(%s) error = %#v, want *net.OpError", rawURL, err)
	}
	if opErr.Op != "dial" {
		t.Errorf("OpError.Op = %q, want \"dial\"", opErr.Op)
	}
	var sysErr *os.SyscallError
	if !errors.As(err, &sysErr) || sysErr.Syscall != "connect" {
		t.Errorf("RoundTrip(%s) error = %v, want an os.SyscallError for \"connect\"", rawURL, err)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("RoundTrip(%s) error = %v, want errors.Is ECONNREFUSED", rawURL, err)
	}
}

func TestTransportAnyPortBeforeSetPort(t *testing.T) {
	tr := dashapitest.NewTransport(t, dashapitest.DefaultHandlers())
	for _, p := range []int{1, 50810, 51090, 65535} {
		rawURL := fmt.Sprintf("http://127.0.0.1:%d/health", p)
		status, err := roundTrip(t, tr, rawURL)
		if err != nil {
			t.Fatalf("RoundTrip(%s) before SetPort: %v", rawURL, err)
		}
		if status != http.StatusOK {
			t.Errorf("RoundTrip(%s) status = %d, want 200", rawURL, status)
		}
	}
	if got := len(tr.Requests()); got != 4 {
		t.Errorf("Requests() has %d entries, want 4", got)
	}
}

func TestTransportSetPort(t *testing.T) {
	tr := dashapitest.NewTransport(t, dashapitest.DefaultHandlers())
	tr.SetPort(50810, 51090)

	for _, p := range []int{50810, 51090} {
		rawURL := fmt.Sprintf("http://127.0.0.1:%d/health", p)
		status, err := roundTrip(t, tr, rawURL)
		if err != nil {
			t.Fatalf("RoundTrip(%s) on an open port: %v", rawURL, err)
		}
		if status != http.StatusOK {
			t.Errorf("RoundTrip(%s) status = %d, want 200", rawURL, status)
		}
	}
	for _, p := range []int{50811, 80, 1} {
		rawURL := fmt.Sprintf("http://127.0.0.1:%d/health", p)
		_, err := roundTrip(t, tr, rawURL)
		checkRefused(t, err, rawURL)
	}

	want := []dashapitest.Request{
		{Method: "GET", Path: "/health", Port: 50810},
		{Method: "GET", Path: "/health", Port: 51090},
	}
	if got := tr.Requests(); !slices.Equal(got, want) {
		t.Errorf("Requests() =\n%+v\nwant only the answered requests\n%+v", got, want)
	}
}

// A second SetPort replaces the open ports, as when Dash relaunches on a new one.
func TestTransportSetPortReplaces(t *testing.T) {
	tr := dashapitest.NewTransport(t, dashapitest.DefaultHandlers())
	tr.SetPort(50810)
	tr.SetPort(51090)

	oldURL := "http://127.0.0.1:50810/health"
	_, err := roundTrip(t, tr, oldURL)
	checkRefused(t, err, oldURL)

	newURL := "http://127.0.0.1:51090/health"
	status, err := roundTrip(t, tr, newURL)
	if err != nil {
		t.Fatalf("RoundTrip(%s): %v", newURL, err)
	}
	if status != http.StatusOK {
		t.Errorf("RoundTrip(%s) status = %d, want 200", newURL, status)
	}
	want := []dashapitest.Request{{Method: "GET", Path: "/health", Port: 51090}}
	if got := tr.Requests(); !slices.Equal(got, want) {
		t.Errorf("Requests() = %+v, want %+v", got, want)
	}
}

// SetPort with no ports means Dash is down: no port answers, not "any port"
// as before the first SetPort.
func TestTransportSetPortNone(t *testing.T) {
	tests := []struct {
		name   string
		before []int // ports set before SetPort(); nil = no earlier SetPort
	}{
		{"after SetPort(50810)", []int{50810}},
		{"fresh transport", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := dashapitest.NewTransport(t, dashapitest.DefaultHandlers())
			if tt.before != nil {
				tr.SetPort(tt.before...)
			}
			tr.SetPort()
			for _, p := range []int{50810, 51090, 1} {
				rawURL := fmt.Sprintf("http://127.0.0.1:%d/health", p)
				_, err := roundTrip(t, tr, rawURL)
				checkRefused(t, err, rawURL)
			}
			if got := tr.Requests(); len(got) != 0 {
				t.Errorf("Requests() = %+v, want none: refused requests are not recorded", got)
			}
		})
	}
}

// FakeRunner calls SetPort from the resolver's goroutine while other callers
// send requests; the port set must be safe for that.
func TestTransportSetPortConcurrent(t *testing.T) {
	const n = 40
	tr := dashapitest.NewTransport(t, dashapitest.DefaultHandlers())
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, transportBase+"/health", nil)
			if err != nil {
				t.Error(err)
				return
			}
			resp, err := tr.RoundTrip(req)
			if err != nil {
				t.Errorf("RoundTrip to the open port: %v", err)
				return
			}
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, resp.Body)
		})
		wg.Go(func() { tr.SetPort(50810) })
	}
	wg.Wait()
	if got := len(tr.Requests()); got != n {
		t.Errorf("Requests() has %d entries, want %d", got, n)
	}
}

func TestServerBlock(t *testing.T) {
	// The literal "block" is the contract: handlers.json in regression
	// scripts spells it this way.
	srv := dashapitest.NewServer(t, dashapitest.Handlers{"GET /search": "block", "GET /health": "health_200"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/search?query=x", nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		resp, err := (&http.Client{}).Do(req)
		if err == nil {
			_ = resp.Body.Close()
			t.Errorf("blocked request returned status %d, want it to wait for the context", resp.StatusCode)
		}
		done <- err
	}()

	// The request is recorded on receipt, so once it shows up it is held in
	// the Block handler.
	_, p := hostPort(t, srv.URL)
	want := dashapitest.Request{Method: "GET", Path: "/search", RawQuery: "query=x", Port: p}
	deadline := time.Now().Add(10 * time.Second)
	for !slices.Contains(srv.Requests(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("Requests() = %+v, never recorded the blocked request %+v", srv.Requests(), want)
		}
		select {
		case err := <-done:
			t.Fatalf("blocked request returned (%v) before it was recorded", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	select {
	case err := <-done:
		t.Fatalf("blocked request returned (%v) before the context ended", err)
	default:
	}

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("blocked request error = %v, want context.Canceled", err)
	}
	// Other routes keep answering while and after a request blocks.
	got := get(t, http.DefaultClient, srv.URL+"/health")
	checkResponse(t, "GET /health after a blocked request", got, readFixture(t, "health_200"))
}

func TestTransportBlock(t *testing.T) {
	tests := []struct {
		name    string
		ctx     func(context.Context) (context.Context, context.CancelFunc)
		cancel  bool // cancel by hand after the request is blocked
		wantErr error
		wait    time.Duration // fake time the request takes
	}{
		{
			name:    "canceled",
			ctx:     context.WithCancel,
			cancel:  true,
			wantErr: context.Canceled,
		},
		{
			name: "deadline",
			ctx: func(ctx context.Context) (context.Context, context.CancelFunc) {
				return context.WithTimeout(ctx, 5*time.Second)
			},
			wantErr: context.DeadlineExceeded,
			wait:    5 * time.Second,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tr := dashapitest.NewTransport(t, dashapitest.Handlers{"GET /search": dashapitest.Block})
				ctx, cancel := tt.ctx(t.Context())
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, transportBase+"/search?query=x", nil)
				if err != nil {
					t.Fatal(err)
				}

				start := time.Now()
				done := make(chan error, 1)
				go func() {
					resp, err := tr.RoundTrip(req)
					if err == nil {
						defer resp.Body.Close()
						t.Errorf("blocked RoundTrip returned status %d", resp.StatusCode)
					} else if resp != nil {
						t.Errorf("blocked RoundTrip returned both a response and error %v", err)
					}
					done <- err
				}()

				// Wait returns only once the RoundTrip goroutine is durably blocked.
				synctest.Wait()
				select {
				case err := <-done:
					t.Fatalf("RoundTrip returned %v before the context ended", err)
				default:
				}
				if got := len(tr.Requests()); got != 1 {
					t.Errorf("Requests() while blocked has %d entries, want 1", got)
				}

				if tt.cancel {
					cancel()
				}
				err = <-done
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("RoundTrip error = %v, want %v", err, tt.wantErr)
				}
				if got := time.Since(start); got != tt.wait {
					t.Errorf("RoundTrip took %v of fake time, want %v", got, tt.wait)
				}
			})
		})
	}
}

// The fixtures are embedded: the fake works from any working directory, as
// it must for tests in other packages (T1.1 runs from src/internal/dashapi).
func TestFixturesEmbedded(t *testing.T) {
	want := readFixture(t, "health_200") // reads testdata relative to the package dir
	t.Chdir(t.TempDir())

	for _, ep := range entryPoints {
		t.Run(ep.name, func(t *testing.T) {
			f := ep.start(t, dashapitest.DefaultHandlers())
			checkResponse(t, "GET /health", get(t, f.client, f.base+"/health"), want)
			if got := get(t, f.client, f.base+"/Dash/big/page.html"); got.status != http.StatusOK || len(got.body) < 100_000 {
				t.Errorf("big page: status %d, %d bytes; want 200 and about 120 KB", got.status, len(got.body))
			}
		})
	}
}

// A request held by Block when the test ends must not hang the server's
// cleanup, and the listener is gone once the test has ended.
func TestServerClosesWithTest(t *testing.T) {
	// The request outlives the inner test, so its context is not the inner
	// t.Context(), which ends before cleanup and would free Close by itself.
	// If Close waits on the request, the watchdog cancels it after a while,
	// which ends the wait and lets the test report it.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	watchdog := time.AfterFunc(10*time.Second, cancel)
	done := make(chan error, 1)

	var u string
	t.Run("inner", func(t *testing.T) {
		srv := dashapitest.NewServer(t, dashapitest.Handlers{"GET /search": dashapitest.Block})
		u = srv.URL
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u+"/search?query=x", nil)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			resp, err := (&http.Client{}).Do(req)
			if err == nil {
				_ = resp.Body.Close()
				err = fmt.Errorf("status %d", resp.StatusCode)
			}
			done <- err
		}()
		deadline := time.Now().Add(5 * time.Second)
		for len(srv.Requests()) == 0 {
			if time.Now().After(deadline) {
				t.Fatal("the fake never received the request to block")
			}
			time.Sleep(5 * time.Millisecond)
		}
		// The inner test ends with the request held in Block.
	})
	if !watchdog.Stop() {
		t.Fatal("cleanup waited on the request held by Block until the watchdog canceled it")
	}
	if err := <-done; err == nil || errors.Is(err, context.Canceled) {
		t.Errorf("held request ended with %v, want a broken connection", err)
	}

	c := &http.Client{Transport: &http.Transport{}} // no pooled connections
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u+"/search", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatalf("GET %s/search after the test ended: status %d, want a dial error", u, resp.StatusCode)
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "dial" {
		t.Errorf("GET %s/search after the test ended: %v, want a dial error", u, err)
	}
}

func TestImportsOnlyStandardLibrary(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatalf("read package: %v", err)
	}
	for _, path := range pkg.Imports {
		first, _, _ := strings.Cut(path, "/")
		if strings.Contains(first, ".") {
			t.Errorf("package imports %q, want the standard library only", path)
		}
	}
}

func TestTransportPreCanceledContext(t *testing.T) {
	for _, route := range []string{"health_200", dashapitest.Block} {
		t.Run(route, func(t *testing.T) {
			tr := dashapitest.NewTransport(t, dashapitest.Handlers{"GET /health": route})
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, transportBase+"/health", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := tr.RoundTrip(req)
			if resp != nil {
				_ = resp.Body.Close()
				t.Errorf("RoundTrip with a canceled context returned a response (status %d)", resp.StatusCode)
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("RoundTrip error = %v, want context.Canceled", err)
			}
			if got := tr.Requests(); len(got) != 0 {
				t.Errorf("Requests() = %v, want none for a canceled request", got)
			}
		})
	}
}
