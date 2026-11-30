package dash

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// healthTTL is how long a passed health check lets the probe skip the next
// one on the same port (design §5.2, §6.2). The check is skipped only when
// it is less than healthTTL old.
const healthTTL = 60 * time.Second

// opFn is the fn an operation passes to withDash.
type opFn = func(context.Context, *dashapi.Client) error

// counted wraps fn and counts its runs, so a test can tell whether withDash
// re-ran the operation. withDash runs fn on the caller's goroutine.
func counted(fn opFn) (opFn, *int) {
	n := new(int)
	return func(ctx context.Context, c *dashapi.Client) error {
		*n++
		return fn(ctx, c)
	}, n
}

// listFn is the fn listDocsets passes: one GET /docsets/list.
func listFn(ctx context.Context, c *dashapi.Client) error {
	_, err := c.ListDocsets(ctx)
	return err
}

// since returns the requests the fake received after the first mark ones.
func since(f *fakeDash, mark int) []dashapitest.Request {
	return f.tr.Requests()[mark:]
}

// countSince counts the requests for path after the first mark ones.
func countSince(f *fakeDash, mark int, path string) int {
	n := 0
	for _, r := range since(f, mark) {
		if r.Path == path {
			n++
		}
	}
	return n
}

// warmService returns a Service for opts after one call that passed GET
// /health on statusPort, so its health cache holds statusPort.
func warmService(t *testing.T, f *fakeDash, opts Options) *Service {
	t.Helper()
	s := newService(t, opts)
	if _, err := listDocsets(t.Context(), s); err != nil {
		t.Fatalf("first call: %v", err)
	}
	want := []dashapitest.Request{req("/health", statusPort), req("/docsets/list", statusPort)}
	if got := f.tr.Requests(); !slices.Equal(got, want) {
		t.Fatalf("first call sent %+v, want %+v", got, want)
	}
	return s
}

// launchingOptions are discovery Options for a Dash up on statusPort, with
// AutoLaunch on and open scripted to succeed, so a needless discovery cycle
// would show in the Runner calls.
func (f *fakeDash) launchingOptions(t *testing.T) Options {
	t.Helper()
	opts := f.discoveryOptions(statusFileOnPort(t, f))
	opts.AutoLaunch = true
	scriptKeyMissing(f.runner)
	f.runner.Script(openDashdoc, "", nil)
	return opts
}

// pageURL is a load_url target on the fake at port.
func pageURL(port int, path string) url.URL {
	return url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), Path: path}
}

// TestHealthCacheWindow checks that the probe skips GET /health when the
// same port passed it less than 60s ago, and that only a real check, never
// a skip, refreshes the entry.
func TestHealthCacheWindow(t *testing.T) {
	tests := []struct {
		name string
		// gaps are the waits before each call after the first.
		gaps       []time.Duration
		wantHealth int // /health requests over all the calls
	}{
		{"second call 10s later", []time.Duration{10 * time.Second}, 1},
		{"second call 59s later", []time.Duration{healthTTL - time.Second}, 1},
		{"second call exactly 60s later", []time.Duration{healthTTL}, 2},
		{"second call 61s later", []time.Duration{healthTTL + time.Second}, 2},
		{"a skip does not refresh the entry", []time.Duration{30 * time.Second, 31 * time.Second}, 2},
		{"a new check refreshes the entry", []time.Duration{healthTTL + time.Second, 30 * time.Second}, 2},
		{"five calls 10s apart", []time.Duration{10 * time.Second, 10 * time.Second, 10 * time.Second, 10 * time.Second}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := warmService(t, f, f.discoveryOptions(statusFileOnPort(t, f)))

				for i, gap := range tt.gaps {
					time.Sleep(gap)
					if _, err := listDocsets(t.Context(), s); err != nil {
						t.Fatalf("call %d: %v", i+2, err)
					}
				}
				if got := countRequests(f, "/health"); got != tt.wantHealth {
					t.Errorf("%d /health requests, want %d; Requests() = %+v", got, tt.wantHealth, f.tr.Requests())
				}
				if got, want := countRequests(f, "/docsets/list"), len(tt.gaps)+1; got != want {
					t.Errorf("%d /docsets/list requests, want %d", got, want)
				}
				requireNoRunnerCalls(t, f.runner)
			})
		})
	}
}

