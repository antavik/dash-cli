package cmd

import (
	"flag"
	"strings"
)

// Args holds the positional arguments ParseArgs found.
type Args struct {
	Sub string   // subcommand; "" when absent
	Pos []string // operands after Sub
}

// ParseArgs parses args with fs, letting flags come before, after and
// between positional arguments. The first positional is Sub, the rest Pos.
// "--" makes only the argument right after it positional, even when it
// starts with "-"; flags may follow it.
func ParseArgs(fs *flag.FlagSet, args []string) (Args, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return Args{}, err
		}
		if fs.NArg() == 0 {
			break
		}
		pos, args = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
	var a Args
	if len(pos) > 0 {
		a.Sub, a.Pos = pos[0], pos[1:]
	}
	return a, nil
}

// StringList is a repeatable flag.Value that also splits on commas:
// "-d a,b -d c" gives [a b c]. Empty items are dropped.
type StringList []string

// String joins the items with commas.
func (l *StringList) String() string {
	if l == nil {
		return ""
	}
	return strings.Join(*l, ",")
}

// Set appends the non-empty comma-separated items of v.
func (l *StringList) Set(v string) error {
	for item := range strings.SplitSeq(v, ",") {
		if item != "" {
			*l = append(*l, item)
		}
	}
	return nil
}
