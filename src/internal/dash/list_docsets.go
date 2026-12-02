package dash

import (
	"context"

	"github.com/antavik/dash-cli/src/internal/dashapi"
)

// ListDocsets returns as many installed docsets as fit the per-copy budget
// minus the envelope (the empty result's estimate). Total is the full count.
func (s *Service) ListDocsets(ctx context.Context) (DocsetResults, error) {
	out := DocsetResults{Docsets: []dashapi.Docset{}}
	var all []dashapi.Docset
	err := s.withDash(ctx, "list_docsets", func(ctx context.Context, c *dashapi.Client) error {
		var err error
		all, err = c.ListDocsets(ctx)
		return err
	})
	if err != nil {
		return finish(out, err)
	}
	if all == nil {
		all = []dashapi.Docset{}
	}
	envelope := estimate(out)
	out.Docsets, out.Truncated = Truncate(all, s.budget-envelope)
	out.Total = len(all)
	return out, nil
}