// TestHealthCacheSkipSendsOnlyTheRequest checks what a cached call sends:
// the operation's request on the port status.json names, and nothing else.
func TestHealthCacheSkipSendsOnlyTheRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := warmService(t, f, f.discoveryOptions(statusFileOnPort(t, f)))

		time.Sleep(10 * time.Second)
		mark := len(f.tr.Requests())
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("second call: %v", err)
		}
		want := []dashapitest.Request{req("/docsets/list", statusPort)}
		if got := since(f, mark); !slices.Equal(got, want) {
			t.Errorf("second call sent %+v, want %+v", got, want)
		}
	})
}

// TestHealthCacheNewPortChecked checks that the status file is still read on
// every call, so a new port is health-checked before use even within 60s,
// and that the cache holds only the last port that passed.
func TestHealthCacheNewPortChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := warmService(t, f, f.discoveryOptions(statusFileOnPort(t, f)))

		// Dash relaunches on a new port within the 60s.
		time.Sleep(10 * time.Second)
		f.tr.SetPort(otherPort)
		writeStatus(t, f.dir, otherPort)
		mark := len(f.tr.Requests())
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("call on the new port: %v", err)
		}
		want := []dashapitest.Request{req("/health", otherPort), req("/docsets/list", otherPort)}
		if got := since(f, mark); !slices.Equal(got, want) {
			t.Errorf("call on the new port sent %+v, want %+v", got, want)
		}

		// And back on the first port, still within 60s of its check: the
		// entry now names otherPort, so statusPort is checked again.
		time.Sleep(10 * time.Second)
		f.tr.SetPort(statusPort)
		writeStatus(t, f.dir, statusPort)
		mark = len(f.tr.Requests())
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("call back on the first port: %v", err)
		}
		want = []dashapitest.Request{req("/health", statusPort), req("/docsets/list", statusPort)}
		if got := since(f, mark); !slices.Equal(got, want) {
			t.Errorf("call back on the first port sent %+v, want %+v", got, want)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

// TestHealthCacheFilledByPoll checks that the health check that ends the
// discovery poll fills the cache.
func TestHealthCacheFilledByPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.launchOptions(t)
		opts.AutoSetup = false
		scriptKeyMissing(f.runner)
		f.runner.Script(openDashdoc, "", nil)
		f.startDashOn(t, openDashdoc, 300*time.Millisecond)
		s := newService(t, opts)
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("call that launches Dash: %v", err)
		}

		time.Sleep(10 * time.Second)
		mark := len(f.tr.Requests())
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("call after the poll: %v", err)
		}
		want := []dashapitest.Request{req("/docsets/list", statusPort)}
		if got := since(f, mark); !slices.Equal(got, want) {
			t.Errorf("call after the poll sent %+v, want %+v (no /health)", got, want)
		}
		requireCalls(t, f.runner, withReads(openDashdoc)...)
	})
}

// TestFailedRequestClearsEntry checks that any request that fails after a
// skipped check clears the entry, page requests included, so the next call
// checks health again. None of these failures is Unavailable, so none
// re-runs the operation.
func TestFailedRequestClearsEntry(t *testing.T) {
	tests := []struct {
		name     string
		handlers dashapitest.Handlers
		fn       opFn
	}{
		{
			name:     "search 400",
			handlers: dashapitest.Handlers{"GET /search": "search_400_docset"},
			fn: func(ctx context.Context, c *dashapi.Client) error {
				_, err := c.Search(ctx, dashapi.SearchQuery{Query: "x", DocsetIdentifiers: "nosuchid", MaxResults: 10})
				return err
			},
		},
		{
			name:     "enable_fts 404",
			handlers: dashapitest.Handlers{"GET /docsets/enable_fts": "enable_fts_404"},
			fn: func(ctx context.Context, c *dashapi.Client) error {
				return c.EnableFTS(ctx, "nosuchid")
			},
		},
		{
			name:     "page 404",
			handlers: dashapitest.Handlers{"GET /Dash/missing/": "page_404"},
			fn: func(ctx context.Context, c *dashapi.Client) error {
				_, err := c.Page(ctx, pageURL(statusPort, "/Dash/missing/index.html"))
				return err
			},
		},
		{
			name: "fn fails with a plain error",
			fn: func(context.Context, *dashapi.Client) error {
				return errors.New("boom")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, tt.handlers)
				s := warmService(t, f, f.discoveryOptions(statusFileOnPort(t, f)))

				time.Sleep(10 * time.Second)
				mark := len(f.tr.Requests())
				fn, runs := counted(tt.fn)
				err := s.withDash(t.Context(), opName, fn)
				var de *dashapi.Error
				if !errors.As(err, &de) || de.Kind == dashapi.Unavailable {
					t.Fatalf("failing call: error = %v (%T), want a *dashapi.Error that is not Unavailable", err, err)
				}
				if *runs != 1 {
					t.Errorf("fn ran %d times, want 1 (no re-run)", *runs)
				}
				if n := countSince(f, mark, "/health"); n != 0 {
					t.Errorf("failing call sent %d /health requests, want 0 (the entry was fresh)", n)
				}

				time.Sleep(time.Second)
				mark = len(f.tr.Requests())
				if _, err := listDocsets(t.Context(), s); err != nil {
					t.Fatalf("call after the failure: %v", err)
				}
				want := []dashapitest.Request{req("/health", statusPort), req("/docsets/list", statusPort)}
				if got := since(f, mark); !slices.Equal(got, want) {
					t.Errorf("call after the failure sent %+v, want %+v (health checked again)", got, want)
				}
				requireNoRunnerCalls(t, f.runner)
			})
		})
	}
}

