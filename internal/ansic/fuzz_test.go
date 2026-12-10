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
// The second property, len(out) <= len(in), is the "never dropped" rule made machine-checkable.
// Every branch either copies a byte through, consumes an escape of n>=2 characters to emit at
// most n bytes, or leaves the escape as written; nothing expands. A violation would mean some
// input produces MORE than it consumed, which is the only way this function could fabricate a
// character bash would not have.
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
