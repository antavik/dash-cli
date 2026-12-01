package dash

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode"

	"github.com/antavik/dash-cli/src/internal/dashapi"
	"github.com/antavik/dash-cli/src/internal/dashapi/dashapitest"
)

// docPort is the port of Dash's doc server in the tests: load_urls name it,
// and it differs from both the API port in status.json and the override.
const docPort = 50777

// The page paths the tests load. docsetPath is served by page_docset (the
// "GET /Dash/" route), bigPath by the generated big page.
const (
	docsetPath = "/Dash/qrwirqkv/pkg.go.dev/context@go1.27.html"
	bigPath    = "/Dash/big/page.html"
)

// docURL is a load_url on the doc server for path, with an optional
// fragment or query already in it.
func docURL(pathAndMore string) string {
	return "http://127.0.0.1:" + strconv.Itoa(docPort) + pathAndMore
}

// requirePageFailed checks the full-shape Out of a failed LoadPage: LoadURL
// echoes the input, Error is the error's Text() and there is no content.
func requirePageFailed(t *testing.T, out DocumentationPage, err error, loadURL string) {
	t.Helper()
	requireErrorField(t, out.Error, err)
	if out.LoadURL != loadURL {
		t.Errorf("LoadURL = %q, want the input %q", out.LoadURL, loadURL)
	}
	if out.Content != "" || out.Truncated || out.NextOffset != nil {
		t.Errorf("Out = {Content: %d bytes, Truncated: %v, NextOffset: %v}, want empty, false, nil",
			len(out.Content), out.Truncated, out.NextOffset)
	}
}

// TestLoadPageRejectedURL checks that LoadPage runs Check before anything
// else. Check's own rows live in urlpolicy_test.go.
func TestLoadPageRejectedURL(t *testing.T) {
	tests := []struct {
		name    string
		loadURL string
	}{
		{"empty", ""},
		{"non-loopback host", "http://192.168.1.2:50777" + docsetPath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := validatingService(t, f)

				out, err := s.LoadPage(t.Context(), tt.loadURL, 0)
				requireDashError(t, err, dashapi.InvalidInput, dashapi.HintUseSearchURL)
				requirePageFailed(t, out, err, tt.loadURL)
				requireNothingSent(t, f)
			})
		})
	}
}

func TestLoadPageNegativeOffset(t *testing.T) {
	for _, offset := range []int{-1, -1000} {
		t.Run(strconv.Itoa(offset), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := validatingService(t, f)
				loadURL := docURL(docsetPath)

				out, err := s.LoadPage(t.Context(), loadURL, offset)
				requireDashError(t, err, dashapi.InvalidInput, "")
				requirePageFailed(t, out, err, loadURL)
				requireNothingSent(t, f)
			})
		})
	}
}

// longLoadURL is a load_url on the big page that Check accepts (it takes
// any query string) and whose envelope is well above the page budgets the
// boundary tests use.
var longLoadURL = docURL(bigPath + "?q=" + strings.Repeat("a", 400))

// pageEnvelope is the envelope LoadPage takes off the budget: exactly the
// estimate of the empty DocumentationPage carrying the load_url (design
// §11). The boundary rows below pin this definition, so LoadPage must not
// add other fields to it.
func pageEnvelope(loadURL string) int {
	return estimate(DocumentationPage{LoadURL: loadURL})
}

// TestLoadPageEnvelopeTooLarge checks that a load_url whose envelope leaves
// no room for content ((s.budget - envelope) * 4 < 1, design §11) is
// rejected before any request, rather than reaching Paginate as an internal
// error. "budget equals envelope" is the boundary: the page size is 0 there.
func TestLoadPageEnvelopeTooLarge(t *testing.T) {
	tests := []struct {
		name    string
		loadURL string
		budget  func(env int) int // s.budget; nil keeps the default
	}{
		{"default budget", docURL(docsetPath + "?q=" + strings.Repeat("a", 4*perCopyBudget+64)), nil},
		{"budget equals envelope", longLoadURL, func(env int) int { return env }},
		{"budget below envelope", longLoadURL, func(env int) int { return env - 1 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := validatingService(t, f)
				env := pageEnvelope(tt.loadURL)
				if tt.budget != nil {
					s.budget = tt.budget(env)
				}
				if _, err := Check(tt.loadURL); err != nil {
					t.Fatalf("Check(load_url) = %v, want it accepted: the test is about the budget", err)
				}
				if env < s.budget {
					t.Fatalf("envelope %d < budget %d: the load_url is not long enough", env, s.budget)
				}

				out, err := s.LoadPage(t.Context(), tt.loadURL, 0)
				requireDashError(t, err, dashapi.InvalidInput, dashapi.HintUseSearchURL)
				requirePageFailed(t, out, err, tt.loadURL)
				requireNothingSent(t, f)
			})
		})
	}
}

