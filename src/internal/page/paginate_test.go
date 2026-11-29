package page

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPaginate(t *testing.T) {
	a := strings.Repeat
	tests := []struct {
		name      string
		md        string
		offset    int
		maxBytes  int
		wantChunk string
		wantNext  int // -1 means next == nil
	}{
		// The rest fits: the whole rest, no next.
		{name: "short text fits", md: "hello world", maxBytes: 20, wantChunk: "hello world", wantNext: -1},
		{name: "exactly maxBytes fits", md: a("x", 20), maxBytes: 20, wantChunk: a("x", 20), wantNext: -1},
		{name: "empty text", md: "", maxBytes: 20, wantChunk: "", wantNext: -1},
		{
			name: "rest from an offset fits", md: a("a", 15) + "\n" + a("b", 20), offset: 16, maxBytes: 20,
			wantChunk: a("b", 20), wantNext: -1,
		},

		// Offset at or past the end: empty chunk, no next.
		{name: "offset at end", md: "hello", offset: 5, maxBytes: 20, wantChunk: "", wantNext: -1},
		{name: "offset past end", md: "hello", offset: 99, maxBytes: 20, wantChunk: "", wantNext: -1},
		{name: "offset at end counts runes, not bytes", md: "日本語", offset: 3, maxBytes: 20, wantChunk: "", wantNext: -1},

		// Cut at the last blank line in the chunk.
		{
			name: "cut after a blank line", md: a("a", 12) + "\n\n" + a("b", 20), maxBytes: 20,
			wantChunk: a("a", 12) + "\n\n", wantNext: 14,
		},
		{
			// Both blank lines keep at least half, so only the last one is right.
			name: "cut after the last of several usable blank lines", md: a("a", 10) + "\n\n" + "bbb\n\n" + a("c", 20), maxBytes: 20,
			wantChunk: a("a", 10) + "\n\nbbb\n\n", wantNext: 17,
		},
		{
			name: "blank line beats a later newline", md: a("a", 11) + "\n\n" + "bbbb\n" + a("c", 20), maxBytes: 20,
			wantChunk: a("a", 11) + "\n\n", wantNext: 13,
		},
		{
			name: "blank-line cut keeping exactly half is used", md: a("a", 8) + "\n\n" + a("b", 20), maxBytes: 20,
			wantChunk: a("a", 8) + "\n\n", wantNext: 10,
		},
		{
			name: "cut from an offset", md: a("z", 5) + a("a", 12) + "\n\n" + a("b", 20), offset: 5, maxBytes: 20,
			wantChunk: a("a", 12) + "\n\n", wantNext: 19,
		},

		// No usable blank line: cut at the last newline.
		{
			name: "cut after a newline", md: a("a", 15) + "\n" + a("b", 20), maxBytes: 20,
			wantChunk: a("a", 15) + "\n", wantNext: 16,
		},
		{
			name: "blank line under half falls back to newline", md: "aa\n\n" + a("b", 13) + "\n" + a("c", 10), maxBytes: 20,
			wantChunk: "aa\n\n" + a("b", 13) + "\n", wantNext: 18,
		},

		// No usable newline: cut at the rune boundary.
		{name: "no newline cuts at maxBytes", md: a("x", 30), maxBytes: 20, wantChunk: a("x", 20), wantNext: 20},
		{
			name: "newline under half falls back to rune cut", md: a("a", 5) + "\n" + a("b", 30), maxBytes: 20,
			wantChunk: a("a", 5) + "\n" + a("b", 14), wantNext: 20,
		},
		{
			name: "blank line and newline under half fall back to rune cut", md: "a\n\n" + a("b", 30), maxBytes: 20,
			wantChunk: "a\n\n" + a("b", 17), wantNext: 20,
		},
		{
			name: "blank-line cut keeping just under half is skipped", md: a("a", 7) + "\n\n" + a("b", 30), maxBytes: 20,
			wantChunk: a("a", 7) + "\n\n" + a("b", 11), wantNext: 20,
		},

		// Multibyte runes are never split, and offsets count runes.
		{name: "CJK first chunk", md: "日本語テキスト", maxBytes: 10, wantChunk: "日本語", wantNext: 3},
		{name: "CJK middle chunk", md: "日本語テキスト", offset: 3, maxBytes: 10, wantChunk: "テキス", wantNext: 6},
		{name: "CJK last chunk", md: "日本語テキスト", offset: 6, maxBytes: 10, wantChunk: "ト", wantNext: -1},
		{name: "rune cut stops before a rune that would overflow", md: "ab日本", maxBytes: 4, wantChunk: "ab", wantNext: 2},
		{name: "emoji stops the chunk", md: "a😀b", maxBytes: 2, wantChunk: "a", wantNext: 1},
		{
			// A rune longer than maxBytes is still taken whole, so next > offset.
			name: "a rune longer than maxBytes is taken whole", md: "a😀b", offset: 1, maxBytes: 2,
			wantChunk: "😀", wantNext: 2,
		},
		{
			name: "blank-line cut returns a rune offset", md: "日本\n\n" + a("x", 10), maxBytes: 12,
			wantChunk: "日本\n\n", wantNext: 4,
		},
		{
			name: "newline cut returns a rune offset", md: "日本語\n" + a("x", 10), maxBytes: 12,
			wantChunk: "日本語\n", wantNext: 4,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chunk, next, err := Paginate(tt.md, tt.offset, tt.maxBytes)
			if err != nil {
				t.Fatalf("Paginate(%q, %d, %d) error = %v", tt.md, tt.offset, tt.maxBytes, err)
			}
			if chunk != tt.wantChunk {
				t.Errorf("Paginate(%q, %d, %d) chunk = %q, want %q", tt.md, tt.offset, tt.maxBytes, chunk, tt.wantChunk)
			}
			switch {
			case tt.wantNext < 0 && next != nil:
				t.Errorf("Paginate(%q, %d, %d) next = %d, want nil", tt.md, tt.offset, tt.maxBytes, *next)
			case tt.wantNext >= 0 && next == nil:
				t.Errorf("Paginate(%q, %d, %d) next = nil, want %d", tt.md, tt.offset, tt.maxBytes, tt.wantNext)
			case tt.wantNext >= 0 && *next != tt.wantNext:
				t.Errorf("Paginate(%q, %d, %d) next = %d, want %d", tt.md, tt.offset, tt.maxBytes, *next, tt.wantNext)
			}
		})
	}
}

