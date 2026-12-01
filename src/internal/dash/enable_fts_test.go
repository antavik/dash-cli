package dash

import (
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

func TestEnableFTSSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := newService(t, f.overrideOptions(t))

		out, err := s.EnableFTS(t.Context(), "sowobjyd")
		if err != nil {
			t.Fatalf("EnableFTS: %v", err)
		}
		want := FTSResult{Result: true, Identifier: "sowobjyd"}
		if out != want {
			t.Errorf("Out = %+v, want %+v", out, want)
		}
		reqs := f.tr.Requests()
		if len(reqs) != 1 || reqs[0].Path != "/docsets/enable_fts" {
			t.Fatalf("Requests() = %+v, want one GET /docsets/enable_fts", reqs)
		}
		q, err := url.ParseQuery(reqs[0].RawQuery)
		if err != nil || q.Get("identifier") != "sowobjyd" {
			t.Errorf("query %q, want identifier=sowobjyd", reqs[0].RawQuery)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

func TestEnableFTSBlankIdentifier(t *testing.T) {
	for _, id := range []string{"", "   ", "\t\n"} {
		t.Run(quote(id), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := validatingService(t, f)

				out, err := s.EnableFTS(t.Context(), id)
				requireDashError(t, err, dashapi.InvalidInput, "")
				requireErrorField(t, out.Error, err)
				if out.Result {
					t.Error("Result = true, want false")
				}
				if out.Identifier != id {
					t.Errorf("Identifier = %q, want the input %q", out.Identifier, id)
				}
				requireNothingSent(t, f)
			})
		})
	}
}

// TestEnableFTSDiscovery checks that EnableFTS goes through discovery
// (withDash), not only the override.
func TestEnableFTSDiscovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := discoveredService(t, f)

		out, err := s.EnableFTS(t.Context(), "sowobjyd")
		if err != nil {
			t.Fatalf("EnableFTS: %v", err)
		}
		if want := (FTSResult{Result: true, Identifier: "sowobjyd"}); out != want {
			t.Errorf("Out = %+v, want %+v", out, want)
		}
		requireDiscoveredCall(t, f, "/docsets/enable_fts")
	})
}

// TestEnableFTSNotFound pins the full-shape Out of a failure on Dash's 404
// (an explicit criterion). The Kind and Hint of each status are dashapi's
// rows and are not re-tested here.
func TestEnableFTSNotFound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, dashapitest.Handlers{"GET /docsets/enable_fts": "enable_fts_404"})
		s := newService(t, f.overrideOptions(t))

		out, err := s.EnableFTS(t.Context(), "nosuchid")
		requireErrorField(t, out.Error, err)
		if out.Result {
			t.Error("Result = true, want false")
		}
		if out.Identifier != "nosuchid" {
			t.Errorf("Identifier = %q, want the input %q", out.Identifier, "nosuchid")
		}
	})
}

func TestEnableFTSCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, dashapitest.Handlers{"GET /docsets/enable_fts": dashapitest.Block})
		s := newService(t, f.overrideOptions(t))

		out, err := s.EnableFTS(cancelAfter(t, time.Second), "sowobjyd")
		requireCanceled(t, err)
		if out.Error != nil {
			t.Errorf("Error = %q, want nil on cancellation", *out.Error)
		}
	})
}

// TestEnableFTSIdentifierPrintable checks that the echoed Identifier goes
// through dashapi.Printable on success, on Dash's failure and on the blank
// check, so an identifier with ESC or C1 controls never reaches the agent's
// terminal as is (audit A-102).
func TestEnableFTSIdentifierPrintable(t *testing.T) {
	const dirty = "id\x1b[31mRED\u009b"
	tests := []struct {
		name       string
		identifier string
		handlers   dashapitest.Handlers
		wantResult bool
	}{
		{"success", dirty, nil, true},
		{"dash 404", dirty, dashapitest.Handlers{"GET /docsets/enable_fts": "enable_fts_404"}, false},
		// NEL is a C1 control and white space, so the identifier is blank.
		{"blank with NEL", " \u0085 ", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, tt.handlers)
				s := newService(t, f.overrideOptions(t))

				out, err := s.EnableFTS(t.Context(), tt.identifier)
				if tt.wantResult && err != nil {
					t.Fatalf("EnableFTS: %v", err)
				}
				if !tt.wantResult {
					requireErrorField(t, out.Error, err)
				}
				if out.Result != tt.wantResult {
					t.Errorf("Result = %v, want %v", out.Result, tt.wantResult)
				}
				want := dashapi.Printable(tt.identifier)
				if want == tt.identifier {
					t.Fatalf("Printable(%q) is the input; the row tests nothing", tt.identifier)
				}
				if out.Identifier != want {
					t.Errorf("Identifier = %q, want Printable(input) %q", out.Identifier, want)
				}
				if strings.ContainsAny(out.Identifier, "\x1b\u009b\u0085") {
					t.Errorf("Identifier %q keeps ESC or a C1 control", out.Identifier)
				}
			})
		})
	}
}