// TestLoadPageSizeAfterEnvelope checks that the page size is
// (s.budget - envelope) * 4 bytes, just above the boundary: one token over
// the envelope gives 4-byte chunks, 25 tokens over gives 100-byte chunks.
// A page size without the envelope taken off would be about 4*envelope
// bytes larger.
func TestLoadPageSizeAfterEnvelope(t *testing.T) {
	tests := []struct {
		name     string
		over     int // s.budget - envelope
		maxChunk int
	}{
		{"one token over the envelope", 1, 4},
		{"25 tokens over the envelope", 25, 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := newService(t, f.overrideOptions(t))
				s.budget = pageEnvelope(longLoadURL) + tt.over

				out, err := s.LoadPage(t.Context(), longLoadURL, 0)
				if err != nil {
					t.Fatalf("LoadPage (budget %d, envelope %d): %v", s.budget, pageEnvelope(longLoadURL), err)
				}
				if n := len(out.Content); n < 1 || n > tt.maxChunk {
					t.Errorf("chunk is %d bytes, want 1..%d (budget %d, envelope %d)",
						n, tt.maxChunk, s.budget, pageEnvelope(longLoadURL))
				}
				if out.NextOffset == nil || !out.Truncated {
					t.Errorf("NextOffset = %v, Truncated = %v; want a next offset and true", out.NextOffset, out.Truncated)
				}
				if out.LoadURL != longLoadURL || out.Error != nil {
					t.Errorf("LoadURL = %q, Error = %v; want the input and nil", out.LoadURL, deref(out.Error))
				}
			})
		})
	}
}

// TestLoadPageDiscoveryFirst checks that LoadPage finds Dash first (the
// user's decision; Python does not), and then sends the page request to the
// load_url's own port, not to the API port.
func TestLoadPageDiscoveryFirst(t *testing.T) {
	loadURL := docURL(docsetPath + "#//dash_ref_WithTimeout/Function/WithTimeout/0")

	t.Run("discovery mode", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeDash(t, nil)
			f.tr.SetPort(statusPort, docPort)
			s := newService(t, f.discoveryOptions(writeStatus(t, f.dir, statusPort)))

			out, err := s.LoadPage(t.Context(), loadURL, 0)
			if err != nil {
				t.Fatalf("LoadPage: %v", err)
			}
			want := []dashapitest.Request{req("/health", statusPort), req(docsetPath, docPort)}
			if got := f.tr.Requests(); !slices.Equal(got, want) {
				t.Errorf("Requests() = %+v, want %+v", got, want)
			}
			if out.Content == "" || out.LoadURL != loadURL || out.Error != nil {
				t.Errorf("Out = {Content: %d bytes, LoadURL: %q, Error: %v}, want content, the input, nil",
					len(out.Content), out.LoadURL, deref(out.Error))
			}
			requireNoRunnerCalls(t, f.runner)
		})
	})
	t.Run("override mode", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeDash(t, nil)
			f.tr.SetPort(overridePort, docPort)
			s := newService(t, f.overrideOptions(t))

			if _, err := s.LoadPage(t.Context(), loadURL, 0); err != nil {
				t.Fatalf("LoadPage: %v", err)
			}
			want := []dashapitest.Request{req(docsetPath, docPort)}
			if got := f.tr.Requests(); !slices.Equal(got, want) {
				t.Errorf("Requests() = %+v, want only the page on port %d", got, docPort)
			}
			requireNoRunnerCalls(t, f.runner)
		})
	})
	t.Run("discovery fails, page never requested", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFakeDash(t, nil)
			f.tr.SetPort(docPort) // the doc server answers, the API does not
			opts := f.discoveryOptions(writeStatus(t, f.dir, statusPort))
			opts.AutoLaunch, opts.AutoSetup = false, false
			scriptKeyMissing(f.runner)
			s := newService(t, opts)

			out, err := s.LoadPage(t.Context(), loadURL, 0)
			requireDashError(t, err, dashapi.Unavailable, dashapi.HintEnableDash)
			requirePageFailed(t, out, err, loadURL)
			for _, r := range f.tr.Requests() {
				if r.Port == docPort {
					t.Errorf("page request %+v sent although discovery failed", r)
				}
			}
			requireNoRunnerCalls(t, f.runner)
		})
	})
}

