package dash

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// The command lines discovery runs, keyed as FakeRunner keys them. The argv
// is exactly the Python server's: the string YES, no type flag.
const (
	readDashdoc  = "defaults read com.kapeli.dashdoc DHAPIServerEnabled"
	readSetapp   = "defaults read com.kapeli.dash-setapp DHAPIServerEnabled"
	writeDashdoc = "defaults write com.kapeli.dashdoc DHAPIServerEnabled YES"
	writeSetapp  = "defaults write com.kapeli.dash-setapp DHAPIServerEnabled YES"
	openDashdoc  = "open -g -j -b com.kapeli.dashdoc"
	openSetapp   = "open -g -j -b com.kapeli.dash-setapp"
)

// pollInterval and pollLimit are the discovery poll's period and length
// (design §6.1).
const (
	pollInterval = 200 * time.Millisecond
	pollLimit    = 15 * time.Second
)

var (
	// errExit1 is what a command that exits 1 returns: defaults read of a
	// missing key, open of a bundle that is not installed.
	errExit1 = errors.New("exit status 1")
	// errKilled is what ExecRunner returns when its context kills the
	// process: a plain error, not the context's.
	errKilled = errors.New("runner: signal: killed")
)

// The outputs real defaults and open print for the failures above.
const (
	missingKeyOut = "\nThe domain/default pair of (com.kapeli.dashdoc, DHAPIServerEnabled) does not exist\n"
	notFoundOut   = "Unable to find application with bundle identifier com.kapeli.dashdoc\n"
)

// launchOptions are the Options of a Service with launch and setup on and
// Dash down. status.json still names statusPort, as it does after Dash quits.
func (f *fakeDash) launchOptions(t *testing.T) Options {
	t.Helper()
	f.tr.SetPort()
	opts := f.discoveryOptions(writeStatus(t, f.dir, statusPort))
	opts.AutoLaunch, opts.AutoSetup = true, true
	return opts
}

// startDashOn makes Dash start on statusPort when the command line key runs:
// status.json is written at once, and the port answers after delay.
func (f *fakeDash) startDashOn(t *testing.T, key string, delay time.Duration) {
	t.Helper()
	f.runner.OnRun(key, func(context.Context) {
		writeStatus(t, f.dir, statusPort)
		if delay == 0 {
			f.tr.SetPort(statusPort)
			return
		}
		time.AfterFunc(delay, func() { f.tr.SetPort(statusPort) })
	})
}

// The exact messages of a failed discovery cycle (design §6.1, plan T4.4a).
// The names carry a want prefix so they never clash with the package's own.
const (
	// wantOffMsg: AutoSetup off and a bundle reads explicitly off.
	wantOffMsg = "Dash API is off in Dash's settings: enable Settings → Integration in Dash, or rerun with -auto-setup to let dash-cli turn it on."
	// wantNoLaunchMsg: AutoLaunch off and nothing written, whatever AutoSetup is.
	wantNoLaunchMsg = "Dash API not found, and -no-auto-launch is set: start Dash."
	// wantOpenFailedMsg: both opens failed and nothing written.
	wantOpenFailedMsg = "Dash API not found, and Dash could not be launched: open failed for com.kapeli.dashdoc and com.kapeli.dash-setapp."
	// wantEnabledMsg: AutoSetup wrote the prefs and the cycle still failed.
	wantEnabledMsg = "Dash API was enabled in Dash's preferences; start Dash, or restart it if it is running."
)

// scriptKeyMissing makes both defaults reads report a missing key, as on a
// Mac where Dash never toggled its API.
func scriptKeyMissing(r *FakeRunner) {
	r.Script(readDashdoc, missingKeyOut, errExit1)
	r.Script(readSetapp, missingKeyOut, errExit1)
}

// scriptPrefsDisabled makes both defaults reads report a missing key and
// both writes succeed.
func scriptPrefsDisabled(r *FakeRunner) {
	scriptKeyMissing(r)
	r.Script(writeDashdoc, "", nil)
	r.Script(writeSetapp, "", nil)
}

// withReads returns calls after the defaults reads of both bundles, which
// every discovery cycle runs first when neither reads enabled, whatever
// AutoSetup is.
func withReads(calls ...string) []string {
	return append([]string{readDashdoc, readSetapp}, calls...)
}

