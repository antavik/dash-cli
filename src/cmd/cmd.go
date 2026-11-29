// Package cmd holds what the CLI commands share. Each command lives in its
// own package under cmd/ and registers itself from init with Register; main
// imports the package for that side effect.
package cmd

import (
	"context"
	"errors"
	"flag"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/antavik/dash-cli/src/internal/config"
)

// ErrUsage marks bad usage found after parsing, such as a missing operand.
// Wrap it, e.g. fmt.Errorf("%w: search needs a query", ErrUsage), so main can
// tell usage errors from failed operations.
var ErrUsage = errors.New("usage")

// Command is a top-level command, such as "search", with its subcommands.
type Command struct {
	Name string
	// Usage has one help line per form of the command: the synopsis, a tab,
	// then a summary, e.g. "docsets\tlist installed docsets".
	Usage []string
	// Parse returns the action for args after Name. It defines its own flags
	// on fs, which holds the global ones, before parsing args: help lists
	// them by calling Parse with "-h" on an empty set. Any error means bad
	// usage.
	Parse func(fs *flag.FlagSet, args []string) (Action, error)
}

// registry holds the registered commands by name. Only init functions write
// it, and they run one at a time before main, so it needs no lock.
var registry = map[string]Command{}

// Register makes c available to main. Call it from the command package's
// init. It panics if c has no name or Parse, or if its name is taken.
func Register(c Command) {
	if c.Name == "" || c.Parse == nil {
		panic("cmd: Register needs a Name and a Parse")
	}
	if _, dup := registry[c.Name]; dup {
		panic("cmd: Register called twice for " + c.Name)
	}
	registry[c.Name] = c
}

// Lookup returns the command named name.
func Lookup(name string) (Command, bool) {
	c, ok := registry[name]
	return c, ok
}

// All returns the registered commands sorted by name, the order the help
// shows them.
func All() []Command {
	return slices.SortedFunc(maps.Values(registry), func(a, b Command) int {
		return strings.Compare(a.Name, b.Name)
	})
}

// IO is where a command reads input and writes output. main passes the
// process's standard streams; tests pass buffers.
type IO struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

// Action runs one parsed command.
type Action func(context.Context, config.Config, IO) error