// TestLoadPageStaleAfterSkippedHealth checks that, with the health check
// skipped, a dial error on the page's port is Failed with the stale-URL hint,
// with no /health and no re-run in that call (design §6.2, §10.2).
func TestLoadPageStaleAfterSkippedHealth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		f.tr.SetPort(statusPort, docPort)
		opts := f.discoveryOptions(writeStatus(t, f.dir, statusPort))
		opts.AutoLaunch = true
		f.runner.Script(openDashdoc, "", nil)
		s := newService(t, opts)
		loadURL := docURL(docsetPath)

		if _, err := s.LoadPage(t.Context(), loadURL, 0); err != nil {
			t.Fatalf("first call: %v", err)
		}
		// Dash relaunched: the API is still on statusPort, the doc server moved.
		time.Sleep(10 * time.Second)
		f.tr.SetPort(statusPort)
		mark := len(f.tr.Requests())

		out, err := s.LoadPage(t.Context(), loadURL, 0)
		requireDashError(t, err, dashapi.Failed, dashapi.HintStaleURL)
		requirePageFailed(t, out, err, loadURL)
		if n := countSince(f, mark, "/health"); n != 0 {
			t.Errorf("%d /health requests in the second call, want 0 (cached, no re-run)", n)
		}
		requireNoRunnerCalls(t, f.runner)
	})
}

// TestLoadPageFailure pins the full-shape Out of a failed page request. The
// Kind and Hint of each status are dashapi's rows and are not re-tested here.
func TestLoadPageFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, dashapitest.Handlers{"GET /Dash/": "page_404"})
		s := newService(t, f.overrideOptions(t))
		loadURL := docURL(docsetPath + "#//dash_ref_WithTimeout/Function/WithTimeout/0")

		out, err := s.LoadPage(t.Context(), loadURL, 0)
		requirePageFailed(t, out, err, loadURL)
	})
}

// TestLoadPageFragment checks that a fragment selects one section of the
// big page: section 5 is a heading with id="s5" and three paragraphs, and
// the section ends at the next heading of the same level.
func TestLoadPageFragment(t *testing.T) {
	tests := []struct {
		name     string
		fragment string
	}{
		{"plain id", "#s5"},
		{"dash_ref", "#//dash_ref_s5/Section/Five/0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, nil)
				s := newService(t, f.overrideOptions(t))
				loadURL := docURL(bigPath + tt.fragment)

				out, err := s.LoadPage(t.Context(), loadURL, 0)
				if err != nil {
					t.Fatalf("LoadPage: %v", err)
				}
				for _, want := range []string{"Section 5", "Section 5, paragraph 1.", "Section 5, paragraph 3."} {
					if !strings.Contains(out.Content, want) {
						t.Errorf("content lacks %q:\n%s", want, out.Content)
					}
				}
				for _, other := range []string{"Big page", "Section 4,", "Section 6"} {
					if strings.Contains(out.Content, other) {
						t.Errorf("content has %q from outside section 5:\n%s", other, out.Content)
					}
				}
				if out.Truncated || out.NextOffset != nil {
					t.Errorf("Truncated = %v, NextOffset = %v; want one chunk for one section", out.Truncated, out.NextOffset)
				}
				if out.LoadURL != loadURL {
					t.Errorf("LoadURL = %q, want the input %q", out.LoadURL, loadURL)
				}
			})
		})
	}
}

// pageStub serves body as a text/html page for path and passes every other
// request on to rt. It stands in for a doc server page with control
// characters, which no captured fixture has, and for a page that changes or
// goes away between calls: a test may set body and status between LoadPage
// calls. status 0 means 200. It counts the requests for path.
type pageStub struct {
	rt     http.RoundTripper
	path   string
	body   string
	status int

	mu   sync.Mutex
	hits int
}

// Hits returns the number of requests for path so far.
func (p *pageStub) Hits() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hits
}

func (p *pageStub) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != p.path {
		return p.rt.RoundTrip(r)
	}
	p.mu.Lock()
	p.hits++
	p.mu.Unlock()
	status := p.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{
		StatusCode:    status,
		Status:        strconv.Itoa(status) + " " + http.StatusText(status),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": {"text/html"}},
		Body:          io.NopCloser(strings.NewReader(p.body)),
		ContentLength: int64(len(p.body)),
		Request:       r,
	}, nil
}

