package dash

import (
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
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
			requireCalls(t, f.runner, withReads()...)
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

// pageStub serves body as a 200 text/html page for path and passes every
// other request on to rt. It stands in for a doc server page with control
// characters, which no captured fixture has.
type pageStub struct {
	rt   http.RoundTripper
	path string
	body string
}

func (p *pageStub) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != p.path {
		return p.rt.RoundTrip(r)
	}
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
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
