package dashapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// EnableFTS turns on full-text search for a docset. Dash answers 200 with
// {"message", "identifier"}; as in the Python server, a non-JSON 200 fails.
func (c *Client) EnableFTS(ctx context.Context, identifier string) error {
	query := url.Values{"identifier": {identifier}}.Encode()
	body, err := c.get(ctx, "enable_fts", "/docsets/enable_fts", query, jsonLimit)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, new(any)); err != nil {
		return classify("enable_fts", http.StatusOK, body, err)
	}
	return nil
}
