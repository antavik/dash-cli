package dash

import (
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// allDocsets returns the docsets the client decodes from the fixture,
// through withDash, as the reference for ListDocsets.
func allDocsets(t *testing.T, s *Service) []dashapi.Docset {
	t.Helper()
	all, err := listDocsets(t.Context(), s)
	if err != nil {
		t.Fatalf("reference list: %v", err)
	}
	if len(all) < 3 {
		t.Fatalf("fixture has %d docsets, the tests need at least 3", len(all))
	}
	return all
}

func TestListDocsetsReturnsAll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := newService(t, f.overrideOptions(t))
		all := allDocsets(t, s)

		out, err := s.ListDocsets(t.Context())
		if err != nil {
			t.Fatalf("ListDocsets: %v", err)
		}
		if !reflect.DeepEqual(out.Docsets, all) {
			t.Errorf("Docsets = %+v, want every docset Dash listed: %+v", out.Docsets, all)
		}
		if out.Total != len(all) {
			t.Errorf("Total = %d, want %d", out.Total, len(all))
		}
		if out.Truncated {
			t.Error("Truncated = true, want false")
		}
		if out.Error != nil {
			t.Errorf("Error = %q, want nil", *out.Error)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

// TestListDocsetsBudget checks that the list gets the per-copy budget minus
// the envelope (the estimate of the empty result), and that a truncated
// list keeps its order, reports Truncated and the full Total, and is never
// nil. The budgets fall between item boundaries, so an envelope a few
// tokens off still gives the same result.
func TestListDocsetsBudget(t *testing.T) {
	env := estimate(DocsetResults{Docsets: []dashapi.Docset{}})
	tests := []struct {
		name string
		// budget is s.budget, from the envelope and the item costs.
		budget   func(costs []int) int
		wantKept func(n int) int
	}{
		{
			"default budget fits every docset",
			func([]int) int { return perCopyBudget },
			func(n int) int { return n },
		},
		{
			"room for two items after the envelope",
			func(c []int) int { return env + c[0] + c[1] + c[2]/2 },
			func(int) int { return 2 },
		},
		{
			// Exactly two items fit without the envelope; with it only one.
			"envelope is taken off the budget",
			func(c []int) int { return c[0] + c[1] },
			func(int) int { return 1 },
		},
		{
			"budget below the envelope keeps nothing",
			func([]int) int { return 1 },
			func(int) int { return 0 },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := newService(t, f.overrideOptions(t))
				all := allDocsets(t, s)
				costs := make([]int, len(all))
				for i, d := range all {
					costs[i] = estimate(d)
				}
				if env < 2 || costs[1] < env || costs[2] < 4 {
					t.Fatalf("fixture assumptions broken: envelope %d, costs %v", env, costs[:3])
				}
				s.budget = tt.budget(costs)
				want := tt.wantKept(len(all))

				out, err := s.ListDocsets(t.Context())
				if err != nil {
					t.Fatalf("ListDocsets (budget %d): %v", s.budget, err)
				}
				if out.Docsets == nil {
					t.Fatal("Docsets = nil, want a non-nil slice")
				}
				if !reflect.DeepEqual(out.Docsets, all[:want]) {
					t.Errorf("budget %d kept %d docsets, want the first %d (envelope %d, costs %v)",
						s.budget, len(out.Docsets), want, env, costs[:3])
				}
				if wantTrunc := want < len(all); out.Truncated != wantTrunc {
					t.Errorf("Truncated = %v, want %v", out.Truncated, wantTrunc)
				}
				if out.Total != len(all) {
					t.Errorf("Total = %d, want the full count %d", out.Total, len(all))
				}
				if out.Error != nil {
					t.Errorf("Error = %q, want nil", *out.Error)
				}
			})
		})
	}
}

// TestListDocsetsDiscovery checks that ListDocsets goes through discovery
// (withDash), not only the override.
func TestListDocsetsDiscovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := discoveredService(t, f)

		out, err := s.ListDocsets(t.Context())
		if err != nil {
			t.Fatalf("ListDocsets: %v", err)
		}
		if len(out.Docsets) == 0 || out.Total != len(out.Docsets) || out.Error != nil {
			t.Errorf("Out = %+v, want every docset and no error", out)
		}
		requireDiscoveredCall(t, f, "/docsets/list")
	})
}

// TestListDocsetsFailure pins the full-shape Out of a failure. The Kind and
// Hint of each status are dashapi's rows and are not re-tested here.
func TestListDocsetsFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, dashapitest.Handlers{"GET /docsets/list": "docsets_list_404"})
		s := newService(t, f.overrideOptions(t))

		out, err := s.ListDocsets(t.Context())
		requireErrorField(t, out.Error, err)
		if out.Docsets == nil {
			t.Error("Docsets = nil on failure, want a non-nil empty slice")
		}
		if len(out.Docsets) != 0 || out.Total != 0 || out.Truncated {
			t.Errorf("Out = %+v, want the empty result with Error set", out)
		}
	})
}

func TestListDocsetsCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, dashapitest.Handlers{"GET /docsets/list": dashapitest.Block})
		s := newService(t, f.overrideOptions(t))

		out, err := s.ListDocsets(cancelAfter(t, time.Second))
		requireCanceled(t, err)
		if out.Error != nil {
			t.Errorf("Error = %q, want nil on cancellation", *out.Error)
		}
	})
}
