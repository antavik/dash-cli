package skill

import (
	"bytes"
	"flag"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	"github.com/antavik/dash-cli/src/skills"
)

// parseSkill parses args with the registered skill command, as main does
// after the command name.
func parseSkill(t *testing.T, args []string) (cmd.Action, error) {
	t.Helper()
	c, ok := cmd.Lookup("skill")
	if !ok {
		t.Fatal(`cmd.Lookup("skill") found nothing; the package must register it in init`)
	}
	fs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return c.Parse(fs, args)
}

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{name: "no arguments", args: nil},
		{name: "an argument", args: []string{"x"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			action, err := parseSkill(t, tt.args)
			if tt.wantErr {
				if err == nil || action != nil {
					t.Errorf("Parse(%q) = action %v, error %v; want an error", tt.args, action != nil, err)
				}
				return
			}
			if err != nil || action == nil {
				t.Errorf("Parse(%q) = action %v, error %v; want an action", tt.args, action != nil, err)
			}
		})
	}
}

// TestSkill checks skill prints the embedded SKILL.md exactly, and builds no
// Service: configs that WithService would reject as usage errors still
// print it. None of them can start discovery, because skill never reaches
// dash.New.
func TestSkill(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.Config
	}{
		{name: "valid flags", cfg: config.Config{Format: "json", Timeout: 30 * time.Second, APIURL: "http://127.0.0.1:1"}},
		{name: "markdown", cfg: config.Config{Format: "markdown", Timeout: 30 * time.Second, APIURL: "http://127.0.0.1:1"}},
		{name: "bad format", cfg: config.Config{Format: "yaml", Timeout: 30 * time.Second, APIURL: "http://127.0.0.1:1"}},
		{name: "zero timeout", cfg: config.Config{Format: "json", Timeout: 0, APIURL: "http://127.0.0.1:1"}},
		{name: "non-loopback api-url", cfg: config.Config{Format: "json", Timeout: 30 * time.Second, APIURL: "http://example.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			action, err := parseSkill(t, nil)
			if err != nil {
				t.Fatalf("Parse(nil) error = %v", err)
			}
			var out, errOut bytes.Buffer
			if err := action(t.Context(), tt.cfg, cmd.IO{In: strings.NewReader(""), Out: &out, Err: &errOut}); err != nil {
				t.Fatalf("skill action error = %v, want nil", err)
			}
			if got := out.String(); got != skills.SKILL {
				t.Errorf("stdout =\n%s\nwant skills.SKILL:\n%s", got, skills.SKILL)
			}
			if errOut.Len() != 0 {
				t.Errorf("stderr = %q, want nothing", errOut.String())
			}
		})
	}
}
