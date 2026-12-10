package guardbash_test

import (
	"testing"

	"github.com/hwanngo/touchstone/internal/guardbash"
)

// commitHas and pushHas spell the two call shapes hooks/guard-bash.sh actually uses:
//
//	cluster_has "$t" "$SHORT_COMMIT" n "$VALUE_COMMIT"
//	cluster_has "$t" "$SHORT_PUSH"   f "$VALUE_PUSH"
//
// Going through the exported constants rather than inlining their letters is deliberate: a test
// that passed its own letter set would still pass if a letter went missing from a constant, and
// a missing letter is exactly the defect that made `git push -fd origin topic` unrecognisable.
func commitHas(token, want string) bool {
	return guardbash.ClusterHas(token, guardbash.ShortCommit, want, guardbash.ValueCommit)
}

func pushHas(token, want string) bool {
	return guardbash.ClusterHas(token, guardbash.ShortPush, want, guardbash.ValuePush)
}

func TestClusterRecognisesEveryLetterValid(t *testing.T) {
	t.Parallel()
	// `git commit -nq` really does carry --no-verify, and that is the whole point of the rule.
	if !commitHas("-nq", "n") {
		t.Error(`ClusterHas("-nq", commit) should contain n`)
	}
	// Order must not matter, and no length cap may exist: any ceiling is defeated by padding a
	// real flag with harmless repeated valid letters.
	if !commitHas("-qn", "n") {
		t.Error(`ClusterHas("-qn", commit) should contain n`)
	}
	if !commitHas("-nqqqqqqq", "n") {
		t.Error(`ClusterHas("-nqqqqqqq", commit) should contain n`)
	}
	// A valid cluster that simply lacks the wanted letter is not a hit.
	if commitHas("-qv", "n") {
		t.Error(`ClusterHas("-qv", commit) should not contain n`)
	}
}

func TestClusterRejectsUnknownLetter(t *testing.T) {
	t.Parallel()
	// `-standards` is a word (the `d` is not a commit flag), not a cluster, even though it
	// contains an `n`. Treating it as one would deny `git commit --fixup -standards`-style
	// nonsense and, worse, train people to work around the guard.
	if commitHas("-standards", "n") {
		t.Error(`"-standards" is a word, not a cluster containing n`)
	}
	// A long-option token is never a cluster: the second character is not a letter.
	if commitHas("--no-verify", "n") {
		t.Error(`"--no-verify" is a long option, not a cluster`)
	}
	// Nor is a non-letter anywhere in the token, even in the part a value-taking letter would
	// have swallowed — the bash checks the whole body before it scans.
	if commitHas("-mnote1", "n") {
		t.Error(`"-mnote1" has a non-letter, so it is not a cluster`)
	}
	// And a token that is not an option at all.
	if commitHas("origin", "n") {
		t.Error(`"origin" is not an option token`)
	}
	// One letters-all-valid cluster, so this test is not satisfied by a stub that rejects
	// everything: `-sq` (--signoff --quiet) is a real cluster and its `s` is found.
	if !commitHas("-sq", "s") {
		t.Error(`ClusterHas("-sq", commit) should contain s`)
	}
}

func TestClusterStopsAtValueTakingLetter(t *testing.T) {
	t.Parallel()
	// `git commit -mnote` is `-m note`: the `n` is the first character of the MESSAGE, not
	// --no-verify. Reading it as a cluster denied a legitimate commit with a message that
	// claimed --no-verify had been used.
	if commitHas("-mnote", "n") {
		t.Error(`"-mnote" is -m note, not a cluster containing n`)
	}
	// The letter the scan stopped at is still part of the cluster, so searching for it hits.
	if !commitHas("-mnote", "m") {
		t.Error(`"-mnote" should contain m`)
	}
	// A longer message, same reading: the `n` of `noverify` is message text, not --no-verify.
	if commitHas("-mnoverify", "n") {
		t.Error(`"-mnoverify" is -m noverify, not a cluster`)
	}
	// Letters after the value-taking one are the value and are NOT validated against the
	// subcommand's letter set. `git commit -mfix` is an everyday commit whose message happens
	// to contain `f` and `i` — `f` is not a valid commit flag at all (`F` is) — and the -m in
	// it must still be found. An implementation that validated the whole body would miss it.
	if !commitHas("-mfix", "m") {
		t.Error(`"-mfix" should contain m (its value is not validated)`)
	}
}

func TestClusterAmnote(t *testing.T) {
	t.Parallel()
	// The same defect one position over: the value-taking test must be applied at EVERY
	// position, not just the first. Checking only position 0 read `-amnote` as the cluster
	// `amnote` and denied `git commit -amnote` for an `-n` that was never typed.
	if commitHas("-amnote", "n") {
		t.Error(`"-amnote" is -am note, not a cluster containing n`)
	}
	// -a and -m are both really there, up to and including the letter that stopped the scan.
	if !commitHas("-amnote", "a") {
		t.Error(`"-amnote" should contain a`)
	}
	if !commitHas("-amnote", "m") {
		t.Error(`"-amnote" should contain m`)
	}
	// `-amn` is `-a -m n` for the same reason — the message is the single character `n`. With
	// no value-taking letter in the way, `-an` IS an ordinary cluster and its -n is real.
	if commitHas("-amn", "n") {
		t.Error(`"-amn" is -am n, not a cluster containing n`)
	}
	if !commitHas("-an", "n") {
		t.Error(`"-an" should contain n`)
	}
}

