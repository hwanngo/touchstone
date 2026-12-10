package ansic_test

import (
	"testing"

	"github.com/hwanngo/touchstone/internal/ansic"
)

// decodeCases is shared with FuzzDecodeNeverPanics, which seeds itself from every input here:
// the table's inputs are the corpus most likely to reach the interesting branches.
var decodeCases = []struct {
	in   string
	want string
}{
	// The bypass this package exists to close. Each of these is a way to spell `--force`
	// that mvdan.cc/sh hands over undecoded, so without Decode the force-push rule sees a
	// harmless-looking argument and allows the push.
	{`\x2d\x2dforce`, "--force"},
	{`\055\055force`, "--force"},
	{`--force`, "--force"},
	{`\U0000002d-force`, "--force"},
	// A `\u` escape stops at the first non-hex character, exactly as bash does, so fewer
	// than four digits still decodes. Requiring all four would leave this token written
	// as-is and hand back the bypass.
	{`\u2d-force`, "--force"},

	// The named single-character escapes, in full, because every one of them is a character
	// bash would have produced and the AST layer compares decoded tokens for equality.
	{`\a`, "\a"},
	{`\b`, "\b"},
	{`\e`, "\x1b"},
	{`\E`, "\x1b"},
	{`\f`, "\f"},
	{`\n`, "\n"},
	{`\r`, "\r"},
	{`\t`, "\t"},
	{`\v`, "\v"},
	{`\\`, `\`},
	{`\'`, "'"},
	{`\"`, `"`},
	{`\?`, "?"},

	// Left as written, never dropped. Dropping characters is the dangerous direction: it can
	// only shorten a token towards something the deny rules do not recognise.
	{`\x`, `\x`},                 // incomplete: left as written
	{`\q`, `\q`},                 // unrecognised: left as written
	{`\`, `\`},                   // a lone trailing backslash is an incomplete escape too
	{`\cA`, `\cA`},               // \cX (control char) is not decoded; see the doc comment on Decode
	{`\ud800`, `\ud800`},         // surrogate: not a Unicode scalar, left as written
	{`\U00110000`, `\U00110000`}, // above U+10FFFF: likewise

	// An escape that evaluates to NUL ends the word. Every argv word crossing into a real
	// program does so as a NUL-terminated C string, so `git` receives `--force` here however
	// the shell chose to store the word. These are the only rows whose expected value DISCARDS
	// part of the input (the `TAIL`) rather than decoding or preserving it.
	{`--force\x00TAIL`, "--force"},
	{`--force\0TAIL`, "--force"},
	{`--force\400TAIL`, "--force"}, // 0o400 & 0xff == 0: a NUL by the back door
	{`--force\u0000TAIL`, "--force"},
	{`--force\U00000000TAIL`, "--force"},
	{"--force\x00TAIL", "--force"}, // a literal NUL byte, not an escape, truncates alike

	{`plain`, "plain"},
	{``, ``},

	// Digit counts are maxima, and the character after the last digit is literal.
	{`\x2dx`, "-x"},   // two hex digits max, the third is literal
	{`\0555`, "-5"},   // three octal digits max, the fourth is literal
	{`\777`, "\xff"},  // an octal escape is an eight-bit byte, as in bash
	{`\\x2d`, `\x2d`}, // the escaped backslash is consumed whole, so \x2d stays literal
}

func TestDecode(t *testing.T) {
	t.Parallel()
	for _, c := range decodeCases {
		if got := ansic.Decode(c.in); got != c.want {
			t.Errorf("Decode(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestDecodeTruncatedReportsTheNul pins the second return value, which exists because the only
// caller — the AST layer's word flattener — must end the WHOLE word at the NUL, across the parts
// that `$'…'` is only one of. Decode's string cannot carry that fact: the `-fX\x00` row below is
// the counter-example to every scheme that probes for it by appending a sentinel byte, because
// the word's own last character is already an `X`.
func TestDecodeTruncatedReportsTheNul(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in        string
		want      string
		truncated bool
	}{
		// Every spelling of a NUL truncates, and says so.
		{`--force\x00TAIL`, "--force", true},
		{`--force\0TAIL`, "--force", true},
		{`--force\400TAIL`, "--force", true}, // 0o400 & 0xff == 0
		{`--force\u0000TAIL`, "--force", true},
		{"--force\x00TAIL", "--force", true}, // a literal NUL byte, no backslash in sight
		{`\x00`, "", true},                   // nothing before the NUL is still a truncation
		{`-fX\x00`, "-fX", true},             // the sentinel collision
		// Decoding, however much it shortens the string, is not truncation: nothing the
		// program would have received is missing.
		{`\x2d\x2dforce`, "--force", false},
		{`--force`, "--force", false},
		{``, "", false},
		// An escape left as written is not truncation either. These are the tails a sentinel
		// probe would have had to get right, and the reason not to use one.
		{`\`, `\`, false},
		{`\x`, `\x`, false},
		{`\x2`, "\x02", false},
		{`\q`, `\q`, false},
		{`\cA`, `\cA`, false},
		{`\ud800`, `\ud800`, false},
	} {
		got, truncated := ansic.DecodeTruncated(c.in)
		if got != c.want || truncated != c.truncated {
			t.Errorf("DecodeTruncated(%q) = %q, %t, want %q, %t",
				c.in, got, truncated, c.want, c.truncated)
		}
	}
}

// TestDecodeMatchesDecodeTruncated keeps the thin wrapper honest: Decode is DecodeTruncated's
// text and nothing else, over the whole shared table.
func TestDecodeMatchesDecodeTruncated(t *testing.T) {
	t.Parallel()
	for _, c := range decodeCases {
		text, _ := ansic.DecodeTruncated(c.in)
		if got := ansic.Decode(c.in); got != text {
			t.Errorf("Decode(%q) = %q, but DecodeTruncated returned %q", c.in, got, text)
		}
	}
}
