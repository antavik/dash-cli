package dashapi

import (
	"fmt"
	"strings"
	"testing"
)

// Security audit A-102, M1 / MCP-S1: invisible format characters from
// third-party docsets (Unicode tags, zero-width and word-joiner characters,
// BOM, interlinear annotations, soft hyphen, line/paragraph separators,
// variation-selector supplement, Hangul fillers) can carry hidden
// prompt-injection text to the LLM. IsUnprintable names them all; Printable
// drops them.

func TestIsUnprintable(t *testing.T) {
	tests := []struct {
		r    rune
		want bool
	}{
		// Controls, '\n' and '\t' included: IsUnprintable is about the rune,
		// not about what Printable keeps.
		{'\n', true},
		{'\t', true},
		{0x00, true},
		{'\r', true},
		{0x1b, true},
		{0x7f, true},
		{0x80, true},
		{0x9b, true},
		{0x9f, true},
		// Format characters (Cf).
		{0x00ad, true}, // soft hyphen
		{0x061c, true}, // ALM
		{0x200b, true}, // zero width space
		{0x200e, true}, // LRM
		{0x200f, true}, // RLM
		{0x202a, true}, // LRE
		{0x202e, true}, // RLO
		{0x2060, true}, // word joiner
		{0x2061, true}, // function application
		{0x2064, true}, // invisible plus
		{0x2066, true}, // LRI
		{0x2069, true}, // PDI
		{0xfeff, true}, // BOM / ZWNBSP
		{0xfff9, true}, // interlinear annotation anchor
		{0xfffa, true},
		{0xfffb, true},
		{0xe0001, true}, // language tag
		{0xe0020, true}, // tag space
		{0xe0049, true}, // tag latin capital I
		{0xe007f, true}, // cancel tag
		// Line and paragraph separators (Zl, Zp).
		{0x2028, true},
		{0x2029, true},
		// Variation selectors supplement.
		{0xe0100, true},
		{0xe01ef, true},
		// Hangul fillers.
		{0x115f, true},
		{0x1160, true},
		{0x3164, true},
		{0xffa0, true},
		// Joiners are Cf but needed by emoji and Indic scripts.
		{0x200c, false}, // ZWNJ
		{0x200d, false}, // ZWJ
		// Ordinary text.
		{'a', false},
		{'Z', false},
		{'0', false},
		{' ', false},
		{'\'', false},
		{'東', false},
		{0x3000, false}, // ideographic space
		{0x00a0, false}, // NBSP
		{0x202f, false}, // narrow NBSP
		{'🦀', false},
		{0xfe0f, false},  // VS16
		{0xfe00, false},  // VS1
		{0xfffd, false},  // replacement character
		{0x115e, false},  // Hangul letter just below the choseong filler
		{0x1161, false},  // Hangul vowel just above the jungseong filler
		{0xe0080, false}, // between tags and the VS supplement
		{0xe01f0, false}, // just past the VS supplement
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("U+%04X", tt.r), func(t *testing.T) {
			if got := IsUnprintable(tt.r); got != tt.want {
				t.Errorf("IsUnprintable(U+%04X) = %v, want %v", tt.r, got, tt.want)
			}
		})
	}
}

