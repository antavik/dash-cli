package dash

import (
	"encoding/json"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

func strPtr(s string) *string { return &s }

func intPtr(n int) *int { return &n }

// Key names and order follow design §5.2. Optional fields have no omitempty,
// so nil pointers are null; empty slices are [].
func TestOutTypesMarshal(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{
			name: "DocsetResults empty",
			in:   DocsetResults{Docsets: []dashapi.Docset{}},
			want: `{"docsets":[],"truncated":false,"total":0,"error":null}`,
		},
		{
			name: "DocsetResults all set",
			in: DocsetResults{
				Docsets:   []dashapi.Docset{{Name: "Go", Identifier: "go", Platform: "go", FullTextSearch: "enabled"}},
				Truncated: true,
				Total:     7,
				Error:     strPtr("boom"),
			},
			want: `{"docsets":[{"name":"Go","identifier":"go","platform":"go","full_text_search":"enabled","notice":null}],"truncated":true,"total":7,"error":"boom"}`,
		},
		{
			name: "SearchResults empty",
			in:   SearchResults{Results: []dashapi.SearchResult{}},
			want: `{"results":[],"truncated":false,"warning":null,"error":null}`,
		},
		{
			name: "SearchResults all set",
			in: SearchResults{
				Results:   []dashapi.SearchResult{{Name: "fmt", Type: "Package", LoadURL: "http://127.0.0.1:1/Dash/x"}},
				Truncated: true,
				Warning:   strPtr("careful"),
				Error:     strPtr("boom"),
			},
			want: `{"results":[{"name":"fmt","type":"Package","platform":null,"load_url":"http://127.0.0.1:1/Dash/x","docset":null,"description":null,"language":null,"tags":null}],"truncated":true,"warning":"careful","error":"boom"}`,
		},
		{
			name: "DocumentationPage empty",
			in:   DocumentationPage{},
			want: `{"content":"","load_url":"","truncated":false,"next_offset":null,"error":null}`,
		},
		{
			name: "DocumentationPage all set",
			in: DocumentationPage{
				Content:    "# Title",
				LoadURL:    "http://127.0.0.1:1/Dash/x",
				Truncated:  true,
				NextOffset: intPtr(0),
				Error:      strPtr("boom"),
			},
			want: `{"content":"# Title","load_url":"http://127.0.0.1:1/Dash/x","truncated":true,"next_offset":0,"error":"boom"}`,
		},
		{
			name: "FTSResult empty",
			in:   FTSResult{},
			want: `{"result":false,"identifier":"","error":null}`,
		},
		{
			name: "FTSResult all set",
			in:   FTSResult{Result: true, Identifier: "go", Error: strPtr("boom")},
			want: `{"result":true,"identifier":"go","error":"boom"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.in)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("json.Marshal =\n  %s\nwant\n  %s", got, tt.want)
			}
		})
	}
}

// WithError on a zero value must give the full shape: [] for slices and the
// error text (Msg plus Hint) in "error".
func TestWithErrorOnZeroValue(t *testing.T) {
	e := &dashapi.Error{Kind: dashapi.Unavailable, Msg: "Dash is not running.", Hint: dashapi.HintEnableDash}
	bare := &dashapi.Error{Kind: dashapi.InvalidInput, Msg: "query must not be blank"}
	withHint, noHint := quote(e.Text()), quote(bare.Text())

	tests := []struct {
		name string
		got  any
		want string
	}{
		{
			name: "DocsetResults",
			got:  DocsetResults{}.WithError(e),
			want: `{"docsets":[],"truncated":false,"total":0,"error":` + withHint + `}`,
		},
		{
			name: "SearchResults",
			got:  SearchResults{}.WithError(e),
			want: `{"results":[],"truncated":false,"warning":null,"error":` + withHint + `}`,
		},
		{
			name: "DocumentationPage",
			got:  DocumentationPage{}.WithError(e),
			want: `{"content":"","load_url":"","truncated":false,"next_offset":null,"error":` + withHint + `}`,
		},
		{
			name: "FTSResult",
			got:  FTSResult{}.WithError(e),
			want: `{"result":false,"identifier":"","error":` + withHint + `}`,
		},
		{
			name: "SearchResults without hint",
			got:  SearchResults{}.WithError(bare),
			want: `{"results":[],"truncated":false,"warning":null,"error":` + noHint + `}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.got)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("WithError =\n  %s\nwant\n  %s", got, tt.want)
			}
		})
	}
}

// WithError has a value receiver and returns a copy: the fields already set
// are kept, and the receiver is left without an error.
func TestWithErrorKeepsFieldsAndLeavesReceiver(t *testing.T) {
	e := &dashapi.Error{Kind: dashapi.Timeout, Msg: "timed out.", Hint: dashapi.HintRetry}

	in := FTSResult{Identifier: "go"}
	out := in.WithError(e)
	if out.Identifier != "go" {
		t.Errorf("FTSResult.WithError: Identifier = %q, want %q", out.Identifier, "go")
	}
	if in.Error != nil {
		t.Errorf("FTSResult.WithError changed the receiver: Error = %q", *in.Error)
	}

	page := DocumentationPage{LoadURL: "http://127.0.0.1:1/Dash/x"}
	gotPage := page.WithError(e)
	if gotPage.LoadURL != page.LoadURL {
		t.Errorf("DocumentationPage.WithError: LoadURL = %q, want %q", gotPage.LoadURL, page.LoadURL)
	}
	if page.Error != nil {
		t.Errorf("DocumentationPage.WithError changed the receiver: Error = %q", *page.Error)
	}
}

func quote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}
