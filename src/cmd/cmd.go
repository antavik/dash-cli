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

var ErrUsage = errors.New("usage")

// Command is a top-level command, such as "search", with its subcommands.
type Command struct {
	Name  string
	Usage []string
	Parse func(fs *flag.FlagSet, args []string) (Action, error)
}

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

// All returns the registered commands sorted by name.
func All() []Command {
	return slices.SortedFunc(maps.Values(registry), func(a, b Command) int {
		return strings.Compare(a.Name, b.Name)
	})
}

// IO is where a command reads input and writes output; tests pass buffers.
type IO struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

// Action runs one parsed command.
type Action func(context.Context, config.Config, IO) error
