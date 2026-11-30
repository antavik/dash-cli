package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antavik/dash-cli/src/internal/config"
	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
	"github.com/antavik/dash-cli/src/internal/render"
)

// No test here runs an action with an empty API URL: that would start real
// discovery and could reach /usr/bin/open or /usr/bin/defaults. newOptions
// tests only inspect the returned Options; WithService tests always point
// cfg.APIURL at a dashapitest.NewServer.

// validConfig is a Config that newOptions accepts, as the flag defaults
// leave it.
func validConfig() config.Config {
	return config.Config{Format: "json", Timeout: 30 * time.Second}
}

func TestNewOptionsUsageErrors(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*config.Config)
	}{
		{"zero timeout", func(c *config.Config) { c.Timeout = 0 }},
		{"negative timeout", func(c *config.Config) { c.Timeout = -time.Second }},
		{"invalid format", func(c *config.Config) { c.Format = "xml" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			cfg := validConfig()
			tt.modify(&cfg)
			stdio, _, _ := bufIO()
			_, _, err := newOptions(cfg, stdio, "darwin")
			if !errors.Is(err, ErrUsage) {
				t.Errorf("newOptions() error = %v, want one wrapping ErrUsage", err)
			}
		})
	}
}

func TestNewOptionsFields(t *testing.T) {
	tests := []struct {
		name        string
		cfg         config.Config
		wantLaunch  bool
		wantSetup   bool
		wantBaseURL string
		wantTimeout time.Duration
		wantFormat  render.Format
	}{
		{
			// Auto-setup is opt-in: without -auto-setup discovery never
			// writes Dash's preferences.
			name:        "defaults",
			cfg:         config.Config{Format: "json", Timeout: 30 * time.Second},
			wantLaunch:  true,
			wantSetup:   false,
			wantTimeout: 30 * time.Second,
			wantFormat:  render.FormatJSON,
		},
		{
			name:        "no auto launch",
			cfg:         config.Config{Format: "markdown", Timeout: 5 * time.Second, NoAutoLaunch: true, APIURL: "http://127.0.0.1:1234"},
			wantLaunch:  false,
			wantSetup:   false,
			wantBaseURL: "http://127.0.0.1:1234",
			wantTimeout: 5 * time.Second,
			wantFormat:  render.FormatMarkdown,
		},
		{
			name:        "auto setup",
			cfg:         config.Config{Format: "md", Timeout: time.Minute, AutoSetup: true, APIURL: "http://localhost:50000"},
			wantLaunch:  true,
			wantSetup:   true,
			wantBaseURL: "http://localhost:50000",
			wantTimeout: time.Minute,
			wantFormat:  render.FormatMarkdown,
		},
		{
			name:        "no auto launch, auto setup",
			cfg:         config.Config{Format: "JSON", Timeout: time.Millisecond, NoAutoLaunch: true, AutoSetup: true},
			wantLaunch:  false,
			wantSetup:   true,
			wantTimeout: time.Millisecond,
			wantFormat:  render.FormatJSON,
		},
		{
			// The format flag defaults to "json", but an empty value is
			// ParseFormat's "not set" and falls back to JSON.
			name:        "empty format",
			cfg:         config.Config{Format: "", Timeout: time.Second},
			wantLaunch:  true,
			wantSetup:   false,
			wantTimeout: time.Second,
			wantFormat:  render.FormatJSON,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			stdio, _, _ := bufIO()
			opts, f, err := newOptions(tt.cfg, stdio, "darwin")
			if err != nil {
				t.Fatalf("newOptions() error = %v", err)
			}
			if opts.BaseURL != tt.wantBaseURL {
				t.Errorf("BaseURL = %q, want %q", opts.BaseURL, tt.wantBaseURL)
			}
			if opts.AutoLaunch != tt.wantLaunch {
				t.Errorf("AutoLaunch = %v, want %v", opts.AutoLaunch, tt.wantLaunch)
			}
			if opts.AutoSetup != tt.wantSetup {
				t.Errorf("AutoSetup = %v, want %v", opts.AutoSetup, tt.wantSetup)
			}
			if opts.OpTimeout != tt.wantTimeout {
				t.Errorf("OpTimeout = %v, want %v", opts.OpTimeout, tt.wantTimeout)
			}
			// Where Setapp installs its apps: /Applications/Setapp for admin
			// accounts, ~/Applications/Setapp for standard ones. With
			// -auto-setup, discovery touches com.kapeli.dash-setapp only
			// when one of them exists.
			wantSetapp := []string{
				"/Applications/Setapp/Dash.app",
				filepath.Join(home, "Applications", "Setapp", "Dash.app"),
			}
			if !slices.Equal(opts.SetappApps, wantSetapp) {
				t.Errorf("SetappApps = %q, want %q", opts.SetappApps, wantSetapp)
			}
			wantStatus := filepath.Join(home, "Library", "Application Support", "Dash", ".dash_api_server", "status.json")
			if opts.StatusFile != wantStatus {
				t.Errorf("StatusFile = %q, want %q", opts.StatusFile, wantStatus)
			}
			if f != tt.wantFormat {
				t.Errorf("format = %v, want %v", f, tt.wantFormat)
			}
		})
	}
}

