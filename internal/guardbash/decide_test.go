// This test lives INSIDE package guardbash, like rules_git_test.go and rules_write_test.go: the
// two rules Decide composes are unexported, and several assertions below are about WHICH of them
// answered, which is only visible from in here through their reason fingerprints.
package guardbash

import (
	"strings"
	"testing"
	"time"
)

// --- fail open, and say so ---

// A command the shell parser rejects yields NO invocations, so no rule can run and the only
// honest answer is allow. The notice is what keeps that from being a silent allow: a guard that
// is off for this call says so, because the alternative trains people to trust a guard that
// quietly stopped guarding. Asserted as "deny is false AND notice is non-empty" rather than one
// or the other, since either half alone is satisfied by the wrong behaviour.
//
// MEASURED, so the rows are really parse errors: an unterminated heredoc is NOT one of them —
// mvdan.cc/sh accepts `cat <<EOF` with no terminator and treats the rest of the buffer as the
// body, which is why two rows of tests/hooks/guard-bash.test.sh flip to allow against this port
// (the force-push there is heredoc body, i.e. stdin data, not a command). The Parse(…) check
// below is what keeps a row from drifting into that class and passing for the wrong reason.
func TestUnparseableCommandAllowsAndNotices(t *testing.T) {
	for _, command := range []string{
		"echo 'unbalanced",
		gitCmd + " push --force origin main )",
		"if true; then " + gitCmd + " push --force origin main",
	} {
		if _, err := Parse(command); err == nil {
			t.Fatalf("%q: this row is only meaningful on a PARSE ERROR, and Parse accepted it", command)
		}
		reason, deny, notice := Decide(command, testStd)
		if deny {
			t.Fatalf("%q: an unparseable command must allow, got deny: %q", command, reason)
		}
		if notice == "" {
			t.Fatalf("%q: an unparseable command must notice, got a silent allow", command)
		}
	}
}

// The empty command is the shape hooks/guard-bash.sh exits on before any rule runs (`[ -z "$cmd" ]
// && exit 0`), and it arrives on every payload from another tool. It must be SILENT: a notice here
// would fire on ordinary traffic and teach the user to ignore notices, which is what makes the
// fail-open notice above worthless.
//
// NON-VACUITY, STATED: this row passes against an inert Decide that always returns zero values.
// It is pinned only against a Decide that notices too eagerly, which is the regression it is for.
func TestEmptyCommandAllowsSilently(t *testing.T) {
	for _, command := range []string{"", "   ", "# just a comment"} {
		reason, deny, notice := Decide(command, testStd)
		if deny {
			t.Fatalf("%q: must allow, got deny: %q", command, reason)
		}
		if notice != "" {
			t.Fatalf("%q: must allow SILENTLY, got notice %q", command, notice)
		}
	}
}

// --- the loop over invocations ---

// The deny lives in the SECOND invocation, so a Decide that checks only the first allows it. That
// is the shape of the bug this row exists for: `rm -rf dist && git push --force origin main` is
// one Bash tool call, and the violation is the half the user would rather the guard missed.
func TestFirstDenyWinsAcrossInvocations(t *testing.T) {
	command := "rm -rf dist && " + gitCmd + " push --force origin main"
	reason, deny, notice := Decide(command, testStd)
	if !deny {
		t.Fatalf("%q: want deny, got allow (notice %q)", command, notice)
	}
	if !strings.Contains(reason, forceRule) {
		t.Fatalf("%q: want the force-push rule, got %q", command, reason)
	}
}

// PRECEDENCE WITHIN ONE INVOCATION, MEASURED AGAINST THE LIVE BASH HOOK, NOT CHOSEN.
// `git push --force origin main > .env` is a single invocation on which BOTH rules fire, and
// hooks/guard-bash.sh answers with the .env-family reason (measured by feeding the payload on
// stdin as a file). So checkSecretWrite runs before checkGit.
//
// Nothing in the differential harness can catch this: tests/lib/hookcase.sh reads only
// .hookSpecificOutput.permissionDecision, so swapping the two rules produces a deny with the
// WRONG REASON and 346 green assertions. This test is the only thing standing between that swap
// and a user being told to use --force-with-lease when what they actually did was write a secret.
func TestSecretWriteWinsWithinOneInvocation(t *testing.T) {
	command := gitCmd + " push --force origin main > .env"
	reason, deny, _ := Decide(command, testStd)
	if !deny {
		t.Fatalf("%q: want deny, got allow", command)
	}
	if !strings.Contains(reason, secretWriteRule) {
		t.Fatalf("%q: want the .env-family reason the bash hook gives, got %q", command, reason)
	}
}

