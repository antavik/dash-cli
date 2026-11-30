package dash

import (
	"context"
	"errors"
	"log/slog"
	"os"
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
// SetappApps is nil: Setapp Dash is not installed unless a test says so.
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

// setappInstalled returns the path of a Setapp Dash app that exists, in a
// temporary directory, for Options.SetappApps: Setapp Dash counts as
// installed when os.Stat of one of the paths succeeds.
func setappInstalled(t *testing.T) string {
	t.Helper()
	app := filepath.Join(t.TempDir(), "Setapp", "Dash.app")
	if err := os.MkdirAll(app, 0o700); err != nil {
		t.Fatal(err)
	}
	return app
}

// setappMissing returns a Setapp Dash app path that does not exist, for
// Options.SetappApps: alone, Setapp Dash then counts as not installed.
func setappMissing(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "Setapp", "Dash.app")
}

// setappApps returns the Options.SetappApps of a test: one existing app
// when installed, else nil.
func setappApps(t *testing.T, installed bool) []string {
	t.Helper()
	if installed {
		return []string{setappInstalled(t)}
	}
	return nil
}

// The exact messages of a failed discovery cycle (design §6.1, plan T4.4c).
// The names carry a want prefix so they never clash with the package's own.
const (
	// wantOffSuffix ends the poll and no-launch messages when AutoSetup is
	// off: without it dash-cli never reads the pref, so an API that is off
	// shows only as Dash not answering.
	wantOffSuffix = " If Dash's API is off, enable Settings → Integration in Dash, or rerun with -auto-setup to let dash-cli turn it on."
	// wantNoLaunchMsg: AutoLaunch off, AutoSetup on and nothing written.
	wantNoLaunchMsg = "Dash API not found, and -no-auto-launch is set: start Dash."
	// wantNoLaunchOffMsg: AutoLaunch and AutoSetup off.
	wantNoLaunchOffMsg = wantNoLaunchMsg + wantOffSuffix
	// wantPollMsg: AutoSetup on, Dash launched and the poll ran out.
	wantPollMsg = "Dash API not found: Dash was launched but did not answer within 15s."
	// wantPollOffMsg: AutoSetup off, Dash launched and the poll ran out.
	wantPollOffMsg = wantPollMsg + wantOffSuffix
	// wantOpenFailedMsg: both opens failed and nothing written, whatever
	// AutoSetup is.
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

// countOf counts the elements of s equal to v.
func countOf(s []string, v string) int {
	n := 0
	for _, e := range s {
		if e == v {
			n++
		}
	}
	return n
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
				// AutoSetup is off: no defaults call, only the launch.
				requireCalls(t, f.runner, openDashdoc)
			})
		})
	}
}

