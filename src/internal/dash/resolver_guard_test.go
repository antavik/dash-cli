package dash

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// latchWindow is how long a failed discovery cycle keeps the next ones from
// running open or defaults (design §5.2, §6.1).
const latchWindow = 30 * time.Second

// onNthOpen runs fn(n) each time openDashdoc runs, with n the 1-based count
// of openDashdoc calls so far. It is safe for concurrent callers.
func onNthOpen(f *fakeDash, fn func(n int32)) {
	var n atomic.Int32
	f.runner.OnRun(openDashdoc, func(context.Context) { fn(n.Add(1)) })
}

// dashUpAfter makes statusPort answer delay from now. status.json already
// names statusPort (launchOptions wrote it), so nothing writes the file
// while concurrent callers read it.
func dashUpAfter(f *fakeDash, delay time.Duration) {
	time.AfterFunc(delay, func() { f.tr.SetPort(statusPort) })
}

// callResult is the outcome of one concurrent call.
type callResult struct {
	err error
	end time.Time
}

// TestLatch checks that every failed cycle trips the latch: for the next
// 30s a call still fails Unavailable, at once and with no Runner call; after
// 30s the full cycle runs again. The one exception, a *dashapi.Error from the
// Runner, is TestRunnerErrorDoesNotLatch.
func TestLatch(t *testing.T) {
	causes := []struct {
		name                  string
		autoLaunch, autoSetup bool
		script                func(r *FakeRunner)
		// cycle is the Runner calls of one failed cycle.
		cycle []string
	}{
		{
			name:       "poll runs out after 15s",
			autoLaunch: true,
			script: func(r *FakeRunner) {
				scriptKeyMissing(r)
				r.Script(openDashdoc, "", nil)
			},
			cycle: withReads(openDashdoc),
		},
		{
			name:       "fail fast: neither Dash installed",
			autoLaunch: true,
			script: func(r *FakeRunner) {
				scriptKeyMissing(r)
				r.Script(openDashdoc, notFoundOut, errExit1)
				r.Script(openSetapp, notFoundOut, errExit1)
			},
			cycle: withReads(openDashdoc, openSetapp),
		},
		{
			name:       "fail fast: API off in Dash's settings, setup off",
			autoLaunch: true,
			script: func(r *FakeRunner) {
				r.Script(readDashdoc, "0\n", nil)
				r.Script(readSetapp, missingKeyOut, errExit1)
				r.Script(openDashdoc, "", nil)
			},
			cycle: withReads(),
		},
		{
			name:       "fail fast: prefs written, neither Dash installed",
			autoLaunch: true, autoSetup: true,
			script: func(r *FakeRunner) {
				scriptPrefsDisabled(r)
				r.Script(openDashdoc, notFoundOut, errExit1)
				r.Script(openSetapp, notFoundOut, errExit1)
			},
			cycle: []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp, openDashdoc, openSetapp},
		},
		{
			name:      "fail fast: launch off, prefs written",
			autoSetup: true,
			script:    scriptPrefsDisabled,
			cycle:     []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp},
		},
	}
	waits := []struct {
		name  string
		after time.Duration // from the trip to the next call
		rerun bool          // the next call runs the full cycle again
	}{
		{"next call at once", 0, false},
		{"next call 29s later", latchWindow - time.Second, false},
		{"next call 31s later", latchWindow + time.Second, true},
	}
	for _, c := range causes {
		for _, w := range waits {
			t.Run(c.name+"/"+w.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFakeDash(t, nil)
					opts := f.launchOptions(t)
					opts.AutoLaunch, opts.AutoSetup = c.autoLaunch, c.autoSetup
					c.script(f.runner)
					s := newService(t, opts)

					_, err := listDocsets(t.Context(), s)
					requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
					requireCalls(t, f.runner, c.cycle...)

					time.Sleep(w.after)
					start := time.Now()
					_, err = listDocsets(t.Context(), s)
					elapsed := time.Since(start)
					requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
					if w.rerun {
						requireCalls(t, f.runner, slices.Concat(c.cycle, c.cycle)...)
						return
					}
					// Latched: no open, no defaults, and no poll.
					requireCalls(t, f.runner, c.cycle...)
					if elapsed != 0 {
						t.Errorf("latched call failed after %v, want at once", elapsed)
					}
				})
			})
		}
	}
}

