package dashapi

import (
	"fmt"
	"strings"
	"testing"
)

// BenchmarkDecodeSearch decodes a /search body with 1001 results, the most
// Dash sends for max_results 1000.
func BenchmarkDecodeSearch(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`{"results":[`)
	for i := range 1001 {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `{"name":"Name%d","type":"Function","platform":"go","load_url":"http://127.0.0.1:50777/Dash/abc/pkg.go.dev/net/http@go1.27.html#Func%d","docset":"Go","description":"net/http","language":"go","tags":null}`, i, i)
	}
	sb.WriteString(`]}`)
	body := []byte(sb.String())
	b.ReportAllocs()
	for b.Loop() {
		if _, err := decodeSearch(body, 1000); err != nil {
			b.Fatal(err)
		}
	}
}