func requireCalls(t *testing.T, r *FakeRunner, want ...string) {
	t.Helper()
	if got := r.Calls(); !slices.Equal(got, want) {
		t.Errorf("Runner calls = %q, want %q", got, want)
	}
}

// requireRequestRan fails unless the operation's request reached statusPort.
func requireRequestRan(t *testing.T, f *fakeDash) {
	t.Helper()
	if got := f.tr.Requests(); !slices.Contains(got, req("/docsets/list", statusPort)) {
		t.Errorf("Requests() = %+v, want GET /docsets/list on port %d", got, statusPort)
	}
}

// countRequests counts all the requests the fake received for path.
func countRequests(f *fakeDash, path string) int {
	return countSince(f, 0, path)
}

func TestDiscoveryCycleStarts(t *testing.T) {
	tests := []struct {
		name     string
		handlers dashapitest.Handlers
		// setup prepares the fake and returns the StatusFile option.
		setup func(t *testing.T, f *fakeDash) string
		// dashStarts: open makes Dash healthy. A Dash whose /health lacks
		// the identity key never becomes healthy, so that row ends Unavailable.
		dashStarts bool
	}{
		{"missing status file", nil, func(_ *testing.T, f *fakeDash) string {
			f.tr.SetPort()
			return filepath.Join(f.dir, "status.json")
		}, true},
		{"corrupt status file", nil, func(t *testing.T, f *fakeDash) string {
			f.tr.SetPort()
			return writeStatusRaw(t, f.dir, `{"port":`)
		}, true},
		{"health 200 without the identity key", dashapitest.Handlers{"GET /health": "health_no_key"}, statusFileOnPort, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, tt.handlers)
				opts := f.discoveryOptions(tt.setup(t, f))
				opts.AutoLaunch = true
				scriptKeyMissing(f.runner)
				f.runner.Script(openDashdoc, "", nil)
				if tt.dashStarts {
					f.startDashOn(t, openDashdoc, 0)
				}
				s := newService(t, opts)

				_, err := listDocsets(t.Context(), s)
				if tt.dashStarts {
					if err != nil {
						t.Fatalf("withDash: %v", err)
					}
					requireRequestRan(t, f)
				} else {
					requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
				}
				// AutoSetup is off: the cycle reads, never writes, then
				// launches.
				requireCalls(t, f.runner, withReads(openDashdoc)...)
			})
		})
	}
}

func TestDefaultsReadParsing(t *testing.T) {
	type read struct {
		out string
		err error
	}
	missing := read{missingKeyOut, errExit1}
	tests := []struct {
		name            string
		dashdoc, setapp read
		enabled         bool
		// writes are the defaults writes AutoSetup sends when not enabled:
		// only to the bundles whose read exited 0, or to both, in
		// bundleIDs order, when neither did.
		writes []string
	}{
		{"YES", read{"YES\n", nil}, missing, true, nil},
		{"1", read{"1\n", nil}, missing, true, nil},
		{"true", read{"true\n", nil}, missing, true, nil},
		{"True with newline", read{"True\n", nil}, missing, true, nil},
		{"yes lowercase", read{"yes", nil}, missing, true, nil},
		{"enabled in the Setapp bundle only", missing, read{"1\n", nil}, true, nil},
		{"NO", read{"NO\n", nil}, missing, false, []string{writeDashdoc}},
		{"0", read{"0\n", nil}, missing, false, []string{writeDashdoc}},
		{"false", read{"false\n", nil}, missing, false, []string{writeDashdoc}},
		{"0 in the Setapp bundle only", missing, read{"0\n", nil}, false, []string{writeSetapp}},
		{"0 in both bundles", read{"0\n", nil}, read{"0\n", nil}, false, []string{writeDashdoc, writeSetapp}},
		{"missing key exits 1", missing, missing, false, []string{writeDashdoc, writeSetapp}},
		// A non-zero exit means disabled, whatever the output says, and
		// the key counts as missing.
		{"exit 1 with enabling output", read{"1\n", errExit1}, missing, false, []string{writeDashdoc, writeSetapp}},
		{"unknown value", read{"maybe\n", nil}, missing, false, []string{writeDashdoc}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				opts := f.launchOptions(t)
				opts.AutoLaunch = false // keep the cycle to setup
				f.runner.Script(readDashdoc, tt.dashdoc.out, tt.dashdoc.err)
				f.runner.Script(readSetapp, tt.setapp.out, tt.setapp.err)
				f.runner.Script(writeDashdoc, "", nil)
				f.runner.Script(writeSetapp, "", nil)
				s := newService(t, opts)

				_, err := listDocsets(t.Context(), s)
				requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
				calls := f.runner.Calls()
				if len(calls) == 0 || calls[0] != readDashdoc {
					t.Fatalf("Runner calls = %q, want them to start with %q", calls, readDashdoc)
				}
				if tt.enabled {
					if slices.Contains(calls, writeDashdoc) || slices.Contains(calls, writeSetapp) {
						t.Errorf("Runner calls = %q, want no defaults write when the API is enabled", calls)
					}
					return
				}
				requireCalls(t, f.runner, withReads(tt.writes...)...)
			})
		})
	}
}