// TestLatchedProbeFindsDash checks that a latched call still probes, so a
// Dash the user starts by hand works at once.
func TestLatchedProbeFindsDash(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.launchOptions(t)
		opts.AutoSetup = false
		scriptKeyMissing(f.runner)
		f.runner.Script(openDashdoc, "", nil)
		s := newService(t, opts)

		_, err := listDocsets(t.Context(), s)
		requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash) // the poll ran out: latch tripped

		time.Sleep(10 * time.Second)
		f.tr.SetPort(statusPort) // the user starts Dash; status.json names its port
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("withDash within the latch, Dash up: %v", err)
		}
		requireRequestRan(t, f)
		requireCalls(t, f.runner, withReads(openDashdoc)...)
	})
}

// TestLatchRerunSucceeds checks that the cycle after the latch expires is a
// full one that can find Dash.
func TestLatchRerunSucceeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.launchOptions(t)
		opts.AutoSetup = false
		scriptKeyMissing(f.runner)
		f.runner.Script(openDashdoc, "", nil)
		onNthOpen(f, func(n int32) {
			if n == 2 {
				dashUpAfter(f, 300*time.Millisecond)
			}
		})
		s := newService(t, opts)

		_, err := listDocsets(t.Context(), s)
		requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)

		time.Sleep(latchWindow + time.Second)
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("withDash after the latch expired: %v", err)
		}
		requireRequestRan(t, f)
		requireCalls(t, f.runner, slices.Concat(withReads(openDashdoc), withReads(openDashdoc))...)
	})
}

// TestOpTimeoutDuringPoll checks that the deadline, not the 15s limit, ends
// a poll when it comes first, and that it does not trip the latch.
func TestOpTimeoutDuringPoll(t *testing.T) {
	const opTimeout = 5 * time.Second
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.launchOptions(t)
		opts.AutoSetup = false
		opts.OpTimeout = opTimeout
		scriptKeyMissing(f.runner)
		f.runner.Script(openDashdoc, "", nil)
		s := newService(t, opts)

		start := time.Now()
		_, err := listDocsets(t.Context(), s)
		requireDashError(t, err, dashapi.Timeout, dashapi.HintRetry)
		if elapsed := time.Since(start); elapsed != opTimeout {
			t.Errorf("timed out after %v, want the OpTimeout %v", elapsed, opTimeout)
		}
		requireCalls(t, f.runner, withReads(openDashdoc)...)

		// Not latched: the next call, at once, runs the cycle again.
		_, err = listDocsets(t.Context(), s)
		requireDashError(t, err, dashapi.Timeout, dashapi.HintRetry)
		requireCalls(t, f.runner, slices.Concat(withReads(openDashdoc), withReads(openDashdoc))...)
	})
}

