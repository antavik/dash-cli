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

// msgTooComplex is the error of a page the converter refuses as too
// costly to convert (page.ErrTooComplex).
const msgTooComplex = "The page is too complex to convert to Markdown."

// LoadPage loads the documentation page loadURL points to, cut to the
// section its fragment names, as Markdown, from rune offset on. LoadURL
// echoes the input, made safe by dashapi.Printable, on success and on every
// failure; the checks, the fragment and the request use the raw input.
//
// The load_url policy, the offset and the page size are checked before any
// discovery or request. Discovery then runs as for every operation (the
// user's decision; Python skips it), and the page request goes to the
// load_url's own port, Dash's doc server. A chunk holds at most
// (budget - envelope) * 4 bytes, where the envelope is the estimate of the
// empty result carrying the load_url (design §11); follow NextOffset for the
// rest.
//
// Every call fetches the page, so a chunk never comes from a page Dash no
// longer serves. The Markdown of a page read in several chunks is kept in
// s.pages until its last chunk is served, and reused while the fetched body
// has the same length and digest, so paging through a page converts it once
// instead of once per chunk.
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
	// Two fragments of one page are two sections, so the cache key holds
	// the anchor as well as the checked URL. The checked URL never holds a
	// NUL (url.Parse rejects control bytes), so the first NUL ends it and
	// no two (URL, anchor) pairs share a key.
	anchor, _ := page.ParseFragment(loadURL)
	key := target.String() + "\x00" + anchor

	var body []byte
	err = s.withDash(ctx, "load_page", func(ctx context.Context, c *dashapi.Client) error {
		var err error
		body, err = c.Page(ctx, target)
		return err
	})
	if err != nil {
		// The page is stale or Dash is gone, and the agent usually gives up
		// on it: don't keep its Markdown. The entry is never served after a
		// failed fetch either way.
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
	// A conversion error is a bug, not a Dash failure, so it is mapped here,
	// outside withDash, and leaves the health cache alone. withDash has
	// already logged status=ok for the request, so the failure gets its own
	// Error record, with no duration or status attr. A failed conversion
	// caches nothing. The exception is a page the converter's guard refuses
	// (page.ErrTooComplex, A-102): not a bug but a hostile or pathological
	// page, reported with a fixed message.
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
	// Keep the Markdown while chunks remain and let it go with the last one,
	// so the cache holds a page only while an agent is paging through it.
	switch {
	case next == nil:
		s.pages.drop(key)
	case !hit:
		s.pages.put(key, sum, len(body), md)
	}
	out.Content, out.NextOffset, out.Truncated = chunk, next, next != nil
	return out, nil
}

// pageMarkdown turns a page body into Markdown, cut to the section anchor
// names ("" for the whole page) and sanitized with Printable. It is
// Service.markdown outside tests.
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
