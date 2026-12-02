package page

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Paginate returns the chunk of md that starts at rune index offset and fits
// in maxBytes bytes of UTF-8, and the rune index of the next chunk, or nil
// when the chunk reaches the end of md. An offset at or past the end gives an
// empty chunk; a negative offset or a maxBytes below one is an error.
//
// A chunk that does not reach the end is cut after its last blank line, else
// after its last newline, if the cut keeps at least half of the bytes that
// fit; else at the last rune that fits. A rune is never split: one wider than
// maxBytes is taken whole, so next > offset. Paginate ignores Markdown, so a
// chunk may end inside a code block.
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

func cutEnd(chunk string) int {
	if i := strings.LastIndex(chunk, "\n\n"); i >= 0 && 2*(i+2) >= len(chunk) {
		return i + 2
	}
	if i := strings.LastIndexByte(chunk, '\n'); i >= 0 && 2*(i+1) >= len(chunk) {
		return i + 1
	}
	return len(chunk)
}
