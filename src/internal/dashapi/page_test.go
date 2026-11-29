package dashapi

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// pageTarget builds a target the way dash.Check does: scheme, a host literal,
// the decoded path and the raw query, never a parsed input host.
func pageTarget(host, path, rawQuery string) url.URL {
	return url.URL{Scheme: "http", Host: host, Path: path, RawQuery: rawQuery}
}

func TestPageGoesToTargetNotBase(t *testing.T) {
	api := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	docs := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	c := New(mustParseURL(t, api.URL), nil)

	// A decoded path with characters Go must escape, and a raw query whose
	// order and escaping must survive as sent.
	const (
		path     = "/Dash/abcd/a b/ü%.html"
		rawQuery = "z=1&a=%2F%20+x&a=2&b"
	)
	body, err := c.Page(t.Context(), pageTarget(fakeAddr(t, docs), path, rawQuery))
	if err != nil {
		t.Fatalf("Page() error = %v, want nil", err)
	}
	if want := fixtureBody(t, "page_docset"); !bytes.Equal(body, want) {
		t.Errorf("Page() body = %d bytes, want the %d-byte page_docset body", len(body), len(want))
	}
	if got := api.Requests(); len(got) != 0 {
		t.Errorf("base (API) server got %+v, want no requests", got)
	}
	checkOneRequest(t, docs, path, rawQuery)
}

// Both loopback IP literals are accepted, and the request goes to the
// target's port, not the client's base port.
func TestPageAcceptsLoopbackLiterals(t *testing.T) {
	for _, host := range []string{"127.0.0.1:50810", "[::1]:50810"} {
		t.Run(host, func(t *testing.T) {
			tr := dashapitest.NewTransport(t, dashapitest.DefaultHandlers())
			c := New(mustParseURL(t, "http://127.0.0.1:50001"), tr)

			body, err := c.Page(t.Context(), pageTarget(host, "/Dash/abcd/index.html", "x=1"))
			if err != nil {
				t.Fatalf("Page(%s) error = %v, want nil", host, err)
			}
			if len(body) == 0 {
				t.Error("Page() body is empty, want the page_docset body")
			}
			reqs := tr.Requests()
			want := dashapitest.Request{Method: http.MethodGet, Path: "/Dash/abcd/index.html", RawQuery: "x=1", Port: 50810}
			if len(reqs) != 1 || reqs[0] != want {
				t.Errorf("requests = %+v, want exactly %+v", reqs, want)
			}
		})
	}
}

// Page refuses any target but plain http to one of the two loopback IP
// literals with a canonical decimal port, before sending anything. dash.Check
// normalizes localhost to 127.0.0.1, so Page sees only literals (design
// §10.2, phase 2: the backstop behind Check).
func TestPageRefusesNonLoopbackTarget(t *testing.T) {
	const path = "/Dash/abcd/index.html"
	tests := []struct {
		name   string
		target url.URL
	}{
		{"localhost", pageTarget("localhost:50810", path, "")},
		{"example.com", pageTarget("example.com:50810", path, "")},
		{"127.0.0.2", pageTarget("127.0.0.2:50810", path, "")},
		{"127.1", pageTarget("127.1:50810", path, "")},
		{"0.0.0.0", pageTarget("0.0.0.0:50810", path, "")},
		{"[::]", pageTarget("[::]:50810", path, "")},
		{"IPv4-mapped loopback", pageTarget("[::ffff:127.0.0.1]:50810", path, "")},
		{"trailing dot", pageTarget("127.0.0.1.:50810", path, "")},
		// A zone on the accepted literal: netip.ParseAddr("::1%lo0") parses
		// and IsLoopback() is true, so a zone-blind check would let it pass.
		// url.Parse stores the zone unescaped in Host.
		{"zone on ::1", pageTarget("[::1%lo0]:50810", path, "")},
		{"zone on link-local", pageTarget("[fe80::1%en0]:50810", path, "")},
		{"10.0.0.1", pageTarget("10.0.0.1:50810", path, "")},
		{"empty host", pageTarget("", path, "")},
		// url.URL.String() writes Opaque in place of Host and path, so a
		// check on Hostname() alone would send this to example.com.
		{"opaque overrides a loopback host", url.URL{Scheme: "http", Host: "127.0.0.1:50810", Opaque: "//example.com:50810/Dash/x"}},

		// Scheme and user info.
		{"https", url.URL{Scheme: "https", Host: "127.0.0.1:50810", Path: path}},
		{"no scheme", url.URL{Host: "127.0.0.1:50810", Path: path}},
		{"user info", url.URL{Scheme: "http", User: url.UserPassword("u", "p"), Host: "127.0.0.1:50810", Path: path}},

		// Port: present, decimal, 1..65535, canonical. Without the port check
		// "127.0.0.1:" would dial port 80.
		{"no port", pageTarget("127.0.0.1", path, "")},
		{"empty port", pageTarget("127.0.0.1:", path, "")},
		{"port 0", pageTarget("127.0.0.1:0", path, "")},
		{"port 65536", pageTarget("127.0.0.1:65536", path, "")},
		{"leading-zero port", pageTarget("127.0.0.1:050810", path, "")},
		{"signed port", pageTarget("127.0.0.1:+80", path, "")},
		{"[::1] without a port", pageTarget("[::1]", path, "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Every port of the in-memory fake answers, so any request that
			// goes out is recorded, whatever its host.
			tr := dashapitest.NewTransport(t, dashapitest.DefaultHandlers())
			c := New(mustParseURL(t, "http://127.0.0.1:50001"), tr)

			body, err := c.Page(t.Context(), tt.target)
			checkErr(t, err, InvalidInput, HintUseSearchURL)
			if body != nil {
				t.Errorf("body = %d bytes, want nil", len(body))
			}
			if got := tr.Requests(); len(got) != 0 {
				t.Errorf("requests = %+v, want none", got)
			}
		})
	}
}