// TestLoadPageContentPrintable checks that the converted Markdown goes
// through Printable: the converter keeps ESC, NEL (C1) and U+202E (bidi
// override) from the page text, and the content must not.
func TestLoadPageContentPrintable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		const path = "/Dash/ctl/page.html"
		body := "<html><body><p>start\x1b[31mred\u202erlo\u0085nel\tend</p></body></html>"
		opts := f.overrideOptions(t)
		opts.Transport = &pageStub{rt: f.tr, path: path, body: body}
		s := newService(t, opts)

		out, err := s.LoadPage(t.Context(), docURL(path), 0)
		if err != nil {
			t.Fatalf("LoadPage: %v", err)
		}
		for _, r := range out.Content {
			if (unicode.IsControl(r) && r != '\n' && r != '\t') || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
				t.Errorf("content keeps rune %U: %q", r, out.Content)
			}
		}
		for _, want := range []string{"start?", "red?rlo?nel"} {
			if !strings.Contains(out.Content, want) {
				t.Errorf("content %q lacks %q (controls replaced by '?')", out.Content, want)
			}
		}
	})
}

// TestLoadPagePagination follows NextOffset through the big page with the
// default budget. The chunks must join to the whole Markdown, which a
// Service with a budget large enough for one chunk returns in one call.
func TestLoadPagePagination(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		loadURL := docURL(bigPath)

		whole := newService(t, f.overrideOptions(t))
		whole.budget = 1 << 20
		full, err := whole.LoadPage(t.Context(), loadURL, 0)
		if err != nil {
			t.Fatalf("LoadPage with a large budget: %v", err)
		}
		if full.Truncated || full.NextOffset != nil {
			t.Fatalf("large budget: Truncated = %v, NextOffset = %v; want the whole page in one chunk", full.Truncated, full.NextOffset)
		}
		if len(full.Content) <= 4*perCopyBudget {
			t.Fatalf("big page Markdown is %d bytes, want more than one default chunk (%d)", len(full.Content), 4*perCopyBudget)
		}

		s := newService(t, f.overrideOptions(t))
		pageSize := (perCopyBudget - pageEnvelope(loadURL)) * 4
		var joined strings.Builder
		chunks := 0
		for offset := 0; ; {
			out, err := s.LoadPage(t.Context(), loadURL, offset)
			if err != nil {
				t.Fatalf("LoadPage(offset %d): %v", offset, err)
			}
			chunks++
			if chunks > 100 {
				t.Fatal("more than 100 chunks: NextOffset does not advance")
			}
			if out.LoadURL != loadURL {
				t.Errorf("chunk %d: LoadURL = %q, want the input", chunks, out.LoadURL)
			}
			if len(out.Content) > pageSize {
				t.Errorf("chunk %d is %d bytes, over the page size of %d", chunks, len(out.Content), pageSize)
			}
			joined.WriteString(out.Content)
			if out.NextOffset == nil {
				if out.Truncated {
					t.Errorf("last chunk %d: Truncated = true, want false", chunks)
				}
				break
			}
			if !out.Truncated {
				t.Errorf("chunk %d has a NextOffset but Truncated = false", chunks)
			}
			if *out.NextOffset <= offset {
				t.Fatalf("chunk %d: NextOffset %d does not advance past %d", chunks, *out.NextOffset, offset)
			}
			offset = *out.NextOffset
		}
		if chunks < 2 {
			t.Errorf("%d chunk(s), want the big page split", chunks)
		}
		if joined.String() != full.Content {
			t.Errorf("joined chunks (%d bytes) differ from the whole Markdown (%d bytes)", joined.Len(), len(full.Content))
		}
	})
}

func TestLoadPageCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, dashapitest.Handlers{"GET /Dash/": dashapitest.Block})
		s := newService(t, f.overrideOptions(t))

		out, err := s.LoadPage(cancelAfter(t, time.Second), docURL(docsetPath), 0)
		requireCanceled(t, err)
		if out.Error != nil {
			t.Errorf("Error = %q, want nil on cancellation", *out.Error)
		}
	})
}

// The page cache tests below (design §10.1) read a page in chunks through one
// Service and count the conversions LoadPage runs through s.markdown.

// countConversions wraps s.markdown and returns the number of conversions
// run through it so far. LoadPage returns only after s.markdown does, and
// the test reads the counter only between calls, so a plain counter is
// enough.
func countConversions(s *Service) *int {
	n := new(int)
	convert := s.markdown
	s.markdown = func(body []byte, anchor string) (string, error) {
		*n++
		return convert(body, anchor)
	}
	return n
}

