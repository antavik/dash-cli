package dashapi

import (
	"net/url"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

func TestEnableFTSSendsEncodedIdentifier(t *testing.T) {
	tests := []struct {
		name, identifier, rawQuery string
	}{
		{"plain", "sowobjyd", "identifier=sowobjyd"},
		{"with a dash", "cegkmqda-swift", "identifier=cegkmqda-swift"},
		{"query metacharacters", "a b&c=d/é?#", "identifier=a+b%26c%3Dd%2F%C3%A9%3F%23"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, srv := newFakeClient(t, nil)

			if err := c.EnableFTS(t.Context(), tt.identifier); err != nil {
				t.Fatalf("EnableFTS(%q) error = %v, want nil", tt.identifier, err)
			}
			checkOneRequest(t, srv, "/docsets/enable_fts", tt.rawQuery)

			// The server decodes the identifier back unchanged, and it is the
			// only parameter.
			q, err := url.ParseQuery(srv.Requests()[0].RawQuery)
			if err != nil {
				t.Fatalf("ParseQuery: %v", err)
			}
			if len(q) != 1 || len(q["identifier"]) != 1 || q.Get("identifier") != tt.identifier {
				t.Errorf("decoded query = %v, want only identifier=%q", q, tt.identifier)
			}
		})
	}
}

func TestEnableFTSErrors(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		kind    Kind
		hint    string
	}{
		{"404 docset not found", "enable_fts_404", Failed, HintListDocsets},
		{"400 without not supported", "search_400_docset", Failed, HintListDocsets},
		{"400 not supported", "enable_fts_unsupported", Failed, HintFTSUnsupported},
		{"trial expired", "trial_403", TrialExpired, HintTrialExpired},
		{"500", "error_500", Failed, ""},
		// Python parity: enable_docset_fts calls response.json() on the 200
		// body and reports failure when it does not decode.
		{"200 with a body that is not JSON", "malformed_json", Failed, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newFakeClient(t, dashapitest.Handlers{"GET /docsets/enable_fts": tt.fixture})

			checkErr(t, c.EnableFTS(t.Context(), "sowobjyd"), tt.kind, tt.hint)
		})
	}
}