func TestPrintableInvisibleFormat(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		// Deleted outright, no '?' left behind.
		{"tag characters", "a\U000E0049\U000E0047b", "ab"},
		{"tag-smuggled sentence", "ok\U000E0001\U000E0069\U000E0067\U000E006E\U000E006F\U000E0072\U000E0065\U000E007F.", "ok."},
		{"zero width space", "a\u200bb", "ab"},
		{"BOM at start", "\ufeffa", "a"},
		{"soft hyphen", "co\u00adop", "coop"},
		{"word joiner", "a\u2060b", "ab"},
		{"invisible operators U+2061..U+2064", "a\u2061\u2062\u2063\u2064b", "ab"},
		{"VS supplement first", "a\U000E0100b", "ab"},
		{"VS supplement last", "a\U000E01EFb", "ab"},
		{"Hangul filler U+3164", "a\u3164b", "ab"},
		{"Hangul choseong filler U+115F", "a\u115fb", "ab"},
		{"Hangul jungseong filler U+1160", "a\u1160b", "ab"},
		{"halfwidth Hangul filler U+FFA0", "a\uffa0b", "ab"},
		{"interlinear annotation anchor", "a\ufff9b", "ab"},
		{"interlinear annotation full", "a\ufff9hidden\ufffavisible\ufffbb", "ahiddenvisibleb"},

		// Line and paragraph separators become a space.
		{"line separator", "a\u2028b", "a b"},
		{"paragraph separator", "a\u2029b", "a b"},

		// Variation selector runs collapse to their first selector.
		{"VS run collapses to first", "a\ufe0f\ufe0f\ufe01", "a\ufe0f"},
		{"VS run of VS1 collapses", "x\ufe00\ufe00\ufe00y", "x\ufe00y"},
		{"single VS16 on emoji kept", "❤\ufe0f", "❤\ufe0f"},
		{"two separate VS kept", "❤\ufe0f ❤\ufe0f", "❤\ufe0f ❤\ufe0f"},

		// ZWJ/ZWNJ runs collapse to their first joiner.
		{"joiner run collapses to first", "a\u200d\u200c\u200db", "a\u200db"},
		{"ZWNJ run collapses to first", "a\u200c\u200cb", "a\u200cb"},
		{"emoji ZWJ sequence kept", "👨\u200d👩\u200d👧", "👨\u200d👩\u200d👧"},
		{"Indic ZWNJ kept", "क\u094d\u200cष", "क\u094d\u200cष"},

		// After a selector or joiner, a second one is dropped whatever its
		// class, so alternating runs cannot carry a payload either. A joiner
		// right after a variation selector is kept: RGI emoji such as ❤️‍🔥
		// and 🏳️‍🌈 put VS16 before their ZWJ.
		{"alternating VS16 and ZWJ run", "a" + strings.Repeat("\ufe0f\u200d", 50) + "b", "a\ufe0f\u200db"},
		{"alternating ZWJ and VS16 run", "a" + strings.Repeat("\u200d\ufe0f", 50) + "b", "a\u200db"},
		{"alternating ZWNJ and VS1 run", "a" + strings.Repeat("\u200c\ufe00", 50) + "b", "a\u200cb"},
		{"VS after joiner dropped", "a\u200d\ufe0fb", "a\u200db"},
		{"deleted runes do not split a mixed run", "a\ufe0f\u200b\u200d\u200b\ufe0f\u200cb", "a\ufe0f\u200db"},
		{"heart on fire kept", "❤\ufe0f\u200d🔥", "❤\ufe0f\u200d🔥"},
		{"rainbow flag kept", "🏳\ufe0f\u200d🌈", "🏳\ufe0f\u200d🌈"},
		{"eye in speech bubble kept", "👁\ufe0f\u200d🗨\ufe0f", "👁\ufe0f\u200d🗨\ufe0f"},
		{"keycap sequence kept", "1\ufe0f\u20e3 #\ufe0f\u20e3", "1\ufe0f\u20e3 #\ufe0f\u20e3"},
		{"flag sequence kept", "🇯🇵", "🇯🇵"},

		// U+034F (combining grapheme joiner) and the Mongolian free variation
		// selectors U+180B..U+180F count as variation selectors.
		{"CGJ run collapses to first", "a\u034f\u034f\u034fb", "a\u034fb"},
		{"Mongolian FVS run collapses to first", "a\u180b\u180cb", "a\u180bb"},
		{"Mongolian FVS4 after FVS1 dropped", "a\u180b\u180fb", "a\u180bb"},
		{"CGJ, FVS and VS mixed run", "a\ufe0f\u034f\u180b\ufe00b", "a\ufe0fb"},
		{"CGJ after joiner dropped", "a\u200d\u034fb", "a\u200db"},
		{"single CGJ kept", "a\u0308\u034f\u0301", "a\u0308\u034f\u0301"},
		{"single Mongolian FVS kept", "\u1820\u180b", "\u1820\u180b"},

		// Regression guards: behaviour that must not change.
		{"newline and tab kept", "a\tb\nc", "a\tb\nc"},
		{"NUL still ?", "a\x00b", "a?b"},
		{"ESC still ?", "a\x1b[2Jb", "a?[2Jb"},
		{"DEL still ?", "a\x7fb", "a?b"},
		{"C1 CSI still ?", "a\u009b2Jb", "a?2Jb"},
		{"RLO still ?", "a\u202eb", "a?b"},
		{"LRI still ?", "a\u2066b", "a?b"},
		{"LRM still ?", "a\u200eb", "a?b"},
		{"ALM still ?", "a\u061cb", "a?b"},
		{"CJK and ideographic space kept", "東京\u3000ドキュメント", "東京\u3000ドキュメント"},
		{"invalid UTF-8 becomes U+FFFD", "a\x9bb", "a\ufffdb"},
		{"single quote kept outside load_url", "it's", "it's"},
		{"mixed", "名前\u202e\u200b\x1b[0m\U000E0041\n", "名前??[0m\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Printable(tt.in); got != tt.want {
				t.Errorf("Printable(%+q) = %+q, want %+q", tt.in, got, tt.want)
			}
		})
	}
}

// Printable must not allocate on text it leaves alone, emoji and Indic
// sequences with their selectors and joiners included.
func TestPrintableCleanTextDoesNotAllocate(t *testing.T) {
	in := "ok 東京 👨\u200d👩\u200d👧 ❤\ufe0f\u200d🔥 1\ufe0f\u20e3 क\u094d\u200cष a\u0308\u034f\u0301 \u1820\u180b"
	if got := Printable(in); got != in {
		t.Fatalf("Printable(%+q) = %+q, want it unchanged", in, got)
	}
	if n := testing.AllocsPerRun(100, func() { _ = Printable(in) }); n != 0 {
		t.Errorf("Printable on clean text allocated %v times, want 0", n)
	}
}