// stubPagePath is the path pageStub serves in the cache tests.
const stubPagePath = "/Dash/stub/page.html"

// stubPageHTML is a page of n paragraphs that all repeat word. Pages built
// with words of equal length have equal lengths, so only the digest of the
// body tells them apart.
func stubPageHTML(n int, word string) string {
	var b strings.Builder
	b.WriteString("<html><body>")
	for i := range n {
		fmt.Fprintf(&b, "<p>Paragraph %03d: %s %s %s.</p>", i, word, word, word)
	}
	b.WriteString("</body></html>")
	return b.String()
}

// smallChunks sets s.budget so loadURL is read in chunks of at most 100
// bytes.
func smallChunks(s *Service, loadURL string) {
	s.budget = pageEnvelope(loadURL) + 25
}

// TestLoadPageCacheConvertsOnce reads every chunk of the big page through
// one Service: the page is converted once, yet every call still sends the
// page request (the fetched body is the freshness check), and the chunks
// join to the whole Markdown. After the last chunk the cache is empty, so a
// new read of chunk 0 converts again.
func TestLoadPageCacheConvertsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		loadURL := docURL(bigPath)

		whole := newService(t, f.overrideOptions(t))
		whole.budget = 1 << 20
		full, err := whole.LoadPage(t.Context(), loadURL, 0)
		if err != nil {
			t.Fatalf("LoadPage with a large budget: %v", err)
		}

		s := newService(t, f.overrideOptions(t))
		conversions := countConversions(s)
		var joined strings.Builder
		chunks := 0
		for offset := 0; ; {
			before := countSince(f, 0, bigPath)
			out, err := s.LoadPage(t.Context(), loadURL, offset)
			if err != nil {
				t.Fatalf("LoadPage(offset %d): %v", offset, err)
			}
			if n := countSince(f, 0, bigPath) - before; n != 1 {
				t.Errorf("chunk %d: %d page requests, want 1 per call", chunks, n)
			}
			chunks++
			if chunks > 100 {
				t.Fatal("more than 100 chunks: NextOffset does not advance")
			}
			joined.WriteString(out.Content)
			if out.NextOffset == nil {
				break
			}
			offset = *out.NextOffset
		}
		if chunks < 2 {
			t.Fatalf("%d chunk(s), want the big page split", chunks)
		}
		if *conversions != 1 {
			t.Errorf("%d conversions for %d chunks, want 1", *conversions, chunks)
		}
		if joined.String() != full.Content {
			t.Errorf("joined chunks (%d bytes) differ from the whole Markdown (%d bytes)", joined.Len(), len(full.Content))
		}

		before := countSince(f, 0, bigPath)
		out, err := s.LoadPage(t.Context(), loadURL, 0)
		if err != nil {
			t.Fatalf("LoadPage(offset 0) after the last chunk: %v", err)
		}
		if *conversions != 2 {
			t.Errorf("chunk 0 after the last chunk: %d conversions in all, want 2 (the cache is cleared after the last chunk)", *conversions)
		}
		if n := countSince(f, 0, bigPath) - before; n != 1 {
			t.Errorf("chunk 0 after the last chunk: %d page requests, want 1", n)
		}
		if out.Content == "" || !strings.HasPrefix(full.Content, out.Content) {
			t.Errorf("chunk 0 after the last chunk (%d bytes) is not a prefix of the whole Markdown", len(out.Content))
		}
	})
}

// TestLoadPageCacheSingleChunk checks that a page read in one chunk is never
// cached: two reads convert twice and both send the page request.
func TestLoadPageCacheSingleChunk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := newService(t, f.overrideOptions(t))
		conversions := countConversions(s)
		loadURL := docURL(bigPath + "#s5")

		first, err := s.LoadPage(t.Context(), loadURL, 0)
		if err != nil {
			t.Fatalf("first call: %v", err)
		}
		if first.NextOffset != nil {
			t.Fatalf("section 5 is more than one chunk: the test needs a single-chunk page")
		}
		second, err := s.LoadPage(t.Context(), loadURL, 0)
		if err != nil {
			t.Fatalf("second call: %v", err)
		}
		if *conversions != 2 {
			t.Errorf("%d conversions for two single-chunk reads, want 2", *conversions)
		}
		if n := countSince(f, 0, bigPath); n != 2 {
			t.Errorf("%d page requests, want 2", n)
		}
		if second.Content != first.Content {
			t.Errorf("second read differs from the first:\n%q\n%q", second.Content, first.Content)
		}
	})
}

