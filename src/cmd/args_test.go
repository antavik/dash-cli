package cmd

import (
	"errors"
	"flag"
	"io"
	"slices"
	"testing"
)

type testFlags struct {
	limit   *int
	snips   *bool
	docsets StringList
}

func testFlagSet() (*flag.FlagSet, *testFlags) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	f := &testFlags{
		limit: fs.Int("limit", 0, ""),
		snips: fs.Bool("no-snippets", false, ""),
	}
	fs.Var(&f.docsets, "d", "")
	return fs, f
}

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		sub     string
		pos     []string
		limit   int
		noSnips bool
		docsets []string
	}{
		{name: "empty", args: nil},
		{name: "sub only", args: []string{"sort_by"}, sub: "sort_by"},
		{name: "sub and pos", args: []string{"enable", "ruby", "go"}, sub: "enable", pos: []string{"ruby", "go"}},
		{name: "flags before", args: []string{"-d", "ruby", "-limit", "5", "sort_by"}, sub: "sort_by", limit: 5, docsets: []string{"ruby"}},
		{name: "flags after", args: []string{"sort_by", "-d", "ruby", "-limit", "5"}, sub: "sort_by", limit: 5, docsets: []string{"ruby"}},
		{name: "flags between", args: []string{"enable", "-no-snippets", "ruby", "-limit=3", "go"}, sub: "enable", pos: []string{"ruby", "go"}, limit: 3, noSnips: true},
		{
			name: "double dash protects next arg only",
			args: []string{"--", "-webkit-transform", "-d", "css"},
			sub:  "-webkit-transform", docsets: []string{"css"},
		},
		{
			name: "double dash after flags",
			args: []string{"-d", "css", "--", "-moz-box", "-limit", "2"},
			sub:  "-moz-box", limit: 2, docsets: []string{"css"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs, f := testFlagSet()
			a, err := ParseArgs(fs, tt.args)
			if err != nil {
				t.Fatalf("ParseArgs(%q) error = %v", tt.args, err)
			}
			if a.Sub != tt.sub || !slices.Equal(a.Pos, tt.pos) {
				t.Errorf("ParseArgs(%q) = %+v, want Sub %q, Pos %q", tt.args, a, tt.sub, tt.pos)
			}
			if *f.limit != tt.limit || *f.snips != tt.noSnips || !slices.Equal(f.docsets, tt.docsets) {
				t.Errorf("ParseArgs(%q) set -limit %d -no-snippets %v -d %q, want %d %v %q",
					tt.args, *f.limit, *f.snips, f.docsets, tt.limit, tt.noSnips, tt.docsets)
			}
		})
	}
}

func TestParseArgsErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "unknown flag after sub", args: []string{"sort_by", "-bogus"}},
		{name: "unknown flag before sub", args: []string{"-bogus", "sort_by"}},
		{name: "missing flag value", args: []string{"sort_by", "-limit"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs, _ := testFlagSet()
			if _, err := ParseArgs(fs, tt.args); err == nil {
				t.Errorf("ParseArgs(%q) error = nil, want flag error", tt.args)
			}
		})
	}

	fs, _ := testFlagSet()
	if _, err := ParseArgs(fs, []string{"sort_by", "-h"}); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("ParseArgs(-h) error = %v, want flag.ErrHelp", err)
	}
}

func TestStringListSet(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{name: "repeat and commas", args: []string{"-d", "a,b", "-d", "c"}, want: []string{"a", "b", "c"}},
		{name: "single", args: []string{"-d", "ruby"}, want: []string{"ruby"}},
		{name: "empty items dropped", args: []string{"-d", "a,,b,", "-d", ",", "-d", ""}, want: []string{"a", "b"}},
		{name: "unset", args: nil, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs, f := testFlagSet()
			if err := fs.Parse(tt.args); err != nil {
				t.Fatalf("Parse(%q) error = %v", tt.args, err)
			}
			if len(f.docsets) != len(tt.want) || !slices.Equal(f.docsets, tt.want) {
				t.Errorf("Parse(%q) -d = %q, want %q", tt.args, f.docsets, tt.want)
			}
		})
	}
}

func TestStringListString(t *testing.T) {
	tests := []struct {
		list StringList
		want string
	}{
		{list: nil, want: ""},
		{list: StringList{"ruby"}, want: "ruby"},
		{list: StringList{"a", "b", "c"}, want: "a,b,c"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := tt.list.String(); got != tt.want {
				t.Errorf("%q.String() = %q, want %q", []string(tt.list), got, tt.want)
			}
		})
	}
}