// TestDefaultsReadParsing checks setup with AutoSetup on (design §6.1,
// v7.5): the pref of com.kapeli.dashdoc, then of com.kapeli.dash-setapp only
// when Setapp Dash is installed, is read for every bundle, with no stop at
// the first enabled one; then YES is written, in the same order, to each
// bundle whose read is not enabled. Without Setapp Dash, no
// com.kapeli.dash-setapp call of any kind runs, so a stale Setapp entry can
// neither hide an off pref nor be written.
func TestDefaultsReadParsing(t *testing.T) {
	type read struct {
		out string
		err error
	}
	missing := read{missingKeyOut, errExit1}
	// The Options.SetappApps of a row.
	installed := func(t *testing.T) []string { return []string{setappInstalled(t)} }
	notThere := func(t *testing.T) []string { return []string{setappMissing(t), setappMissing(t)} }
	secondOnly := func(t *testing.T) []string { return []string{setappMissing(t), setappInstalled(t)} }
	empty := func(*testing.T) []string { return []string{""} }
	tests := []struct {
		name            string
		dashdoc, setapp read
		// setappApps returns Options.SetappApps; nil means nil.
		setappApps func(*testing.T) []string
		// wantCalls is every Runner call: a read per bundle, then a write
		// per bundle whose read is not enabled.
		wantCalls []string
	}{
		// An enabled dashdoc pref does not stop setup: the Setapp pref is
		// read too, and written when it is off.
		{"YES", read{"YES\n", nil}, missing, installed, []string{readDashdoc, readSetapp, writeSetapp}},
		{"1", read{"1\n", nil}, missing, installed, []string{readDashdoc, readSetapp, writeSetapp}},
		{"true", read{"true\n", nil}, missing, installed, []string{readDashdoc, readSetapp, writeSetapp}},
		{"True with newline", read{"True\n", nil}, missing, installed, []string{readDashdoc, readSetapp, writeSetapp}},
		{"yes lowercase", read{"yes", nil}, missing, installed, []string{readDashdoc, readSetapp, writeSetapp}},
		{"YES, Setapp pref 0", read{"YES\n", nil}, read{"0\n", nil}, installed, []string{readDashdoc, readSetapp, writeSetapp}},
		// An enabled Setapp pref leaves an off dashdoc pref to be written.
		{"enabled in the Setapp bundle only", missing, read{"1\n", nil}, installed, []string{readDashdoc, readSetapp, writeDashdoc}},
		{"0, Setapp pref YES", read{"0\n", nil}, read{"YES\n", nil}, installed, []string{readDashdoc, readSetapp, writeDashdoc}},
		{"enabled in both bundles", read{"1\n", nil}, read{"YES\n", nil}, installed, []string{readDashdoc, readSetapp}},
		{"NO", read{"NO\n", nil}, missing, installed, []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp}},
		{"0", read{"0\n", nil}, missing, installed, []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp}},
		{"false", read{"false\n", nil}, missing, installed, []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp}},
		{"0 in the Setapp bundle only", missing, read{"0\n", nil}, installed, []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp}},
		{"0 in both bundles", read{"0\n", nil}, read{"0\n", nil}, installed, []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp}},
		{"missing key exits 1", missing, missing, installed, []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp}},
		// A non-zero exit means disabled, whatever the output says.
		{"exit 1 with enabling output", read{"1\n", errExit1}, missing, installed, []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp}},
		{"Setapp exit 1 with enabling output", read{"1\n", nil}, read{"1\n", errExit1}, installed, []string{readDashdoc, readSetapp, writeSetapp}},
		{"unknown value", read{"maybe\n", nil}, missing, installed, []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp}},

		// Setapp Dash not installed: only com.kapeli.dashdoc is read and
		// written.
		{"YES, Setapp not installed", read{"YES\n", nil}, missing, nil, []string{readDashdoc}},
		{"0, Setapp not installed", read{"0\n", nil}, missing, nil, []string{readDashdoc, writeDashdoc}},
		{"missing key, Setapp not installed", missing, missing, nil, []string{readDashdoc, writeDashdoc}},
		// Installed means os.Stat of one of SetappApps succeeds: paths that
		// do not exist, or "", are not installed, like nil.
		{"missing key, no Setapp app path exists", missing, missing, notThere, []string{readDashdoc, writeDashdoc}},
		{"missing key, Setapp app path is empty", missing, missing, empty, []string{readDashdoc, writeDashdoc}},
		// Any one path is enough: a standard account's Setapp installs into
		// ~/Applications/Setapp, the second path, while the first is absent.
		{"missing key, only the second Setapp app path exists", missing, missing, secondOnly, []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp}},
		{"YES, Setapp pref 0, only the second Setapp app path exists", read{"YES\n", nil}, read{"0\n", nil}, secondOnly, []string{readDashdoc, readSetapp, writeSetapp}},
		// T4.3 b2: a stale com.kapeli.dash-setapp YES left on a Mac without
		// Setapp Dash must not count as enabled, and is neither read nor
		// written.
		{"stale Setapp YES, Setapp not installed", read{"0\n", nil}, read{"YES\n", nil}, nil, []string{readDashdoc, writeDashdoc}},
		{"missing key, stale Setapp YES, Setapp not installed", missing, read{"YES\n", nil}, nil, []string{readDashdoc, writeDashdoc}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				opts := f.launchOptions(t)
				opts.AutoLaunch = false // keep the cycle to setup
				if tt.setappApps != nil {
					opts.SetappApps = tt.setappApps(t)
				}
				f.runner.Script(readDashdoc, tt.dashdoc.out, tt.dashdoc.err)
				f.runner.Script(readSetapp, tt.setapp.out, tt.setapp.err)
				f.runner.Script(writeDashdoc, "", nil)
				f.runner.Script(writeSetapp, "", nil)
				s := newService(t, opts)

				_, err := listDocsets(t.Context(), s)
				requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
				requireCalls(t, f.runner, tt.wantCalls...)
			})
		})
	}
}