// TestLoadPageCacheBodyChanged checks that a page that changed between two
// chunks is converted again: the body has the same length, so only its
// digest tells it from the cached one, and the second chunk comes from the
// new body.
func TestLoadPageCacheBodyChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		loadURL := docURL(stubPagePath)
		oldBody, newBody := stubPageHTML(40, "alpha"), stubPageHTML(40, "gamma")
		if len(oldBody) != len(newBody) {
			t.Fatalf("bodies differ in length (%d, %d): the test needs equal lengths", len(oldBody), len(newBody))
		}

		stub := &pageStub{rt: f.tr, path: stubPagePath, body: oldBody}
		opts := f.overrideOptions(t)
		opts.Transport = stub
		s := newService(t, opts)
		smallChunks(s, loadURL)
		conversions := countConversions(s)

		first, err := s.LoadPage(t.Context(), loadURL, 0)
		if err != nil {
			t.Fatalf("chunk 0: %v", err)
		}
		if first.NextOffset == nil {
			t.Fatal("chunk 0 has no NextOffset: the test needs a page of several chunks")
		}
		if !strings.Contains(first.Content, "alpha") {
			t.Fatalf("chunk 0 lacks the old body's word:\n%s", first.Content)
		}

		stub.body = newBody
		second, err := s.LoadPage(t.Context(), loadURL, *first.NextOffset)
		if err != nil {
			t.Fatalf("chunk at offset %d: %v", *first.NextOffset, err)
		}
		if *conversions != 2 {
			t.Errorf("%d conversions, want 2 (the body changed)", *conversions)
		}
		if stub.Hits() != 2 {
			t.Errorf("%d page requests, want 2", stub.Hits())
		}
		if strings.Contains(second.Content, "alpha") || !strings.Contains(second.Content, "gamma") {
			t.Errorf("second chunk does not come from the new body:\n%s", second.Content)
		}

		refOpts := f.overrideOptions(t)
		refOpts.Transport = &pageStub{rt: f.tr, path: stubPagePath, body: newBody}
		ref := newService(t, refOpts)
		smallChunks(ref, loadURL)
		want, err := ref.LoadPage(t.Context(), loadURL, *first.NextOffset)
		if err != nil {
			t.Fatalf("reference LoadPage on the new body: %v", err)
		}
		if second.Content != want.Content {
			t.Errorf("second chunk = %q, want the new body's chunk %q", second.Content, want.Content)
		}
		if (second.NextOffset == nil) != (want.NextOffset == nil) ||
			(second.NextOffset != nil && *second.NextOffset != *want.NextOffset) {
			t.Errorf("second chunk NextOffset = %v, want the new body's %v", second.NextOffset, want.NextOffset)
		}
	})
}

// TestLoadPageCacheFragments checks that two fragments of one page do not
// share an entry: with section 5 cached mid-way, chunk 0 of section 6 is
// converted from section 6.
func TestLoadPageCacheFragments(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := newService(t, f.overrideOptions(t))
		urlA, urlB := docURL(bigPath+"#s5"), docURL(bigPath+"#s6")
		if pageEnvelope(urlA) != pageEnvelope(urlB) {
			t.Fatalf("envelopes differ (%d, %d): the URLs must be the same length", pageEnvelope(urlA), pageEnvelope(urlB))
		}
		smallChunks(s, urlA)
		conversions := countConversions(s)

		a, err := s.LoadPage(t.Context(), urlA, 0)
		if err != nil {
			t.Fatalf("chunk 0 of #s5: %v", err)
		}
		if a.NextOffset == nil {
			t.Fatal("section 5 fits one chunk: the test needs it split")
		}
		if !strings.Contains(a.Content, "Section 5") {
			t.Fatalf("chunk 0 of #s5 lacks its heading:\n%s", a.Content)
		}

		b, err := s.LoadPage(t.Context(), urlB, 0)
		if err != nil {
			t.Fatalf("chunk 0 of #s6: %v", err)
		}
		if *conversions != 2 {
			t.Errorf("%d conversions, want 2 (one per fragment)", *conversions)
		}
		if !strings.Contains(b.Content, "Section 6") || strings.Contains(b.Content, "Section 5") {
			t.Errorf("chunk 0 of #s6 is not section 6:\n%s", b.Content)
		}
	})
}

