package dash

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// The ports the tests use. The transport is in memory, so they only have to
// be distinct.
const (
	overridePort = 50001 // the port of the -api-url override
	statusPort   = 50123 // the port status.json names
	otherPort    = 50999 // a port Dash is not on
)

// overrideURL is the -api-url the override tests pass.
var overrideURL = "http://127.0.0.1:" + strconv.Itoa(overridePort)

// opName is the op the tests pass to withDash; the log record carries it.
const opName = "list_docsets"

// fakeDash is a fake Dash in memory, its FakeRunner and a directory for
// status.json. Build it inside the synctest bubble.
type fakeDash struct {
	tr     *dashapitest.Transport
	runner *FakeRunner
	dir    string
}

// newFakeDash starts a fake Dash with DefaultHandlers plus overrides.
func newFakeDash(t *testing.T, overrides dashapitest.Handlers) *fakeDash {
	t.Helper()
	h := dashapitest.DefaultHandlers()
	for route, fixture := range overrides {
		h[route] = fixture
	}
	return &fakeDash{tr: dashapitest.NewTransport(t, h), runner: &FakeRunner{}, dir: t.TempDir()}
}

// discoveryOptions are the Options of a Service that finds Dash through
// statusFile, with launch and setup off.
func (f *fakeDash) discoveryOptions(statusFile string) Options {
	return Options{
		StatusFile: statusFile,
		Runner:     f.runner,
		Transport:  f.tr,
	}
}

// overrideOptions are the Options of a Service in override mode. A
// status.json naming another port is on disk, so a read of it would show.
func (f *fakeDash) overrideOptions(t *testing.T) Options {
	t.Helper()
	return Options{
		BaseURL:    overrideURL,
		StatusFile: writeStatus(t, f.dir, otherPort),
		Runner:     f.runner,
		Transport:  f.tr,
	}
}

func newService(t *testing.T, opts Options) *Service {
	t.Helper()
	s, err := New(opts)
	if err != nil {
		t.Fatalf("New(%+v): %v", opts, err)
	}
	return s
}

// listDocsets runs c.ListDocsets through withDash, as the operations do.
func listDocsets(ctx context.Context, s *Service) ([]dashapi.Docset, error) {
	var docsets []dashapi.Docset
	err := s.withDash(ctx, opName, func(ctx context.Context, c *dashapi.Client) error {
		var err error
		docsets, err = c.ListDocsets(ctx)
		return err
	})
	return docsets, err
}

// requireDashError fails unless err is a *dashapi.Error of kind with hint,
// and returns its message.
func requireDashError(t *testing.T, err error, kind dashapi.Kind, hint string) (msg string) {
	t.Helper()
	var de *dashapi.Error
	if !errors.As(err, &de) {
		t.Fatalf("error = %v (%T), want a *dashapi.Error", err, err)
	}
	if de.Kind != kind || de.Hint != hint {
		t.Fatalf("error = {Kind: %d, Msg: %q, Hint: %q}, want Kind %d, Hint %q", de.Kind, de.Msg, de.Hint, kind, hint)
	}
	return de.Msg
}

func requireNoRunnerCalls(t *testing.T, r *FakeRunner) {
	t.Helper()
	if calls := r.Calls(); len(calls) != 0 {
		t.Errorf("Runner calls = %q, want none", calls)
	}
}

func req(path string, port int) dashapitest.Request {
	return dashapitest.Request{Method: http.MethodGet, Path: path, Port: port}
}

// hostRecorder records the Host of every request before passing it on, so a
// test can see the host New normalized the base URL to.
type hostRecorder struct {
	rt    http.RoundTripper
	mu    sync.Mutex
	hosts []string
}

func (h *hostRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	h.mu.Lock()
	h.hosts = append(h.hosts, r.URL.Host)
	h.mu.Unlock()
	return h.rt.RoundTrip(r)
}

func (h *hostRecorder) recorded() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.hosts...)
}

