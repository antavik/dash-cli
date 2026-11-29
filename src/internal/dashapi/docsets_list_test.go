package dashapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

func TestListDocsetsParsesFixture(t *testing.T) {
	c, srv := newFakeClient(t, nil)

	got, err := c.ListDocsets(t.Context())
	if err != nil {
		t.Fatalf("ListDocsets() error = %v, want nil", err)
	}
	checkOneRequest(t, srv, "/docsets/list", "")

	// Decode the fixture independently for the expected entries.
	var wire struct {
		Docsets []struct {
			Name           string `json:"name"`
			Identifier     string `json:"identifier"`
			Platform       string `json:"platform"`
			FullTextSearch string `json:"full_text_search"`
		} `json:"docsets"`
	}
	if err := json.Unmarshal(fixtureBody(t, "docsets_list_200"), &wire); err != nil {
		t.Fatal(err)
	}
	want := make([]Docset, 0, len(wire.Docsets))
	for _, w := range wire.Docsets {
		want = append(want, Docset{Name: w.Name, Identifier: w.Identifier, Platform: w.Platform, FullTextSearch: w.FullTextSearch})
	}
	checkJSON(t, got, want)

	// Spot-check two known captures, so a decoder that drops fields can't
	// pass by matching an equally broken expectation.
	if len(got) < 4 {
		t.Fatalf("ListDocsets() returned %d docsets, want at least 4", len(got))
	}
	checkJSON(t, got[0], Docset{Name: "Bash", Identifier: "sowobjyd", Platform: "bash", FullTextSearch: "disabled"})
	checkJSON(t, got[3], Docset{Name: "Man Pages", Identifier: "wxulhiyt", Platform: "manPages", FullTextSearch: "not supported"})
}

func TestListDocsetsNoticeAndPrintable(t *testing.T) {
	// \u001b is ESC, U+202E is RIGHT-TO-LEFT OVERRIDE, \u0085 is a C1 control.
	const body = `{"docsets":[` +
		`{"name":"Go\u001b[31m","identifier":"id\u202eab","platform":"go\u0085","full_text_search":"dis\u0007abled","notice":"Update\u001b]0;x\u0007 now"},` +
		`{"name":"Bash\nShell\tx","identifier":"b","platform":"bash","full_text_search":"enabled","notice":null},` +
		`{"name":"日本語 😀","identifier":"c","platform":"p","full_text_search":"not supported"}` +
		`]}`
	c := rawClient(t, http.StatusOK, body)

	got, err := c.ListDocsets(t.Context())
	if err != nil {
		t.Fatalf("ListDocsets() error = %v, want nil", err)
	}
	want := []Docset{
		{Name: "Go?[31m", Identifier: "id?ab", Platform: "go?", FullTextSearch: "dis?abled", Notice: strPtr("Update?]0;x? now")},
		{Name: "Bash\nShell\tx", Identifier: "b", Platform: "bash", FullTextSearch: "enabled", Notice: nil},
		{Name: "日本語 😀", Identifier: "c", Platform: "p", FullTextSearch: "not supported", Notice: nil},
	}
	checkJSON(t, got, want)
}

func TestListDocsetsErrors(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		kind    Kind
		hint    string
	}{
		{"404 no docsets installed", "docsets_list_404", Failed, HintInstallDocsets},
		{"malformed JSON", "malformed_json", Failed, ""},
		{"trial expired", "trial_403", TrialExpired, HintTrialExpired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newFakeClient(t, dashapitest.Handlers{"GET /docsets/list": tt.fixture})

			_, err := c.ListDocsets(t.Context())
			checkErr(t, err, tt.kind, tt.hint)
		})
	}
}