func TestDiscoverySetupAndLaunch(t *testing.T) {
	tests := []struct {
		name   string
		setapp bool // Setapp Dash installed
		script func(r *FakeRunner)
		// launcher is the open that starts Dash.
		launcher string
		// wantCalls is every Runner call, in order.
		wantCalls []string
	}{
		{
			name:   "API disabled, Dash launches",
			setapp: true,
			script: func(r *FakeRunner) {
				scriptPrefsDisabled(r)
				r.Script(openDashdoc, "", nil)
			},
			launcher:  openDashdoc,
			wantCalls: []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp, openDashdoc},
		},
		{
			name: "API disabled, Setapp Dash not installed, Dash launches",
			script: func(r *FakeRunner) {
				scriptPrefsDisabled(r)
				r.Script(openDashdoc, "", nil)
			},
			launcher:  openDashdoc,
			wantCalls: []string{readDashdoc, writeDashdoc, openDashdoc},
		},
		{
			name:   "API disabled, Dash not installed, Setapp Dash launches",
			setapp: true,
			script: func(r *FakeRunner) {
				scriptPrefsDisabled(r)
				r.Script(openDashdoc, notFoundOut, errExit1)
				r.Script(openSetapp, "", nil)
			},
			launcher:  openSetapp,
			wantCalls: []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp, openDashdoc, openSetapp},
		},
		{
			name:   "API enabled in the Dash bundle",
			setapp: true,
			script: func(r *FakeRunner) {
				r.Script(readDashdoc, "1\n", nil)
				r.Script(readSetapp, missingKeyOut, errExit1)
				r.Script(writeSetapp, "", nil)
				r.Script(openDashdoc, "", nil)
			},
			launcher: openDashdoc,
			// An enabled read does not end setup: the Setapp pref is read
			// too, and only it, being off, is written.
			wantCalls: []string{readDashdoc, readSetapp, writeSetapp, openDashdoc},
		},
		{
			name:   "API enabled in the Setapp bundle",
			setapp: true,
			script: func(r *FakeRunner) {
				r.Script(readDashdoc, missingKeyOut, errExit1)
				r.Script(readSetapp, "1\n", nil)
				r.Script(writeDashdoc, "", nil)
				r.Script(openDashdoc, "", nil)
			},
			launcher:  openDashdoc,
			wantCalls: []string{readDashdoc, readSetapp, writeDashdoc, openDashdoc},
		},
		{
			name:   "API enabled in both bundles",
			setapp: true,
			script: func(r *FakeRunner) {
				r.Script(readDashdoc, "1\n", nil)
				r.Script(readSetapp, "1\n", nil)
				r.Script(openDashdoc, "", nil)
			},
			launcher:  openDashdoc,
			wantCalls: []string{readDashdoc, readSetapp, openDashdoc},
		},
		{
			// Launch is Python's fallback whatever setup found: the Setapp
			// bundle is opened after a failed dashdoc open even when no
			// SetappApps path exists.
			name: "Setapp Dash not installed, the launch still falls back to its bundle",
			script: func(r *FakeRunner) {
				r.Script(readDashdoc, "1\n", nil)
				r.Script(openDashdoc, notFoundOut, errExit1)
				r.Script(openSetapp, "", nil)
			},
			launcher:  openSetapp,
			wantCalls: []string{readDashdoc, openDashdoc, openSetapp},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				opts := f.launchOptions(t)
				opts.SetappApps = setappApps(t, tt.setapp)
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
	// Design §6.1 (v7.5): without AutoSetup no defaults call runs, read or
	// write, whatever the prefs hold and whether Setapp Dash is installed.
	// An API that is off in Dash's settings is not detected; the cycle
	// launches as usual (the T4.4a fast-fail is gone). The prefs are
	// scripted off and open brings Dash up, so a read that decided anything,
	// or a write, would show.
	t.Run("AutoSetup off runs no defaults", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeDash(t, nil)
			opts := f.launchOptions(t)
			opts.AutoSetup = false
			opts.SetappApps = []string{setappInstalled(t)}
			scriptPrefsDisabled(f.runner) // a read or write would succeed, and show
			f.runner.Script(openDashdoc, "", nil)
			f.startDashOn(t, openDashdoc, 0)
			s := newService(t, opts)

			if _, err := listDocsets(t.Context(), s); err != nil {
				t.Fatalf("withDash: %v", err)
			}
			requireCalls(t, f.runner, openDashdoc)
		})
	})
	t.Run("AutoLaunch off runs no open", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeDash(t, nil)
			opts := f.launchOptions(t)
			opts.AutoLaunch = false
			f.runner.Script(readDashdoc, "1\n", nil)
			s := newService(t, opts)

			_, err := listDocsets(t.Context(), s)
			requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
			calls := f.runner.Calls()
			if len(calls) == 0 {
				t.Fatal("no Runner calls, want the defaults read of setup")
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
		setapp    bool // Setapp Dash installed
		script    func(r *FakeRunner)
		wantWarns int
	}{
		{"prefs written", true, scriptPrefsDisabled, 1},
		{"prefs written, Setapp Dash not installed", false, func(r *FakeRunner) {
			r.Script(readDashdoc, "0\n", nil)
			r.Script(writeDashdoc, "", nil)
		}, 1},
		{"prefs already enabled", true, func(r *FakeRunner) {
			r.Script(readDashdoc, "1\n", nil)
			r.Script(readSetapp, "1\n", nil)
		}, 0},
		{"only the Setapp pref written", true, func(r *FakeRunner) {
			r.Script(readDashdoc, "1\n", nil)
			r.Script(readSetapp, "0\n", nil)
			r.Script(writeSetapp, "", nil)
		}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				var logs logCapture
				opts := f.launchOptions(t)
				opts.Logger = logs.logger()
				opts.SetappApps = setappApps(t, tt.setapp)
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

// TestDiscoveryPollLogs checks the poll's logs (plan T4.4c): one Debug step
// poll_start when it starts and one Debug step poll with its result; the
// probes inside the poll log nothing, while the failed probes before the
// cycle still log their step.
func TestDiscoveryPollLogs(t *testing.T) {
	tests := []struct {
		name    string
		startIn time.Duration // when Dash answers after open; 0: never
	}{
		{"Dash answers after 1.1s", 1100 * time.Millisecond},
		{"poll runs out", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				var logs logCapture
				opts := f.launchOptions(t)
				opts.AutoSetup = false
				opts.Logger = logs.logger()
				f.runner.Script(openDashdoc, "", nil)
				if tt.startIn != 0 {
					f.startDashOn(t, openDashdoc, tt.startIn)
				}
				s := newService(t, opts)

				_, err := listDocsets(t.Context(), s)
				if tt.startIn != 0 && err != nil {
					t.Fatalf("withDash: %v", err)
				}
				if tt.startIn == 0 {
					requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
				}

				steps := logs.withAttrs("discovery_step")
				names := make([]string, len(steps))
				for i, r := range steps {
					names[i] = r.attrs["discovery_step"].String()
					if r.level != slog.LevelDebug {
						t.Errorf("discovery step %q logged at %v, want Debug", names[i], r.level)
					}
				}
				for _, step := range []string{"poll_start", "poll"} {
					if n := countOf(names, step); n != 1 {
						t.Errorf("discovery steps = %q, want exactly one %s", names, step)
					}
				}
				// The poll's probes log nothing: poll follows poll_start.
				start := slices.Index(names, "poll_start")
				if start < 0 || start+1 >= len(names) || names[start+1] != "poll" {
					t.Fatalf("discovery steps = %q, want poll_start immediately followed by poll", names)
				}
				end := start + 1
				// The probes before the cycle found no Dash on statusPort
				// and still log it.
				if !slices.Contains(names[:start], "health") {
					t.Errorf("discovery steps before poll_start = %q, want the failed probe's health step", names[:start])
				}
				_, hasErr := steps[end].attrs["error"]
				if want := tt.startIn == 0; hasErr != want {
					t.Errorf("poll step has an error attr = %v, want %v (the poll's result)", hasErr, want)
				}
			})
		})
	}
}