// TestLoadPageCacheStale checks that a cached page is never served without a
// successful fetch: when the page is gone (404) by the second chunk, LoadPage
// fails with the stale-URL hint instead of returning cached content.
func TestLoadPageCacheStale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		loadURL := docURL(stubPagePath)
		stub := &pageStub{rt: f.tr, path: stubPagePath, body: stubPageHTML(40, "alpha")}
		opts := f.overrideOptions(t)
		opts.Transport = stub
		s := newService(t, opts)
		conversions := countConversions(s)
		smallChunks(s, loadURL)

		first, err := s.LoadPage(t.Context(), loadURL, 0)
		if err != nil {
			t.Fatalf("chunk 0: %v", err)
		}
		if first.NextOffset == nil {
			t.Fatal("chunk 0 has no NextOffset: the test needs a page of several chunks")
		}

		stub.status = http.StatusNotFound
		stub.body = "<html><body><h1>HTTP Error 404: Not Found</h1></body></html>"
		out, err := s.LoadPage(t.Context(), loadURL, *first.NextOffset)
		requireDashError(t, err, dashapi.Failed, dashapi.HintStaleURL)
		requirePageFailed(t, out, err, loadURL)
		if stub.Hits() != 2 {
			t.Errorf("%d page requests, want 2", stub.Hits())
		}

		// The failed fetch let the entry go: once the page is back, the
		// next chunk converts it again.
		stub.status = 0
		stub.body = stubPageHTML(40, "alpha")
		if _, err := s.LoadPage(t.Context(), loadURL, *first.NextOffset); err != nil {
			t.Fatalf("chunk 1 after the page is back: %v", err)
		}
		if *conversions != 2 {
			t.Errorf("%d conversions, want 2: a failed fetch must clear the entry", *conversions)
		}
	})
}

// TestLoadPageCacheOtherKeyKeepsEntry checks the usual agent pattern: while
// paging through one page, a one-chunk read of another page leaves the
// first page's entry alone, so its next chunk is not converted again.
func TestLoadPageCacheOtherKeyKeepsEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		opts := f.overrideOptions(t)
		opts.Transport = &pageStub{rt: f.tr, path: stubPagePath, body: "<html><body><p>x</p></body></html>"}
		s := newService(t, opts)
		conversions := countConversions(s)
		long := docURL(bigPath + "#s5")
		smallChunks(s, long)

		first, err := s.LoadPage(t.Context(), long, 0)
		if err != nil {
			t.Fatalf("chunk 0: %v", err)
		}
		if first.NextOffset == nil {
			t.Fatal("chunk 0 has no NextOffset: the test needs a page of several chunks")
		}
		other, err := s.LoadPage(t.Context(), docURL(stubPagePath), 0)
		if err != nil {
			t.Fatalf("other page: %v", err)
		}
		if other.NextOffset != nil {
			t.Fatal("the other page is more than one chunk: the test needs a single-chunk page")
		}
		if _, err := s.LoadPage(t.Context(), long, *first.NextOffset); err != nil {
			t.Fatalf("chunk 1: %v", err)
		}
		if *conversions != 2 {
			t.Errorf("%d conversions, want 2: the other page's last chunk must not clear this page's entry", *conversions)
		}
	})
}

// TestLoadPageMarkdownError checks that a failed conversion keeps today's
// error contract (Failed, an internal error message, an Error log record)
// and caches nothing: the next call converts again, and from then on the
// cache works.
func TestLoadPageMarkdownError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		var logs logCapture
		opts := f.overrideOptions(t)
		opts.Logger = logs.logger()
		s := newService(t, opts)
		loadURL := docURL(bigPath)

		conversions := 0
		convert := s.markdown
		s.markdown = func(body []byte, anchor string) (string, error) {
			conversions++
			if conversions == 1 {
				return "", errors.New("converter exploded")
			}
			return convert(body, anchor)
		}

		out, err := s.LoadPage(t.Context(), loadURL, 0)
		msg := requireDashError(t, err, dashapi.Failed, "")
		if !strings.HasPrefix(msg, "internal error: ") || !strings.Contains(msg, "converter exploded") {
			t.Errorf("Msg = %q, want an internal error naming the conversion error", msg)
		}
		requirePageFailed(t, out, err, loadURL)
		var errRecords []logRecord
		for _, r := range logs.withAttrs("op", "error") {
			if r.level == slog.LevelError {
				errRecords = append(errRecords, r)
			}
		}
		if len(errRecords) != 1 {
			t.Fatalf("%d Error records with op and error, want 1: %+v", len(errRecords), logs.Records())
		}
		if op := errRecords[0].attrs["op"].String(); op != "load_page" {
			t.Errorf("op = %q, want load_page", op)
		}
		if e := errRecords[0].attrs["error"].String(); !strings.Contains(e, "converter exploded") {
			t.Errorf("error attr = %q, want it to name the conversion error", e)
		}

		first, err := s.LoadPage(t.Context(), loadURL, 0)
		if err != nil {
			t.Fatalf("chunk 0 after the failed conversion: %v", err)
		}
		if conversions != 2 {
			t.Errorf("%d conversions after the retry, want 2 (the failure cached nothing)", conversions)
		}
		if first.NextOffset == nil {
			t.Fatal("chunk 0 has no NextOffset: the test needs a page of several chunks")
		}
		if _, err := s.LoadPage(t.Context(), loadURL, *first.NextOffset); err != nil {
			t.Fatalf("chunk at offset %d: %v", *first.NextOffset, err)
		}
		if conversions != 2 {
			t.Errorf("%d conversions after chunk 1, want 2 (served from the cache)", conversions)
		}
	})
}

