// Package config holds the global flags every command gets.
package config

import (
	"flag"
	"os"
	"time"
)

// Config holds the global flags. RegisterFlags only stores the values;
// checking them is the caller's job.
type Config struct {
	Format       string
	Timeout      time.Duration
	NoAutoLaunch bool
	AutoSetup    bool
	APIURL       string
	Verbose      bool
	Version      string // set by main, not a flag
}

// RegisterFlags defines the global flags on fs. The API URL defaults to
// DASH_API_URL when that variable is set.
func (cfg *Config) RegisterFlags(fs *flag.FlagSet) {
	fs.StringVar(&cfg.Format, "format", "json", "output format: json or markdown")
	fs.StringVar(&cfg.Format, "f", "json", "shorthand for -format")
	fs.DurationVar(&cfg.Timeout, "timeout", 30*time.Second, "deadline for each operation")
	fs.BoolVar(&cfg.NoAutoLaunch, "no-auto-launch", false, "never launch Dash")
	fs.BoolVar(&cfg.AutoSetup, "auto-setup", false, "let dash-cli turn on Dash's API in its preferences")
	fs.StringVar(&cfg.APIURL, "api-url", envOr("DASH_API_URL", ""), "Dash API base URL (env DASH_API_URL)")
	fs.BoolVar(&cfg.Verbose, "v", false, "debug logs to stderr")
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