func TestNewAcceptsLoopbackBaseURL(t *testing.T) {
	tests := []struct {
		name     string
		baseURL  string
		wantHost string // the host the request goes to
	}{
		{"IPv4 loopback", "http://127.0.0.1:50001", "127.0.0.1:50001"},
		{"localhost becomes 127.0.0.1", "http://localhost:50001", "127.0.0.1:50001"},
		{"IPv6 loopback", "http://[::1]:50001", "[::1]:50001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				rec := &hostRecorder{rt: f.tr}
				s := newService(t, Options{BaseURL: tt.baseURL, Runner: f.runner, Transport: rec})

				if _, err := listDocsets(t.Context(), s); err != nil {
					t.Fatalf("withDash: %v", err)
				}
				if got := rec.recorded(); !slices.Equal(got, []string{tt.wantHost}) {
					t.Errorf("request hosts = %q, want [%q]", got, tt.wantHost)
				}
				requireNoRunnerCalls(t, f.runner)
			})
		})
	}
}

func TestNewRejectsInvalidBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
	}{
		{"https scheme", "https://127.0.0.1:50001"},
		{"ftp scheme", "ftp://127.0.0.1:50001"},
		{"no scheme", "127.0.0.1:50001"},
		{"non-loopback IP", "http://192.168.1.2:50001"},
		{"non-loopback name", "http://example.com:50001"},
		{"missing port", "http://127.0.0.1"},
		{"empty port", "http://127.0.0.1:"},
		{"non-numeric port", "http://127.0.0.1:abc"},
		{"path", "http://127.0.0.1:50001/api"},
		{"query", "http://127.0.0.1:50001?x=1"},
		{"userinfo", "http://user@127.0.0.1:50001"},
		{"userinfo with password", "http://user:pw@127.0.0.1:50001"},
		{"not a URL", "http://[::1"},
		{"trailing slash", "http://127.0.0.1:50001/"},
		{"fragment", "http://127.0.0.1:50001#x"},
		{"port 0", "http://127.0.0.1:0"},
		{"port 65536", "http://127.0.0.1:65536"},
		{"leading-zero port", "http://127.0.0.1:050001"},
		{"bracketed IPv4", "http://[127.0.0.1]:50001"},
		{"zoned ::1", "http://[::1%25lo0]:50001"},
		{"upper-case LOCALHOST", "http://LOCALHOST:50001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(Options{BaseURL: tt.baseURL, Runner: &FakeRunner{}}); err == nil {
				t.Errorf("New(BaseURL %q) succeeded, want an error", tt.baseURL)
			}
		})
	}
}

func TestNewDefaults(t *testing.T) {
	t.Run("zero OpTimeout means 30s", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeDash(t, dashapitest.Handlers{"GET /docsets/list": dashapitest.Block})
			opts := f.overrideOptions(t)
			opts.OpTimeout = 0
			s := newService(t, opts)

			start := time.Now()
			_, err := listDocsets(t.Context(), s)
			requireDashError(t, err, dashapi.Timeout, dashapi.HintRetry)
			if elapsed := time.Since(start); elapsed != 30*time.Second {
				t.Errorf("timed out after %v, want 30s", elapsed)
			}
		})
	})
	t.Run("nil Logger discards", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeDash(t, nil)
			opts := f.overrideOptions(t)
			opts.Logger = nil
			s := newService(t, opts)

			if _, err := listDocsets(t.Context(), s); err != nil {
				t.Fatalf("withDash with a nil Logger: %v", err)
			}
		})
	})
}

