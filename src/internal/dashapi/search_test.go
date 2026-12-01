package dashapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

func TestSearchQueryString(t *testing.T) {
	tests := []struct {
		name string
		q    SearchQuery
		want url.Values
	}{
		{
			"snippets on",
			SearchQuery{Query: "WithTimeout", DocsetIdentifiers: "ezfkjafw", Snippets: true, MaxResults: 100},
			url.Values{"query": {"WithTimeout"}, "docset_identifiers": {"ezfkjafw"}, "search_snippets": {"true"}, "max_results": {"100"}},
		},
		{
			"snippets off",
			SearchQuery{Query: "ls", DocsetIdentifiers: "wxulhiyt", Snippets: false, MaxResults: 1},
			url.Values{"query": {"ls"}, "docset_identifiers": {"wxulhiyt"}, "search_snippets": {"false"}, "max_results": {"1"}},
		},
		{
			// docset_identifiers goes out verbatim: not split, trimmed or
			// deduplicated; the query keeps its metacharacters.
			"metacharacters and identifiers verbatim",
			SearchQuery{Query: "a b+c&d=e#f", DocsetIdentifiers: " go, python,go ,", Snippets: true, MaxResults: 1000},
			url.Values{"query": {"a b+c&d=e#f"}, "docset_identifiers": {" go, python,go ,"}, "search_snippets": {"true"}, "max_results": {"1000"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, srv := newFakeClient(t, nil)

			if _, err := c.Search(t.Context(), tt.q); err != nil {
				t.Fatalf("Search(%+v) error = %v, want nil", tt.q, err)
			}
			reqs := srv.Requests()
			if len(reqs) != 1 || reqs[0].Method != http.MethodGet || reqs[0].Path != "/search" {
				t.Fatalf("requests = %+v, want one GET /search", reqs)
			}
			got, err := url.ParseQuery(reqs[0].RawQuery)
			if err != nil {
				t.Fatalf("ParseQuery(%q): %v", reqs[0].RawQuery, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("query %q decodes to %v, want exactly %v", reqs[0].RawQuery, got, tt.want)
			}
		})
	}
}

func TestSearchParsesFixtures(t *testing.T) {
	const loadURLPrefix = "/Dash/qrwirqkv/pkg.go.dev/context@go1.27.html#//dash_ref_"
	tests := []struct {
		name    string
		fixture string
		want    func(addr string) SearchResponse
	}{
		{"search_200", "search_200", func(addr string) SearchResponse {
			return SearchResponse{Results: []SearchResult{
				{Name: "WithTimeout", Type: "Function", Platform: strPtr("go"), LoadURL: "http://" + addr + loadURLPrefix + "WithTimeout/Function/WithTimeout/0", Docset: strPtr("Go"), Description: strPtr("context")},
				{Name: "WithTimeout", Type: "Sample", Platform: strPtr("go"), LoadURL: "http://" + addr + loadURLPrefix + "example%2DWithTimeout/Sample/WithTimeout/0", Docset: strPtr("Go"), Description: strPtr("context")},
				{Name: "WithTimeoutCause", Type: "Function", Platform: strPtr("go"), LoadURL: "http://" + addr + loadURLPrefix + "WithTimeoutCause/Function/WithTimeoutCause/0", Docset: strPtr("Go"), Description: strPtr("context")},
			}}
		}},
		{"message and a {} entry", "search_message", func(addr string) SearchResponse {
			return SearchResponse{
				Results: []SearchResult{
					{Name: "WithTimeout", Type: "Function", Platform: strPtr("go"), LoadURL: "http://" + addr + loadURLPrefix + "WithTimeout/Function/WithTimeout/0", Docset: strPtr("Go"), Description: strPtr("context")},
				},
				Message: strPtr("Full-text search index is still being built for Bash; results may be incomplete."),
			}
		}},
		{"snippet: absent optional fields stay nil", "search_snippet", func(addr string) SearchResponse {
			return SearchResponse{Results: []SearchResult{
				{Name: "Python print dashclispike", Type: "Snippet", LoadURL: "http://" + addr + "/Dash/dash-snippet/1", Language: strPtr("Python")},
			}}
		}},
		{"special characters are kept", "search_special_chars", func(addr string) SearchResponse {
			return SearchResponse{Results: []SearchResult{
				{
					Name:        "<script> & `tick`\nname",
					Type:        "Element",
					Platform:    strPtr("html"),
					LoadURL:     "http://" + addr + "/Dash/abcdefgh/script.html#//dash_ref/Element/script/0",
					Docset:      strPtr("HTML"),
					Description: strPtr("Use <script> & `code`\nsecond line"),
				},
			}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, srv := newFakeClient(t, dashapitest.Handlers{"GET /search": tt.fixture})

			got, err := c.Search(t.Context(), SearchQuery{Query: "q", DocsetIdentifiers: "x", Snippets: true, MaxResults: 100})
			if err != nil {
				t.Fatalf("Search() error = %v, want nil", err)
			}
			checkJSON(t, got, tt.want(fakeAddr(t, srv)))
		})
	}
}

// [{}] is Dash's "no results": it decodes to no results, not one empty one.
func TestSearchEmptyEntryOnly(t *testing.T) {
	for _, fixture := range []string{"search_empty", "search_empty_multi"} {
		t.Run(fixture, func(t *testing.T) {
			c, _ := newFakeClient(t, dashapitest.Handlers{"GET /search": fixture})

			got, err := c.Search(t.Context(), SearchQuery{Query: "q", DocsetIdentifiers: "x", Snippets: true, MaxResults: 100})
			if err != nil {
				t.Fatalf("Search() error = %v, want nil", err)
			}
			if len(got.Results) != 0 {
				t.Errorf("Results = %d entries, want none", len(got.Results))
			}
			if got.Message != nil {
				t.Errorf("Message = %q, want nil", *got.Message)
			}
		})
	}
}

// hit is a minimal wire result named n.
func hit(n string) string {
	return fmt.Sprintf(`{"name":%q,"type":"Function","load_url":"http://127.0.0.1:50810/Dash/x/%s.html"}`, n, n)
}

func hitResult(n string) SearchResult {
	return SearchResult{Name: n, Type: "Function", LoadURL: "http://127.0.0.1:50810/Dash/x/" + n + ".html"}
}

// Dash sends up to max_results+1 entries, the extra one possibly {}. The
// client drops {} first, then keeps the first MaxResults.
func TestSearchClipsToMaxResults(t *testing.T) {
	tests := []struct {
		name    string
		entries []string
		max     int
		want    []string
	}{
		{"max+1 real entries", []string{hit("a"), hit("b"), hit("c")}, 2, []string{"a", "b"}},
		{"max+1 with a trailing {}", []string{hit("a"), hit("b"), "{}"}, 2, []string{"a", "b"}},
		{"{} dropped before clipping", []string{hit("a"), "{}", hit("b")}, 2, []string{"a", "b"}},
		{"leading {} dropped before clipping", []string{"{}", hit("a"), hit("b"), hit("c")}, 2, []string{"a", "b"}},
		{"max of 1", []string{"{}", hit("a"), hit("b")}, 1, []string{"a"}},
		{"fewer than max", []string{hit("a"), "{}"}, 5, []string{"a"}},
		{"exactly max", []string{hit("a"), hit("b")}, 2, []string{"a", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := rawClient(t, http.StatusOK, `{"results":[`+strings.Join(tt.entries, ",")+`]}`)

			got, err := c.Search(t.Context(), SearchQuery{Query: "q", DocsetIdentifiers: "x", Snippets: true, MaxResults: tt.max})
			if err != nil {
				t.Fatalf("Search() error = %v, want nil", err)
			}
			want := make([]SearchResult, 0, len(tt.want))
			for _, n := range tt.want {
				want = append(want, hitResult(n))
			}
			checkJSON(t, got.Results, want)
		})
	}
}

func TestSearchPrintable(t *testing.T) {
	// search_special_chars' text plus control characters: \u001b ESC,
	// U+202E RIGHT-TO-LEFT OVERRIDE, \u0007 BEL, \u0085 NEL (C1), U+2066 LRI.
	// load_url is Dash-provided text too (design §12) and is printed verbatim
	// in Markdown (§8.5), so it is sanitized like every other field.
	const body = `{"results":[{` +
		`"docset":"HTML\u001b[0m",` +
		`"description":"Use <script> & ` + "`code`" + `\nsecond\u202eline",` +
		`"load_url":"http://127.0.0.1:50810/Dash/abcdefgh/a\u001bb\u202ec.html",` +
		`"name":"<script> & ` + "`tick`" + `\nname\u0007",` +
		`"type":"Elem\u0085ent",` +
		`"platform":"ht\u2066ml",` +
		`"language":"Py\u200fthon\t3",` +
		`"tags":"a\u0000b"` +
		`},{}],"message":"Index\u001b]0;owned\u0007 building; 日本語 😀"}`
	c := rawClient(t, http.StatusOK, body)

	got, err := c.Search(t.Context(), SearchQuery{Query: "q", DocsetIdentifiers: "x", Snippets: true, MaxResults: 100})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	checkJSON(t, got, SearchResponse{Results: []SearchResult{{
		Name:        "<script> & `tick`\nname?",
		Type:        "Elem?ent",
		Platform:    strPtr("ht?ml"),
		LoadURL:     "http://127.0.0.1:50810/Dash/abcdefgh/a?b?c.html",
		Docset:      strPtr("HTML?[0m"),
		Description: strPtr("Use <script> & `code`\nsecond?line"),
		Language:    strPtr("Py?thon\t3"),
		Tags:        strPtr("a?b"),
	}}, Message: strPtr("Index?]0;owned? building; 日本語 😀")})
}

// Security audit A-102: SKILL.md tells agents to single-quote load_urls in
// shell, so a "'" from a docset file name must not reach them raw. load_url's
// "'" becomes "%27" in the path and the fragment; other fields keep "'".
func TestSearchLoadURLQuoteEscaped(t *testing.T) {
	const body = `{"results":[{` +
		`"name":"it's","type":"Function",` +
		`"load_url":"http://127.0.0.1:50001/Dash/abc/a'b.html#x'y",` +
		`"docset":"Bob's Docs"` +
		`},{` +
		`"name":"already","type":"Function",` +
		`"load_url":"http://127.0.0.1:50001/Dash/abc/a%27b.html"` +
		`},{` +
		`"name":"invisible","type":"Function",` +
		`"load_url":"http://127.0.0.1:50001/Dash/abc/q\u200b'\udb40\udc41.html"` +
		`}]}`
	c := rawClient(t, http.StatusOK, body)

	got, err := c.Search(t.Context(), SearchQuery{Query: "q", DocsetIdentifiers: "x", Snippets: false, MaxResults: 100})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	checkJSON(t, got, SearchResponse{Results: []SearchResult{
		{
			Name:    "it's",
			Type:    "Function",
			LoadURL: "http://127.0.0.1:50001/Dash/abc/a%27b.html#x%27y",
			Docset:  strPtr("Bob's Docs"),
		},
		{
			Name:    "already",
			Type:    "Function",
			LoadURL: "http://127.0.0.1:50001/Dash/abc/a%27b.html",
		},
		{
			Name:    "invisible",
			Type:    "Function",
			LoadURL: "http://127.0.0.1:50001/Dash/abc/q%27.html",
		},
	}})
	for _, r := range got.Results {
		if strings.Contains(r.LoadURL, "'") {
			t.Errorf("LoadURL = %q, want no single quote", r.LoadURL)
		}
	}
}

func TestSearchErrors(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		kind    Kind
		hint    string
	}{
		{"400 docset not found", "search_400_docset", Failed, HintListDocsets},
		{"400 no docsets found", "search_400_nodocsets", Failed, HintSelectDocsets},
		{"403 trial expired", "trial_403", TrialExpired, HintTrialExpired},
		{"malformed JSON", "malformed_json", Failed, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newFakeClient(t, dashapitest.Handlers{"GET /search": tt.fixture})

			_, err := c.Search(t.Context(), SearchQuery{Query: "q", DocsetIdentifiers: "nosuchid", Snippets: false, MaxResults: 100})
			checkErr(t, err, tt.kind, tt.hint)
		})
	}
}

// Dash's "no results" entry is {} or null; whitespace around or inside it
// does not make it a result. An object with only keys the client does not
// know is still a result, not an empty entry.
func TestSearchDropsEmptyEntriesKeepsUnknownKeys(t *testing.T) {
	tests := []struct {
		name    string
		entries []string
		want    []SearchResult
	}{
		{"{}", []string{"{}", hit("a")}, []SearchResult{hitResult("a")}},
		{"{} with inner whitespace", []string{"{ \n }", hit("a"), "{\t\r\n }"}, []SearchResult{hitResult("a")}},
		{"null", []string{"null", hit("a")}, []SearchResult{hitResult("a")}},
		{"null with surrounding whitespace", []string{hit("a"), " null ", "\n\tnull\r\n"}, []SearchResult{hitResult("a")}},
		{"only empty entries", []string{"{}", " null ", "{ \n }"}, []SearchResult{}},
		{"unknown keys only is kept", []string{`{"score":3,"extra":"x"}`, hit("a")}, []SearchResult{{}, hitResult("a")}},
		{"explicit null known key is kept", []string{`{"tags":null}`}, []SearchResult{{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := rawClient(t, http.StatusOK, `{"results":[`+strings.Join(tt.entries, ",")+`]}`)

			got, err := c.Search(t.Context(), SearchQuery{Query: "q", DocsetIdentifiers: "x", Snippets: true, MaxResults: 100})
			if err != nil {
				t.Fatalf("Search() error = %v, want nil", err)
			}
			checkJSON(t, got.Results, tt.want)
		})
	}
}

// An entry that is not an object, or an object with a wrongly typed known
// field, is a decode error: Failed, no hint, and a message that reads as a
// decode failure without leaking Go's anonymous struct or map types.
func TestSearchBadEntryIsDecodeFailure(t *testing.T) {
	tests := []struct {
		name  string
		entry string
	}{
		{"string", `"x"`},
		{"number", `1`},
		{"array", `[1]`},
		{"bool", `true`},
		{"wrongly typed name", `{"name":1}`},
		{"wrongly typed optional field", `{"name":"a","tags":[1]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := rawClient(t, http.StatusOK, `{"results":[`+hit("a")+`,`+tt.entry+`]}`)

			got, err := c.Search(t.Context(), SearchQuery{Query: "q", DocsetIdentifiers: "x", Snippets: true, MaxResults: 100})
			msg := checkErr(t, err, Failed, "")
			if !strings.Contains(msg, "could not be decoded") {
				t.Errorf("Msg = %q, want it to contain %q", msg, "could not be decoded")
			}
			for _, leak := range []string{"struct {", "map["} {
				if strings.Contains(msg, leak) {
					t.Errorf("Msg = %q, want no %q in it", msg, leak)
				}
			}
			if len(got.Results) != 0 || got.Message != nil {
				t.Errorf("Search() = %+v, want the zero SearchResponse on error", got)
			}
		})
	}
}

// The limit is checked before an entry is looked at: an entry past
// MaxResults is never decoded, so a bad one there is not an error.
func TestSearchBadEntryPastMaxResultsIsIgnored(t *testing.T) {
	c := rawClient(t, http.StatusOK, `{"results":[`+hit("a")+`,"x"]}`)

	got, err := c.Search(t.Context(), SearchQuery{Query: "q", DocsetIdentifiers: "x", Snippets: true, MaxResults: 1})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	checkJSON(t, got.Results, []SearchResult{hitResult("a")})
}

// isEmptyEntry spots Dash's "no results" entry on the raw JSON: null, or an
// object with no members, with any JSON whitespace around or inside it.
func TestIsEmptyEntry(t *testing.T) {
	tests := []struct {
		raw  string
		want bool
	}{
		{`{}`, true},
		{`{ }`, true},
		{"{ \n }", true},
		{"{\t\r\n }", true},
		{" {} ", true},
		{"\n\t{}\r\n", true},
		{`null`, true},
		{` null `, true},
		{"\r\nnull\t", true},
		{`{"name":"a"}`, false},
		{`{"score":3}`, false},
		{`{"":null}`, false},
		{`{ "tags" : null }`, false},
		{`[]`, false},
		{`"null"`, false},
		{`""`, false},
		{`"{}"`, false},
		{`0`, false},
		{`false`, false},
		{``, false},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.raw), func(t *testing.T) {
			if got := isEmptyEntry(json.RawMessage(tt.raw)); got != tt.want {
				t.Errorf("isEmptyEntry(%q) = %v, want %v", tt.raw, got, tt.want)
			}
		})
	}
}
