package dash

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// Helpers shared by the Service tests. Every Service test runs under
// testing/synctest with a dashapitest.Transport built inside the bubble, and
// with a FakeRunner, so no test ever runs the real open or defaults.

// errUnscripted is what FakeRunner returns for a command no test scripted.
var errUnscripted = errors.New("fake runner: command not scripted")

// fakeResult is the scripted outcome of one command.
type fakeResult struct {
	out []byte
	err error
}

// FakeRunner is a Runner with scripted results per command line. The key of
// a command is its name and arguments joined by single spaces, e.g.
// "open -g -j -b com.kapeli.dashdoc". Every call is recorded, scripted or
// not; an unscripted call fails with errUnscripted. Like
// exec.Cmd.Start, a call whose context has already ended is recorded and
// fails with the context's error at once. A hook set with OnRun runs before
// the scripted result is returned, so a test can make Dash "start" when open
// runs, or wait for the context as a killed process does.
type FakeRunner struct {
	mu      sync.Mutex
	results map[string]fakeResult
	hooks   map[string]func(ctx context.Context)
	calls   []string
}

var _ Runner = (*FakeRunner)(nil)

// Script sets the output and error the command line key returns.
func (r *FakeRunner) Script(key, out string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.results == nil {
		r.results = make(map[string]fakeResult)
	}
	r.results[key] = fakeResult{out: []byte(out), err: err}
}

// OnRun sets fn to run, with the Run context, each time the command line
// key runs, before its scripted result is returned. fn runs without the
// runner's lock held.
func (r *FakeRunner) OnRun(key string, fn func(ctx context.Context)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.hooks == nil {
		r.hooks = make(map[string]func(context.Context))
	}
	r.hooks[key] = fn
}

// Run records the call, runs its hook and returns its scripted result.
func (r *FakeRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	r.mu.Lock()
	r.calls = append(r.calls, key)
	res, ok := r.results[key]
	hook := r.hooks[key]
	r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("runner: %s: %w", name, err)
	}
	if hook != nil {
		hook(ctx)
	}
	if !ok {
		return nil, fmt.Errorf("%w: %q", errUnscripted, key)
	}
	return res.out, res.err
}

// Calls returns the command lines run so far, in order.
func (r *FakeRunner) Calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

// writeStatus writes Dash's status.json, exactly {"port":N} as Dash 8.2
// writes it, into dir and returns its path. Calling it again rewrites the
// file, as Dash does when it starts on a new port.
func writeStatus(t testing.TB, dir string, port int) string {
	t.Helper()
	return writeStatusRaw(t, dir, fmt.Sprintf(`{"port":%d}`, port))
}

// writeStatusRaw writes body as status.json into dir and returns its path.
func writeStatusRaw(t testing.TB, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "status.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// logRecord is one captured log record: its level and its attrs. Tests check
// level and attrs, never the message.
type logRecord struct {
	level slog.Level
	attrs map[string]slog.Value
}

// logCapture collects every record a logger emits, at every level.
type logCapture struct {
	mu      sync.Mutex
	records []logRecord
}

// logger returns a logger that writes into c.
func (c *logCapture) logger() *slog.Logger {
	return slog.New(&captureHandler{c: c})
}

// Records returns the records captured so far, in order.
func (c *logCapture) Records() []logRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]logRecord(nil), c.records...)
}

// withAttrs returns the captured records that carry every one of keys.
func (c *logCapture) withAttrs(keys ...string) []logRecord {
	var out []logRecord
	for _, r := range c.Records() {
		has := true
		for _, k := range keys {
			if _, ok := r.attrs[k]; !ok {
				has = false
				break
			}
		}
		if has {
			out = append(out, r)
		}
	}
	return out
}

// captureHandler is the slog.Handler behind logCapture. The Service logs
// only flat attrs through LogAttrs, never through With or WithGroup, so the
// handler ignores both.
type captureHandler struct {
	c *logCapture
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	rec := logRecord{level: r.Level, attrs: make(map[string]slog.Value)}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.Resolve()
		return true
	})
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	h.c.records = append(h.c.records, rec)
	return nil
}

func (h *captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *captureHandler) WithGroup(string) slog.Handler { return h }

// Helpers shared by the operation tests (list_docsets, search, load_page,
// enable_fts).

// validatingService returns a Service in discovery mode with status.json on
// statusPort, every port of the fake answering (so any request, a page
// included, is recorded), and both AutoLaunch and AutoSetup on, with open
// scripted to succeed. Any probe would send GET /health and any discovery
// cycle would call the Runner, so a validation failure that reached
// withDash shows in Requests() or Calls().
func validatingService(t *testing.T, f *fakeDash) *Service {
	t.Helper()
	opts := f.discoveryOptions(writeStatus(t, f.dir, statusPort))
	opts.AutoLaunch, opts.AutoSetup = true, true
	f.runner.Script(openDashdoc, "", nil)
	return newService(t, opts)
}

// discoveredService returns a Service in discovery mode that finds Dash on
// statusPort, the only port the fake answers on, with launch and setup off.
func discoveredService(t *testing.T, f *fakeDash) *Service {
	t.Helper()
	return newService(t, f.discoveryOptions(statusFileOnPort(t, f)))
}

// requireDiscoveredCall fails unless the fake received exactly GET /health
// and then GET path, both on statusPort, and the Runner ran nothing: the op
// went through discovery (withDash) and sent its request to the port found.
func requireDiscoveredCall(t *testing.T, f *fakeDash, path string) {
	t.Helper()
	got := f.tr.Requests()
	for i := range got {
		got[i].RawQuery = "" // the op's query is checked elsewhere
	}
	want := []dashapitest.Request{req("/health", statusPort), req(path, statusPort)}
	if !slices.Equal(got, want) {
		t.Errorf("Requests() = %+v, want %+v", got, want)
	}
	requireNoRunnerCalls(t, f.runner)
}

// requireNothingSent fails if the fake received any request or the Runner
// ran any command.
func requireNothingSent(t *testing.T, f *fakeDash) {
	t.Helper()
	if got := f.tr.Requests(); len(got) != 0 {
		t.Errorf("Requests() = %+v, want none", got)
	}
	requireNoRunnerCalls(t, f.runner)
}

// requireErrorField fails unless field is set to the Text() of err, which
// must be a *dashapi.Error.
func requireErrorField(t *testing.T, field *string, err error) {
	t.Helper()
	var de *dashapi.Error
	if !errors.As(err, &de) {
		t.Fatalf("error = %v (%T), want a *dashapi.Error", err, err)
	}
	if field == nil {
		t.Fatalf("Out.Error = nil, want %q", de.Text())
	}
	if *field != de.Text() {
		t.Errorf("Out.Error = %q, want the error's Text() %q", *field, de.Text())
	}
}

// requireCanceled fails unless err is context.Canceled as is, not a
// *dashapi.Error.
func requireCanceled(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v (%T), want context.Canceled", err, err)
	}
	var de *dashapi.Error
	if errors.As(err, &de) {
		t.Errorf("error is a *dashapi.Error {Kind: %d, Msg: %q}, want context.Canceled as is", de.Kind, de.Msg)
	}
}

// cancelAfter returns a context that is cancelled d after the call.
func cancelAfter(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	time.AfterFunc(d, cancel)
	return ctx
}

// deref shows a *string in a failure message.
func deref(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
