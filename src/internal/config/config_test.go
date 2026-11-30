package config

import (
	"flag"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// parse registers the global flags on a fresh FlagSet and parses args.
func parse(t *testing.T, args ...string) Config {
	t.Helper()
	var cfg Config
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	cfg.RegisterFlags(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatalf("Parse(%q): %v", args, err)
	}
	return cfg
}

func TestRegisterFlagsDefaults(t *testing.T) {
	tests := []struct {
		name   string
		env    string // value of DASH_API_URL; "" means empty
		unset  bool   // unset DASH_API_URL entirely
		apiURL string
	}{
		{name: "env unset", unset: true, apiURL: ""},
		{name: "env empty", env: "", apiURL: ""},
		{name: "env set", env: "http://127.0.0.1:50001", apiURL: "http://127.0.0.1:50001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DASH_API_URL", tt.env)
			if tt.unset {
				if err := os.Unsetenv("DASH_API_URL"); err != nil {
					t.Fatal(err)
				}
			}

			got := parse(t)
			want := Config{Format: "json", Timeout: 30 * time.Second, APIURL: tt.apiURL}
			if got != want {
				t.Fatalf("defaults: got %+v, want %+v", got, want)
			}
		})
	}
}

func TestRegisterFlagsFromCommandLine(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want Config
	}{
		{
			name: "-format long name",
			args: []string{"-format", "markdown"},
			want: Config{Format: "markdown", Timeout: 30 * time.Second, APIURL: "http://127.0.0.1:1"},
		},
		{
			name: "-f short name",
			args: []string{"-f", "markdown"},
			want: Config{Format: "markdown", Timeout: 30 * time.Second, APIURL: "http://127.0.0.1:1"},
		},
		{
			name: "last of -f and -format wins",
			args: []string{"-format", "markdown", "-f", "json"},
			want: Config{Format: "json", Timeout: 30 * time.Second, APIURL: "http://127.0.0.1:1"},
		},
		{
			name: "-api-url overrides DASH_API_URL",
			args: []string{"-api-url", "http://127.0.0.1:2"},
			want: Config{Format: "json", Timeout: 30 * time.Second, APIURL: "http://127.0.0.1:2"},
		},
		{
			name: "booleans and timeout",
			args: []string{"-timeout", "5s", "-no-auto-launch", "-auto-setup", "-v"},
			want: Config{
				Format:       "json",
				Timeout:      5 * time.Second,
				NoAutoLaunch: true,
				AutoSetup:    true,
				APIURL:       "http://127.0.0.1:1",
				Verbose:      true,
			},
		},
		{
			name: "-auto-setup alone",
			args: []string{"-auto-setup"},
			want: Config{Format: "json", Timeout: 30 * time.Second, APIURL: "http://127.0.0.1:1", AutoSetup: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DASH_API_URL", "http://127.0.0.1:1")
			if got := parse(t, tt.args...); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestAutoSetupFlag pins the -auto-setup usage text the plan names.
func TestAutoSetupFlag(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var cfg Config
	cfg.RegisterFlags(fs)

	f := fs.Lookup("auto-setup")
	if f == nil {
		t.Fatal("flag -auto-setup is not registered")
	}
	const wantUsage = "let dash-cli turn on Dash's API in its preferences"
	if f.Usage != wantUsage {
		t.Errorf("-auto-setup usage = %q, want %q", f.Usage, wantUsage)
	}
}

// RegisterFlags only stores values; checking them is the caller's job
// (cmd.WithService), so bad values must parse without error.
func TestRegisterFlagsDoesNoValidation(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want Config
	}{
		{
			name: "unknown format",
			args: []string{"-format", "yaml"},
			want: Config{Format: "yaml", Timeout: 30 * time.Second},
		},
		{
			name: "zero timeout",
			args: []string{"-timeout", "0s"},
			want: Config{Format: "json"},
		},
		{
			name: "negative timeout",
			args: []string{"-timeout", "-1s"},
			want: Config{Format: "json", Timeout: -time.Second},
		},
		{
			name: "non-loopback api url",
			args: []string{"-api-url", "https://example.com"},
			want: Config{Format: "json", Timeout: 30 * time.Second, APIURL: "https://example.com"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DASH_API_URL", "")
			if got := parse(t, tt.args...); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// config sits at the bottom of the import graph: every other package may
// import it, so it must import none of them.
func TestImportsNothingInternal(t *testing.T) {
	const module = "github.com/antavik/dash-cli"

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var checked int
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if path == module || strings.HasPrefix(path, module+"/") {
				t.Errorf("%s imports internal package %q", file, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no non-test Go files found")
	}
}