func TestDiscoverySetupAndLaunch(t *testing.T) {
	tests := []struct {
		name   string
		script func(r *FakeRunner)
		// launcher is the open that starts Dash.
		launcher string
		// wantCalls is every Runner call, in order.
		wantCalls []string
	}{
		{
			name: "API disabled, Dash launches",
			script: func(r *FakeRunner) {
				scriptPrefsDisabled(r)
				r.Script(openDashdoc, "", nil)
			},
			launcher:  openDashdoc,
			wantCalls: []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp, openDashdoc},
		},
		{
			name: "API disabled, Dash not installed, Setapp Dash launches",
			script: func(r *FakeRunner) {
				scriptPrefsDisabled(r)
				r.Script(openDashdoc, notFoundOut, errExit1)
				r.Script(openSetapp, "", nil)
			},
			launcher:  openSetapp,
			wantCalls: []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp, openDashdoc, openSetapp},
		},
		{
			name: "API enabled in the Dash bundle",
			script: func(r *FakeRunner) {
				r.Script(readDashdoc, "1\n", nil)
				r.Script(openDashdoc, "", nil)
			},
			launcher: openDashdoc,
			// The first enabled read ends setup: no Setapp read, no write.
			wantCalls: []string{readDashdoc, openDashdoc},
		},
		{
			name: "API enabled in the Setapp bundle",
			script: func(r *FakeRunner) {
				r.Script(readDashdoc, missingKeyOut, errExit1)
				r.Script(readSetapp, "1\n", nil)
				r.Script(openDashdoc, "", nil)
			},
			launcher:  openDashdoc,
			wantCalls: []string{readDashdoc, readSetapp, openDashdoc},
		},
		{
			name: "API off in the Dash bundle, no Setapp key: only the Dash bundle is written",
			script: func(r *FakeRunner) {
				r.Script(readDashdoc, "0\n", nil)
				r.Script(readSetapp, missingKeyOut, errExit1)
				r.Script(writeDashdoc, "", nil)
				r.Script(writeSetapp, "", nil)
				r.Script(openDashdoc, "", nil)
			},
			launcher:  openDashdoc,
			wantCalls: []string{readDashdoc, readSetapp, writeDashdoc, openDashdoc},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				opts := f.launchOptions(t)
				tt.script(f.runner)
				f.startDashOn(t, tt.launcher, 0)
				s := newService(t, opts)

				if _, err := listDocsets(t.Context(), s); err != nil {
					t.Fatalf("withDash: %v", err)
				}
				requireRequestRan(t, f)
				requireCalls(t, f.runner, tt.wantCalls...)
			})
		})
	}
}

func TestDiscoveryOptOuts(t *testing.T) {
	t.Run("AutoSetup off reads but never writes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeDash(t, nil)
			opts := f.launchOptions(t)
			opts.AutoSetup = false
			scriptPrefsDisabled(f.runner) // a write would succeed, and show
			f.runner.Script(openDashdoc, "", nil)
			f.startDashOn(t, openDashdoc, 0)
			s := newService(t, opts)

			if _, err := listDocsets(t.Context(), s); err != nil {
				t.Fatalf("withDash: %v", err)
			}
			requireCalls(t, f.runner, withReads(openDashdoc)...)
		})
	})
	t.Run("AutoLaunch off runs no open", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeDash(t, nil)
			opts := f.launchOptions(t)
			opts.AutoLaunch = false
			f.runner.Script(readDashdoc, "1\n", nil)
			f.runner.Script(readSetapp, "1\n", nil)
			s := newService(t, opts)

			_, err := listDocsets(t.Context(), s)
			requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
			calls := f.runner.Calls()
			if len(calls) == 0 {
				t.Fatal("no Runner calls, want the defaults reads of setup")
			}
			for _, c := range calls {
				if strings.HasPrefix(c, "open ") {
					t.Errorf("Runner calls = %q, want no open with AutoLaunch off", calls)
				}
			}
		})
	})
}

