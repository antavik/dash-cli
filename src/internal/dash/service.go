package dash

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// defaultOpTimeout is the per-operation deadline when Options.OpTimeout is
// zero (design §5.2).
const defaultOpTimeout = 30 * time.Second

// Options configure a Service. The zero value of each field is usable.
type Options struct {
	// BaseURL is the -api-url / DASH_API_URL override; "" means discover.
	// It must be http on a loopback host with a numeric port and an empty
	// path; localhost becomes 127.0.0.1.
	BaseURL string
	// StatusFile is Dash's status.json, read on every discovery probe.
	StatusFile string
	// AutoLaunch and AutoSetup allow discovery to start Dash and to enable
	// its API.
	AutoLaunch, AutoSetup bool
	// OpTimeout is the deadline of one operation, discovery included. Zero
	// means 30s.
	OpTimeout time.Duration
	// Runner runs open and defaults for discovery. nil means
	// UnsupportedRunner.
	Runner Runner
	// Transport carries every request. nil means one dashapi.NewTransport,
	// built in New and shared by all clients.
	Transport http.RoundTripper
	// Logger gets one Debug record per operation and the discovery steps.
	// nil discards.
	Logger *slog.Logger
}

// Service runs the operations both front ends call. It is safe to call from
// several goroutines at once.
type Service struct {
	opts   Options
	budget int // tokens per copy of a result; tests may lower it
	tr     http.RoundTripper
	log    *slog.Logger
	// override is the client for Options.BaseURL; nil in discovery mode.
	override *dashapi.Client
	// sem (capacity 1) runs one discovery cycle at a time. A caller takes
	// it with a select on sem and on its own ctx.Done().
	sem chan struct{}
	// latchedUntil ends the latch a failed cycle trips, and latchErr is that
	// cycle's error, which latched calls return. Both are read and written
	// only while holding sem.
	latchedUntil time.Time
	latchErr     *dashapi.Error
}

// New returns a Service for opts with the defaults filled in. Its only error
// is an invalid BaseURL.
func New(opts Options) (*Service, error) {
	if opts.OpTimeout == 0 {
		opts.OpTimeout = defaultOpTimeout
	}
	s := &Service{
		opts:   opts,
		budget: perCopyBudget,
		tr:     opts.Transport,
		log:    opts.Logger,
		sem:    make(chan struct{}, 1),
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if s.opts.Runner == nil {
		s.opts.Runner = UnsupportedRunner{}
	}
	if s.tr == nil {
		s.tr = dashapi.NewTransport()
	}
	if opts.BaseURL != "" {
		base, err := parseBaseURL(opts.BaseURL)
		if err != nil {
			return nil, err
		}
		s.override = dashapi.New(base, s.tr)
	}
	return s, nil
}

// parseBaseURL checks the override URL and returns it rebuilt from its
// checked parts, with localhost as 127.0.0.1.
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

// withDash finds Dash and runs fn with a client bound to it, under the
// OpTimeout deadline. op names the operation in logs. The error follows the
// contract of every operation: nil, a *dashapi.Error, or context.Canceled
// when the caller cancelled; anything else is wrapped as Failed.
func (s *Service) withDash(ctx context.Context, op string, fn func(context.Context, *dashapi.Client) error) error {
	start := time.Now()
	opCtx, cancel := context.WithTimeout(ctx, s.opts.OpTimeout)
	defer cancel()

	err := s.contract(opCtx, s.run(opCtx, fn))
	s.log.LogAttrs(ctx, slog.LevelDebug, "operation",
		slog.String("op", op),
		slog.Duration("duration", time.Since(start)),
		slog.String("status", status(err)),
	)
	return err
}

// run resolves Dash and calls fn.
func (s *Service) run(ctx context.Context, fn func(context.Context, *dashapi.Client) error) error {
	c, err := s.resolve(ctx)
	if err != nil {
		return err
	}
	return fn(ctx, c)
}

// contract maps err to the error contract. opCtx tells a deadline or a
// cancellation from an error that only mentions one.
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

// status is the value of the status attr of an operation's log record.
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

// kindName names k in logs.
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
