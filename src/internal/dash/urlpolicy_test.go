package dash

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// acceptCases are load_urls Check must accept, each with the exact target it
// must rebuild (design §10.2, "Output of phase 1"): http, a loopback IP
// literal with the input's port, the decoded path, the raw query, and nothing
// else (no fragment, no user, no RawPath, no ForceQuery).
var acceptCases = []struct {
	name string
	raw  string
	want url.URL
}{
	{
		name: "host 127.0.0.1",
		raw:  "http://127.0.0.1:50810/Dash/abc/index.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/index.html"},
	},
	{
		name: "host ::1",
		raw:  "http://[::1]:50810/Dash/abc/index.html",
		want: url.URL{Scheme: "http", Host: "[::1]:50810", Path: "/Dash/abc/index.html"},
	},
	{
		name: "host localhost normalized to 127.0.0.1",
		raw:  "http://localhost:50810/Dash/abc/index.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/index.html"},
	},
	{
		name: "port 1 lowest",
		raw:  "http://127.0.0.1:1/Dash/abc/index.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:1", Path: "/Dash/abc/index.html"},
	},
	{
		name: "port 65535 highest",
		raw:  "http://127.0.0.1:65535/Dash/abc/index.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:65535", Path: "/Dash/abc/index.html"},
	},
	{
		name: "trailing slash",
		raw:  "http://127.0.0.1:50810/Dash/abc/",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/"},
	},
	{
		name: "fragment dropped",
		raw:  "http://127.0.0.1:50810/Dash/abc/index.html#//dash_ref_Foo/Function/Foo/0",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/index.html"},
	},
	{
		// url.Parse lowercases the scheme; the target is rebuilt as "http".
		name: "scheme uppercase HTTP",
		raw:  "HTTP://127.0.0.1:50810/Dash/abc/index.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/index.html"},
	},
	{
		name: "scheme mixed case Http",
		raw:  "Http://localhost:50810/Dash/abc/index.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/index.html"},
	},
	{
		name: "single-encoded space in a segment",
		raw:  "http://127.0.0.1:50810/Dash/abc/user%20guide.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/user guide.html"},
	},
	{
		// The single-encoded twin of "other leftover escape": one decode
		// leaves no escape, so the rule on %2e, %2f and %5c does not apply.
		name: "single-encoded = in a segment",
		raw:  "http://127.0.0.1:50810/Dash/abc/operator%3D.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/operator=.html"},
	},
	{
		name: "path is decoded",
		raw:  "http://127.0.0.1:50810/Dash/abc/a%20b%2Dc.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/a b-c.html"},
	},
	{
		name: "raw query kept as is",
		raw:  "http://127.0.0.1:50810/Dash/dash-apple-api/load?request_key=ls/documentation/uikit/uiview",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/dash-apple-api/load", RawQuery: "request_key=ls/documentation/uikit/uiview"},
	},
	{
		name: "query is not subject to path rules",
		raw:  "http://127.0.0.1:50810/Dash/x/load?a=%2e%2e/..&b=%252f%5c",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/x/load", RawQuery: "a=%2e%2e/..&b=%252f%5c"},
	},
	{
		name: "query and fragment",
		raw:  "http://[::1]:51090/Dash/dash-man-page/load?query=ls(1)#top",
		want: url.URL{Scheme: "http", Host: "[::1]:51090", Path: "/Dash/dash-man-page/load", RawQuery: "query=ls(1)"},
	},
	{
		name: "empty query drops the trailing ?",
		raw:  "http://127.0.0.1:50810/Dash/abc/index.html?",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/index.html"},
	},

	// The path rules are exact: only whole "." and ".." segments and the three
	// leftover escapes %2e, %2f and %5c are refused, nothing wider.
	{
		name: "dots inside a segment",
		raw:  "http://127.0.0.1:50810/Dash/abc/a..b.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/a..b.html"},
	},
	{
		name: "segments starting with dots",
		raw:  "http://127.0.0.1:50810/Dash/abc/..foo/.bar",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/..foo/.bar"},
	},
	{
		name: "other leftover escape",
		raw:  "http://127.0.0.1:50810/Dash/abc/operator%253D.html",
		want: url.URL{Scheme: "http", Host: "127.0.0.1:50810", Path: "/Dash/abc/operator%3D.html"},
	},
}