// TestOpTimeoutWaitingForSemaphore checks that a caller waiting for the
// discovery semaphore gives up at its own deadline, with no Runner call.
func TestOpTimeoutWaitingForSemaphore(t *testing.T) {
	const opTimeout = 5 * time.Second
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.launchOptions(t)
		opts.AutoSetup = false
		opts.OpTimeout = opTimeout
		scriptKeyMissing(f.runner)
		f.runner.Script(openDashdoc, "", nil)
		// The first open hangs, deaf to its context, until release: its
		// caller holds the semaphore past every deadline in this test.
		release := make(chan struct{})
		onNthOpen(f, func(n int32) {
			if n == 1 {
				<-release
			}
		})
		s := newService(t, opts)

		var wg sync.WaitGroup
		wg.Go(func() { _, _ = listDocsets(t.Context(), s) })
		time.Sleep(100 * time.Millisecond) // the first caller is in open

		// Two waiters, one after the other, while the holder still hangs. A
		// waiter that gave up must not release a token it never took: else
		// the second one would take the semaphore and run its own cycle.
		type waiterResult struct {
			err     error
			elapsed time.Duration
			calls   []string
		}
		var waiters [2]waiterResult
		for i := range waiters {
			start := time.Now()
			_, err := listDocsets(t.Context(), s)
			waiters[i] = waiterResult{err: err, elapsed: time.Since(start), calls: f.runner.Calls()}
		}
		close(release)
		wg.Wait()

		for i, w := range waiters {
			requireDashError(t, w.err, dashapi.Timeout, dashapi.HintRetry)
			if w.elapsed != opTimeout {
				t.Errorf("waiter %d timed out after %v, want its OpTimeout %v", i, w.elapsed, opTimeout)
			}
			if want := withReads(openDashdoc); !slices.Equal(w.calls, want) {
				t.Errorf("Runner calls when waiter %d gave up = %q, want %q (only the holder's)", i, w.calls, want)
			}
		}
	})
}

// TestRunnerErrorDoesNotLatch checks that a *dashapi.Error from the Runner
// (the UnsupportedRunner off darwin) does not trip the latch: the next call,
// at once, runs the cycle again and fails with the Runner's error, not the
// latch's Unavailable with HintEnableDash (design §6.1 diagram, §7.2).
func TestRunnerErrorDoesNotLatch(t *testing.T) {
	tests := []struct {
		name    string
		failing string // the command that returns the error
		// cycle is the Runner calls of one cycle, the failing one last.
		cycle []string
	}{
		{"from the first open", openDashdoc, withReads(openDashdoc)},
		// AutoSetup is off, but the reads run in every cycle.
		{"from defaults read", readDashdoc, []string{readDashdoc}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				runnerErr := &dashapi.Error{Kind: dashapi.Unavailable, Msg: "runner refused", Hint: dashapi.HintSetAPIURL}
				f := newFakeDash(t, nil)
				opts := f.launchOptions(t)
				opts.AutoSetup = false
				scriptKeyMissing(f.runner)
				f.runner.Script(openDashdoc, "", nil)
				f.runner.Script(tt.failing, "", runnerErr)
				s := newService(t, opts)

				for i := range 2 {
					_, err := listDocsets(t.Context(), s)
					var de *dashapi.Error
					if !errors.As(err, &de) || de != runnerErr {
						t.Errorf("call %d: error = %#v, want the Runner's *dashapi.Error unchanged", i, err)
					}
				}
				requireCalls(t, f.runner, slices.Concat(tt.cycle, tt.cycle)...)
			})
		})
	}
}

// TestSuccessfulCycleDoesNotLatch checks that only a failed cycle trips the
// latch: after a cycle that found Dash, Dash quits, and the next call
// launches it again.
func TestSuccessfulCycleDoesNotLatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.launchOptions(t)
		opts.AutoSetup = false
		scriptKeyMissing(f.runner)
		f.runner.Script(openDashdoc, "", nil)
		onNthOpen(f, func(int32) { dashUpAfter(f, 300*time.Millisecond) })
		s := newService(t, opts)

		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("first call: %v", err)
		}
		f.tr.SetPort() // Dash quits
		time.Sleep(time.Second)
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("call after Dash quit, within %v of a successful cycle: %v, want a relaunch", latchWindow, err)
		}
		requireCalls(t, f.runner, slices.Concat(withReads(openDashdoc), withReads(openDashdoc))...)
		requireRequestRan(t, f)
	})
}