func TestPushForceDeleteCluster(t *testing.T) {
	t.Parallel()
	// `git push -fd origin topic` is a real force-delete. `d` is in SHORT_PUSH precisely so
	// this token still counts as a cluster: a cluster needs EVERY letter valid, so omitting a
	// harmless letter hides the dangerous one sitting next to it.
	if !pushHas("-fd", "f") {
		t.Error(`ClusterHas("-fd", push) should contain f`)
	}
	if !pushHas("-ufqv", "f") {
		t.Error(`ClusterHas("-ufqv", push) should contain f`)
	}
	// `4` and `6` are in SHORT_PUSH, but a cluster body must be ALL LETTERS, so `-f4` is not a
	// cluster and the `f` in it is not found. That is what hooks/guard-bash.sh does and the
	// port matches it decision for decision; see the note on ClusterHas.
	if pushHas("-f4", "f") {
		t.Error(`"-f4" has a non-letter body, so it is not a cluster (bash parity)`)
	}
	if pushHas("-qv", "f") {
		t.Error(`ClusterHas("-qv", push) should not contain f`)
	}
}

func TestPushOptionAttachedValue(t *testing.T) {
	t.Parallel()
	// `-of` is `--push-option f`, not a force-push: `o` takes a value, so everything after it
	// is that value.
	if pushHas("-of", "f") {
		t.Error(`"-of" is push-option f, not a force-push`)
	}
	if !pushHas("-of", "o") {
		t.Error(`"-of" should contain o`)
	}
	// With the force flag ahead of the push option, the force is real and is found.
	if !pushHas("-fo", "f") {
		t.Error(`ClusterHas("-fo", push) should contain f`)
	}
}

func TestHooksPathKeyIsCaseInsensitive(t *testing.T) {
	t.Parallel()
	// Git config key names are case-insensitive — `git -c core.hookspath=X config --get
	// core.hooksPath` returns X — and the guard's pattern was not, so a one-character change
	// of case walked past the hook-bypass rule entirely.
	for _, token := range []string{
		"core.hooksPath",
		"core.hookspath",
		"core.HooksPath=/dev/null",
		"CORE.HOOKSPATH",
		"core.hooksPath=",
		"core.hooksPath=a=b",
	} {
		if !guardbash.IsHooksPathKey(token) {
			t.Errorf("IsHooksPathKey(%q) = false, want true", token)
		}
	}
	for _, token := range []string{
		"core.hooksPathx",
		"core.hooks",
		"xcore.hooksPath",
		"coreXhooksPath", // the dot is literal, not a wildcard
		"core.editor=vim",
		"",
		// The fold is ASCII-only, matching the bash's bracket classes. strings.EqualFold
		// would call this one equal, because U+212A KELVIN SIGN folds to `k`; the bash does
		// not, and parity with the bash is the contract.
		"core.hooKsPath",
	} {
		if guardbash.IsHooksPathKey(token) {
			t.Errorf("IsHooksPathKey(%q) = true, want false", token)
		}
	}
}

func TestTakesValueExcludesForceWithLease(t *testing.T) {
	t.Parallel()
	// Only the SEPARATE-WORD forms are listed. --force-with-lease must never be here: it is a
	// bare flag as often as it is a valued one, so consuming the following word would swallow
	// a real flag — including, on a bad day, the very flag a deny rule was looking for.
	for _, token := range []string{"--force-with-lease", "--force-with-lease=main", "-S", "--force", "-f"} {
		if guardbash.TakesValue("push", token) {
			t.Errorf("TakesValue(push, %q) = true, want false", token)
		}
	}
	// The flags that DO consume the next word, so the negatives above are not just the
	// function's default answer.
	for _, c := range []struct{ sub, token string }{
		{"commit", "-m"},
		{"commit", "--message"},
		{"commit", "-F"},
		{"commit", "--file"},
		{"commit", "--author"},
		{"commit", "--date"},
		{"commit", "--cleanup"},
		{"commit", "--trailer"},
		{"commit", "--pathspec-from-file"},
		{"commit", "-C"},
		{"commit", "--reuse-message"},
		{"commit", "-c"},
		{"commit", "--reedit-message"},
		{"commit", "-t"},
		{"commit", "--template"},
		{"commit", "--fixup"},
		{"commit", "--squash"},
		{"push", "-o"},
		{"push", "--push-option"},
		{"push", "--repo"},
		{"push", "--receive-pack"},
		{"push", "--exec"},
		{"merge", "-s"},
		{"merge", "--strategy"},
		{"merge", "-X"},
		{"merge", "--strategy-option"},
		{"merge", "--into-name"},
		{"push", "-m"}, // the shared list applies to every subcommand
	} {
		if !guardbash.TakesValue(c.sub, c.token) {
			t.Errorf("TakesValue(%q, %q) = false, want true", c.sub, c.token)
		}
	}
	// A subcommand-specific flag does not consume a value under a different subcommand.
	for _, c := range []struct{ sub, token string }{
		{"push", "-C"},
		{"push", "--template"},
		{"commit", "-o"},
		{"commit", "--push-option"},
		{"commit", "-s"},
		{"push", "-s"},
		{"merge", "-C"},
	} {
		if guardbash.TakesValue(c.sub, c.token) {
			t.Errorf("TakesValue(%q, %q) = true, want false", c.sub, c.token)
		}
	}
}
