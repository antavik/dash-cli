package dashapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// Helpers shared by the dashapi test files.

func strPtr(s string) *string { return &s }

func mustParseURL(t *testing.T, raw string) url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	return *u
}

// jsonOf marshals v for comparison and failure messages; nil pointers show
// as null.
func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// checkJSON compares got and want through their JSON form, which shows nil
// pointers as null.
func checkJSON(t *testing.T, got, want any) {
	t.Helper()
	if g, w := jsonOf(t, got), jsonOf(t, want); g != w {
		t.Errorf("got\n  %s\nwant\n  %s", g, w)
	}
}

// newFakeClient starts the fake Dash with DefaultHandlers plus overrides and
// returns a client on it with the default transport.
func newFakeClient(t *testing.T, overrides dashapitest.Handlers) (*Client, *dashapitest.Server) {
	t.Helper()
	h := dashapitest.DefaultHandlers()
	for route, fixture := range overrides {
		h[route] = fixture
	}
	srv := dashapitest.NewServer(t, h)
	return New(mustParseURL(t, srv.URL), nil), srv
}

// fakeAddr is the host:port of a fake server URL, as {{DASH_ADDR}} becomes.
func fakeAddr(t *testing.T, srv *dashapitest.Server) string {
	t.Helper()
	return mustParseURL(t, srv.URL).Host
}

// rawClient returns a client on a plain httptest server that answers every
// request with status and body. It serves synthetic bodies the captured
// fixtures don't cover (control characters, notices, clipping).
func rawClient(t *testing.T, status int, body string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return New(mustParseURL(t, srv.URL), nil)
}

// closedServerURL returns the URL of an httptest server that is already
// closed: a real socket nobody listens on.
func closedServerURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	raw := srv.URL
	srv.Close()
	return raw
}

// fixtureBody returns the body of a dashapitest fixture: everything after
// the "<status> <content-type>" header line.
func fixtureBody(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("dashapitest", "testdata", name)) //nolint:gosec // G304: names are fixture names chosen by the test
	if err != nil {
		t.Fatal(err)
	}
	_, body, ok := strings.Cut(string(data), "\n")
	if !ok {
		t.Fatalf("fixture %s has no header line", name)
	}
	return []byte(body)
}

// checkOneRequest asserts the fake got exactly one GET to path with rawQuery.
func checkOneRequest(t *testing.T, srv *dashapitest.Server, path, rawQuery string) {
	t.Helper()
	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %+v, want exactly one", reqs)
	}
	want := dashapitest.Request{Method: http.MethodGet, Path: path, RawQuery: rawQuery, Port: reqs[0].Port}
	if reqs[0] != want {
		t.Errorf("request = %+v, want %+v", reqs[0], want)
	}
}

// asError asserts err is a *Error and returns it.
func asError(t *testing.T, err error) *Error {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil, want a *dashapi.Error")
	}
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("error = %T %v, want a *dashapi.Error", err, err)
	}
	return e
}

// checkErr asserts err is a *Error with kind and hint ("" for none) and
// returns its Msg.
func checkErr(t *testing.T, err error, kind Kind, hint string) string {
	t.Helper()
	e := asError(t, err)
	if e.Kind != kind || e.Hint != hint {
		t.Errorf("Kind, Hint = %v, %q, want %v, %q", e.Kind, e.Hint, kind, hint)
	}
	return e.Msg
}
