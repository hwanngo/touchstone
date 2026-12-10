package guardbash

// This file is the package's one entry point: everything else here is a part Decide composes.
// It answers the question cmd/touchstone-hook asks of the Bash guard — may this command run? —
// by parsing the command once and running each rule over each invocation.
//
// The failure mode to read it against is a SILENT ALLOW. Decide returning allow is the DEFAULT,
// not a decision: drop an invocation, swallow a rule's answer, or return before the loop and
// nothing turns red — the command simply runs. So the loop below is deliberately the dullest
// code in the package, with the two things that are easy to get wrong (what happens on a parse
// error, and in what order the rules see an invocation) stated here rather than left to the
// reader.

// unparseableNotice is said when the shell parser rejects the command.
//
// FAIL OPEN IS NOT FALL SILENT. A command Parse cannot read yields no invocations, so no rule
// ran, so the guard is off for this call — and the only alternative to allowing would be denying
// on text the shell would never have run. hooks/guard-bash.sh has no equivalent: its tokenizer
// never failed, it merely mis-segmented, which is the behaviour the AST replaced. A deliberate
// divergence, and the point of it is that a guard switched off for a command must leave a trace
// the user can see; otherwise the one case where the guard stops working is also the one case
// nobody finds out about.
//
// The parser's own error text is deliberately NOT included. It quotes the offending token, which
// puts a fragment of the user's command into a message the agent will read back and may act on,
// and the position it reports is of no use to someone who did not write the command by hand.
//
// A DISCLOSED UNDER-DENY LIVES HERE, and it is wider than "the user typed an unbalanced quote".
// mvdan.cc/sh refuses to parse past 10000 levels of nesting (syntax/parser.go:654; maxNesting is
// a constant with no parser option to raise it), and `&&`, `||` and `|` nest one level per link.
// So ~100 KB of `echo x && ` padding is an unparseable command, and the force-push after it is
// allowed here while hooks/guard-bash.sh denies it — both directions measured, at 10001 links.
// It is not closed in this file: the fix would be in Parse and would change its contract (the
// parser's RecoverErrors hands back a PARTIAL AST, i.e. deciding on text the shell would not have
// run), so it is on Task 14's ledger. Pinned by TestDeepNestingAllowsWithANotice, which also
// records that no row of tests/hooks/guard-bash.test.sh comes anywhere near the limit: logging
// every command string the suite feeds the hook gives 346 records whose longest is 95 bytes.
const unparseableNotice = "touchstone: this Bash command could not be parsed — " +
	"the Bash guard is OFF for this call"

// Decide reports whether one Bash command must be denied, with what reason, and — when the guard
// could not act at all — with what notice. std is where the standards docs live (see
// internal/stdpath); it is threaded through to the reasons rather than resolved here so a caller
// can pin the exact message.
//
// Exactly one of the three outcomes is live at a time: a deny (reason set), a silent allow (all
// zero), or a fail-open allow (notice set). notice is NOT an error return and not a fourth
// concept — a parse failure is precisely the case where the guard has nothing to say about a
// command it could not read.
//
// PRECEDENCE IS MEASURED AGAINST hooks/guard-bash.sh, NOT CHOSEN. Three payloads, fed on stdin
// as files rather than through a shell variable:
//
//	git push --force origin main > .env                  -> .env-family reason
//	cp secrets.txt .env && git push --force origin main  -> .env-family reason
//	git push --force origin main && cp secrets.txt .env  -> force-push reason
//
// So: invocations in SOURCE ORDER, and within one invocation checkSecretWrite BEFORE checkGit,
// returning the first deny. Not "collect every deny and rank them by rule", which would answer
// the third row with the .env reason.
//
// Nothing in the differential harness can referee this. tests/lib/hookcase.sh reads only
// .hookSpecificOutput.permissionDecision, so the wrong order here is a deny carrying the WRONG
// REASON and 346 green assertions — a user told to use --force-with-lease when what they did was
// write a secret. It is pinned by TestSecretWriteWinsWithinOneInvocation and
// TestEarlierInvocationWinsWhicheverRuleFires, and by nothing else in the repo.
func Decide(command string, std string) (reason string, deny bool, notice string) {
	invocations, err := Parse(command)
	if err != nil {
		return "", false, unparseableNotice
	}

	for _, invocation := range invocations {
		if reason, deny := checkSecretWrite(invocation, std); deny {
			return reason, true, ""
		}
		if reason, deny := checkGit(invocation, std); deny {
			return reason, true, ""
		}
	}

	return "", false, ""
}