// TestPaginateInvalidArgs pins that a negative offset and a budget below one
// byte are errors, not silently empty or one-rune pages.
func TestPaginateInvalidArgs(t *testing.T) {
	tests := []struct {
		name     string
		offset   int
		maxBytes int
	}{
		{name: "offset -1", offset: -1, maxBytes: 20},
		{name: "offset -100", offset: -100, maxBytes: 20},
		{name: "maxBytes 0", offset: 0, maxBytes: 0},
		{name: "maxBytes -1", offset: 0, maxBytes: -1},
		{name: "maxBytes 0 at the end", offset: 5, maxBytes: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chunk, next, err := Paginate("hello", tt.offset, tt.maxBytes)
			if err == nil {
				t.Errorf("Paginate(offset %d, maxBytes %d) error = nil, want an error", tt.offset, tt.maxBytes)
			}
			if chunk != "" || next != nil {
				t.Errorf("Paginate(offset %d, maxBytes %d) = %q, %v; want empty chunk and nil next with the error",
					tt.offset, tt.maxBytes, chunk, next)
			}
		})
	}
}

// TestPaginateRoundTrip pages each sample from 0 until next == nil and checks
// that the chunks join back to the source exactly. Every budget is at least
// utf8.UTFMax, so no rune is wider than maxBytes and len(chunk) <= maxBytes holds.
func TestPaginateRoundTrip(t *testing.T) {
	samples := map[string]string{
		"markdown": roundTripMarkdown(),
		"multibyte": strings.Repeat("## 見出し 😀\n\n日本語の段落です。Emoji 🎉🚀 and ASCII mixed.\n"+
			"Ünïcödé çombining é line.\n\n", 40),
		"one long line": strings.Repeat("word, 単語, слово, 🙂; ", 200), // 6400 B: cuts mid-line at 4096 too
	}
	for name, src := range samples {
		for _, maxBytes := range []int{4, 64, 4096} {
			t.Run(name+"/"+strconv.Itoa(maxBytes), func(t *testing.T) {
				var joined strings.Builder
				offset := 0
				total := utf8.RuneCountInString(src)
				for range total + 2 {
					chunk, next, err := Paginate(src, offset, maxBytes)
					if err != nil {
						t.Fatalf("Paginate(offset %d) error = %v", offset, err)
					}
					if !utf8.ValidString(chunk) {
						t.Fatalf("Paginate(offset %d) split a rune: %q", offset, chunk)
					}
					if len(chunk) > maxBytes {
						t.Fatalf("Paginate(offset %d) chunk is %d bytes, over maxBytes %d", offset, len(chunk), maxBytes)
					}
					joined.WriteString(chunk)
					if next == nil {
						if joined.String() != src {
							t.Fatalf("joined chunks differ from the source:\ngot  %q\nwant %q", joined.String(), src)
						}
						return
					}
					if *next <= offset {
						t.Fatalf("Paginate(offset %d) next = %d, want > offset", offset, *next)
					}
					if want := offset + utf8.RuneCountInString(chunk); *next != want {
						t.Fatalf("Paginate(offset %d) next = %d, want offset + runes in chunk = %d", offset, *next, want)
					}
					offset = *next
				}
				t.Fatalf("paging did not end after %d calls", total+2)
			})
		}
	}
}

func roundTripMarkdown() string {
	var b strings.Builder
	for i := range 30 {
		b.WriteString("## Section " + strconv.Itoa(i) + "\n\n")
		b.WriteString("Some prose with a [link](https://example.com/" + strconv.Itoa(i) + ") and `inline code`.\n")
		b.WriteString("A second line in the same paragraph.\n\n")
		b.WriteString("| Name | Type |\n|------|------|\n| size | int |\n\n")
		b.WriteString("```go\nfunc f() {\n\n\treturn\n}\n```\n\n")
	}
	return b.String()
}