// TestConcurrentDiscovery checks that concurrent callers with Dash down run
// one discovery cycle between them.
func TestConcurrentDiscovery(t *testing.T) {
	const callers = 10
	tests := []struct {
		name   string
		dashUp bool // Dash answers 1.1s after open; else never
	}{
		{"Dash starts: all succeed", true},
		{"Dash never starts: all fail", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				opts := f.launchOptions(t)
				opts.AutoSetup = false
				scriptKeyMissing(f.runner)
				f.runner.Script(openDashdoc, "", nil)
				if tt.dashUp {
					onNthOpen(f, func(int32) { dashUpAfter(f, 1100*time.Millisecond) })
				}
				s := newService(t, opts)

				start := time.Now()
				results := make([]callResult, callers)
				var wg sync.WaitGroup
				for i := range callers {
					wg.Go(func() {
						_, err := listDocsets(t.Context(), s)
						results[i] = callResult{err: err, end: time.Now()}
					})
				}
				wg.Wait()

				requireCalls(t, f.runner, withReads(openDashdoc)...)
				for i, r := range results {
					if tt.dashUp {
						if r.err != nil {
							t.Errorf("caller %d: %v, want success", i, r.err)
						}
						continue
					}
					requireDashError(t, r.err, dashapi.Unavailable, dashapi.HintEnableDash)
					// The waiters find the latch tripped and fail at once.
					if elapsed := r.end.Sub(start); elapsed > pollLimit+pollInterval {
						t.Errorf("caller %d failed after %v, want by the end of the %v poll", i, elapsed, pollLimit)
					}
				}
			})
		})
	}
}

// TestWaiterProbesAgain checks that a caller that took the semaphore after
// another cycle found Dash probes first, and so runs nothing and polls
// nothing.
func TestWaiterProbesAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.launchOptions(t)
		opts.AutoSetup = false
		scriptKeyMissing(f.runner)
		f.runner.Script(openDashdoc, "", nil)
		onNthOpen(f, func(int32) { dashUpAfter(f, 1100*time.Millisecond) })
		s := newService(t, opts)

		var first callResult
		var wg sync.WaitGroup
		wg.Go(func() {
			_, err := listDocsets(t.Context(), s)
			first = callResult{err: err, end: time.Now()}
		})
		time.Sleep(100 * time.Millisecond) // the first caller holds the semaphore
		_, err := listDocsets(t.Context(), s)
		end := time.Now()
		wg.Wait()

		if first.err != nil {
			t.Fatalf("first caller: %v", first.err)
		}
		if err != nil {
			t.Fatalf("second caller: %v", err)
		}
		requireCalls(t, f.runner, withReads(openDashdoc)...)
		if end.After(first.end) {
			t.Errorf("second caller finished %v after the first, want at once (a probe, no poll)", end.Sub(first.end))
		}
	})
}

// TestCancelledHolderHandsOver checks that cancelling the caller that runs
// the cycle fails only that caller: the semaphore is released, the latch is
// not tripped, and a waiter runs the cycle and finds Dash.
func TestCancelledHolderHandsOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.launchOptions(t)
		opts.AutoSetup = false
		scriptKeyMissing(f.runner)
		f.runner.Script(openDashdoc, "", nil)
		// The first launch never brings Dash up; the second one does.
		onNthOpen(f, func(n int32) {
			if n == 2 {
				dashUpAfter(f, 1050*time.Millisecond)
			}
		})
		s := newService(t, opts)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(900*time.Millisecond, cancel) // during the first caller's poll

		var holderErr error
		others := make([]error, 2)
		var wg sync.WaitGroup
		wg.Go(func() { _, holderErr = listDocsets(ctx, s) })
		for i := range others {
			time.Sleep(100 * time.Millisecond)
			wg.Go(func() { _, others[i] = listDocsets(t.Context(), s) })
		}
		wg.Wait()

		var de *dashapi.Error
		if !errors.Is(holderErr, context.Canceled) || errors.As(holderErr, &de) {
			t.Errorf("cancelled caller: error = %v (%T), want context.Canceled as is", holderErr, holderErr)
		}
		for i, err := range others {
			if err != nil {
				t.Errorf("waiting caller %d: %v, want success after it took over", i, err)
			}
		}
		// The cancelled cycle's open, then the one of the caller that took over.
		requireCalls(t, f.runner, slices.Concat(withReads(openDashdoc), withReads(openDashdoc))...)
		requireRequestRan(t, f)
	})
}