// rejectCases are load_urls Check must reject, one row per rule of design
// §10.2, named after the rule.
var rejectCases = []struct {
	name string
	raw  string
}{
	// The URL itself.
	{"unparsable", "http://127.0.0.1:50810/Dash/%zz"},
	{"empty", ""},
	{"no scheme", "/Dash/abc/index.html"},
	{"scheme https", "https://127.0.0.1:50810/Dash/abc/index.html"},
	{"scheme file", "file:///Dash/abc/index.html"},
	{"scheme ftp", "ftp://127.0.0.1:50810/Dash/abc/index.html"},
	{"userinfo user", "http://user@127.0.0.1:50810/Dash/abc/index.html"},
	{"userinfo user and password", "http://user:pass@127.0.0.1:50810/Dash/abc/index.html"},
	{"userinfo hides another host", "http://127.0.0.1:50810@example.com/Dash/abc/index.html"},
	{"opaque", "http:127.0.0.1:50810/Dash/abc/index.html"},

	// Host literals.
	{"host other name", "http://example.com:50810/Dash/abc/index.html"},
	{"host other IP", "http://10.0.0.1:50810/Dash/abc/index.html"},
	{"host 127.0.0.2", "http://127.0.0.2:50810/Dash/abc/index.html"},
	{"host short form 127.1", "http://127.1:50810/Dash/abc/index.html"},
	{"host hex 0x7f.1", "http://0x7f.1:50810/Dash/abc/index.html"},
	{"host decimal 2130706433", "http://2130706433:50810/Dash/abc/index.html"},
	{"host octal 0177.0.0.1", "http://0177.0.0.1:50810/Dash/abc/index.html"},
	{"host 0.0.0.0", "http://0.0.0.0:50810/Dash/abc/index.html"},
	{"host trailing dot 127.0.0.1.", "http://127.0.0.1.:50810/Dash/abc/index.html"},
	{"host trailing dot localhost.", "http://localhost.:50810/Dash/abc/index.html"},
	{"host subdomain of localhost", "http://evil.localhost:50810/Dash/abc/index.html"},
	{"host IPv4-mapped IPv6", "http://[::ffff:127.0.0.1]:50810/Dash/abc/index.html"},
	{"host long form of ::1", "http://[0:0:0:0:0:0:0:1]:50810/Dash/abc/index.html"},
	{"host zone ID on ::1", "http://[::1%25lo0]:50810/Dash/abc/index.html"},
	{"host zone ID on fe80::1", "http://[fe80::1%25en0]:50810/Dash/abc/index.html"},
	{"host empty", "http://:50810/Dash/abc/index.html"},
	{"host uppercase LOCALHOST", "http://LOCALHOST:50810/Dash/abc/index.html"},
	{"host mixed case Localhost", "http://Localhost:50810/Dash/abc/index.html"},

	// Port.
	{"port missing", "http://127.0.0.1/Dash/abc/index.html"},
	{"port missing on localhost", "http://localhost/Dash/abc/index.html"},
	{"port missing on ::1", "http://[::1]/Dash/abc/index.html"},
	{"port empty", "http://127.0.0.1:/Dash/abc/index.html"},
	// url.Parse itself rejects this one: it pins that a parse error becomes
	// the policy error, not Check's own decimal rule.
	{"port non-numeric", "http://127.0.0.1:http/Dash/abc/index.html"},
	{"port zero", "http://127.0.0.1:0/Dash/abc/index.html"},
	{"port above 65535", "http://127.0.0.1:65536/Dash/abc/index.html"},
	{"port overflow", "http://127.0.0.1:99999999999999999999/Dash/abc/index.html"},
	{"port leading zero", "http://127.0.0.1:080/Dash/abc/index.html"},
	{"port leading zero on localhost", "http://localhost:050810/Dash/abc/index.html"},
	{"port all zeros", "http://127.0.0.1:00/Dash/abc/index.html"},

	// Decoded path: UTF-8.
	{"path invalid UTF-8", "http://127.0.0.1:50810/Dash/abc/%ff.html"},
	{"path overlong dot dot", "http://127.0.0.1:50810/Dash/%c0%ae%c0%ae/docsets/list"},

	// Decoded path: backslash and double slash.
	{"path backslash", "http://127.0.0.1:50810/Dash/abc\\index.html"},
	{"path encoded backslash", "http://127.0.0.1:50810/Dash/abc%5cindex.html"},
	{"path encoded backslash upper", "http://127.0.0.1:50810/Dash/abc%5Cindex.html"},
	{"path backslash dot dot", "http://127.0.0.1:50810/Dash/abc\\..\\..\\docsets\\list"},
	{"path double slash", "http://127.0.0.1:50810/Dash//abc/index.html"},
	{"path leading double slash", "http://127.0.0.1:50810//Dash/abc/index.html"},
	{"path encoded double slash", "http://127.0.0.1:50810/Dash/abc%2f%2findex.html"},
	{"path trailing double slash", "http://127.0.0.1:50810/Dash/abc//"},

	// Decoded path: dot segments.
	{"path dot segment", "http://127.0.0.1:50810/Dash/./abc/index.html"},
	{"path dot segment at end", "http://127.0.0.1:50810/Dash/abc/."},
	{"path dot dot segment", "http://127.0.0.1:50810/Dash/abc/../index.html"},
	{"path dot dot segment at end", "http://127.0.0.1:50810/Dash/abc/.."},
	{"path dot dot escapes allowlist", "http://127.0.0.1:50810/Dash/../docsets/enable_fts"},
	{"path encoded dot dot", "http://127.0.0.1:50810/Dash/%2e%2e/docsets/list"},
	{"path encoded dot dot upper", "http://127.0.0.1:50810/Dash/%2E%2E/docsets/list"},
	{"path encoded dot", "http://127.0.0.1:50810/Dash/%2e/abc/index.html"},
	{"path dot dot encoded slash", "http://127.0.0.1:50810/Dash/..%2Fdocsets/list"},
	{"path dot dot encoded slash lower", "http://127.0.0.1:50810/Dash/abc/..%2f..%2fhealth"},

	// Decoded path: leftover percent escapes (double encoding).
	{"path leftover %2e", "http://127.0.0.1:50810/Dash/%252e%252e/docsets/list"},
	{"path leftover %2E", "http://127.0.0.1:50810/Dash/%252E%252E/docsets/list"},
	{"path leftover %2f", "http://127.0.0.1:50810/Dash/abc%252fdef"},
	{"path leftover %2F", "http://127.0.0.1:50810/Dash/abc%252Fdef"},
	{"path leftover %5c", "http://127.0.0.1:50810/Dash/abc%255cdef"},
	{"path leftover %5C", "http://127.0.0.1:50810/Dash/abc%255Cdef"},

	// Decoded path: allowlist.
	{"path empty", "http://127.0.0.1:50810"},
	{"path root", "http://127.0.0.1:50810/"},
	{"path outside allowlist", "http://127.0.0.1:50810/abc/index.html"},
	{"path allowlist wrong case", "http://127.0.0.1:50810/dash/abc/index.html"},
	{"path allowlist prefix without slash", "http://127.0.0.1:50810/Dashboard/abc/index.html"},
	{"path allowlist without trailing slash", "http://127.0.0.1:50810/Dash"},
	{"path allowlist not at start", "http://127.0.0.1:50810/x/Dash/abc/index.html"},

	// Decoded path: API endpoints. The allowlist already refuses these; the
	// rows pin the endpoints by name, not an independent rule.
	{"API endpoint /health", "http://127.0.0.1:50810/health"},
	{"API endpoint /search", "http://127.0.0.1:50810/search?query=fmt"},
	{"API endpoint /docsets/list", "http://127.0.0.1:50810/docsets/list"},
	{"API endpoint /docsets/enable_fts", "http://127.0.0.1:50810/docsets/enable_fts?identifier=go"},
	{"API endpoint /docsets/ trailing slash", "http://127.0.0.1:50810/docsets/"},

	// The rejection message must be Printable-clean (design §10.2, residual
	// risk): assertPolicyError checks it on every row; these carry controls.
	{"message sanitizes bidi in host", "http://127.0.0.1\u202e:50810/Dash/abc/index.html"},
	{"message sanitizes controls in path", "http://127.0.0.1:50810/x/%e2%80%ae%c2%9b"},
}

