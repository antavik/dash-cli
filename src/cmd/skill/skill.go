// Package skill implements "dash-cli skill": print the agent skill
// (SKILL.md) embedded in the binary.
package skill

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/antavik/dash-cli/src/cmd"
	"github.com/antavik/dash-cli/src/internal/config"
	"github.com/antavik/dash-cli/src/skills"
)

func init() {
	cmd.Register(cmd.Command{
		Name:  "skill",
		Usage: []string{"skill\tprint the agent skill (SKILL.md)"},
		Parse: parse,
	})
}

func parse(fs *flag.FlagSet, args []string) (cmd.Action, error) {
	a, err := cmd.ParseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if a.Sub != "" {
		return nil, errors.New("skill takes no arguments")
	}
	// No Service: printing the skill needs neither Dash nor valid global
	// flags.
	return func(_ context.Context, _ config.Config, stdio cmd.IO) error {
		_, err := io.WriteString(stdio.Out, skills.SKILL)
		return err
	}, nil
}
