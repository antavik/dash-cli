package dash

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// Discovery constants (design §5.2, §6.1).
const (
	// pollEvery is the period of the probe after a launch.
	pollEvery = 200 * time.Millisecond
	// pollFor is how long the poll waits for a launched Dash to answer.
	pollFor = 15 * time.Second
	// latchFor is how long a failed discovery cycle keeps the next ones
	// from running open or defaults.
	latchFor = 30 * time.Second
	// healthFor is how long a passed health check lets the probe skip the
	// next one on the same port.
	healthFor = 60 * time.Second
)

// bundleIDs are Dash's two bundle IDs, the direct download first, then
// Setapp's. Launch tries both in this order; setup uses the Setapp one only
// when Setapp Dash is installed (see prefBundles).
var bundleIDs = [...]string{"com.kapeli.dashdoc", "com.kapeli.dash-setapp"}

// prefKey is the Dash preference that turns the API server on.
const prefKey = "DHAPIServerEnabled"

// apiOffAdvice ends the poll and no-launch messages when AutoSetup is off:
// discovery then never reads the pref, so an API that is off in Dash's
// settings shows only as a Dash that does not answer.
const apiOffAdvice = " If Dash's API is off, enable Settings → Integration in Dash, or rerun with -auto-setup to let dash-cli turn it on."

