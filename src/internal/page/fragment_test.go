package page

import "testing"

func TestParseFragment(t *testing.T) {
	tests := []struct {
		name    string
		loadURL string
		anchor  string
		ok      bool
	}{
		// The four Python TestParseFragment cases.
		{
			name:    "dash_ref form",
			loadURL: "http://127.0.0.1:1234/Dash/abc/Enumerable.html#//dash_ref_method%2Di%2Dsort%5Fby/Method/sort_by/0",
			anchor:  "method-i-sort_by", ok: true,
		},
		{name: "plain fragment", loadURL: "http://127.0.0.1:1234/page.html#some-anchor", anchor: "some-anchor", ok: true},
		{name: "no fragment", loadURL: "http://127.0.0.1:1234/page.html"},
		{name: "empty fragment", loadURL: "http://127.0.0.1:1234/page.html#"},

		// Fragments of load_urls captured from Dash 8.2.0 (src/internal/dash/testdata/load_urls.txt).
		{
			name:    "go dash_ref",
			loadURL: "http://127.0.0.1:50810/Dash/qrwirqkv/pkg.go.dev/context@go1.27.html#//dash_ref_WithTimeout/Function/WithTimeout/0",
			anchor:  "WithTimeout", ok: true,
		},
		{
			name:    "go dash_ref with encoded dash",
			loadURL: "http://127.0.0.1:50810/Dash/qrwirqkv/pkg.go.dev/context@go1.27.html#//dash_ref_example%2DWithTimeout/Sample/WithTimeout/0",
			anchor:  "example-WithTimeout", ok: true,
		},
		{
			name:    "cheatsheet dash_ref with encoded space",
			loadURL: "http://127.0.0.1:50810/Dash/nbommgbt/index.html#//dash_ref_Local%20Changes/Entry/Commit%20previously%20staged%20changes/0",
			anchor:  "Local Changes", ok: true,
		},
		{
			name:    "apple_ref is a plain fragment",
			loadURL: "http://127.0.0.1:50810/Dash/trpakiqb/doc/library/os.path.html#//apple_ref/Function/os.path.join",
			anchor:  "//apple_ref/Function/os.path.join", ok: true,
		},
		{
			name:    "dotted plain fragment",
			loadURL: "http://127.0.0.1:50810/Dash/pfosdihr/reference/reference.html#pytest.fixture",
			anchor:  "pytest.fixture", ok: true,
		},
		{
			name:    "upper-case plain fragment",
			loadURL: "http://127.0.0.1:50810/Dash/llnperrl/plpgsql-statements.html#PLPGSQL-STATEMENTS-SQL-ONEROW",
			anchor:  "PLPGSQL-STATEMENTS-SQL-ONEROW", ok: true,
		},
		{
			name:    "query and no fragment",
			loadURL: "http://127.0.0.1:50810/Dash/dash-apple-api/load?request_key=ls/documentation/uikit/uiview",
		},

		// Edge cases.
		{name: "percent-encoded plain fragment", loadURL: "http://127.0.0.1:1234/page.html#some%2Danchor%20x", anchor: "some-anchor x", ok: true},
		{name: "dash_ref without trailing path", loadURL: "http://127.0.0.1:1234/page.html#//dash_ref_Foo", anchor: "Foo", ok: true},
		// Python parity: the fragment is decoded first, then split on "/", so an
		// encoded slash ends the id.
		{name: "dash_ref with encoded slash in id", loadURL: "http://127.0.0.1:1234/page.html#//dash_ref_a%2Fb/Method/x/0", anchor: "a", ok: true},
		{name: "dash_ref with empty id", loadURL: "http://127.0.0.1:1234/page.html#//dash_ref_/Method/x/0"},
		{name: "bad escape in plain fragment", loadURL: "http://127.0.0.1:1234/page.html#%zz"},
		{name: "truncated escape in plain fragment", loadURL: "http://127.0.0.1:1234/page.html#100%"},
		{name: "bad escape in dash_ref id", loadURL: "http://127.0.0.1:1234/page.html#//dash_ref_%zz/Method/x/0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			anchor, ok := ParseFragment(tt.loadURL)
			if anchor != tt.anchor || ok != tt.ok {
				t.Errorf("ParseFragment(%q) = %q, %v, want %q, %v", tt.loadURL, anchor, ok, tt.anchor, tt.ok)
			}
		})
	}
}