func TestDiscoveryFailsFast(t *testing.T) {
	tests := []struct {
		name                  string
		autoLaunch, autoSetup bool
		setapp                bool // Setapp Dash installed
		script                func(r *FakeRunner)
		wantCalls             []string
		wantMsg               string // the whole message
	}{
		{
			name:      "launch and setup off",
			setapp:    true,
			script:    scriptPrefsDisabled,
			wantCalls: nil,
			wantMsg:   wantNoLaunchOffMsg,
		},
		{
			name:      "launch off, setup on, API already enabled: nothing written",
			autoSetup: true,
			setapp:    true,
			script: func(r *FakeRunner) {
				r.Script(readDashdoc, "1\n", nil)
				r.Script(readSetapp, "1\n", nil)
			},
			wantCalls: []string{readDashdoc, readSetapp},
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
			wantCalls: []string{readDashdoc, writeDashdoc, openDashdoc, openSetapp},
			// Design §6.1: the prefs were written, so the message says so
			// even though the launch, not the opt-out, ended the cycle.
			wantMsg: wantEnabledMsg,
		},
		{
			name:       "setup off, neither Dash installed",
			autoLaunch: true,
			setapp:     true,
			script: func(r *FakeRunner) {
				scriptPrefsDisabled(r)
				r.Script(openDashdoc, notFoundOut, errExit1)
				r.Script(openSetapp, notFoundOut, errExit1)
			},
			wantCalls: []string{openDashdoc, openSetapp},
			// The open-failed message has no -auto-setup advice.
			wantMsg: wantOpenFailedMsg,
		},
		{
			name:      "launch off, prefs written",
			autoSetup: true,
			setapp:    true,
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
				opts.SetappApps = setappApps(t, tt.setapp)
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
			{"from the Setapp read", true, readSetapp, []string{readDashdoc, readSetapp}},
			{"from defaults write", true, writeDashdoc, []string{readDashdoc, readSetapp, writeDashdoc}},
			{"from the Setapp write", true, writeSetapp, []string{readDashdoc, readSetapp, writeDashdoc, writeSetapp}},
			{"from the first open", false, openDashdoc, []string{openDashdoc}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					runnerErr := &dashapi.Error{Kind: dashapi.Unavailable, Msg: "runner refused", Hint: dashapi.HintSetAPIURL}
					f := newFakeDash(t, nil)
					opts := f.launchOptions(t)
					opts.AutoSetup = tt.autoSetup
					opts.SetappApps = []string{setappInstalled(t)}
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
				requireCalls(t, f.runner, openDashdoc)
			})
		})
	}
}

