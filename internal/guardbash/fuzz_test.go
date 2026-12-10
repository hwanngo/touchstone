package guardbash_test

import (
	"flag"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hwanngo/touchstone/internal/guardbash"
)

// seedFloor is the fewest corpus files that may run as subtests. It is a floor on a corpus of
// real rows, not a target: the directory holds one file per distinct command the replay logs and
// tests/tools/gen-corpus.sh produce, plus named rows for the shapes this port measured.
const seedFloor = 200

const seedDir = "testdata/fuzz/FuzzDecide"

// FuzzDecide fuzzes the one entry point the hook calls, with the properties that make a decision
// well-formed rather than the decision itself.
//
// The failure mode of this port is a SILENT ALLOW, and a fuzzer can only see the part of it that
// is structural: a panic (the hook renders no decision, which the harness reads as allow), a
// deny that arrives with nothing to tell the user, or a result that is not a function of its
// input. Those are what is asserted below, for every input:
//
//   - nothing is written to os.Stderr while Decide runs;
//   - a deny carries a non-empty reason, and an allow carries an empty one;
//   - a notice is only ever said alongside an allow;
//   - two calls on the same input return the same three values.
//
// WHAT THIS DOES NOT COVER, stated because "never panics" reads like more than it is. It does
// not check that a dangerous command is denied: Decide returning "" / false / "" for everything
// would satisfy every property above, and so would one that denied everything with a reason.
// Which commands deny is pinned row by row in decide_test.go and by the differential replay
// against hooks/guard-bash.sh, and deliberately NOT encoded here — a fuzz invariant that
// restated a rule's current answer would be a change-detector. The stderr check swaps os.Stderr,
// so it sees writes through that variable and not a raw write to file descriptor 2 or the
// println builtin. Only the command is fuzzed; std is fixed.
//
// The seeds are the files under testdata/fuzz/FuzzDecide, and there are no f.Add calls on
// purpose: every subtest that runs is then a file from that directory, which is what the
// seed-count check below counts.
func FuzzDecide(f *testing.F) {
	var ran atomic.Int64
	f.Cleanup(func() {
		// In a fuzzing campaign the coordinator process runs no seed subtests itself, so the
		// count is only meaningful in the plain `go test` form CI runs.
		if fuzzing := flag.Lookup("test.fuzz"); fuzzing != nil && fuzzing.Value.String() != "" {
			return
		}
		entries, err := os.ReadDir(seedDir)
		if err != nil {
			f.Errorf("reading %s: %v", seedDir, err)

			return
		}
		got := int(ran.Load())
		if got < seedFloor {
			f.Errorf("only %d seed subtests ran, want at least %d: "+
				"is %s empty, misnamed, or are its files malformed?", got, seedFloor, seedDir)
		}
		if got != len(entries) {
			f.Errorf("%d seed subtests ran but %s holds %d files", got, seedDir, len(entries))
		}
	})

	f.Fuzz(func(t *testing.T, command string) {
		// A name like FuzzDecide/seed#0 is an f.Add seed; anything else is a corpus file.
		if !strings.Contains(t.Name(), "/seed#") {
			ran.Add(1)
		}

		const std = "/std"

		scratch, err := os.CreateTemp(t.TempDir(), "stderr")
		if err != nil {
			t.Fatal(err)
		}
		defer scratch.Close()

		realStderr := os.Stderr
		os.Stderr = scratch
		reason, deny, notice := guardbash.Decide(command, std)
		reason2, deny2, notice2 := guardbash.Decide(command, std)
		os.Stderr = realStderr

		if info, err := scratch.Stat(); err != nil || info.Size() != 0 {
			t.Fatalf("Decide(%q) wrote to stderr (stat err %v)", command, err)
		}
		if deny && reason == "" {
			t.Fatalf("Decide(%q) denied with an empty reason", command)
		}
		if !deny && reason != "" {
			t.Fatalf("Decide(%q) allowed but returned reason %q", command, reason)
		}
		if notice != "" && deny {
			t.Fatalf("Decide(%q) denied and also said notice %q", command, notice)
		}
		if reason != reason2 || deny != deny2 || notice != notice2 {
			t.Fatalf("Decide(%q) is not deterministic: (%q, %v, %q) then (%q, %v, %q)",
				command, reason, deny, notice, reason2, deny2, notice2)
		}
	})
}