func TestDiscoveryLogs(t *testing.T) {
	tests := []struct {
		name      string
		script    func(r *FakeRunner)
		wantWarns int
	}{
		{"prefs written", scriptPrefsDisabled, 1},
		{"prefs written to the bundle that reads off only", func(r *FakeRunner) {
			r.Script(readDashdoc, missingKeyOut, errExit1)
			r.Script(readSetapp, "0\n", nil)
			r.Script(writeSetapp, "", nil)
		}, 1},
		{"prefs already enabled", func(r *FakeRunner) {
			r.Script(readDashdoc, "1\n", nil)
			r.Script(readSetapp, "1\n", nil)
		}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				var logs logCapture
				opts := f.launchOptions(t)
				opts.Logger = logs.logger()
				tt.script(f.runner)
				f.runner.Script(openDashdoc, "", nil)
				f.startDashOn(t, openDashdoc, 0)
				s := newService(t, opts)

				if _, err := listDocsets(t.Context(), s); err != nil {
					t.Fatalf("withDash: %v", err)
				}

				warns := 0
				steps := map[string]bool{}
				for _, r := range logs.Records() {
					if r.level == slog.LevelWarn {
						warns++
					}
					if v, ok := r.attrs["discovery_step"]; ok && r.level == slog.LevelDebug {
						steps[v.String()] = true
					}
				}
				if warns != tt.wantWarns {
					t.Errorf("%d Warn records, want %d: %+v", warns, tt.wantWarns, logs.Records())
				}
				// The failed probe, setup and launch are at least three
				// distinct steps, each with its own Debug record.
				if len(steps) < 3 {
					t.Errorf("Debug discovery_step values = %v, want at least 3 distinct steps (probe, setup, launch)", steps)
				}
			})
		})
	}
}

func TestDiscoveryFailsFast(t *testing.T) {
	tests := []struct {
		name                  string
		autoLaunch, autoSetup bool
		script                func(r *FakeRunner)
		wantCalls             []string
		wantMsg               string // the whole message
	}{
		{
			name:      "launch and setup off, key missing in both bundles",
			script:    scriptPrefsDisabled,
			wantCalls: withReads(),
			wantMsg:   wantNoLaunchMsg,
		},
		{
			name:      "launch off, setup on, API already enabled: nothing written",
			autoSetup: true,
			script:    func(r *FakeRunner) { r.Script(readDashdoc, "1\n", nil) },
			wantCalls: []string{readDashdoc},
			wantMsg:   wantNoLaunchMsg,
		},
		{
			name:       "prefs written, neither Dash installed",
			autoLaunch: true, autoSetup: true,
			script: func(r *FakeRunner) {
				scriptPrefsDisabled(r)
				r.Script(openDashdoc, notFoundOut, errExit1)
				r.Script(openSetapp, notFoundOut, errExit1)
			},
			wantCalls: []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp, openDashdoc, openSetapp},
			// Design §6.1: the prefs were written, so the message says so
			// even though the launch, not the opt-out, ended the cycle.
			wantMsg: wantEnabledMsg,
		},
		{
			name:       "setup off, neither Dash installed",
			autoLaunch: true,
			script: func(r *FakeRunner) {
				scriptPrefsDisabled(r)
				r.Script(openDashdoc, notFoundOut, errExit1)
				r.Script(openSetapp, notFoundOut, errExit1)
			},
			wantCalls: withReads(openDashdoc, openSetapp),
			wantMsg:   wantOpenFailedMsg,
		},
		{
			name:      "launch off, prefs written",
			autoSetup: true,
			script:    scriptPrefsDisabled,
			wantCalls: []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp},
			wantMsg:   wantEnabledMsg,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				opts := f.launchOptions(t)
				opts.AutoLaunch, opts.AutoSetup = tt.autoLaunch, tt.autoSetup
				tt.script(f.runner)
				s := newService(t, opts)

				start := time.Now()
				_, err := listDocsets(t.Context(), s)
				msg := requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
				if elapsed := time.Since(start); elapsed != 0 {
					t.Errorf("failed after %v, want at once (no poll)", elapsed)
				}
				if msg != tt.wantMsg {
					t.Errorf("message = %q, want %q", msg, tt.wantMsg)
				}
				requireCalls(t, f.runner, tt.wantCalls...)
				if strings.Contains(msg, f.dir) {
					t.Errorf("message %q names the status file path", msg)
				}

				// Latched calls repeat the message of the cycle that
				// tripped the latch, with no Runner call.
				time.Sleep(10 * time.Second)
				_, err = listDocsets(t.Context(), s)
				if again := requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash); again != msg {
					t.Errorf("latched message = %q, want the first %q", again, msg)
				}
				requireCalls(t, f.runner, tt.wantCalls...)
			})
		})
	}
}