func TestNewOptionsRunner(t *testing.T) {
	tests := []struct {
		goos string
		want dash.Runner
	}{
		{"darwin", dash.ExecRunner{Open: "/usr/bin/open", Defaults: "/usr/bin/defaults"}},
		{"linux", dash.UnsupportedRunner{}},
		{"windows", dash.UnsupportedRunner{}},
	}
	for _, tt := range tests {
		t.Run(tt.goos, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			stdio, _, _ := bufIO()
			opts, _, err := newOptions(validConfig(), stdio, tt.goos)
			if err != nil {
				t.Fatalf("newOptions() error = %v", err)
			}
			if opts.Runner != tt.want {
				t.Errorf("Runner = %#v, want %#v", opts.Runner, tt.want)
			}
		})
	}
}

// The Service's logs go to stderr (design §12), i.e. stdio.Err, never to
// stdout, which carries only results; -v (cfg.Verbose) reaches the logger.
// Level filtering itself is TestNewLogger's job.
func TestNewOptionsLoggerWritesToStderr(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := validConfig()
	cfg.Verbose = true
	stdio, out, errOut := bufIO()
	opts, _, err := newOptions(cfg, stdio, "darwin")
	if err != nil {
		t.Fatalf("newOptions() error = %v", err)
	}
	if opts.Logger == nil {
		t.Fatal("Logger = nil, want a logger on stdio.Err")
	}
	if !opts.Logger.Enabled(context.Background(), slog.LevelDebug) {
		t.Error("Logger has Debug disabled with cfg.Verbose = true, want it enabled")
	}
	opts.Logger.Warn("probe-warning")
	if got := errOut.String(); !strings.Contains(got, "probe-warning") {
		t.Errorf("stdio.Err = %q, want the warning record", got)
	}
	if out.Len() != 0 {
		t.Errorf("stdio.Out = %q, want nothing", out.String())
	}
}

func TestNewLogger(t *testing.T) {
	tests := []struct {
		name      string
		verbose   bool
		wantDebug bool
	}{
		{"verbose", true, true},
		{"quiet", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, w := bufIO()
			log := NewLogger(config.Config{Verbose: tt.verbose}, w)
			log.Debug("debug-record", "op", "search")
			log.Info("info-record", "op", "search")
			log.Warn("warn-record", "op", "search")
			got := w.String()

			// Text handler records: key=value pairs.
			if !strings.Contains(got, "level=WARN") || !strings.Contains(got, "msg=warn-record") || !strings.Contains(got, "op=search") {
				t.Errorf("output = %q, want a text Warn record", got)
			}
			hasDebug := strings.Contains(got, "msg=debug-record")
			if hasDebug != tt.wantDebug {
				t.Errorf("output = %q, Debug record present = %v, want %v", got, hasDebug, tt.wantDebug)
			}
			if tt.wantDebug && !strings.Contains(got, "level=DEBUG") {
				t.Errorf("output = %q, want level=DEBUG", got)
			}
			// C7: quiet means warn level, so Info is dropped too.
			if hasInfo := strings.Contains(got, "msg=info-record"); hasInfo != tt.verbose {
				t.Errorf("output = %q, Info record present = %v, want %v", got, hasInfo, tt.verbose)
			}
		})
	}
}

