package page

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Paginate returns the chunk of md that starts at rune index offset and fits in
// maxBytes bytes of UTF-8, and the rune index of the next chunk, or nil when
// the chunk reaches the end of md.
//
// A chunk that does not reach the end is cut after its last blank line, else
// after its last newline, else at the last rune that fits. A blank-line or
// newline cut is used only if it keeps at least half of the bytes that fit.
// A rune is never split; a single rune wider than maxBytes is taken whole, so
// next is always greater than offset. Paginate knows nothing about Markdown:
// a chunk may end inside a code block.
//
// An offset at or past the end gives an empty chunk and nil next. A negative
// offset or a maxBytes below one is an error.
func Paginate(md string, offset, maxBytes int) (chunk string, next *int, err error) {
	if offset < 0 {
		return "", nil, fmt.Errorf("negative page offset %d", offset)
	}
	if maxBytes < 1 {
		return "", nil, errors.New("page size must be at least one byte")
	}

	rest := md[byteIndex(md, offset):]
	if len(rest) <= maxBytes {
		return rest, nil, nil
	}

	end := fitEnd(rest, maxBytes)
	chunk = rest[:cutEnd(rest[:end])]
	n := offset + utf8.RuneCountInString(chunk)
	return chunk, &n, nil
}

// byteIndex returns the byte index of rune index i in s, or len(s) when s has
// i runes or fewer.
func byteIndex(s string, i int) int {
	n := 0
	for b := range s {
		if n == i {
			return b
		}
		n++
	}
	return len(s)
}

// fitEnd returns the byte length of the longest prefix of s, ending on a rune
// boundary, that fits in maxBytes. If even the first rune does not fit, it is
// taken whole. s is longer than maxBytes.
func fitEnd(s string, maxBytes int) int {
	end := 0
	for b := range s {
		if b > maxBytes {
			break
		}
		end = b
	}
	if end == 0 {
		_, end = utf8.DecodeRuneInString(s)
	}
	return end
}

// cutEnd returns where to end chunk: after its last blank line, else after its
// last newline, as long as the cut keeps at least half of chunk; else at its
// end.
func cutEnd(chunk string) int {
	if i := strings.LastIndex(chunk, "\n\n"); i >= 0 && 2*(i+2) >= len(chunk) {
		return i + 2
	}
	if i := strings.LastIndexByte(chunk, '\n'); i >= 0 && 2*(i+1) >= len(chunk) {
		return i + 1
	}
	return len(chunk)
}