// fuzzExtraSeeds are the traversal seeds design §10.2 names for FuzzCheck on
// top of the table rows.
var fuzzExtraSeeds = []string{
	"http://127.0.0.1:50810/Dash/../docsets/enable_fts",
	"http://127.0.0.1:50810/Dash/%2e%2e/docsets/enable_fts",
	"http://127.0.0.1:50810/Dash/..%2Fdocsets/enable_fts",
	"http://127.0.0.1:50810/Dash/%252e%252e/docsets/enable_fts",
	"http://127.0.0.1:50810/Dash/%c0%ae%c0%ae/docsets/enable_fts",
	"http://127.0.0.1:50810/Dash/..\\docsets\\enable_fts",
	"http://127.0.0.1:50810/Dash/..%5cdocsets%5cenable_fts",
	"http://127.0.0.1:50810/Dash/..%255cdocsets%255cenable_fts",
	"http://localhost:50810/Dash/%2E%2E%2Fhealth",
	"http://[::1]:50810/Dash/a/b/../../../search",
}

func TestCheckAccepts(t *testing.T) {
	for _, tt := range acceptCases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Check(tt.raw)
			if err != nil {
				t.Fatalf("Check(%q) error = %v, want nil", tt.raw, err)
			}
			if got != tt.want {
				t.Errorf("Check(%q) target = %#v, want %#v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestCheckRejects(t *testing.T) {
	for _, tt := range rejectCases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Check(tt.raw)
			if err == nil {
				t.Fatalf("Check(%q) = %q, nil; want an error", tt.raw, got.String())
			}
			assertPolicyError(t, err)
		})
	}
}