func TestWithServiceUsageErrors(t *testing.T) {
	srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	tests := []struct {
		name   string
		modify func(*config.Config)
	}{
		// One newOptions error, to show WithService passes it through;
		// TestNewOptionsUsageErrors covers the rest.
		{"zero timeout", func(c *config.Config) { c.Timeout = 0 }},
		{"non-loopback api url", func(c *config.Config) { c.APIURL = "http://example.com:80" }},
		{"https api url", func(c *config.Config) { c.APIURL = strings.Replace(srv.URL, "http://", "https://", 1) }},
		{"api url with path", func(c *config.Config) { c.APIURL = srv.URL + "/api" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			cfg := validConfig()
			cfg.APIURL = srv.URL
			tt.modify(&cfg)
			called := false
			act := WithService(func(context.Context, *dash.Service, render.Format, IO) error {
				called = true
				return nil
			})
			stdio, out, _ := bufIO()
			err := act(context.Background(), cfg, stdio)
			if !errors.Is(err, ErrUsage) {
				t.Errorf("action error = %v, want one wrapping ErrUsage", err)
			}
			if called {
				t.Error("fn was called, want it not called on a usage error")
			}
			if out.Len() != 0 {
				t.Errorf("stdio.Out = %q, want nothing", out.String())
			}
		})
	}
	if reqs := srv.Requests(); len(reqs) != 0 {
		t.Errorf("fake Dash got %d requests, want none: %+v", len(reqs), reqs)
	}
}

func TestWithServiceCallsFn(t *testing.T) {
	tests := []struct {
		format string
		want   render.Format
	}{
		{"json", render.FormatJSON},
		{"markdown", render.FormatMarkdown},
		{"md", render.FormatMarkdown},
	}
	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
			cfg := validConfig()
			cfg.APIURL = srv.URL
			cfg.Format = tt.format

			errDone := errors.New("fn done")
			var gotFormat render.Format
			var docsets dash.DocsetResults
			var opErr error
			called := false
			act := WithService(func(ctx context.Context, svc *dash.Service, f render.Format, stdio IO) error {
				called = true
				gotFormat = f
				docsets, opErr = svc.ListDocsets(ctx)
				_, _ = fmt.Fprint(stdio.Out, "from fn")
				return errDone
			})
			stdio, out, _ := bufIO()
			err := act(context.Background(), cfg, stdio)

			if !called {
				t.Fatal("fn was not called")
			}
			if !errors.Is(err, errDone) {
				t.Errorf("action error = %v, want fn's error", err)
			}
			// fn's error comes back as is: wrapping it in ErrUsage would turn
			// exit 1 into exit 2 in main.exitCode.
			if errors.Is(err, ErrUsage) {
				t.Errorf("action error = %v wraps ErrUsage, want fn's error unwrapped", err)
			}
			if gotFormat != tt.want {
				t.Errorf("fn got format %v, want %v", gotFormat, tt.want)
			}
			if opErr != nil {
				t.Fatalf("ListDocsets() error = %v, want nil against the fake", opErr)
			}
			if len(docsets.Docsets) == 0 {
				t.Errorf("ListDocsets() = %+v, want the fixture's docsets", docsets)
			}
			if got := out.String(); got != "from fn" {
				t.Errorf("stdio.Out = %q, want what fn wrote to its IO", got)
			}
			hit := slices.ContainsFunc(srv.Requests(), func(r dashapitest.Request) bool {
				return r.Method == "GET" && r.Path == "/docsets/list"
			})
			if !hit {
				t.Errorf("fake Dash requests = %+v, want GET /docsets/list", srv.Requests())
			}
		})
	}
}

// The timeout bounds each operation (Options.OpTimeout), never the action:
// dash-cli mcp runs for hours on one context. A 1ns timeout would expire
// at once if WithService built its context from it.
func TestWithServiceContextHasNoDeadline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	cfg := validConfig()
	cfg.APIURL = srv.URL
	cfg.Timeout = time.Nanosecond

	called := false
	act := WithService(func(ctx context.Context, _ *dash.Service, _ render.Format, _ IO) error {
		called = true
		if d, ok := ctx.Deadline(); ok {
			t.Errorf("ctx.Deadline() = %v, true; want no deadline", d)
		}
		return nil
	})
	stdio, _, _ := bufIO()
	if err := act(context.Background(), cfg, stdio); err != nil {
		t.Fatalf("action error = %v", err)
	}
	if !called {
		t.Fatal("fn was not called")
	}
}