func TestDiscoveryPollRunsOut(t *testing.T) {
	tests := []struct {
		name     string
		handlers dashapitest.Handlers
		// up: the status port answers, but /health fails the identity check.
		up        bool
		autoSetup bool
		wantCalls []string
		// wantMsg: with AutoSetup off the message adds the advice to
		// enable the API or rerun with -auto-setup.
		wantMsg string
	}{
		{"Dash never answers", nil, false, false, []string{openDashdoc}, wantPollOffMsg},
		{"health never passes", dashapitest.Handlers{"GET /health": "health_not_ok"}, true, false, []string{openDashdoc}, wantPollOffMsg},
		{"Dash never answers, AutoSetup on", nil, false, true, []string{readDashdoc, writeDashdoc, openDashdoc}, wantPollMsg},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, tt.handlers)
				opts := f.launchOptions(t)
				if tt.up {
					f.tr.SetPort(statusPort)
				}
				opts.AutoSetup = tt.autoSetup
				scriptPrefsDisabled(f.runner)
				f.runner.Script(openDashdoc, "", nil)
				s := newService(t, opts) // OpTimeout 30s: the poll limit comes first

				start := time.Now()
				_, err := listDocsets(t.Context(), s)
				msg := requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
				if elapsed := time.Since(start); elapsed < pollLimit || elapsed > pollLimit+pollInterval {
					t.Errorf("failed after %v, want after the %v poll", elapsed, pollLimit)
				}
				if msg != tt.wantMsg {
					t.Errorf("message = %q, want %q", msg, tt.wantMsg)
				}
				requireCalls(t, f.runner, tt.wantCalls...)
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
		{"OpTimeout during open", false, openDashdoc, 0, false, []string{openDashdoc}},
		{"caller cancels during defaults read", true, readDashdoc, time.Second, true, []string{readDashdoc}},
		{"caller cancels during the Setapp read", true, readSetapp, time.Second, true, []string{readDashdoc, readSetapp}},
		{"caller cancels during open", false, openDashdoc, time.Second, true, []string{openDashdoc}},
	}
	const opTimeout = 2 * time.Second
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				opts := f.launchOptions(t)
				opts.AutoSetup = tt.autoSetup
				opts.SetappApps = []string{setappInstalled(t)}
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
