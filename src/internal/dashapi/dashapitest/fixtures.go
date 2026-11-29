// Package dashapitest runs a fake Dash for tests: a real HTTP server
// (NewServer) and an in-memory transport (NewTransport) over the same
// handlers. Handlers map routes to fixtures captured from a real Dash and
// embedded from testdata. The fake serves API routes and /Dash/ pages on one
// port.
package dashapitest

import (
	"bytes"
	"embed"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

//go:embed testdata
var testdata embed.FS

// Handlers maps a route, "METHOD /path", to a fixture name or Block. A route
// lookup tries the exact "METHOD /path" first, then the longest key that ends
// in "/" and is a prefix of it, so "GET /Dash/" serves every page below
// /Dash/. No match is a 404.
type Handlers map[string]string

// Block is a handler that waits until the request context ends, then fails
// the request with the context's error.
const Block = "block"

// bigPage is the handler value of the page generated in code. It is not a
// fixture file, so testdata holds fixtures only.
const bigPage = "big_page"

// addrPlaceholder in a fixture body is replaced with the host:port the
// request was sent to, so captured load_urls point back at the fake.
const addrPlaceholder = "{{DASH_ADDR}}"

// DefaultHandlers maps each Dash route to its happy-path fixture, plus
// GET /Dash/big/page.html to a page of about 120 KB for pagination tests.
// Each call returns a new map, so a test may override routes in it.
func DefaultHandlers() Handlers {
	return Handlers{
		"GET /health":             "health_200",
		"GET /docsets/list":       "docsets_list_200",
		"GET /search":             "search_200",
		"GET /docsets/enable_fts": "enable_fts_200",
		"GET /Dash/":              "page_docset",
		"GET /Dash/big/page.html": bigPage,
	}
}

// Request is one request the fake received.
type Request struct {
	Method   string
	Path     string
	RawQuery string
	Port     int // the port the request was sent to
}

// reply is what a handler answers with.
type reply struct {
	status      int
	contentType string
	body        []byte
	block       bool
}

// notFound answers a request that matches no route, as http.NotFound does.
var notFound = reply{
	status:      http.StatusNotFound,
	contentType: "text/plain; charset=utf-8",
	body:        []byte("404 page not found\n"),
}

// fake holds the resolved routes and the requests received. Server and
// Transport share it.
type fake struct {
	routes map[string]reply

	mu       sync.Mutex
	requests []Request
}

// newFake resolves every handler value, failing the test on one that is not a
// fixture, Block or the big page, so a typo can't turn into a 404.
func newFake(t testing.TB, h Handlers) *fake {
	t.Helper()
	routes := make(map[string]reply, len(h))
	for route, name := range h {
		r, err := resolve(name)
		if err != nil {
			t.Fatalf("dashapitest: route %q: %v", route, err)
		}
		routes[route] = r
	}
	return &fake{routes: routes}
}

// receive records a request and returns the reply for it, with the address
// placeholder replaced by host.
func (f *fake) receive(req Request, host string) reply {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.mu.Unlock()

	r := f.route(req.Method + " " + req.Path)
	if !r.block {
		r.body = bytes.ReplaceAll(r.body, []byte(addrPlaceholder), []byte(host))
	}
	return r
}

func (f *fake) route(key string) reply {
	if r, ok := f.routes[key]; ok {
		return r
	}
	best, found := "", notFound
	for k, r := range f.routes {
		if strings.HasSuffix(k, "/") && strings.HasPrefix(key, k) && len(k) > len(best) {
			best, found = k, r
		}
	}
	return found
}

func (f *fake) recorded() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// resolve turns a handler value into a reply.
func resolve(name string) (reply, error) {
	switch name {
	case Block:
		return reply{block: true}, nil
	case bigPage:
		return reply{status: http.StatusOK, contentType: "text/html", body: bigPageHTML()}, nil
	}
	return loadFixture(name)
}

// loadFixture reads testdata/<name>: line 1 is "<status> <content-type>",
// the rest is the body, byte for byte.
func loadFixture(name string) (reply, error) {
	data, err := testdata.ReadFile("testdata/" + name)
	if err != nil {
		return reply{}, fmt.Errorf("unknown fixture %q: %w", name, err)
	}
	head, body, ok := strings.Cut(string(data), "\n")
	if !ok {
		return reply{}, fmt.Errorf("fixture %q has no header line", name)
	}
	code, ctype, ok := strings.Cut(head, " ")
	if !ok || ctype == "" {
		return reply{}, fmt.Errorf("fixture %q header %q is not \"<status> <content-type>\"", name, head)
	}
	status, err := strconv.Atoi(code)
	if err != nil {
		return reply{}, fmt.Errorf("fixture %q has a bad status %q: %w", name, code, err)
	}
	return reply{status: status, contentType: ctype, body: []byte(body)}, nil
}

// bigPageSections and bigPageParagraphs size the generated page to about
// 120 KB.
const (
	bigPageSections   = 114
	bigPageParagraphs = 3
)

const bigPageText = "Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod " +
	"tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis " +
	"nostrud exercitation ullamco laboris nisi ut aliquip ex ea commodo consequat. " +
	"Duis aute irure dolor in reprehenderit in voluptate velit esse cillum dolore."

// bigPageHTML is a stable page of numbered sections: each is a heading with
// id="sN" followed by paragraphs. It is built once and shared read-only.
var bigPageHTML = sync.OnceValue(func() []byte {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html>\n<head><title>Big page</title></head>\n<body>\n<h1>Big page</h1>\n")
	for s := 1; s <= bigPageSections; s++ {
		fmt.Fprintf(&b, "<h2 id=\"s%d\">Section %d</h2>\n", s, s)
		for p := 1; p <= bigPageParagraphs; p++ {
			fmt.Fprintf(&b, "<p>Section %d, paragraph %d. %s</p>\n", s, p, bigPageText)
		}
	}
	b.WriteString("</body>\n</html>\n")
	return []byte(b.String())
})
