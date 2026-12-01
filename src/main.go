// Command dash-cli searches and reads the documentation installed in Dash
// (kapeli.com/dash) through Dash's local API, from the shell or as an MCP
// server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"unicode/utf8"

	"github.com/antavik/dash-cli/src/cmd"
	_ "github.com/antavik/dash-cli/src/cmd/docsets"
	_ "github.com/antavik/dash-cli/src/cmd/fts"
	_ "github.com/antavik/dash-cli/src/cmd/install"
	_ "github.com/antavik/dash-cli/src/cmd/mcp"
	_ "github.com/antavik/dash-cli/src/cmd/page"
	_ "github.com/antavik/dash-cli/src/cmd/search"
	_ "github.com/antavik/dash-cli/src/cmd/skill"
	"github.com/antavik/dash-cli/src/internal/config"
	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// version is set at build time with -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() {
	var cfg config.Config
	fs := newFlagSet(&cfg)
	action, err := parseCommandLine(fs, &cfg, os.Args[1:])
	switch {
	case errors.Is(err, errNoCommand):
		printUsage(os.Stderr)
		os.Exit(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, "dash-cli:", err)
		printUsage(os.Stderr)
		os.Exit(2)
	}

	if err := run(cfg, action); err != nil {
		fmt.Fprintln(os.Stderr, errorLine(err))
		os.Exit(exitCode(err))
	}
}

// newFlagSet defines the global flags into cfg. Its own set keeps other
// packages' flags out of the help; it prints nothing itself.
func newFlagSet(cfg *config.Config) *flag.FlagSet {
	fs := flag.NewFlagSet("dash-cli", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfg.RegisterFlags(fs)
	return fs
}

// errNoCommand means no command was given; main prints the help.
var errNoCommand = errors.New("no command")

// parseCommandLine parses global flags, the command and its arguments.
// -h, -help and "help" give an action that prints help. Any error means bad
// usage. fs must come from newFlagSet(cfg), so parsing fills cfg; its values
// are not checked here but in cmd.WithService (design §9).
func parseCommandLine(fs *flag.FlagSet, cfg *config.Config, argv []string) (cmd.Action, error) {
	showVersion := fs.Bool("version", false, "print version and exit")
	if err := fs.Parse(argv); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return helpAction(printUsage), nil
		}
		return nil, err
	}
	if *showVersion {
		return printVersion, nil
	}
	if fs.NArg() == 0 {
		return nil, errNoCommand
	}
	if fs.Arg(0) == "help" {
		return parseHelp(fs.Args()[1:])
	}
	c, ok := cmd.Lookup(fs.Arg(0))
	if !ok {
		return nil, fmt.Errorf("unknown command %q", fs.Arg(0))
	}
	// c parses into a copy of the global flags, so its own flags stay out
	// of fs and the top-level help.
	cfs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
	cfs.SetOutput(io.Discard)
	fs.VisitAll(func(f *flag.Flag) { cfs.Var(f.Value, f.Name, f.Usage) })
	action, err := c.Parse(cfs, fs.Args()[1:])
	if errors.Is(err, flag.ErrHelp) {
		return helpAction(func(w io.Writer) { printCommandUsage(w, c) }), nil
	}
	if err != nil {
		return nil, err
	}
	if *showVersion { // "search -version"
		return printVersion, nil
	}
	return action, nil
}

func printVersion(_ context.Context, _ config.Config, stdio cmd.IO) error {
	_, err := fmt.Fprintln(stdio.Out, "dash-cli", version)
	return err
}

// run calls action with the process's streams and a context that ends on
// SIGINT or SIGTERM. The context has no deadline: -timeout bounds each
// operation, not the process, so an MCP session can run for hours.
//
// The first signal cancels the context; after it the default handling is
// restored, so a second SIGINT or SIGTERM ends the process even if the
// action is stuck in work that doesn't watch the context.
func run(cfg config.Config, action cmd.Action) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()
	cfg.Version = version
	return action(ctx, cfg, cmd.IO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr})
}

