package cmd

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/antavik/dash-cli/src/internal/config"
	"github.com/antavik/dash-cli/src/internal/dash"
	"github.com/antavik/dash-cli/src/internal/render"
)

// WithService wraps fn in an action that builds the Service from the global
// flags. A bad flag, including an -api-url dash.New rejects, is a usage error
// and fn is not called. ctx gets no deadline: -timeout bounds each operation
// via Options.OpTimeout, because dash-cli mcp runs for hours on one context.
func WithService(fn func(ctx context.Context, svc *dash.Service, f render.Format, stdio IO) error) Action {
	return func(ctx context.Context, cfg config.Config, stdio IO) error {
		opts, f, err := newOptions(cfg, stdio, runtime.GOOS)
		if err != nil {
			return err
		}
		svc, err := dash.New(opts)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUsage, err)
		}
		return fn(ctx, svc, f, stdio)
	}
}

// newOptions turns the flags into Service options and the output format. A
// bad -timeout or -format, or an unknown home without -api-url, wraps
// ErrUsage; dash.New checks the API URL.
func newOptions(cfg config.Config, stdio IO, goos string) (dash.Options, render.Format, error) {
	if cfg.Timeout <= 0 {
		return dash.Options{}, 0, fmt.Errorf("%w: -timeout must be positive, got %v", ErrUsage, cfg.Timeout)
	}
	f, _, err := render.ParseFormat(cfg.Format)
	if err != nil {
		return dash.Options{}, 0, fmt.Errorf("%w: %w", ErrUsage, err)
	}
	statusFile, err := DefaultStatusFile()
	// Only discovery reads the status file, so this matters only without an
	// API URL. Failing now beats launching Dash and polling a missing file.
	if err != nil && cfg.APIURL == "" {
		return dash.Options{}, 0, fmt.Errorf("%w: %w", ErrUsage, err)
	}
	opts := dash.Options{
		BaseURL:    cfg.APIURL,
		StatusFile: statusFile,
		AutoLaunch: !cfg.NoAutoLaunch,
		AutoSetup:  cfg.AutoSetup,
		SetappApps: setappApps(),
		OpTimeout:  cfg.Timeout,
		Runner:     dash.UnsupportedRunner{},
		Logger:     NewLogger(cfg, stdio.Err),
	}
	if goos == "darwin" {
		opts.Runner = dash.ExecRunner{Open: "/usr/bin/open", Defaults: "/usr/bin/defaults"}
	}
	return opts, f, nil
}

// setappApps returns where Setapp installs Dash: /Applications/Setapp for
// admin accounts, ~/Applications/Setapp (if home is known) for standard ones.
// With -auto-setup, discovery touches com.kapeli.dash-setapp only if one exists.
func setappApps() []string {
	apps := []string{"/Applications/Setapp/Dash.app"}
	if home, err := os.UserHomeDir(); err == nil {
		apps = append(apps, filepath.Join(home, "Applications", "Setapp", "Dash.app"))
	}
	return apps
}

// DefaultStatusFile returns the path of the status.json where Dash writes its
// API port, as in the Python server.
func DefaultStatusFile() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding Dash's status file: %w", err)
	}
	return filepath.Join(home, "Library", "Application Support", "Dash", ".dash_api_server", "status.json"), nil
}

// NewLogger returns a text logger on w: debug level with -v, warn without.
func NewLogger(cfg config.Config, w io.Writer) *slog.Logger {
	level := slog.LevelWarn
	if cfg.Verbose {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level}))
}
