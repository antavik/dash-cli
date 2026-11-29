package dashapi

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

func TestHealth(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		wantErr bool
	}{
		{"status ok", "health_200", false},
		{"status ok with an extra key", "health_extra_key", false},
		{"no status key", "health_no_key", true},
		{"status not ok", "health_not_ok", true},
		{"not JSON", "health_not_json", true},
		{"500", "error_500", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, srv := newFakeClient(t, dashapitest.Handlers{"GET /health": tt.fixture})

			err := c.Health(t.Context())
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("Health() error = %v, want nil", err)
				}
			} else {
				// Every endpoint error is a *dashapi.Error built by classify
				// (C3, design §5.1): a 200 that is not {"status":"ok"} and a
				// 500 are both Failed. The hint is not pinned.
				e := asError(t, err)
				if e.Kind != Failed {
					t.Errorf("Kind = %v, want Failed", e.Kind)
				}
				if e.Msg == "" {
					t.Error("Msg is empty")
				}
			}
			checkOneRequest(t, srv, "/health", "")
		})
	}
}

func TestHealthDialErrorIsUnavailable(t *testing.T) {
	c := New(mustParseURL(t, closedServerURL(t)), nil)

	checkErr(t, c.Health(t.Context()), Unavailable, HintEnableDash)
}

// Health has a 2 s timeout of its own, derived from the caller's context: a
// longer or missing caller deadline still ends at 2 s, a shorter one wins.
func TestHealthOwnTimeout(t *testing.T) {
	tests := []struct {
		name          string
		callerTimeout time.Duration // 0: no deadline
		wantElapsed   time.Duration
	}{
		{"no caller deadline", 0, 2 * time.Second},
		{"longer caller deadline", 30 * time.Second, 2 * time.Second},
		{"shorter caller deadline", 500 * time.Millisecond, 500 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tr := dashapitest.NewTransport(t, dashapitest.Handlers{"GET /health": dashapitest.Block})
				c := New(mustParseURL(t, "http://127.0.0.1:50001"), tr)
				ctx := t.Context()
				if tt.callerTimeout > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tt.callerTimeout)
					defer cancel()
				}

				start := time.Now()
				err := c.Health(ctx)
				elapsed := time.Since(start)

				e := asError(t, err)
				if e.Kind != Timeout {
					t.Errorf("Kind = %v, want Timeout", e.Kind)
				}
				if elapsed != tt.wantElapsed {
					t.Errorf("Health returned after %v, want %v", elapsed, tt.wantElapsed)
				}
				if n := len(tr.Requests()); n != 1 {
					t.Errorf("requests = %d, want 1", n)
				}
			})
		})
	}
}

func TestHealthCallerCancelIsReturnedAsIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := dashapitest.NewTransport(t, dashapitest.Handlers{"GET /health": dashapitest.Block})
		c := New(mustParseURL(t, "http://127.0.0.1:50001"), tr)
		ctx, cancel := context.WithCancel(t.Context())

		var err error
		done := make(chan struct{})
		go func() {
			defer close(done)
			err = c.Health(ctx)
		}()
		synctest.Wait()
		if n := len(tr.Requests()); n != 1 {
			t.Fatalf("requests before cancel = %d, want 1", n)
		}
		time.Sleep(time.Second) // well inside the 2 s health timeout
		cancel()
		<-done

		if err != context.Canceled { //nolint:errorlint // the caller's context.Canceled must come back as is
			t.Errorf("error = %T %v, want context.Canceled as is", err, err)
		}
	})
}