// exitCode maps an action's error to the exit codes in design §9.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	if de, ok := errors.AsType[*dashapi.Error](err); ok {
		return de.Kind.ExitCode()
	}
	if errors.Is(err, cmd.ErrUsage) {
		return 2
	}
	return 1
}

// errorLine is the one line main prints to stderr when an action fails. A
// *dashapi.Error contributes its hint too, since that is what the caller
// acts on.
func errorLine(err error) string {
	if de, ok := errors.AsType[*dashapi.Error](err); ok {
		return "dash-cli: " + de.Text()
	}
	return "dash-cli: " + err.Error()
}

// usageTail is the part of the top-level help after the commands, as in
// design §9. It is written out rather than built with fs.PrintDefaults, so
// -f and -format share a line and each flag shows its value form.
const usageTail = `
Environment:
  DASH_API_URL   Dash API base URL; skips discovery (loopback only)

Flags:
  -f, -format json|markdown   output format (default json)
  -timeout 30s                deadline for each operation
  -no-auto-launch             never launch Dash
  -auto-setup                 let dash-cli turn on Dash's API in its preferences
  -api-url URL                Dash API base URL (env DASH_API_URL)
  -v                          debug logs to stderr
  -version                    print version and exit

Run "dash-cli help <command>" for command details.
`

// synopsisMax is the widest synopsis that shares a line with its summary in
// the top-level help; a longer one puts its summary on the next line, so
// one long command doesn't push every summary right (design §9).
const synopsisMax = 40

// printUsage prints the top-level help. The flags section is the fixed text
// in usageTail (design §9), not fs.PrintDefaults.
func printUsage(w io.Writer) {
	type line struct{ synopsis, summary string }
	var lines []line
	width := 0
	for _, c := range cmd.All() {
		for _, u := range c.Usage {
			synopsis, summary, _ := strings.Cut(u, "\t")
			lines = append(lines, line{synopsis, summary})
			if n := utf8.RuneCountInString(synopsis); n <= synopsisMax {
				width = max(width, n)
			}
		}
	}
	fmt.Fprint(w, "Usage: dash-cli [flags] <command>\n\nCommands:\n")
	for _, l := range lines {
		synopsis := l.synopsis
		if utf8.RuneCountInString(synopsis) > width {
			fmt.Fprintf(w, "  %s\n", synopsis)
			synopsis = ""
		}
		fmt.Fprintf(w, "  %-*s  %s\n", width, synopsis, l.summary)
	}
	fmt.Fprint(w, usageTail)
}

// parseHelp handles "help [command]".
func parseHelp(args []string) (cmd.Action, error) {
	if len(args) > 1 {
		return nil, errors.New("help takes at most one command")
	}
	if len(args) == 0 || slices.Contains([]string{"help", "-h", "-help", "--help"}, args[0]) {
		return helpAction(printUsage), nil
	}
	c, ok := cmd.Lookup(args[0])
	if !ok {
		return nil, fmt.Errorf("unknown command %q", args[0])
	}
	return helpAction(func(w io.Writer) { printCommandUsage(w, c) }), nil
}

// helpAction prints requested help to stdout.
func helpAction(printHelp func(io.Writer)) cmd.Action {
	return func(_ context.Context, _ config.Config, stdio cmd.IO) error {
		printHelp(stdio.Out)
		return nil
	}
}

// printCommandUsage prints c's forms and its own flags. c.Parse defines its
// flags on a fresh set, without the global ones; "-h" stops it right after.
func printCommandUsage(w io.Writer, c cmd.Command) {
	fs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	_, _ = c.Parse(fs, []string{"-h"})

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprint(tw, "Usage:\n")
	for _, u := range c.Usage {
		fmt.Fprintf(tw, "  dash-cli %s\n", u)
	}
	_ = tw.Flush()

	hasFlags := false
	fs.VisitAll(func(*flag.Flag) { hasFlags = true })
	if hasFlags {
		fmt.Fprint(w, "\nFlags:\n")
		fs.SetOutput(w)
		fs.PrintDefaults()
	}
}
