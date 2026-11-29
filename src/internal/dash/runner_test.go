package dash

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// ExecRunner is called on a value (ExecRunner{...}.Run), so both runners must
// satisfy Runner as values.
var (
	_ Runner = ExecRunner{}
	_ Runner = UnsupportedRunner{}
)

// These tests never run the real open or defaults: the paths point at
// harmless binaries present on macOS and on the ubuntu runner.
func TestExecRunnerCapturesOutput(t *testing.T) {
	tests := []struct {
		name   string
		runner ExecRunner
		cmd    string
		args   []string
		want   string
	}{
		{
			name:   "open uses Open",
			runner: ExecRunner{Open: "/bin/echo", Defaults: "/usr/bin/false"},
			cmd:    "open",
			args:   []string{"hi"},
			want:   "hi\n",
		},
		{
			name:   "defaults uses Defaults",
			runner: ExecRunner{Open: "/usr/bin/false", Defaults: "/bin/echo"},
			cmd:    "defaults",
			args:   []string{"read", "com.kapeli.dashdoc"},
			want:   "read com.kapeli.dashdoc\n",
		},
		{
			name:   "args are passed without a shell",
			runner: ExecRunner{Open: "/bin/echo"},
			cmd:    "open",
			args:   []string{"$HOME;", "a b", "*"},
			want:   "$HOME; a b *\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.runner.Run(context.Background(), tt.cmd, tt.args...)
			if err != nil {
				t.Fatalf("Run(%q, %q) error = %v, want nil", tt.cmd, tt.args, err)
			}
			if string(got) != tt.want {
				t.Errorf("Run(%q, %q) = %q, want %q", tt.cmd, tt.args, got, tt.want)
			}
		})
	}
}

// The output is combined: stderr of a failing command comes back too.
func TestExecRunnerCapturesStderr(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-file")
	got, err := ExecRunner{Open: "/bin/ls"}.Run(context.Background(), "open", missing)
	if err == nil {
		t.Fatalf("Run(open, %q) error = nil, want an error", missing)
	}
	if !strings.Contains(string(got), "no-such-file") {
		t.Errorf("Run(open, %q) output = %q, want it to contain the stderr message", missing, got)
	}
}

func TestExecRunnerFails(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name   string
		ctx    context.Context
		runner ExecRunner
		cmd    string
	}{
		{name: "non-zero exit", ctx: context.Background(), runner: ExecRunner{Open: "/usr/bin/false"}, cmd: "open"},
		{name: "defaults non-zero exit", ctx: context.Background(), runner: ExecRunner{Defaults: "/usr/bin/false"}, cmd: "defaults"},
		{name: "empty path", ctx: context.Background(), runner: ExecRunner{}, cmd: "open"},
		{name: "canceled context", ctx: canceled, runner: ExecRunner{Open: "/bin/echo"}, cmd: "open"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.runner.Run(tt.ctx, tt.cmd); err == nil {
				t.Errorf("Run(%q) error = nil, want an error", tt.cmd)
			}
		})
	}
}

// A name other than "open" or "defaults" is rejected before anything runs.
// Both paths point at touch: if anything ran, the marker file would exist.
func TestExecRunnerRejectsUnknownName(t *testing.T) {
	names := []string{"", "Open", "DEFAULTS", "touch", "/usr/bin/touch", "open "}
	runner := ExecRunner{Open: "/usr/bin/touch", Defaults: "/usr/bin/touch"}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "ran")
			out, err := runner.Run(context.Background(), name, marker)
			if err == nil {
				t.Errorf("Run(%q) error = nil, want an error", name)
			}
			if len(out) != 0 {
				t.Errorf("Run(%q) output = %q, want none", name, out)
			}
			if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("Run(%q) ran a command: marker stat = %v, want not exist", name, statErr)
			}
		})
	}
}

func TestUnsupportedRunner(t *testing.T) {
	for _, name := range []string{"open", "defaults", "other"} {
		t.Run(name, func(t *testing.T) {
			out, err := UnsupportedRunner{}.Run(context.Background(), name, "-g", "com.kapeli.dashdoc")
			if len(out) != 0 {
				t.Errorf("Run(%q) output = %q, want none", name, out)
			}
			var de *dashapi.Error
			if !errors.As(err, &de) {
				t.Fatalf("Run(%q) error = %v (%T), want *dashapi.Error", name, err, err)
			}
			if de.Kind != dashapi.Unavailable {
				t.Errorf("Run(%q) Kind = %v, want Unavailable (%v)", name, de.Kind, dashapi.Unavailable)
			}
			if de.Hint != dashapi.HintSetAPIURL {
				t.Errorf("Run(%q) Hint = %q, want %q", name, de.Hint, dashapi.HintSetAPIURL)
			}
			if de.Msg == "" {
				t.Errorf("Run(%q) Msg is empty, want a message", name)
			}
		})
	}
}