func TestPage404IsStale(t *testing.T) {
	c, srv := newFakeClient(t, dashapitest.Handlers{"GET /Dash/": "page_404"})

	_, err := c.Page(t.Context(), pageTarget(fakeAddr(t, srv), "/Dash/abcd/gone.html", ""))
	checkErr(t, err, Failed, HintStaleURL)
}

// A dial error on the target's port means the doc server moved: Failed with
// the stale hint, never Unavailable (which would trigger the §6.2 re-run).
func TestPageDialErrorIsStale(t *testing.T) {
	c, api := newFakeClient(t, nil)
	closed := mustParseURL(t, closedServerURL(t))

	_, err := c.Page(t.Context(), pageTarget(closed.Host, "/Dash/abcd/index.html", ""))
	checkErr(t, err, Failed, HintStaleURL)
	if got := api.Requests(); len(got) != 0 {
		t.Errorf("base (API) server got %+v, want no requests", got)
	}
}

// The page limit is 16 MiB (design §7.1): a body of exactly the limit comes
// back, one byte more is Failed.
func TestPageBodyLimit(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		wantErr bool
	}{
		{"16 MiB is returned", 16 << 20, false},
		{"16 MiB + 1 is Failed", 16<<20 + 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page := bytes.Repeat([]byte("a"), tt.size)
			docs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write(page)
			}))
			t.Cleanup(docs.Close)
			c := New(mustParseURL(t, "http://127.0.0.1:50001"), nil)

			body, err := c.Page(t.Context(), pageTarget(mustParseURL(t, docs.URL).Host, "/Dash/big.html", ""))
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("Page() error = %v, want nil", err)
				}
				if len(body) != tt.size {
					t.Errorf("body = %d bytes, want %d", len(body), tt.size)
				}
				return
			}
			checkErr(t, err, Failed, "")
		})
	}
}

// The URL in an error message goes through Printable: a query that carries
// bidi or C1 controls can't inject them into the terminal or the agent's text.
func TestPageErrorURLIsPrintable(t *testing.T) {
	c, _ := newFakeClient(t, nil)
	closed := mustParseURL(t, closedServerURL(t))

	_, err := c.Page(t.Context(), pageTarget(closed.Host, "/Dash/x", "a=\u202e\u009b31m"))
	msg := checkErr(t, err, Failed, HintStaleURL)
	for _, r := range []string{"\u202e", "\u009b"} {
		if strings.Contains(msg, r) {
			t.Errorf("Msg %q contains control %U", msg, []rune(r)[0])
		}
	}
	if !strings.Contains(msg, closed.Host) {
		t.Errorf("Msg %q does not name the target %s", msg, closed.Host)
	}
}