// Every load_url captured from Dash 8.2.0 in T0.3 must pass, and its target
// must keep the captured port, the decoded path and the raw query.
func TestCheckAcceptsCapturedLoadURLs(t *testing.T) {
	urls := readLoadURLs(t)
	if len(urls) == 0 {
		t.Fatal("testdata/load_urls.txt has no URLs")
	}
	for _, lu := range urls {
		raw := lu.raw
		t.Run(fmt.Sprintf("line %d", lu.line), func(t *testing.T) {
			got, err := Check(raw)
			if err != nil {
				t.Fatalf("Check(%q) error = %v, want nil", raw, err)
			}
			u, err := url.Parse(raw)
			if err != nil {
				t.Fatalf("url.Parse(%q): %v", raw, err)
			}
			want := url.URL{Scheme: "http", Host: "127.0.0.1:" + u.Port(), Path: u.Path, RawQuery: u.RawQuery}
			if got != want {
				t.Errorf("Check(%q) target = %#v, want %#v", raw, got, want)
			}
		})
	}
}

func FuzzCheck(f *testing.F) {
	for _, tt := range acceptCases {
		f.Add(tt.raw)
	}
	for _, tt := range rejectCases {
		f.Add(tt.raw)
	}
	for _, raw := range fuzzExtraSeeds {
		f.Add(raw)
	}
	for _, lu := range readLoadURLs(f) {
		f.Add(lu.raw)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		target, err := Check(raw)
		if err != nil {
			assertPolicyError(t, err)
			return
		}

		in, perr := url.Parse(raw)
		if perr != nil {
			t.Fatalf("Check accepted %q, which url.Parse rejects: %v", raw, perr)
		}
		checked := in.Path

		if target.Scheme != "http" || target.User != nil || target.Opaque != "" || target.Fragment != "" {
			t.Fatalf("Check(%q) target = %#v: want plain http with no user, opaque or fragment", raw, target)
		}
		if target.Path != checked {
			t.Fatalf("Check(%q) target path = %q, want the checked path %q", raw, target.Path, checked)
		}
		if target.RawQuery != in.RawQuery {
			t.Fatalf("Check(%q) target query = %q, want %q", raw, target.RawQuery, in.RawQuery)
		}

		// What goes on the wire: Go re-escapes the target, and the result
		// must decode, after dot-segment removal, back to the checked path,
		// still under the allowlist.
		wire := target.String()
		back, perr := url.Parse(wire)
		if perr != nil {
			t.Fatalf("Check(%q) target %q does not parse: %v", raw, wire, perr)
		}
		if got := removeDotSegments(back.Path); got != checked {
			t.Fatalf("Check(%q) target %q decodes to path %q, want %q", raw, wire, got, checked)
		}
		if !strings.HasPrefix(back.Path, "/Dash/") {
			t.Fatalf("Check(%q) target %q path %q lost the /Dash/ prefix", raw, wire, back.Path)
		}

		// The host is the checked loopback literal and the port is the input's.
		wantHost := in.Hostname()
		if wantHost == "localhost" {
			wantHost = "127.0.0.1"
		}
		if wantHost != "127.0.0.1" && wantHost != "::1" {
			t.Fatalf("Check accepted %q with host %q", raw, in.Hostname())
		}
		if back.Hostname() != wantHost || back.Port() != in.Port() {
			t.Fatalf("Check(%q) target %q host %q port %q, want host %q port %q",
				raw, wire, back.Hostname(), back.Port(), wantHost, in.Port())
		}
		if back.User != nil || back.Fragment != "" {
			t.Fatalf("Check(%q) target %q has user info or a fragment", raw, wire)
		}
	})
}

