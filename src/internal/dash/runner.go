package dash

import (
	"context"
	"fmt"
	"os/exec"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// Runner runs one of the two macOS tools discovery needs ("open" or
// "defaults") and returns its combined stdout and stderr. It is the only
// interface seam of the package; tests replace it with a fake.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (combinedOutput []byte, err error)
}

// ExecRunner runs the real tools. Open and Defaults are absolute paths
// (normally /usr/bin/open and /usr/bin/defaults, applied by the caller).
type ExecRunner struct {
	Open     string
	Defaults string
}

// Run runs the tool for name, which must be "open" or "defaults", without a
// shell. The output is captured, never inherited, so it cannot reach stdout.
func (r ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	var path string
	switch name {
	case "open":
		path = r.Open
	case "defaults":
		path = r.Defaults
	default:
		return nil, fmt.Errorf("runner: unknown command %q", name)
	}
	// An empty path fails in exec ("exec: no command") and runs nothing.
	out, err := exec.CommandContext(ctx, path, args...).CombinedOutput() //nolint:gosec // G204: path is a fixed absolute path set at start-up
	if err != nil {
		return out, fmt.Errorf("runner: %s: %w", name, err)
	}
	return out, nil
}

// UnsupportedRunner is used off macOS, where Dash cannot be launched or set
// up: every Run fails with Unavailable and the hint to set the API URL.
type UnsupportedRunner struct{}

// Run always returns an Unavailable *dashapi.Error.
func (UnsupportedRunner) Run(context.Context, string, ...string) ([]byte, error) {
	return nil, &dashapi.Error{
		Kind: dashapi.Unavailable,
		Msg:  "Dash discovery works only on macOS.",
		Hint: dashapi.HintSetAPIURL,
	}
}
