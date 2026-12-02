package dash

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"

	"golang.org/x/net/html"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/page"
)

const msgTooComplex = "The page is too complex to convert to Markdown."

// LoadPage loads the page loadURL points to as Markdown, cut to the section
// its fragment names, from rune offset on. LoadURL echoes the input through
// dashapi.Printable; everything else uses the raw input.
//
// The load_url policy, offset and page size are checked before any discovery
// or request. Unlike Python, it then runs discovery (the user's decision). The
// page is fetched from the load_url's own port (Dash's doc server). A chunk holds at most (budget - envelope) * 4
// bytes (design §11); follow NextOffset for the rest. Every call refetches,
// so a chunk never comes from a page Dash no longer serves; s.pages lets
// paging convert the page only once.
func (s *Service) LoadPage(ctx context.Context, loadURL string, offset int) (DocumentationPage, error) {
	out := DocumentationPage{LoadURL: dashapi.Printable(loadURL)}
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
	// Two fragments are two sections, so the key includes the anchor. The
	// checked URL cannot contain NUL (url.Parse rejects it), so keys are unique.
	anchor, _ := page.ParseFragment(loadURL)
	key := target.String() + "\x00" + anchor

	var body []byte
	err = s.withDash(ctx, "load_page", func(ctx context.Context, c *dashapi.Client) error {
		var err error
		body, err = c.Page(ctx, target)
		return err
	})
	if err != nil {
		// The page is stale or Dash is gone; the agent usually gives up on it.
		s.pages.drop(key)
		return finish(out, err)
	}
	sum := s.pages.digest(body)
	md, hit := s.pages.get(key, sum, len(body))
	var convErr error
	if !hit {
		md, convErr = s.markdown(body, anchor)
	}
	var chunk string
	var next *int
	if convErr == nil {
		chunk, next, convErr = page.Paginate(md, offset, room*4)
	}
	// A conversion error is a bug, not a Dash failure: map it outside withDash
	// (health cache untouched) and log it separately, since withDash logged
	// status=ok. page.ErrTooComplex is instead a hostile or
	// pathological page, reported with a fixed message.
	if err := convErr; err != nil {
		if errors.Is(err, page.ErrTooComplex) {
			err = &dashapi.Error{Kind: dashapi.Failed, Msg: msgTooComplex, Err: err}
		}
		err = s.contract(ctx, err)
		s.opts.Logger.LogAttrs(ctx, slog.LevelError, "page conversion failed",
			slog.String("op", "load_page"),
			slog.String("error", dashapi.Printable(err.Error())),
		)
		return finish(out, err)
	}
	// Cache the Markdown only while chunks remain.
	switch {
	case next == nil:
		s.pages.drop(key)
	case !hit:
		s.pages.put(key, sum, len(body), md)
	}
	out.Content, out.NextOffset, out.Truncated = chunk, next, next != nil
	return out, nil
}

// pageMarkdown is Service.markdown outside tests. An anchor of "" means the
// whole page.
func pageMarkdown(body []byte, anchor string) (string, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("parse page: %w", err)
	}
	md, err := page.ToMarkdown(page.ExtractSection(doc, anchor))
	if err != nil {
		return "", err
	}
	return dashapi.Printable(md), nil
}