func TestOverrideModeGoesStraightToURL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := newService(t, f.overrideOptions(t))

		docsets, err := listDocsets(t.Context(), s)
		if err != nil {
			t.Fatalf("withDash: %v", err)
		}
		if len(docsets) == 0 {
			t.Error("fn got no docsets from the client")
		}
		// No /health, and nothing sent to the port status.json names.
		want := []dashapitest.Request{req("/docsets/list", overridePort)}
		if got := f.tr.Requests(); !slices.Equal(got, want) {
			t.Errorf("Requests() = %+v, want %+v", got, want)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

func TestOverrideModeDialError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		f.tr.SetPort() // nothing answers
		s := newService(t, f.overrideOptions(t))

		_, err := listDocsets(t.Context(), s)
		msg := requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
		if !strings.Contains(msg, "127.0.0.1:"+strconv.Itoa(overridePort)) {
			t.Errorf("message %q does not name the URL %s", msg, overrideURL)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

func TestDiscoveryHealthyDash(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		f.tr.SetPort(statusPort)
		s := newService(t, f.discoveryOptions(writeStatus(t, f.dir, statusPort)))

		docsets, err := listDocsets(t.Context(), s)
		if err != nil {
			t.Fatalf("withDash: %v", err)
		}
		if len(docsets) == 0 {
			t.Error("fn got no docsets from the client")
		}
		want := []dashapitest.Request{req("/health", statusPort), req("/docsets/list", statusPort)}
		if got := f.tr.Requests(); !slices.Equal(got, want) {
			t.Errorf("Requests() = %+v, want %+v", got, want)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

func TestDiscoveryFollowsPortChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		f.tr.SetPort(statusPort)
		s := newService(t, f.discoveryOptions(writeStatus(t, f.dir, statusPort)))
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("first call: %v", err)
		}

		// Dash relaunches on a new port and rewrites status.json.
		f.tr.SetPort(otherPort)
		writeStatus(t, f.dir, otherPort)
		before := len(f.tr.Requests())
		if _, err := listDocsets(t.Context(), s); err != nil {
			t.Fatalf("second call: %v", err)
		}

		second := f.tr.Requests()[before:]
		if !slices.Contains(second, req("/docsets/list", otherPort)) {
			t.Errorf("second call sent %+v, want GET /docsets/list on port %d", second, otherPort)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

func TestDiscoveryFailsWithLaunchAndSetupOff(t *testing.T) {
	tests := []struct {
		name     string
		handlers dashapitest.Handlers
		// setup prepares the fake and returns the StatusFile option.
		setup func(t *testing.T, f *fakeDash) string
	}{
		{"missing status file", nil, func(_ *testing.T, f *fakeDash) string {
			return filepath.Join(f.dir, "status.json")
		}},
		{"empty status file", nil, func(t *testing.T, f *fakeDash) string {
			return writeStatusRaw(t, f.dir, "")
		}},
		{"status file not JSON", nil, func(t *testing.T, f *fakeDash) string {
			return writeStatusRaw(t, f.dir, "port=50123")
		}},
		{"status file without port", nil, func(t *testing.T, f *fakeDash) string {
			return writeStatusRaw(t, f.dir, "{}")
		}},
		{"status file port zero", nil, func(t *testing.T, f *fakeDash) string {
			return writeStatusRaw(t, f.dir, `{"port":0}`)
		}},
		{"status file port is a string", nil, func(t *testing.T, f *fakeDash) string {
			return writeStatusRaw(t, f.dir, `{"port":"50123"}`)
		}},
		{"Dash down, stale port in status file", nil, func(t *testing.T, f *fakeDash) string {
			f.tr.SetPort()
			return writeStatus(t, f.dir, statusPort)
		}},
		{"another port answers", nil, func(t *testing.T, f *fakeDash) string {
			f.tr.SetPort(otherPort)
			return writeStatus(t, f.dir, statusPort)
		}},
		{"health status not ok", dashapitest.Handlers{"GET /health": "health_not_ok"}, statusFileOnPort},
		{"health without the status key", dashapitest.Handlers{"GET /health": "health_no_key"}, statusFileOnPort},
		{"health not JSON", dashapitest.Handlers{"GET /health": "health_not_json"}, statusFileOnPort},
		{"health 500", dashapitest.Handlers{"GET /health": "error_500"}, statusFileOnPort},
		{"health hangs past its own timeout", dashapitest.Handlers{"GET /health": dashapitest.Block}, statusFileOnPort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, tt.handlers)
				opts := f.discoveryOptions(tt.setup(t, f))
				opts.AutoLaunch, opts.AutoSetup = false, false
				scriptKeyMissing(f.runner)
				s := newService(t, opts)

				_, err := listDocsets(t.Context(), s)
				requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
				for _, r := range f.tr.Requests() {
					if r.Path != "/health" {
						t.Errorf("request %+v sent, want only /health checks", r)
					}
				}
				// The reads run in every cycle; with both opt-ins off,
				// nothing else does.
				requireCalls(t, f.runner, withReads()...)
			})
		})
	}
}

