package ansic_test

import (
	"testing"

	"github.com/hwanngo/touchstone/internal/ansic"
)

// FuzzDecodeNeverPanics guards the two properties a decoder on a hook's hot path must have on
// every input, including bytes no shell would ever emit.
//
// Decode runs inside a PreToolUse hook. A panic there is not a crash the user can read and work
// around: it is the guard failing to render a decision at all, which the harness reads as "no
// opinion" — a silent allow. Index arithmetic over a half-finished escape at the end of the
// buffer is exactly where a decoder goes out of bounds, so the corpus is seeded from the table's
// inputs, which are dense in truncated escapes.
//
// The second property is len(out) <= len(in). Every branch either copies a byte through,
// consumes an escape of n>=2 characters to emit at most n bytes, leaves the escape as written,
// or stops at a NUL; nothing expands. A violation would mean some input produced MORE than it
// consumed, which is the only way this function could fabricate a character bash would not have.
//
// Note what this does NOT pin, because reading it as "never drops" is what hid the NUL bug for a
// round: the bound is one-sided, and a decoder that returned "" for everything would satisfy it.
// Dropping is checked by the table instead, row by row — including the NUL rows, which are the
// one place dropping is correct and whose expected values are deliberately shorter than their
// inputs. That is also why no ">=" companion invariant can exist here.
func FuzzDecodeNeverPanics(f *testing.F) {
	for _, c := range decodeCases {
		f.Add(c.in)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := ansic.Decode(s)
		if len(got) > len(s) {
			t.Fatalf("Decode(%q) = %q: grew from %d to %d bytes", s, got, len(s), len(got))
		}
	})
}