// assertPolicyError fails unless err is the one rejection Check returns: a
// *dashapi.Error with InvalidInput, the use-a-search-URL hint, and a message
// that is already Printable-clean, since any URL in it comes from the agent
// (design §10.2: every URL in an error message goes through Printable).
func assertPolicyError(t *testing.T, err error) {
	t.Helper()
	var de *dashapi.Error
	if !errors.As(err, &de) {
		t.Fatalf("error = %T %v, want *dashapi.Error", err, err)
	}
	if de.Kind != dashapi.InvalidInput {
		t.Errorf("Kind = %v, want InvalidInput", de.Kind)
	}
	if de.Hint != dashapi.HintUseSearchURL {
		t.Errorf("Hint = %q, want HintUseSearchURL", de.Hint)
	}
	if de.Msg == "" {
		t.Error("Msg is empty")
	}
	if p := dashapi.Printable(de.Msg); p != de.Msg {
		t.Errorf("Msg %q is not Printable-clean", de.Msg)
	}
}

// loadURL is one URL of testdata/load_urls.txt and its 1-based line number.
type loadURL struct {
	line int
	raw  string
}

// readLoadURLs returns the non-blank lines of testdata/load_urls.txt.
func readLoadURLs(tb testing.TB) []loadURL {
	tb.Helper()
	path := filepath.Join("testdata", "load_urls.txt")
	f, err := os.Open(path) //nolint:gosec // G304: fixed path to a checked-in test fixture
	if err != nil {
		tb.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	var urls []loadURL
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			urls = append(urls, loadURL{line: n, raw: line})
		}
	}
	if err := sc.Err(); err != nil {
		tb.Fatalf("read %s: %v", path, err)
	}
	return urls
}

// removeDotSegments is RFC 3986 §5.2.4 for an absolute path: it drops "."
// segments and lets ".." remove the segment before it. A trailing "." or ".."
// leaves a trailing slash.
func removeDotSegments(p string) string {
	if !strings.HasPrefix(p, "/") {
		return p
	}
	segs := strings.Split(p[1:], "/")
	out := make([]string, 0, len(segs))
	for i, s := range segs {
		last := i == len(segs)-1
		switch s {
		case ".":
			if last {
				out = append(out, "")
			}
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			if last {
				out = append(out, "")
			}
		default:
			out = append(out, s)
		}
	}
	return "/" + strings.Join(out, "/")
}
