package dash

import (
	"context"
	"strings"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// EnableFTS turns on full-text search for the docset with identifier.
// Identifier echoes the input, made safe by dashapi.Printable, on success
// and on every failure; Result is true only on success. A blank identifier
// is rejected before any request; the check and the request use the raw
// input.
func (s *Service) EnableFTS(ctx context.Context, identifier string) (FTSResult, error) {
	out := FTSResult{Identifier: dashapi.Printable(identifier)}
	if strings.TrimSpace(identifier) == "" {
		return finish(out, invalidInput("Docset identifier cannot be empty."))
	}
	err := s.withDash(ctx, "enable_fts", func(ctx context.Context, c *dashapi.Client) error {
		return c.EnableFTS(ctx, identifier)
	})
	if err != nil {
		return finish(out, err)
	}
	out.Result = true
	return out, nil
}
