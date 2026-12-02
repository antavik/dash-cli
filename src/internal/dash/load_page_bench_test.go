package dash

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// benchPagePath is the page the LoadPage benchmarks load from benchPageStub.
const benchPagePath = "/Dash/bench/page.html"

// benchPageHTML returns a synthetic documentation page of about 340 KB:
// 600 h2 sections, each with an id, a few paragraphs, a code block and a
// table, so the Markdown spans about 5 default chunks.
func benchPageHTML() []byte {
	var b strings.Builder
	b.WriteString("<html><head><title>bench</title></head><body><nav>menu</nav><main>")
	for i := range 600 {
		fmt.Fprintf(&b, `<h2 id="s%d">Section %d</h2>`, i, i)
		for j := range 3 {
			fmt.Fprintf(&b, "<p>Paragraph %d of section %d. It has <code>inline code</code>, a <a href=\"#s%d\">link</a> and some <em>emphasis</em> to convert.</p>", j, i, i)
		}
		fmt.Fprintf(&b, "<pre><code>func Example%d() {\n\tfmt.Println(%d)\n}\n</code></pre>", i, i)
		b.WriteString(`<table><tr><th>Name</th><th>Value</th></tr><tr><td>a</td><td>1</td></tr></table>`)
	}
	b.WriteString("</main></body></html>")
	return []byte(b.String())
}

// benchPageStub serves body as a 200 text/html page for benchPagePath and 404
// for any other path. Unlike the fake Dash it records nothing and copies
// nothing, so B/op is LoadPage's own.
type benchPageStub struct{ body []byte }

func (s benchPageStub) RoundTrip(r *http.Request) (*http.Response, error) {
	resp := &http.Response{
		StatusCode: http.StatusNotFound,
		Status:     "404 Not Found",
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     http.Header{},
		Body:       http.NoBody,
		Request:    r,
	}
	if r.URL.Path == benchPagePath {
		resp.StatusCode, resp.Status = http.StatusOK, "200 OK"
		resp.Header.Set("Content-Type", "text/html")
		resp.Body = io.NopCloser(bytes.NewReader(s.body))
		resp.ContentLength = int64(len(s.body))
	}
	return resp, nil
}

// benchService returns a Service in override mode (no discovery, no Runner)
// whose requests all go to benchPageStub.
func benchService(b *testing.B) *Service {
	b.Helper()
	s, err := New(Options{BaseURL: "http://127.0.0.1:50001", Transport: benchPageStub{body: benchPageHTML()}})
	if err != nil {
		b.Fatal(err)
	}
	return s
}

// BenchmarkLoadPageAllChunks reads the whole bench page the way an MCP agent
// does: chunk 0, then each NextOffset until there is none.
func BenchmarkLoadPageAllChunks(b *testing.B) {
	s := benchService(b)
	loadURL := "http://127.0.0.1:50777" + benchPagePath
	b.ReportAllocs()
	chunks := 0
	for b.Loop() {
		chunks = 0
		for offset := 0; ; chunks++ {
			out, err := s.LoadPage(b.Context(), loadURL, offset)
			if err != nil {
				b.Fatal(err)
			}
			if out.NextOffset == nil {
				chunks++
				break
			}
			offset = *out.NextOffset
		}
	}
	b.ReportMetric(float64(chunks), "chunks/op")
}

// BenchmarkLoadPageFragment loads one section of the bench page by its
// fragment, the most common agent call: a single chunk.
func BenchmarkLoadPageFragment(b *testing.B) {
	s := benchService(b)
	loadURL := "http://127.0.0.1:50777" + benchPagePath + "#s300"
	b.ReportAllocs()
	for b.Loop() {
		out, err := s.LoadPage(b.Context(), loadURL, 0)
		if err != nil {
			b.Fatal(err)
		}
		if out.NextOffset != nil {
			b.Fatal("fragment load is more than one chunk")
		}
	}
}