// TestHealthFailureClearsEntry checks that a failed health check clears the
// entry too: status.json briefly names a port Dash is not on, then names
// the cached port again within 60s, and that port is checked again.
func TestHealthFailureClearsEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		scriptKeyMissing(f.runner)
		s := warmService(t, f, f.discoveryOptions(statusFileOnPort(t, f)))

		time.Sleep(5 * time.Second)
		writeStatus(t, f.dir, otherPort) // only statusPort answers
		_, err := listDocsets(t.Context(), s)
		requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)

		time.Sleep(5 * time.Second)
		writeStatus(t, f.dir, statusPort)
		mark := len(f.tr.Requests())
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("call back on the cached port: %v", err)
		}
		want := []dashapitest.Request{req("/health", statusPort), req("/docsets/list", statusPort)}
		if got := since(f, mark); !slices.Equal(got, want) {
			t.Errorf("call back on the cached port sent %+v, want %+v", got, want)
		}
		// The failed call's cycle read the prefs (AutoSetup off: no write);
		// the call back on the cached port ran nothing.
		requireCalls(t, f.runner, withReads()...)
	})
}

// TestStaleSkipRerun checks the one re-run: health is cached, then Dash
// quits. The request's Unavailable clears the entry and the operation runs
// once more from the probe, which does a real health check, finds no Dash,
// and runs the discovery cycle; Dash comes back through FakeRunner.
func TestStaleSkipRerun(t *testing.T) {
	tests := []struct {
		name       string
		relaunchOn int // the port Dash comes back on when open runs
	}{
		{"Dash back on a new port", otherPort},
		{"Dash back on the same port", statusPort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := warmService(t, f, f.launchingOptions(t))
				f.runner.OnRun(openDashdoc, func(context.Context) {
					writeStatus(t, f.dir, tt.relaunchOn)
					f.tr.SetPort(tt.relaunchOn)
				})

				time.Sleep(10 * time.Second)
				f.tr.SetPort() // Dash quits; status.json still names statusPort
				mark := len(f.tr.Requests())
				fn, runs := counted(listFn)
				if err := s.withDash(t.Context(), opName, fn); err != nil {
					t.Fatalf("call after Dash quit: %v", err)
				}
				if *runs != 2 {
					t.Errorf("fn ran %d times, want 2 (the stale skip, then the re-run)", *runs)
				}
				requireCalls(t, f.runner, withReads(openDashdoc)...)
				// The first attempt's request was refused, so it is not
				// recorded; the re-run checked health before its request.
				want := []dashapitest.Request{req("/health", tt.relaunchOn), req("/docsets/list", tt.relaunchOn)}
				if got := since(f, mark); !slices.Equal(got, want) {
					t.Errorf("call after Dash quit sent %+v, want %+v", got, want)
				}

				// The poll's check filled the cache again.
				time.Sleep(10 * time.Second)
				mark = len(f.tr.Requests())
				if _, err := listDocsets(t.Context(), s); err != nil {
					t.Fatalf("call after the relaunch: %v", err)
				}
				want = []dashapitest.Request{req("/docsets/list", tt.relaunchOn)}
				if got := since(f, mark); !slices.Equal(got, want) {
					t.Errorf("call after the relaunch sent %+v, want %+v", got, want)
				}
			})
		})
	}
}