// fn's ctx derives from the action's ctx, so SIGINT/SIGTERM from main's
// signal.NotifyContext reaches the operations (exit 130, design §9). Parent to
// child cancellation is synchronous for stdlib contexts.
func TestWithServiceContextFollowsParentCancel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := dashapitest.NewServer(t, dashapitest.DefaultHandlers())
	cfg := validConfig()
	cfg.APIURL = srv.URL

	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	called := false
	act := WithService(func(ctx context.Context, _ *dash.Service, _ render.Format, _ IO) error {
		called = true
		if err := ctx.Err(); err != nil {
			t.Errorf("fn ctx.Err() = %v before the parent was canceled, want nil", err)
		}
		cancel()
		if err := ctx.Err(); !errors.Is(err, context.Canceled) {
			t.Errorf("fn ctx.Err() = %v after the parent was canceled, want context.Canceled", err)
		}
		return nil
	})
	stdio, _, _ := bufIO()
	if err := act(parent, cfg, stdio); err != nil {
		t.Fatalf("action error = %v", err)
	}
	if !called {
		t.Fatal("fn was not called")
	}
}

// -timeout reaches the Service: an operation that hangs ends with a Timeout
// error after about cfg.Timeout, while fn's own context stays live.
func TestWithServiceTimeoutBoundsOperation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := dashapitest.NewServer(t, dashapitest.Handlers{"GET /docsets/list": dashapitest.Block})
	cfg := validConfig()
	cfg.APIURL = srv.URL
	cfg.Timeout = 100 * time.Millisecond

	var opErr, ctxErr error
	var elapsed time.Duration
	act := WithService(func(ctx context.Context, svc *dash.Service, _ render.Format, _ IO) error {
		start := time.Now()
		_, opErr = svc.ListDocsets(ctx)
		elapsed = time.Since(start)
		ctxErr = ctx.Err()
		return nil
	})
	stdio, _, _ := bufIO()
	if err := act(context.Background(), cfg, stdio); err != nil {
		t.Fatalf("action error = %v", err)
	}
	// 50x above cfg.Timeout and 6x below dash.New's 30s default: fails only
	// when -timeout did not reach Options.OpTimeout.
	if elapsed > 5*time.Second {
		t.Errorf("operation took %v, want about cfg.Timeout (100ms): -timeout did not reach Options.OpTimeout", elapsed)
	}
	de, ok := errors.AsType[*dashapi.Error](opErr)
	if !ok || de.Kind != dashapi.Timeout {
		t.Errorf("ListDocsets() error = %v, want a Timeout *dashapi.Error", opErr)
	}
	if ctxErr != nil {
		t.Errorf("fn's ctx.Err() = %v after the operation timed out, want nil", ctxErr)
	}
}

// Without a home directory there is no status file to discover: that is a
// usage error, unless -api-url makes discovery unnecessary.
func TestNewOptionsNoHome(t *testing.T) {
	t.Run("discovery", func(t *testing.T) {
		t.Setenv("HOME", "")
		stdio, _, _ := bufIO()
		if _, _, err := newOptions(validConfig(), stdio, "darwin"); !errors.Is(err, ErrUsage) {
			t.Errorf("newOptions() error = %v, want one wrapping ErrUsage", err)
		}
	})
	t.Run("api-url set", func(t *testing.T) {
		t.Setenv("HOME", "")
		cfg := validConfig()
		cfg.APIURL = "http://127.0.0.1:1234"
		stdio, _, _ := bufIO()
		opts, _, err := newOptions(cfg, stdio, "darwin")
		if err != nil {
			t.Fatalf("newOptions() error = %v, want nil", err)
		}
		if opts.StatusFile != "" {
			t.Errorf("StatusFile = %q, want empty", opts.StatusFile)
		}
	})
}
