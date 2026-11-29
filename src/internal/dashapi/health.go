package dashapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// jsonLimit caps the body of every JSON endpoint (design §7.1).
const jsonLimit = 8 << 20

// healthTimeout bounds GET /health inside the caller's context, so a stale
// port that accepts but never answers cannot hold discovery (design §6.1).
const healthTimeout = 2 * time.Second

// errHealthNotOK is the decode error for a 200 that is not {"status":"ok"}.
var errHealthNotOK = errors.New(`"status" is not "ok"`)

// Health checks that base is a Dash API: a 200 whose body is a JSON object
// with "status": "ok". Extra keys are allowed, so a Dash update that adds a
// field does not break discovery.
func (c *Client) Health(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()

	body, err := c.get(ctx, "health", "/health", "", jsonLimit)
	if err != nil {
		return err
	}
	var res struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return classify("health", http.StatusOK, body, err)
	}
	if res.Status != "ok" {
		return classify("health", http.StatusOK, body, errHealthNotOK)
	}
	return nil
}