// statusFileOnPort makes only statusPort answer and points status.json at it.
func statusFileOnPort(t *testing.T, f *fakeDash) string {
	f.tr.SetPort(statusPort)
	return writeStatus(t, f.dir, statusPort)
}

func TestOpTimeoutCoversOperation(t *testing.T) {
	tests := []struct {
		name      string
		handlers  dashapitest.Handlers
		override  bool
		opTimeout time.Duration
	}{
		{"override, request blocks", dashapitest.Handlers{"GET /docsets/list": dashapitest.Block}, true, 5 * time.Second},
		{"discovery, request blocks", dashapitest.Handlers{"GET /docsets/list": dashapitest.Block}, false, 5 * time.Second},
		{"discovery, deadline during the health check", dashapitest.Handlers{"GET /health": dashapitest.Block}, false, time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, tt.handlers)
				var opts Options
				if tt.override {
					opts = f.overrideOptions(t)
				} else {
					opts = f.discoveryOptions(statusFileOnPort(t, f))
				}
				opts.OpTimeout = tt.opTimeout
				s := newService(t, opts)

				start := time.Now()
				_, err := listDocsets(t.Context(), s)
				requireDashError(t, err, dashapi.Timeout, dashapi.HintRetry)
				if elapsed := time.Since(start); elapsed != tt.opTimeout {
					t.Errorf("timed out after %v, want the OpTimeout %v", elapsed, tt.opTimeout)
				}
				requireNoRunnerCalls(t, f.runner)
			})
		})
	}
}

func TestCallerCancellation(t *testing.T) {
	tests := []struct {
		name     string
		handlers dashapitest.Handlers
		override bool
		cancelAt time.Duration // 0: cancelled before the call
	}{
		{"override, cancelled before the call", nil, true, 0},
		{"override, cancelled during the request", dashapitest.Handlers{"GET /docsets/list": dashapitest.Block}, true, time.Second},
		{"discovery, cancelled before the call", nil, false, 0},
		{"discovery, cancelled during the health check", dashapitest.Handlers{"GET /health": dashapitest.Block}, false, time.Second},
		{"discovery, cancelled during the request", dashapitest.Handlers{"GET /docsets/list": dashapitest.Block}, false, time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, tt.handlers)
				var opts Options
				if tt.override {
					opts = f.overrideOptions(t)
				} else {
					opts = f.discoveryOptions(statusFileOnPort(t, f))
				}
				s := newService(t, opts)

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tt.cancelAt == 0 {
					cancel()
				} else {
					time.AfterFunc(tt.cancelAt, cancel)
				}

				_, err := listDocsets(ctx, s)
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("error = %v (%T), want context.Canceled", err, err)
				}
				var de *dashapi.Error
				if errors.As(err, &de) {
					t.Errorf("error is a *dashapi.Error {Kind: %d, Msg: %q}, want context.Canceled as is", de.Kind, de.Msg)
				}
				requireNoRunnerCalls(t, f.runner)
			})
		})
	}
}

