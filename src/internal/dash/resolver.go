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

// Discovery timing (design §5.2, §6.1).
const (
	// pollEvery is the probe period after a launch.
	pollEvery = 200 * time.Millisecond
	// pollFor is how long to wait for a launched Dash to answer.
	pollFor = 15 * time.Second
	// latchFor is how long a failed cycle blocks further open/defaults runs.
	latchFor = 30 * time.Second
	// healthFor is how long a passed health check is trusted for its port.
	healthFor = 60 * time.Second
)

// bundleIDs are the direct-download and Setapp bundle IDs, in launch order.
// Setup uses the Setapp one only when Setapp Dash is installed.
var bundleIDs = [...]string{"com.kapeli.dashdoc", "com.kapeli.dash-setapp"}

// prefKey is the Dash preference that turns the API server on.
const prefKey = "DHAPIServerEnabled"

// apiOffAdvice is appended without AutoSetup: discovery then never reads the
// pref, so a disabled API looks like a Dash that does not answer.
const apiOffAdvice = " If Dash's API is off, -auto-setup lets dash-cli turn it on."

// resolve returns the override client in override mode, else the client a
// probe or a discovery cycle finds; skipped reports that the probe trusted the
// health cache. Cycles run one at a time under the semaphore, and a caller
// that waited probes again first, since the previous cycle may have found
// Dash. Within latchFor of a failed cycle, callers fail at once with its error.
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

// discover enables the API (only with AutoSetup), launches Dash and waits for
// it. Runner *dashapi.Errors pass through; once ctx has ended the error is
// ctx's whatever the Runner returned (a killed process reports only its exit
// status). Other failures trip the latch. The caller holds the semaphore.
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

func (s *Service) offAdvice() string {
	if s.opts.AutoSetup {
		return ""
	}
	return apiOffAdvice
}

// fail trips the latch and returns the cycle's error, which latched calls
// repeat. The caller holds the semaphore.
func (s *Service) fail(msg string) *dashapi.Error {
	s.latchedUntil = time.Now().Add(latchFor)
	s.latchErr = unavailable(msg)
	return s.latchErr
}

func unavailable(msg string) *dashapi.Error {
	return &dashapi.Error{Kind: dashapi.Unavailable, Msg: msg, Hint: dashapi.HintEnableDash}
}

// setup enables the API pref. Without AutoSetup it runs nothing, since
// changing Dash's settings needs the user's consent (design §6.1). It reads
// the pref of each of prefBundles and writes it where it is off: deciding per
// bundle keeps one edition's enabled pref from hiding the other's disabled one.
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

// prefBundles returns com.kapeli.dashdoc, plus com.kapeli.dash-setapp only
// when one of Options.SetappApps exists. Python always uses both; skipping an
// absent Setapp Dash avoids creating a stray com.kapeli.dash-setapp entry.
func (s *Service) prefBundles() []string {
	for _, app := range s.opts.SetappApps {
		if _, err := os.Stat(app); err == nil {
			return bundleIDs[:]
		}
	}
	return bundleIDs[:1]
}

// prefEnabled reports whether defaults read output means on. Dash's own
// toggle stores a boolean, which defaults prints as 1 or 0.
func prefEnabled(out []byte) bool {
	switch strings.ToLower(strings.TrimSpace(string(out))) {
	case "yes", "1", "true":
		return true
	}
	return false
}

// launch opens Dash in the background, trying each bundle ID in turn. open
// also exits 0 when Dash is already running.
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

// runErr returns the error that ends the cycle after a Runner call: ctx's
// once it has ended, a *dashapi.Error unchanged, else nil (a plain failure is
// an answer: disabled, or not installed).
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

// poll probes every pollEvery until Dash answers, pollFor passes or ctx ends.
// skipped comes from the answering probe, since a caller outside the
// semaphore may have filled the health cache meanwhile.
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

// probe reads the status file and checks health; ok=false means "start
// discovery". skipped reports that the port passed a check within healthFor,
// so none was made.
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

func (s *Service) healthCached(port int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return port == s.healthyPort && time.Since(s.healthyAt) < healthFor
}

func (s *Service) rememberHealth(port int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.healthyPort, s.healthyAt = port, time.Now()
}

func (s *Service) forgetHealth() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.healthyPort, s.healthyAt = 0, time.Time{}
}

// readPort returns the port in Dash's status.json ({"port":N} in Dash 8.2).
// The file outlives Dash, so the port says nothing about whether Dash is up.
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

// maxOutput caps, in bytes, the Runner output a discovery step logs.
const maxOutput = 512

func outputAttr(out []byte) slog.Attr {
	out = bytes.TrimSpace(out)
	if len(out) > maxOutput {
		out = out[:maxOutput]
	}
	return slog.String("output", dashapi.Printable(string(out)))
}

func (s *Service) step(ctx context.Context, name string, err error, attrs ...slog.Attr) {
	attrs = append(attrs, slog.String("discovery_step", name))
	if err != nil {
		attrs = append(attrs, slog.String("error", dashapi.Printable(err.Error())))
	}
	s.opts.Logger.LogAttrs(ctx, slog.LevelDebug, "discovery step", attrs...)
}
