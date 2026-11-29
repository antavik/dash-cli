package cmd

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/internal/config"
)

// The registry is a package variable shared by every test in the package,
// so each test registers commands under names no other test uses.

func noopParse(*flag.FlagSet, []string) (Action, error) { return nil, nil }

// registerOnce registers c unless a command of that name is already there, so
// setup registrations survive go test -count=2 in one test binary.
func registerOnce(c Command) {
	if _, ok := Lookup(c.Name); !ok {
		Register(c)
	}
}

func TestRegisterLookup(t *testing.T) {
	registerOnce(Command{
		Name:  "t-lookup",
		Usage: []string{"t-lookup\tsay hello"},
		Parse: func(fs *flag.FlagSet, args []string) (Action, error) {
			if _, err := ParseArgs(fs, args); err != nil {
				return nil, err
			}
			return func(_ context.Context, cfg config.Config, stdio IO) error {
				_, err := fmt.Fprintf(stdio.Out, "hello %s", cfg.Format)
				return err
			}, nil
		},
	})

	c, ok := Lookup("t-lookup")
	if !ok {
		t.Fatal(`Lookup("t-lookup") not found`)
	}
	if c.Name != "t-lookup" || !slices.Equal(c.Usage, []string{"t-lookup\tsay hello"}) {
		t.Errorf(`Lookup("t-lookup") = %+v, want the registered command`, c)
	}

	act, err := c.Parse(flag.NewFlagSet("t-lookup", flag.ContinueOnError), nil)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	var out bytes.Buffer
	if err := act(t.Context(), config.Config{Format: "json"}, IO{In: strings.NewReader(""), Out: &out, Err: &bytes.Buffer{}}); err != nil {
		t.Fatalf("action error = %v", err)
	}
	if got := out.String(); got != "hello json" {
		t.Errorf("action wrote %q, want %q", got, "hello json")
	}

	if _, ok := Lookup("t-never-registered"); ok {
		t.Error(`Lookup("t-never-registered") found an unregistered command`)
	}
}

func TestAllSortedByName(t *testing.T) {
	for _, name := range []string{"t-all-c", "t-all-a", "t-all-b"} {
		registerOnce(Command{Name: name, Parse: noopParse})
	}

	all := All()
	var names, ours []string
	for _, c := range all {
		names = append(names, c.Name)
		if strings.HasPrefix(c.Name, "t-all-") {
			ours = append(ours, c.Name)
		}
	}
	if !slices.IsSorted(names) {
		t.Errorf("All() names = %q, want sorted by name", names)
	}
	if want := []string{"t-all-a", "t-all-b", "t-all-c"}; !slices.Equal(ours, want) {
		t.Errorf("All() registered test commands = %q, want %q", ours, want)
	}
}

func TestRegisterPanics(t *testing.T) {
	registerOnce(Command{Name: "t-dup", Parse: noopParse})

	tests := []struct {
		name string
		c    Command
	}{
		{name: "empty name", c: Command{Name: "", Parse: noopParse}},
		{name: "nil Parse", c: Command{Name: "t-nil-parse"}},
		{name: "duplicate name", c: Command{Name: "t-dup", Parse: noopParse}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("Register(%+v) did not panic", tt.c)
				}
			}()
			Register(tt.c)
		})
	}

	if _, ok := Lookup("t-nil-parse"); ok {
		t.Error("Register stored a command with a nil Parse")
	}
}

func TestErrUsage(t *testing.T) {
	err := fmt.Errorf("%w: search needs a query", ErrUsage)
	if !errors.Is(err, ErrUsage) {
		t.Errorf("errors.Is(%v, ErrUsage) = false, want true", err)
	}
	if errors.Is(errors.New("usage"), ErrUsage) {
		t.Error("errors.Is matched an unrelated error with the same text")
	}
}