// TestDiscoveryAPIOffInSettings checks the opt-in rule of design §6.1 (v7.4):
// with AutoSetup off, a bundle whose read exits 0 with an off value, and no
// bundle enabled, ends the cycle at once: Unavailable with the settings
// message, the latch tripped, and no write and no open, even with
// AutoLaunch. open is scripted to bring Dash up, so a launch would show as a
// success.
func TestDiscoveryAPIOffInSettings(t *testing.T) {
	type read struct {
		out string
		err error
	}
	missing := read{missingKeyOut, errExit1}
	reads := []struct {
		name            string
		dashdoc, setapp read
	}{
		{"off in the Dash bundle, no Setapp key", read{"0\n", nil}, missing},
		{"off in the Setapp bundle, no Dash key", missing, read{"NO\n", nil}},
		{"off in both bundles", read{"0\n", nil}, read{"0\n", nil}},
	}
	for _, rd := range reads {
		for _, autoLaunch := range []bool{true, false} {
			name := rd.name + "/AutoLaunch off"
			if autoLaunch {
				name = rd.name + "/AutoLaunch on"
			}
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFakeDash(t, nil)
					opts := f.launchOptions(t)
					opts.AutoLaunch, opts.AutoSetup = autoLaunch, false
					f.runner.Script(readDashdoc, rd.dashdoc.out, rd.dashdoc.err)
					f.runner.Script(readSetapp, rd.setapp.out, rd.setapp.err)
					f.runner.Script(writeDashdoc, "", nil)
					f.runner.Script(writeSetapp, "", nil)
					f.runner.Script(openDashdoc, "", nil)
					f.runner.Script(openSetapp, "", nil)
					f.startDashOn(t, openDashdoc, 0)
					f.startDashOn(t, openSetapp, 0)
					s := newService(t, opts)

					start := time.Now()
					_, err := listDocsets(t.Context(), s)
					msg := requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
					if msg != wantOffMsg {
						t.Errorf("message = %q, want %q", msg, wantOffMsg)
					}
					if elapsed := time.Since(start); elapsed != 0 {
						t.Errorf("failed after %v, want at once (no launch, no poll)", elapsed)
					}
					// Both reads, then nothing: no write, no open.
					requireCalls(t, f.runner, withReads()...)

					// The latch is tripped: a call within 30s repeats the
					// message and runs nothing.
					time.Sleep(10 * time.Second)
					_, err = listDocsets(t.Context(), s)
					if again := requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash); again != wantOffMsg {
						t.Errorf("latched message = %q, want %q", again, wantOffMsg)
					}
					requireCalls(t, f.runner, withReads()...)
				})
			})
		}
	}

	// An off bundle decides nothing when the other one reads enabled: the
	// cycle launches as usual.
	t.Run("one bundle off, the other enabled: launch as usual", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeDash(t, nil)
			opts := f.launchOptions(t)
			opts.AutoSetup = false
			f.runner.Script(readDashdoc, "0\n", nil)
			f.runner.Script(readSetapp, "1\n", nil)
			f.runner.Script(writeDashdoc, "", nil)
			f.runner.Script(writeSetapp, "", nil)
			f.runner.Script(openDashdoc, "", nil)
			f.startDashOn(t, openDashdoc, 0)
			s := newService(t, opts)

			if _, err := listDocsets(t.Context(), s); err != nil {
				t.Fatalf("withDash: %v", err)
			}
			requireRequestRan(t, f)
			requireCalls(t, f.runner, withReads(openDashdoc)...)
		})
	})
}