// PRECEDENCE ACROSS INVOCATIONS, MEASURED THE SAME WAY: the EARLIER invocation wins regardless of
// which rule it triggers. Both directions are asserted, because a Decide that collected every
// deny and ranked them by RULE instead of by position would pass the first row and fail only the
// second — and the second is the one whose reason would then be wrong.
func TestEarlierInvocationWinsWhicheverRuleFires(t *testing.T) {
	for _, row := range []struct {
		command string
		want    string
	}{
		{"cp secrets.txt .env && " + gitCmd + " push --force origin main", secretWriteRule},
		{gitCmd + " push --force origin main && cp secrets.txt .env", forceRule},
	} {
		reason, deny, _ := Decide(row.command, testStd)
		if !deny {
			t.Fatalf("%q: want deny, got allow", row.command)
		}
		if !strings.Contains(reason, row.want) {
			t.Fatalf("%q: want the rule matching %q, got %q", row.command, row.want, reason)
		}
	}
}

// --- bounded work ---

// A Bash tool call carries whatever the model wrote, and a PreToolUse hook sits in front of the
// user's keystroke: a guard that takes a minute on a large command is a guard that gets switched
// off. One MiB of ordinary shell with the violation at the FAR END, so this row also proves the
// walk reaches the tail rather than bailing out early — a deadline test on a command Decide was
// free to ignore would pass at any speed.
//
// NEWLINE-SEPARATED, not `&&`-joined, and the difference is a measurement rather than a taste:
// `&&` nests in the AST, and the parser gives up past 10000 levels (see
// TestDeepNestingAllowsWithANotice), so a 1 MiB `&&` chain measures the fail-open path and not
// the work this row is about. Separated by newlines the same 1 MiB yields ~150k invocations, all
// of them scanned. MEASURED, five consecutive calls timed around Decide alone on this exact
// input: 103, 103, 113, 122, 124 ms. The row's own wall clock reads 0.13-0.16s because it also
// builds the 1 MiB string. So the 2s deadline is ~16x headroom, not a coin flip.
//
// The deadline is enforced in a goroutine rather than by timing afterwards, so a Decide that
// never returns fails this test instead of hanging the package.
func TestOneMiBCommandIsBounded(t *testing.T) {
	const oneMiB = 1 << 20
	filler := "echo x\n"
	command := strings.Repeat(filler, oneMiB/len(filler)+1) + gitCmd + " push --force origin main"
	if len(command) < oneMiB {
		t.Fatalf("the test input is %d bytes, which is under the 1 MiB this row is about", len(command))
	}

	type answer struct {
		reason string
		deny   bool
		notice string
	}
	done := make(chan answer, 1)
	go func() {
		reason, deny, notice := Decide(command, testStd)
		done <- answer{reason, deny, notice}
	}()

	select {
	case got := <-done:
		if !got.deny {
			t.Fatalf("1 MiB command: want deny on the trailing force-push, got allow (notice %q)", got.notice)
		}
		if !strings.Contains(got.reason, forceRule) {
			t.Fatalf("1 MiB command: want the force-push rule, got %q", got.reason)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Decide did not answer a 1 MiB command within 2s")
	}
}

// A DISCLOSED UNDER-DENY, pinned here so it is a known property rather than a surprise.
//
// mvdan.cc/sh refuses to parse past 10000 levels of nesting (syntax/parser.go:654, maxNesting, a
// constant with no parser option to raise it), and `&&`, `||` and `|` all nest one level per
// link. So a chain of more than 10000 of them is unparseable, and Decide fails open with a
// notice. Measured, both sides, at 10001 links:
//
//	hooks/guard-bash.sh   deny   (its scan is per-segment and has no depth at all)
//	Decide                allow + notice
//
// That is a bypass a crafted command can reach — ~100 KB of `echo x && ` padding switches the
// Bash guard off for the force-push at the end. It is NOT silent: the notice says the guard is
// off for this call, which is the whole reason fail-open carries one. Not closed here because the
// fix is in Parse rather than in this file and would change its contract (RecoverErrors would
// hand back a partial AST, i.e. deciding on text the shell would not have run); on Task 14's
// ledger. No row of tests/hooks/guard-bash.test.sh has this shape, which is a measurement and not
// an impression: logging every command string the suite feeds the hook (hookcase.sh's
// HOOKCASE_LOG_FILE, NUL-separated) gives 346 records whose longest is 95 bytes.
//
// The deep-paren row is the same limit reached by a different route, and it checks that the
// notice is not specific to the operator chain.
func TestDeepNestingAllowsWithANotice(t *testing.T) {
	for _, command := range []string{
		strings.Repeat("echo x && ", 10001) + gitCmd + " push --force origin main",
		strings.Repeat("echo x | ", 10001) + gitCmd + " push --force origin main",
	} {
		reason, deny, notice := Decide(command, testStd)
		if deny {
			t.Fatalf("%d-byte nested command: the measurement says this ALLOWS; it denied with %q "+
				"— if the parser's limit changed, re-measure and rewrite this row", len(command), reason)
		}
		if notice == "" {
			t.Fatalf("%d-byte nested command: fail open is not fall silent, got no notice", len(command))
		}
	}
}