// TestSamePortRelaunchWithinCache checks what a real Dash does: it relaunches
// on the same API port. Health is cached, Dash goes down and comes back on
// that port within 60s, and the next call succeeds with no re-run and no
// health check.
func TestSamePortRelaunchWithinCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := warmService(t, f, f.launchingOptions(t))

		time.Sleep(5 * time.Second)
		f.tr.SetPort() // Dash quits
		time.Sleep(3 * time.Second)
		f.tr.SetPort(statusPort) // and is back on the same port
		time.Sleep(2 * time.Second)

		mark := len(f.tr.Requests())
		fn, runs := counted(listFn)
		if err := s.withDash(t.Context(), opName, fn); err != nil {
			t.Fatalf("call after the relaunch: %v", err)
		}
		if *runs != 1 {
			t.Errorf("fn ran %d times, want 1 (no re-run)", *runs)
		}
		want := []dashapitest.Request{req("/docsets/list", statusPort)}
		if got := since(f, mark); !slices.Equal(got, want) {
			t.Errorf("call after the relaunch sent %+v, want %+v", got, want)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

// TestPageDialErrorNoRerun checks that a page's dial error, which dashapi
// maps to Failed with the stale-URL hint, never triggers the re-run, even
// after a skipped check: fn runs once, no /health is sent, the error is
// returned unchanged, and the entry is cleared.
func TestPageDialErrorNoRerun(t *testing.T) {
	staleErr := &dashapi.Error{
		Kind: dashapi.Failed,
		Msg:  "Documentation server not reachable",
		Hint: dashapi.HintStaleURL,
		Err:  &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")},
	}
	tests := []struct {
		name string
		fn   opFn
		want *dashapi.Error // nil: only Kind and Hint are checked
	}{
		{
			name: "fn returns the stale-URL error",
			fn:   func(context.Context, *dashapi.Client) error { return staleErr },
			want: staleErr,
		},
		{
			name: "page on a port that does not answer",
			fn: func(ctx context.Context, c *dashapi.Client) error {
				_, err := c.Page(ctx, pageURL(otherPort, "/Dash/x/index.html"))
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := warmService(t, f, f.launchingOptions(t)) // only statusPort answers

				time.Sleep(10 * time.Second)
				mark := len(f.tr.Requests())
				fn, runs := counted(tt.fn)
				err := s.withDash(t.Context(), opName, fn)
				requireDashError(t, err, dashapi.Failed, dashapi.HintStaleURL)
				if tt.want != nil {
					var de *dashapi.Error
					if !errors.As(err, &de) || de != tt.want {
						t.Errorf("error = %#v, want fn's error unchanged, %#v", de, tt.want)
					}
				}
				if *runs != 1 {
					t.Errorf("fn ran %d times, want 1 (no re-run)", *runs)
				}
				if n := countSince(f, mark, "/health"); n != 0 {
					t.Errorf("page call sent %d /health requests, want 0", n)
				}
				requireNoRunnerCalls(t, f.runner)

				time.Sleep(time.Second)
				mark = len(f.tr.Requests())
				if _, err := listDocsets(t.Context(), s); err != nil {
					t.Fatalf("call after the page failure: %v", err)
				}
				want := []dashapitest.Request{req("/health", statusPort), req("/docsets/list", statusPort)}
				if got := since(f, mark); !slices.Equal(got, want) {
					t.Errorf("call after the page failure sent %+v, want %+v (entry cleared)", got, want)
				}
			})
		})
	}
}

// TestRerunAtMostOnce checks that the re-run happens once per operation:
// when the second attempt is Unavailable too, the operation fails
// Unavailable, and the entry is cleared again.
func TestRerunAtMostOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := warmService(t, f, f.launchingOptions(t))

		unavail := &dashapi.Error{Kind: dashapi.Unavailable, Msg: "Dash API not reachable", Hint: dashapi.HintEnableDash}
		time.Sleep(10 * time.Second)
		mark := len(f.tr.Requests())
		fn, runs := counted(func(context.Context, *dashapi.Client) error { return unavail })
		err := s.withDash(t.Context(), opName, fn)
		requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
		if *runs != 2 {
			t.Errorf("fn ran %d times, want 2 (one re-run, no more)", *runs)
		}
		// The re-run probes for real: one health check, which passes.
		want := []dashapitest.Request{req("/health", statusPort)}
		if got := since(f, mark); !slices.Equal(got, want) {
			t.Errorf("failing call sent %+v, want %+v", got, want)
		}
		requireNoRunnerCalls(t, f.runner)

		time.Sleep(time.Second)
		mark = len(f.tr.Requests())
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("call after the failure: %v", err)
		}
		want = []dashapitest.Request{req("/health", statusPort), req("/docsets/list", statusPort)}
		if got := since(f, mark); !slices.Equal(got, want) {
			t.Errorf("call after the failure sent %+v, want %+v (entry cleared)", got, want)
		}
	})
}

