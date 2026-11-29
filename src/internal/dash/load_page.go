package dash

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"

	"golang.org/x/net/html"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/page"
)

// LoadPage loads the documentation page loadURL points to, cut to the
// section its fragment names, as Markdown, from rune offset on. LoadURL
// echoes the input, on success and on every failure.
//
// The load_url policy, the offset and the page size are checked before any
// discovery or request. Discovery then runs as for every operation (the
// user's decision; Python skips it), and the page request goes to the
// load_url's own port, Dash's doc server. A chunk holds at most
// (budget - envelope) * 4 bytes, where the envelope is the estimate of the
// empty result carrying the load_url (design §11); follow NextOffset for the
// rest.
func (s *Service) LoadPage(ctx context.Context, loadURL string, offset int) (DocumentationPage, error) {
	out := DocumentationPage{LoadURL: loadURL}
	target, err := Check(loadURL)
	if err != nil {
		return finish(out, err)
	}
	if offset < 0 {
		return finish(out, invalidInput("offset must be 0 or more."))
	}
	// room < 1 is (budget - envelope) * 4 < 1 without the overflow.
	room := s.budget - estimate(out)
	if room < 1 {
		return finish(out, &dashapi.Error{
			Kind: dashapi.InvalidInput,
			Msg:  "The load_url is too long: it leaves no room for page content.",
			Hint: dashapi.HintUseSearchURL,
		})
	}

	var body []byte
	err = s.withDash(ctx, "load_page", func(ctx context.Context, c *dashapi.Client) error {
		var err error
		body, err = c.Page(ctx, target)
		return err
	})
	if err != nil {
		return finish(out, err)
	}
	// A conversion error is a bug, not a Dash failure, so it is mapped here,
	// outside withDash, and leaves the health cache alone. withDash has
	// already logged status=ok for the request, so the failure gets its own
	// Error record, with no duration or status attr.
	chunk, next, err := convertPage(body, loadURL, offset, room*4)
	if err != nil {
		err = s.contract(ctx, err)
		s.opts.Logger.LogAttrs(ctx, slog.LevelError, "page conversion failed",
			slog.String("op", "load_page"),
			slog.String("error", dashapi.Printable(err.Error())),
		)
		return finish(out, err)
	}
	out.Content, out.NextOffset, out.Truncated = chunk, next, next != nil
	return out, nil
}

// convertPage turns the page body into Markdown, cut to the section the
// fragment of loadURL names and sanitized with Printable, and returns the
// chunk of at most maxBytes from rune offset on.
func convertPage(body []byte, loadURL string, offset, maxBytes int) (chunk string, next *int, err error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return "", nil, fmt.Errorf("parse page: %w", err)
	}
	anchor, _ := page.ParseFragment(loadURL)
	md, err := page.ToMarkdown(page.ExtractSection(doc, anchor))
	if err != nil {
		return "", nil, err
	}
	return page.Paginate(dashapi.Printable(md), offset, maxBytes)
}