// A nil Runner means UnsupportedRunner: discovery that needs it ends with
// UnsupportedRunner's error, not a panic.
func TestNilRunnerIsUnsupported(t *testing.T) {
	_, unsupported := UnsupportedRunner{}.Run(context.Background(), "open")
	var want *dashapi.Error
	if !errors.As(unsupported, &want) {
		t.Fatalf("UnsupportedRunner error = %v (%T), want a *dashapi.Error", unsupported, unsupported)
	}
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.launchOptions(t)
		opts.Runner = nil
		s := newService(t, opts)

		_, err := listDocsets(t.Context(), s)
		requireDashError(t, err, want.Kind, want.Hint)
	})
}

func TestDiscoveryRunnerDashError(t *testing.T) {
	_, unsupported := UnsupportedRunner{}.Run(context.Background(), "open")
	var wantUnsupported *dashapi.Error
	if !errors.As(unsupported, &wantUnsupported) {
		t.Fatalf("UnsupportedRunner error = %v (%T), want a *dashapi.Error", unsupported, unsupported)
	}

	t.Run("UnsupportedRunner", func(t *testing.T) {
		tests := []struct {
			name                  string
			autoLaunch, autoSetup bool
		}{
			{"setup and launch on", true, true},
			{"setup only", false, true},
			{"launch only", true, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFakeDash(t, nil)
					opts := f.launchOptions(t)
					opts.AutoLaunch, opts.AutoSetup = tt.autoLaunch, tt.autoSetup
					opts.Runner = UnsupportedRunner{}
					s := newService(t, opts)

					start := time.Now()
					_, err := listDocsets(t.Context(), s)
					msg := requireDashError(t, err, wantUnsupported.Kind, wantUnsupported.Hint)
					if msg != wantUnsupported.Msg {
						t.Errorf("message = %q, want the UnsupportedRunner's %q unchanged", msg, wantUnsupported.Msg)
					}
					if elapsed := time.Since(start); elapsed != 0 {
						t.Errorf("failed after %v, want at once", elapsed)
					}
				})
			})
		}
	})

	t.Run("dashapi error from FakeRunner ends the cycle", func(t *testing.T) {
		tests := []struct {
			name      string
			autoSetup bool
			failing   string // the command that returns the error
			wantCalls []string
		}{
			{"from defaults read", true, readDashdoc, []string{readDashdoc}},
			{"from defaults read, AutoSetup off", false, readDashdoc, []string{readDashdoc}},
			{"from the Setapp read, AutoSetup off", false, readSetapp, withReads()},
			{"from defaults write", true, writeDashdoc, []string{readDashdoc, readSetapp, writeDashdoc}},
			{"from the first open", false, openDashdoc, withReads(openDashdoc)},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					runnerErr := &dashapi.Error{Kind: dashapi.Unavailable, Msg: "runner refused", Hint: dashapi.HintSetAPIURL}
					f := newFakeDash(t, nil)
					opts := f.launchOptions(t)
					opts.AutoSetup = tt.autoSetup
					scriptPrefsDisabled(f.runner)
					f.runner.Script(openSetapp, "", nil)
					f.runner.Script(tt.failing, "", runnerErr)
					s := newService(t, opts)

					_, err := listDocsets(t.Context(), s)
					var de *dashapi.Error
					if !errors.As(err, &de) || de != runnerErr {
						t.Errorf("error = %#v, want the Runner's *dashapi.Error unchanged", err)
					}
					requireCalls(t, f.runner, tt.wantCalls...)
				})
			})
		}
	})
}

func TestDiscoveryPollFindsDash(t *testing.T) {
	tests := []struct {
		name    string
		startIn time.Duration // when Dash answers, after open
		want    time.Duration // the probe that finds it
	}{
		{"Dash answers after 300ms", 300 * time.Millisecond, 2 * pollInterval},
		{"Dash answers after 1.1s", 1100 * time.Millisecond, 6 * pollInterval},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				opts := f.launchOptions(t)
				opts.AutoSetup = false
				scriptKeyMissing(f.runner)
				f.runner.Script(openDashdoc, "", nil)
				f.startDashOn(t, openDashdoc, tt.startIn)
				s := newService(t, opts)

				start := time.Now()
				if _, err := listDocsets(t.Context(), s); err != nil {
					t.Fatalf("withDash: %v", err)
				}
				if elapsed := time.Since(start); elapsed != tt.want {
					t.Errorf("succeeded after %v, want %v (a probe every %v)", elapsed, tt.want, pollInterval)
				}
				requireRequestRan(t, f)
				requireCalls(t, f.runner, withReads(openDashdoc)...)
			})
		})
	}
}