// TestLoadPageLoadURLPrintable checks that the echoed LoadURL goes through
// dashapi.Printable on success, on a page failure and on a Check rejection
// (audit A-102). The fragment is not path-checked, so a bidi override there
// reaches a successful load.
func TestLoadPageLoadURLPrintable(t *testing.T) {
	tests := []struct {
		name     string
		loadURL  string
		handlers dashapitest.Handlers
		wantErr  bool
	}{
		{"success, RLO in fragment", docURL(bigPath + "#//dash_ref_s5/Section/Fi\u202Eve/0"), nil, false},
		{"page 404, RLO in fragment", docURL(docsetPath + "#//dash_ref_x/Function/\u202EX/0"), dashapitest.Handlers{"GET /Dash/": "page_404"}, true},
		{"rejected, ESC in path", docURL("/Dash/abc/a\x1b[31mb.html"), nil, true},
		{"rejected, RLO in path", docURL("/Dash/abc/a\u202Eb.html"), nil, true},
		{"rejected, C1 CSI in host", "http://127.0.0.1\u009b:50777" + docsetPath, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeDash(t, tt.handlers)
				s := newService(t, f.overrideOptions(t))
				want := dashapi.Printable(tt.loadURL)
				if want == tt.loadURL {
					t.Fatalf("Printable(%q) is the input; the row tests nothing", tt.loadURL)
				}

				out, err := s.LoadPage(t.Context(), tt.loadURL, 0)
				if tt.wantErr {
					requirePageFailed(t, out, err, want)
				} else if err != nil {
					t.Fatalf("LoadPage: %v", err)
				} else if out.LoadURL != want {
					t.Errorf("LoadURL = %q, want Printable(input) %q", out.LoadURL, want)
				}
				for _, r := range out.LoadURL {
					if dashapi.IsUnprintable(r) {
						t.Errorf("LoadURL %q keeps rune %U", out.LoadURL, r)
					}
				}
			})
		})
	}
}

// TestLoadPageTooComplex checks that a page the converter would take
// quadratic time or unbounded memory on (A-102) fails as Failed with a
// fixed message instead of "internal error", and that nothing is cached:
// the next call converts again.
func TestLoadPageTooComplex(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeDash(t, nil)
		s := newService(t, f.overrideOptions(t))
		loadURL := docURL(bigPath)

		// The fetched body is replaced by a hostile page, run through the
		// real conversion so the page guard and its error take part.
		hostile := []byte("<p>" + strings.Repeat("[", 128<<10) + "</p>")
		conversions := 0
		s.markdown = func(_ []byte, anchor string) (string, error) {
			conversions++
			return pageMarkdown(hostile, anchor)
		}

		out, err := s.LoadPage(t.Context(), loadURL, 0)
		msg := requireDashError(t, err, dashapi.Failed, "")
		if msg != "The page is too complex to convert to Markdown." {
			t.Errorf("Msg = %q, want the fixed too-complex message", msg)
		}
		requirePageFailed(t, out, err, loadURL)

		if _, err := s.LoadPage(t.Context(), loadURL, 0); err == nil {
			t.Fatal("second call succeeded, want the same failure")
		}
		if conversions != 2 {
			t.Errorf("conversions = %d, want 2 (a failed conversion is not cached)", conversions)
		}
	})
}