// TestDialErrorAfterRealCheckNoRerun checks that the re-run follows only a
// skipped check: when Dash dies between a real health check and the
// request, the dial error is Unavailable and nothing runs again.
func TestDialErrorAfterRealCheckNoRerun(t *testing.T) {
	tests := []struct {
		name string
		// warm: a call fills the cache first, and the failing call comes
		// after it expires.
		warm bool
	}{
		{"empty cache", false},
		{"entry expired", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				opts := f.launchingOptions(t)
				f.startDashOn(t, openDashdoc, 0) // a needless cycle would succeed and show
				var s *Service
				if tt.warm {
					s = warmService(t, f, opts)
					time.Sleep(healthTTL + time.Second)
				} else {
					s = newService(t, opts)
				}

				mark := len(f.tr.Requests())
				fn, runs := counted(func(ctx context.Context, c *dashapi.Client) error {
					f.tr.SetPort() // Dash dies after the health check
					return listFn(ctx, c)
				})
				err := s.withDash(t.Context(), opName, fn)
				requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
				if *runs != 1 {
					t.Errorf("fn ran %d times, want 1 (no re-run after a real check)", *runs)
				}
				want := []dashapitest.Request{req("/health", statusPort)}
				if got := since(f, mark); !slices.Equal(got, want) {
					t.Errorf("failing call sent %+v, want %+v", got, want)
				}
				requireNoRunnerCalls(t, f.runner)
			})
		})
	}
}

// TestOverrideModeNoHealthCache checks that override mode never sends
// /health and never re-runs: it has no probe, so no check is ever skipped.
func TestOverrideModeNoHealthCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.overrideOptions(t)
		opts.AutoLaunch = true
		f.runner.Script(openDashdoc, "", nil)
		s := newService(t, opts)

		for i, gap := range []time.Duration{0, 10 * time.Second, healthTTL + time.Second} {
			time.Sleep(gap)
			if _, err := listDocsets(t.Context(), s); err != nil {
				t.Fatalf("call %d: %v", i+1, err)
			}
		}

		// A dial error, then an Unavailable from fn: neither re-runs.
		time.Sleep(time.Second)
		f.tr.SetPort()
		fn, runs := counted(listFn)
		err := s.withDash(t.Context(), opName, fn)
		requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
		if *runs != 1 {
			t.Errorf("dial error: fn ran %d times, want 1", *runs)
		}
		f.tr.SetPort(overridePort)
		unavail := &dashapi.Error{Kind: dashapi.Unavailable, Msg: "Dash API not reachable", Hint: dashapi.HintEnableDash}
		fn, runs = counted(func(context.Context, *dashapi.Client) error { return unavail })
		err = s.withDash(t.Context(), opName, fn)
		requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
		if *runs != 1 {
			t.Errorf("Unavailable from fn: fn ran %d times, want 1", *runs)
		}

		if n := countRequests(f, "/health"); n != 0 {
			t.Errorf("%d /health requests in override mode, want 0", n)
		}
		for _, r := range f.tr.Requests() {
			if r.Port != overridePort {
				t.Errorf("request %+v not sent to the override port %d", r, overridePort)
			}
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

// TestConcurrentCallsEmptyCache checks that concurrent calls with Dash up
// and an empty cache all succeed with no data race (run with -race), and
// that the cache they fill serves the next call.
func TestConcurrentCallsEmptyCache(t *testing.T) {
	const callers = 10
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := newService(t, f.discoveryOptions(statusFileOnPort(t, f)))

		errs := make([]error, callers)
		var wg sync.WaitGroup
		for i := range callers {
			wg.Go(func() { _, errs[i] = listDocsets(t.Context(), s) })
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("caller %d: %v", i, err)
			}
		}
		if n := countRequests(f, "/docsets/list"); n != callers {
			t.Errorf("%d /docsets/list requests, want %d", n, callers)
		}
		if n := countRequests(f, "/health"); n < 1 || n > callers {
			t.Errorf("%d /health requests, want 1 to %d", n, callers)
		}

		time.Sleep(10 * time.Second)
		mark := len(f.tr.Requests())
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("call after the concurrent ones: %v", err)
		}
		want := []dashapitest.Request{req("/docsets/list", statusPort)}
		if got := since(f, mark); !slices.Equal(got, want) {
			t.Errorf("call after the concurrent ones sent %+v, want %+v", got, want)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}
