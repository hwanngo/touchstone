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