// resolve returns the client for this operation: the override's in override
// mode (no status file, no health check, no Runner call), else the client a
// probe found, else the one the discovery cycle found. skipped reports that
// the probe that found the client trusted the health cache. When ctx has
// ended, the error is ctx's.
//
// The cycle runs under the semaphore, one at a time: a caller that waited
// for it probes again first, since the cycle before may have found Dash.
// Within latchFor of a failed cycle, a caller that still finds no Dash fails
// at once, with no Runner call, and gets the error of that cycle.
func (s *Service) resolve(ctx context.Context) (c *dashapi.Client, skipped bool, err error) {
	if s.override != nil {
		return s.override, false, nil
	}
	if c, skipped, ok := s.probe(ctx, true); ok {
		return c, skipped, nil
	}
	select {
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	defer func() { <-s.sem }()

	if c, skipped, ok := s.probe(ctx, true); ok {
		return c, skipped, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if time.Now().Before(s.latchedUntil) {
		s.step(ctx, "latched", nil)
		return nil, false, s.latchErr
	}
	return s.discover(ctx)
}

// discover enables the API (only with AutoSetup), launches and waits. It
// returns a client once Dash answers, and whether the probe that found it
// skipped the health check. A *dashapi.Error from the Runner ends the cycle
// unchanged; once ctx has ended, the error is ctx's, whatever the Runner
// returned (a killed process reports only its exit status). Every other
// failure trips the latch (see fail). The caller holds the semaphore.
func (s *Service) discover(ctx context.Context) (c *dashapi.Client, skipped bool, err error) {
	wrote, err := s.setup(ctx)
	if err != nil {
		return nil, false, err
	}
	var launched bool
	if s.opts.AutoLaunch {
		if launched, err = s.launch(ctx); err != nil {
			return nil, false, err
		}
	}
	if launched {
		return s.poll(ctx)
	}
	var msg string
	switch {
	case wrote:
		msg = "Dash API was enabled in Dash's preferences; start Dash, or restart it if it is running."
	case !s.opts.AutoLaunch:
		msg = "Dash API not found, and -no-auto-launch is set: start Dash." + s.offAdvice()
	default:
		msg = "Dash API not found, and Dash could not be launched: open failed for " +
			bundleIDs[0] + " and " + bundleIDs[1] + "."
	}
	// A Runner call that succeeded as ctx ended still ends in ctx's error.
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	return nil, false, s.fail(msg)
}

// offAdvice returns the advice that ends the poll and no-launch messages:
// apiOffAdvice without AutoSetup, else "".
func (s *Service) offAdvice() string {
	if s.opts.AutoSetup {
		return ""
	}
	return apiOffAdvice
}

// fail trips the latch and returns the Unavailable error of a failed cycle,
// which latched calls repeat. The caller holds the semaphore.
func (s *Service) fail(msg string) *dashapi.Error {
	s.latchedUntil = time.Now().Add(latchFor)
	s.latchErr = unavailable(msg)
	return s.latchErr
}

// unavailable returns an Unavailable error that tells the user to start
// Dash or enable its API.
func unavailable(msg string) *dashapi.Error {
	return &dashapi.Error{Kind: dashapi.Unavailable, Msg: msg, Hint: dashapi.HintEnableDash}
}

// setup enables the API pref, and runs no command at all without AutoSetup
// (design §6.1): changing Dash's settings needs the user's consent. With
// it, setup reads the pref of each of prefBundles, then writes it, in the
// same order, to each bundle whose read is not enabled. The end state is
// Python's, which writes both bundles: every bundle setup uses has the pref
// on, so whichever edition open launches answers. Deciding per bundle keeps
// an enabled pref in one edition from hiding an off pref in the other.
// wrote reports that a write succeeded.
func (s *Service) setup(ctx context.Context) (wrote bool, err error) {
	if !s.opts.AutoSetup {
		return false, nil
	}
	var off []string
	for _, id := range s.prefBundles() {
		out, err := s.opts.Runner.Run(ctx, "defaults", "read", id, prefKey)
		if stop := runErr(ctx, err); stop != nil {
			return false, stop
		}
		on := err == nil && prefEnabled(out)
		s.step(ctx, "defaults_read", err, slog.String("bundle", id), slog.Bool("enabled", on), outputAttr(out))
		if !on {
			off = append(off, id)
		}
	}
	for _, id := range off {
		out, err := s.opts.Runner.Run(ctx, "defaults", "write", id, prefKey, "YES")
		if stop := runErr(ctx, err); stop != nil {
			return wrote, stop
		}
		s.step(ctx, "defaults_write", err, slog.String("bundle", id), outputAttr(out))
		wrote = wrote || err == nil
	}
	if wrote {
		s.opts.Logger.LogAttrs(ctx, slog.LevelWarn, "enabled the Dash API in Dash's preferences",
			slog.String("key", prefKey))
	}
	return wrote, nil
}

// prefBundles returns the bundles whose pref setup reads and writes:
// com.kapeli.dashdoc, then com.kapeli.dash-setapp only when Setapp Dash is
// installed, that is when os.Stat of one of Options.SetappApps succeeds.
// The Python server uses both always; skipping a Setapp Dash that is not
// there keeps setup from creating a stray com.kapeli.dash-setapp entry.
func (s *Service) prefBundles() []string {
	for _, app := range s.opts.SetappApps {
		if _, err := os.Stat(app); err == nil {
			return bundleIDs[:]
		}
	}
	return bundleIDs[:1]
}

// prefEnabled reports whether the output of a successful defaults read
// means on: YES, 1 or true, in any case, around any space. Dash's own
// toggle stores a boolean, which defaults prints as 1 or 0.
func prefEnabled(out []byte) bool {
	switch strings.ToLower(strings.TrimSpace(string(out))) {
	case "yes", "1", "true":
		return true
	}
	return false
}

// launch opens Dash in the background, trying each bundle ID in turn.
// launched reports that an open exited 0, which it also does when Dash
// already runs.
func (s *Service) launch(ctx context.Context) (launched bool, err error) {
	for _, id := range bundleIDs {
		out, err := s.opts.Runner.Run(ctx, "open", "-g", "-j", "-b", id)
		if stop := runErr(ctx, err); stop != nil {
			return false, stop
		}
		s.step(ctx, "open", err, slog.String("bundle", id), outputAttr(out))
		if err == nil {
			return true, nil
		}
	}
	return false, nil
}

// runErr returns the error that ends the cycle after a Runner call that
// returned err: ctx's once it has ended, a *dashapi.Error unchanged, else
// nil (a plain failure is an answer: disabled, or not installed).
func runErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	var de *dashapi.Error
	if errors.As(err, &de) {
		return de
	}
	return nil
}

// poll probes every pollEvery until Dash answers, for up to pollFor or
// until ctx ends. skipped is the answering probe's: a caller outside the
// semaphore may have filled the health cache meanwhile. It logs one step
// poll_start and one step poll with its result; its probes log nothing.
func (s *Service) poll(ctx context.Context) (c *dashapi.Client, skipped bool, err error) {
	s.step(ctx, "poll_start", nil)
	deadline := time.Now().Add(pollFor)
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			s.step(ctx, "poll", ctx.Err())
			return nil, false, ctx.Err()
		case <-t.C:
		}
		if c, skipped, ok := s.probe(ctx, false); ok {
			s.step(ctx, "poll", nil, slog.Bool("health_cached", skipped))
			return c, skipped, nil
		}
		if err := ctx.Err(); err != nil {
			s.step(ctx, "poll", err)
			return nil, false, err
		}
		if !time.Now().Before(deadline) {
			e := s.fail(fmt.Sprintf("Dash API not found: Dash was launched but did not answer within %v.", pollFor) + s.offAdvice())
			s.step(ctx, "poll", e)
			return nil, false, e
		}
	}
}