func TestWithDashErrorContract(t *testing.T) {
	errBoom := errors.New("boom")
	dashErr := &dashapi.Error{Kind: dashapi.TrialExpired, Msg: "trial", Hint: dashapi.HintTrialExpired}

	t.Run("nil stays nil", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := newService(t, newFakeDash(t, nil).overrideOptions(t))
			if err := s.withDash(t.Context(), opName, func(context.Context, *dashapi.Client) error { return nil }); err != nil {
				t.Errorf("error = %v, want nil", err)
			}
		})
	})
	t.Run("dashapi error returned unchanged", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := newService(t, newFakeDash(t, nil).overrideOptions(t))
			err := s.withDash(t.Context(), opName, func(context.Context, *dashapi.Client) error { return dashErr })
			var de *dashapi.Error
			if !errors.As(err, &de) || de != dashErr {
				t.Errorf("error = %#v, want the *dashapi.Error fn returned, unchanged", err)
			}
		})
	})
	t.Run("other error wrapped as Failed internal error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := newService(t, newFakeDash(t, nil).overrideOptions(t))
			err := s.withDash(t.Context(), opName, func(context.Context, *dashapi.Client) error {
				return fmt.Errorf("decode: %w", errBoom)
			})
			msg := requireDashError(t, err, dashapi.Failed, "")
			if !strings.Contains(msg, "internal error") {
				t.Errorf("message = %q, want it to say internal error", msg)
			}
			if !errors.Is(err, errBoom) {
				t.Errorf("error %v does not wrap fn's error", err)
			}
		})
	})
}

func TestOperationLogRecord(t *testing.T) {
	tests := []struct {
		name string
		prep func(f *fakeDash)
		fn   func(ctx context.Context, c *dashapi.Client) error
	}{
		{"success", nil, func(ctx context.Context, c *dashapi.Client) error {
			_, err := c.ListDocsets(ctx)
			return err
		}},
		{"Dash unreachable", func(f *fakeDash) { f.tr.SetPort() }, func(ctx context.Context, c *dashapi.Client) error {
			_, err := c.ListDocsets(ctx)
			return err
		}},
		{"internal error", nil, func(context.Context, *dashapi.Client) error { return io.ErrUnexpectedEOF }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				if tt.prep != nil {
					tt.prep(f)
				}
				var logs logCapture
				opts := f.overrideOptions(t)
				opts.Logger = logs.logger()
				s := newService(t, opts)

				_ = s.withDash(t.Context(), opName, tt.fn)

				recs := logs.withAttrs("op", "duration", "status")
				if len(recs) != 1 {
					t.Fatalf("%d records with op, duration and status, want 1: %+v", len(recs), logs.Records())
				}
				if recs[0].level != slog.LevelDebug {
					t.Errorf("level = %v, want DEBUG", recs[0].level)
				}
				if got := recs[0].attrs["op"].String(); got != opName {
					t.Errorf("op = %q, want %q", got, opName)
				}
			})
		})
	}
}

// TestTransportShared checks that every client of one Service, the health
// check's included, sends over one transport: with the default transport,
// sequential requests reuse one keep-alive connection. A transport per
// client would open a connection per client. The server is a real loopback
// listener, so this test runs outside synctest.
func TestTransportShared(t *testing.T) {
	tests := []struct {
		name     string
		override bool
	}{
		{"override", true},
		{"discovery", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			conns := 0
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/health":
					_, _ = io.WriteString(w, `{"status":"ok"}`)
				case "/docsets/list":
					_, _ = io.WriteString(w, `{"docsets":[]}`)
				default:
					http.NotFound(w, r)
				}
			}))
			srv.Config.ConnState = func(_ net.Conn, st http.ConnState) {
				if st == http.StateNew {
					mu.Lock()
					conns++
					mu.Unlock()
				}
			}
			srv.Start()
			t.Cleanup(srv.Close)

			u, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			port, err := strconv.Atoi(u.Port())
			if err != nil {
				t.Fatal(err)
			}
			runner := &FakeRunner{}
			opts := Options{Runner: runner} // Transport nil: the default
			if tt.override {
				opts.BaseURL = srv.URL
			} else {
				opts.StatusFile = writeStatus(t, t.TempDir(), port)
			}
			s := newService(t, opts)

			for i := range 3 {
				if _, err := listDocsets(t.Context(), s); err != nil {
					t.Fatalf("call %d: %v", i+1, err)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if conns != 1 {
				t.Errorf("server saw %d connections, want 1 (one transport shared by every client)", conns)
			}
			requireNoRunnerCalls(t, runner)
		})
	}
}