func TestDiscoveryPollRunsOut(t *testing.T) {
	tests := []struct {
		name     string
		handlers dashapitest.Handlers
		// up: the status port answers, but /health fails the identity check.
		up bool
	}{
		{"Dash never answers", nil, false},
		{"health never passes", dashapitest.Handlers{"GET /health": "health_not_ok"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, tt.handlers)
				opts := f.launchOptions(t)
				if tt.up {
					f.tr.SetPort(statusPort)
				}
				opts.AutoSetup = false
				scriptKeyMissing(f.runner)
				f.runner.Script(openDashdoc, "", nil)
				s := newService(t, opts) // OpTimeout 30s: the poll limit comes first

				start := time.Now()
				_, err := listDocsets(t.Context(), s)
				requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
				if elapsed := time.Since(start); elapsed < pollLimit || elapsed > pollLimit+pollInterval {
					t.Errorf("failed after %v, want after the %v poll", elapsed, pollLimit)
				}
				requireCalls(t, f.runner, withReads(openDashdoc)...)
				if !tt.up {
					return
				}
				// One probe before the cycle (two once a re-probe exists), then
				// one every 200ms for 15s.
				polls := int(pollLimit / pollInterval)
				if n := countRequests(f, "/health"); n < polls || n > polls+3 {
					t.Errorf("%d /health requests, want about %d (a probe every %v for %v)", n, polls, pollInterval, pollLimit)
				}
			})
		})
	}
}

// TestDiscoveryRunnerKilled checks the deadline contract for Runner calls.
// ExecRunner returns a plain error when its context kills the process, so
// the resolver, not the Runner, must report the deadline or cancellation.
func TestDiscoveryRunnerKilled(t *testing.T) {
	tests := []struct {
		name       string
		autoSetup  bool
		blocking   string        // the command that runs until its context ends
		cancelAt   time.Duration // 0: the OpTimeout ends it
		wantCancel bool
		// wantCalls are the Runner calls, the blocking one last.
		wantCalls []string
	}{
		{"OpTimeout during defaults read", true, readDashdoc, 0, false, []string{readDashdoc}},
		{"OpTimeout during defaults read, AutoSetup off", false, readDashdoc, 0, false, []string{readDashdoc}},
		{"OpTimeout during open", false, openDashdoc, 0, false, withReads(openDashdoc)},
		{"caller cancels during defaults read", true, readDashdoc, time.Second, true, []string{readDashdoc}},
		{"caller cancels during the Setapp read, AutoSetup off", false, readSetapp, time.Second, true, withReads()},
		{"caller cancels during open", false, openDashdoc, time.Second, true, withReads(openDashdoc)},
	}
	const opTimeout = 2 * time.Second
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				opts := f.launchOptions(t)
				opts.AutoSetup = tt.autoSetup
				opts.OpTimeout = opTimeout
				scriptPrefsDisabled(f.runner)
				f.runner.Script(openDashdoc, "", nil)
				f.runner.Script(tt.blocking, "", errKilled)
				f.runner.OnRun(tt.blocking, func(ctx context.Context) { <-ctx.Done() })
				s := newService(t, opts)

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tt.cancelAt != 0 {
					time.AfterFunc(tt.cancelAt, cancel)
				}

				start := time.Now()
				_, err := listDocsets(ctx, s)
				elapsed := time.Since(start)
				// Once the context ends the cycle stops: no defaults write,
				// no further read, no second open.
				requireCalls(t, f.runner, tt.wantCalls...)
				if tt.wantCancel {
					var de *dashapi.Error
					if !errors.Is(err, context.Canceled) || errors.As(err, &de) {
						t.Errorf("error = %v (%T), want context.Canceled as is", err, err)
					}
					if elapsed != tt.cancelAt {
						t.Errorf("returned after %v, want at the cancel, %v", elapsed, tt.cancelAt)
					}
					return
				}
				requireDashError(t, err, dashapi.Timeout, dashapi.HintRetry)
				if elapsed != opTimeout {
					t.Errorf("timed out after %v, want the OpTimeout %v", elapsed, opTimeout)
				}
			})
		})
	}
}