// probe reads the status file and checks health. ok=false means "start the
// discovery cycle". skipped reports that the health check was skipped
// because the same port passed it less than healthFor ago. A passed check
// refreshes the health cache entry and a failed one clears it. logSteps
// logs the probe's steps; the poll's probes pass false.
func (s *Service) probe(ctx context.Context, logSteps bool) (c *dashapi.Client, skipped, ok bool) {
	step := func(name string, err error, attrs ...slog.Attr) {
		if logSteps {
			s.step(ctx, name, err, attrs...)
		}
	}
	port, err := readPort(s.opts.StatusFile)
	if err != nil {
		step("read_status", err)
		return nil, false, false
	}
	c = dashapi.New(url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}, s.opts.Transport)
	if s.healthCached(port) {
		step("health_cached", nil, slog.Int("port", port))
		return c, true, true
	}
	if err := c.Health(ctx); err != nil {
		s.forgetHealth()
		step("health", err)
		return nil, false, false
	}
	s.rememberHealth(port)
	return c, false, true
}

// healthCached reports whether port passed GET /health less than healthFor
// ago.
func (s *Service) healthCached(port int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return port == s.healthyPort && time.Since(s.healthyAt) < healthFor
}

// rememberHealth records that port passed GET /health now.
func (s *Service) rememberHealth(port int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.healthyPort, s.healthyAt = port, time.Now()
}

// forgetHealth clears the health cache entry, so the next probe checks
// health.
func (s *Service) forgetHealth() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.healthyPort, s.healthyAt = 0, time.Time{}
}

// readPort returns the API port in Dash's status.json, which Dash 8.2
// writes as exactly {"port":N}. The file outlives Dash, so a port from it
// says nothing about whether Dash is up.
func readPort(path string) (int, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the path is Dash's status file, set by the caller
	if err != nil {
		return 0, err
	}
	var st struct {
		Port int `json:"port"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return 0, fmt.Errorf("status file %s: %w", path, err)
	}
	if st.Port < 1 || st.Port > 65535 {
		return 0, fmt.Errorf("status file %s: port %d is not in 1-65535", path, st.Port)
	}
	return st.Port, nil
}

// maxOutput caps the Runner output a discovery step logs.
const maxOutput = 512

// outputAttr is the output attr of a step that ran a command: its combined
// output, trimmed, cut to maxOutput bytes, through Printable.
func outputAttr(out []byte) slog.Attr {
	out = bytes.TrimSpace(out)
	if len(out) > maxOutput {
		out = out[:maxOutput]
	}
	return slog.String("output", dashapi.Printable(string(out)))
}

// step logs one discovery step at Debug, with its error when it failed.
func (s *Service) step(ctx context.Context, name string, err error, attrs ...slog.Attr) {
	attrs = append(attrs, slog.String("discovery_step", name))
	if err != nil {
		attrs = append(attrs, slog.String("error", dashapi.Printable(err.Error())))
	}
	s.opts.Logger.LogAttrs(ctx, slog.LevelDebug, "discovery step", attrs...)
}
