package dash

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

const defaultOpTimeout = 30 * time.Second

type Options struct {
	// BaseURL is the -api-url / DASH_API_URL override; "" means discover. It
	// must be http://<loopback>:<port>; localhost becomes 127.0.0.1.
	BaseURL string
	// StatusFile is Dash's status.json, read on every discovery probe.
	StatusFile string
	// AutoLaunch and AutoSetup let discovery start Dash and enable its API.
	// Without AutoSetup no defaults command runs.
	AutoLaunch, AutoSetup bool
	// SetappApps are the possible Setapp Dash paths. Only if one exists does
	// AutoSetup touch com.kapeli.dash-setapp's pref.
	SetappApps []string
	// OpTimeout bounds one operation, discovery included; zero means 30s.
	OpTimeout time.Duration
	// Runner runs open and defaults; nil means UnsupportedRunner.
	Runner Runner
	// Transport carries every request; nil means a shared dashapi.NewTransport.
	Transport http.RoundTripper
	// Logger gets operation and discovery-step Debug records; nil discards.
	Logger *slog.Logger
}

type Service struct {
	// opts has Runner, Transport and Logger filled in by New.
	opts   Options
	budget int // tokens per copy of a result; tests may lower it
	// markdown is pageMarkdown; tests replace it to count or fail conversions.
	pages    *pageCache
	markdown func(body []byte, anchor string) (string, error)
	// override is the client for Options.BaseURL; nil in discovery mode.
	override *dashapi.Client
	// sem (capacity 1) serializes discovery cycles.
	sem chan struct{}
	// latchedUntil and latchErr record a failed cycle; latched calls return
	// latchErr as is. Both are accessed only while holding sem.
	latchedUntil time.Time
	latchErr     *dashapi.Error
	// mu guards the health cache (the last port to pass GET /health, and when)
	// and is never held across I/O. Override mode never uses the cache.
	mu          sync.Mutex
	healthyPort int
	healthyAt   time.Time
}

func New(opts Options) (*Service, error) {
	if opts.OpTimeout == 0 {
		opts.OpTimeout = defaultOpTimeout
	}
	if opts.Runner == nil {
		opts.Runner = UnsupportedRunner{}
	}
	if opts.Transport == nil {
		opts.Transport = dashapi.NewTransport()
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	s := &Service{
		opts:     opts,
		budget:   perCopyBudget,
		pages:    newPageCache(),
		markdown: pageMarkdown,
		sem:      make(chan struct{}, 1),
	}
	if opts.BaseURL != "" {
		base, err := parseBaseURL(opts.BaseURL)
		if err != nil {
			return nil, err
		}
		s.override = dashapi.New(base, opts.Transport)
	}
	return s, nil
}

func parseBaseURL(raw string) (url.URL, error) {
	invalid := func(reason string) (url.URL, error) {
		return url.URL{}, fmt.Errorf("invalid Dash API URL %q: %s", dashapi.Printable(raw), reason)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return invalid("not a valid URL")
	}
	if u.Scheme != "http" {
		return invalid("scheme must be http")
	}
	if u.User != nil || u.Opaque != "" {
		return invalid("user info and opaque URLs are not allowed")
	}
	if u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return invalid("path, query and fragment must be empty")
	}
	hostname, port := u.Hostname(), u.Port()
	if !validPort(port) {
		return invalid("port must be a decimal number in 1-65535 with no leading zero")
	}
	ip := hostname
	if ip == "localhost" {
		ip = "127.0.0.1"
	}
	// The round trip rejects forms Hostname accepts, such as [127.0.0.1]:port.
	if (ip != "127.0.0.1" && ip != "::1") || u.Host != net.JoinHostPort(hostname, port) {
		return invalid("host must be 127.0.0.1, ::1 or localhost")
	}
	return url.URL{Scheme: "http", Host: net.JoinHostPort(ip, port)}, nil
}

// withDash runs fn with a client for Dash under the OpTimeout deadline. It
// returns nil, a *dashapi.Error, or context.Canceled when the caller
// cancelled; any other error is wrapped as Failed.
func (s *Service) withDash(ctx context.Context, op string, fn func(context.Context, *dashapi.Client) error) error {
	start := time.Now()
	opCtx, cancel := context.WithTimeout(ctx, s.opts.OpTimeout)
	defer cancel()

	err := s.contract(opCtx, s.run(opCtx, fn))
	s.opts.Logger.LogAttrs(ctx, slog.LevelDebug, "operation",
		slog.String("op", op),
		slog.Duration("duration", time.Since(start)),
		slog.String("status", status(err)),
	)
	return err
}

// run resolves Dash and calls fn. If the probe trusted the health cache and
// fn fails with Unavailable (Dash quit since), run tries once more with a real
// health check (design §6.2). There is no other retry.
func (s *Service) run(ctx context.Context, fn func(context.Context, *dashapi.Client) error) error {
	skipped, err := s.attempt(ctx, fn)
	var de *dashapi.Error
	if skipped && errors.As(err, &de) && de.Kind == dashapi.Unavailable {
		s.step(ctx, "rerun", err)
		_, err = s.attempt(ctx, fn)
	}
	return err
}

// attempt resolves Dash and calls fn once. A failed fn clears the health
// cache, except in override mode.
func (s *Service) attempt(ctx context.Context, fn func(context.Context, *dashapi.Client) error) (skipped bool, err error) {
	c, skipped, err := s.resolve(ctx)
	if err != nil {
		return false, err
	}
	if err = fn(ctx, c); err != nil && s.override == nil {
		s.forgetHealth()
	}
	return skipped, err
}

// contract maps err to the error contract. opCtx tells a real deadline or
// cancellation from an error that merely wraps one.
func (s *Service) contract(opCtx context.Context, err error) error {
	if err == nil {
		return nil
	}
	var de *dashapi.Error
	if errors.As(err, &de) {
		return de
	}
	ctxErr := opCtx.Err()
	switch {
	case errors.Is(err, context.Canceled) && errors.Is(ctxErr, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded) && errors.Is(ctxErr, context.DeadlineExceeded):
		return &dashapi.Error{
			Kind: dashapi.Timeout,
			Msg:  fmt.Sprintf("Dash did not answer within %v.", s.opts.OpTimeout),
			Hint: dashapi.HintRetry,
			Err:  err,
		}
	}
	return &dashapi.Error{Kind: dashapi.Failed, Msg: "internal error: " + dashapi.Printable(err.Error()), Err: err}
}

func status(err error) string {
	var de *dashapi.Error
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &de):
		return kindName(de.Kind)
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return "error"
}

func kindName(k dashapi.Kind) string {
	switch k {
	case dashapi.InvalidInput:
		return "invalid_input"
	case dashapi.Unavailable:
		return "unavailable"
	case dashapi.TrialExpired:
		return "trial_expired"
	case dashapi.Timeout:
		return "timeout"
	case dashapi.Failed:
		return "failed"
	}
	return "error"
}
