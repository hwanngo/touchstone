// This test lives INSIDE package guardbash, unlike parse_test.go and gitflags_test.go, because
// checkGit is unexported: Task 10's Decide is its only production caller and the plan keeps it
// that way, so there is no exported surface to test through.
package guardbash

import (
	"strings"
	"testing"
)

// gitCmd and commitSub are assembled from fragments for the same reason
// tests/hooks/guard-bash.test.sh assembles its own `G` and `C`: so this file does not itself
// carry the literal command strings the live guard is in the business of denying.
var (
	gitCmd    = "g" + "it"
	commitSub = "c" + "ommit"
)

// testStd is the standards location checkGit interpolates; the real value comes from
// stdpath.Resolve. Every deny assertion checks the reason routes through it, so a message built
// against a hard-coded `standards/…` would fail here rather than at review time.
const testStd = "resolved-standards"

// The five deny messages differ only in their middle clause, and which one fired is the only
// thing visible from outside. These are the fingerprints the tests assert on; the full strings
// are carried verbatim from hooks/guard-bash.sh and reviewed by eye, not frozen here.
//
// Asserting the fingerprint and not merely `deny` is what stops a rule from passing a row for
// the wrong reason — the defect class the bash guard hit repeatedly, where an ordinary commit
// was blocked AND told it had used a flag it never used.
const (
	envRule       = "disable git hooks via the environment"
	hooksPathRule = "pointing core.hooksPath elsewhere"
	noVerifyRule  = "bypass git hooks with --no-verify"
	shortNRule    = "bypass git hooks with -n"
	forceRule     = "never a bare --force/-f or a +refspec"
)

// firstDeny runs checkGit over every invocation of command and returns the first deny, which is
// exactly what Task 10's Decide does with this rule.
//
// It FAILS on a command that yields no invocations at all. That is a non-vacuity guard for the
// allow rows below: "no invocations" and "every rule skipped" are indistinguishable from the
// outside, and an allow row that silently stopped exercising the rule would keep passing.
func firstDeny(t *testing.T, command string) (string, bool) {
	t.Helper()
	invocations, err := Parse(command)
	if err != nil {
		t.Fatalf("Parse(%q): %v", command, err)
	}
	if len(invocations) == 0 {
		t.Fatalf("Parse(%q): no invocations, so no rule could have run", command)
	}
	for _, invocation := range invocations {
		if reason, deny := checkGit(invocation, testStd); deny {
			return reason, true
		}
	}

	return "", false
}

// mustDeny asserts command is denied, by the rule whose message contains want, with a reason
// that routes to the resolved standards path.
func mustDeny(t *testing.T, want, command string) {
	t.Helper()
	reason, deny := firstDeny(t, command)
	if !deny {
		t.Fatalf("%q: want deny, got allow", command)
	}
	if !strings.Contains(reason, want) {
		t.Fatalf("%q: want the rule matching %q, got %q", command, want, reason)
	}
	if !strings.Contains(reason, testStd+"/practices/collaboration.md") {
		t.Fatalf("%q: reason does not route to the resolved standards path: %q", command, reason)
	}
}

func mustAllow(t *testing.T, command string) {
	t.Helper()
	if reason, deny := firstDeny(t, command); deny {
		t.Fatalf("%q: want allow, got deny: %q", command, reason)
	}
}

// --- hook bypass: --no-verify ---

// `--no-veri` and `--no-verif` are ambiguous-looking but unique abbreviations of `--no-verify`,
// which git's parse-options accepts, so they really do skip hooks. `merge` is in the rule's
// subcommand set because `git merge --no-verify` skips the pre-merge and commit-msg hooks.
func TestNoVerifyDenies(t *testing.T) {
	for _, command := range []string{
		gitCmd + " " + commitSub + " --no-verify -m x",
		gitCmd + " " + commitSub + " --no-veri -m x",
		gitCmd + " " + commitSub + " --no-verif -m x",
		gitCmd + " push --no-verify origin main",
		gitCmd + " merge --no-verify topic",
		gitCmd + " merge --no-ver topic",
	} {
		mustDeny(t, noVerifyRule, command)
	}

	// `--` ENDS THE VALUE AS WELL AS THE FLAGS, and this row is the only thing in either suite
	// that pins it. `git commit -m -- --no-verify` commits with an EMPTY message and treats
	// `--no-verify` as a pathspec, so no hook is skipped and the bash hook allows it (measured).
	// subcommandArgv therefore refuses to swallow a `--` as a flag's value; drop that one guard
	// and this denies, with nothing in the 346-row suite flipping to say so.
	mustAllow(t, gitCmd+" "+commitSub+" -m -- --no-verify")
}

// Two carve-outs, both of them real git options with nothing to do with hooks, and both of them
// past false positives of this very rule (GB-181 and GB-191 in the bash suite).
//
// `--no-verbose` is parse-options auto-negation of `-v/--verbose`; `--no-verb` is the shortest
// prefix that belongs to it and not to `--no-verify`. `--no-verify-signatures` negates
// `--verify-signatures` on `git merge`/`git pull`, and every `--no-verify-` spelling is either
// that option or a unique prefix of it — none can reach git's own shorter `--no-verify`.
//
// PINNED BY TestNoVerifyDenies: these rows share the `--no-ver` prefix with the denied
// spellings, so a rule that dropped the matcher entirely would pass here and fail there, and a
// rule that dropped the carve-outs fails here. The trailing `-` row is the boundary: one byte
// shorter is `--no-verify`, which denies.
func TestNoVerbosePrefixAllows(t *testing.T) {
	for _, command := range []string{
		gitCmd + " push --no-verbose origin main",
		gitCmd + " push --no-verbos origin main",
		gitCmd + " push --no-verb origin main",
		gitCmd + " merge --no-verify-signatures topic",
		gitCmd + " merge --no-verify-s topic",
		gitCmd + " merge --no-verify- topic",
		gitCmd + " merge --verify-signatures topic",
	} {
		mustAllow(t, command)
	}
}

// --- hook bypass: -n on commit ---

// `-n` is `--no-verify` on `git commit`, and it travels inside a cluster: a rule comparing whole
// tokens missed the `-n` in `-nq` entirely.
func TestShortNClusterDenies(t *testing.T) {
	for _, command := range []string{
		gitCmd + " " + commitSub + " -n -m x",
		gitCmd + " " + commitSub + " -nq -m x",
		gitCmd + " " + commitSub + " -nope -m x",
	} {
		mustDeny(t, shortNRule, command)
	}

	// `-n` is `--no-stat` on merge and `--dry-run` on push: neither skips a hook, and the rule
	// runs for `commit` only. PINNED by the rows above — the same tokens deny on commit.
	mustAllow(t, gitCmd+" merge -n feature")
	mustAllow(t, gitCmd+" push -n origin main")

	// A VALUE is not a flag. `-mnote` is `-m note` (the attached form, handled inside
	// ClusterHas) and `-m -nope` is the separate-word form, handled by the argv filter here.
	// PINNED: `-nope` as a flag denies three lines up, so dropping the filter flips this row.
	mustAllow(t, gitCmd+" "+commitSub+" -mnote")
	mustAllow(t, gitCmd+" "+commitSub+" -m -nope")
}

// --- hook bypass: core.hooksPath via git's own options ---

// Three spellings of one bypass, plus the case fold: git config key names are case-insensitive,
// so `core.hookspath` is the same key (GB-040/041/042/043 in the bash suite).
func TestHooksPathViaDashCDenies(t *testing.T) {
	for _, command := range []string{
		gitCmd + " -c core.hooksPath=/dev/null " + commitSub + " -m x",
		gitCmd + " -c core.hookspath=/dev/null " + commitSub + " -m x",
		gitCmd + " -ccore.hooksPath=/dev/null " + commitSub + " -m x",
		gitCmd + " -ccore.hookspath=/dev/null " + commitSub + " -m x",
		gitCmd + " -c Core.HooksPath=/dev/null push origin main",
		gitCmd + " -c CORE.HOOKSPATH=/x " + commitSub + " -m y",
		gitCmd + " --config-env=core.hooksPath=HP " + commitSub + " -m x",
	} {
		mustDeny(t, hooksPathRule, command)
	}

	// Another config key through the same options is ordinary. PINNED by the rows above: the
	// commands differ only in the key, so a rule that denied on `-c` at all fails here.
	mustAllow(t, gitCmd+" -c user.name=Ada "+commitSub+" -m x")
	mustAllow(t, gitCmd+" --config-env=user.name=UN "+commitSub+" -m x")

	// `-C <path>` consumes the next word, and `-c` without one must not read past the end.
	// PINNED: without the -C skip the search for the subcommand would stop at `/tmp` and no
	// rule would fire, so this row would flip to allow.
	mustDeny(t, forceRule, gitCmd+" -C /tmp push --force origin main")
	mustAllow(t, gitCmd+" -c")
}

// `git config core.hooksPath <path>` PERSISTS the bypass in the repo config — strictly more
// durable than the `-c` form (GB-045/046).
func TestGitConfigSetHooksPathDenies(t *testing.T) {
	for _, command := range []string{
		gitCmd + " config core.hooksPath /dev/null",
		gitCmd + " config --local core.hooksPath /dev/null",
		gitCmd + " config --global core.hookspath /dev/null",
		gitCmd + " config core.hooksPath=/dev/null",
	} {
		mustDeny(t, hooksPathRule, command)
	}

	// Only a SET denies. `--get`/`--list` are reads and `--unset` RE-ENABLES hooks, so denying
	// either would block the fix rather than the bypass.
	//
	// EVERY one of the fifteen read flags is listed, and every row carries BOTH the key and a
	// value — so the read flag is the only thing allowing it. Spelled without a value these rows
	// allow for the wrong reason (no value to set), which is a row that would keep passing with
	// the read flag deleted. Each allows on the live hook as written (measured).
	for _, flag := range []string{
		"--get", "--get-all", "--get-regexp", "--get-urlmatch", "--get-color",
		"--get-colorbool", "--list", "-l", "--unset", "--unset-all", "--name-only",
		"--remove-section", "--rename-section", "--edit", "-e",
	} {
		mustAllow(t, gitCmd+" config "+flag+" core.hooksPath /dev/null")
	}

	// A bare key with no value is a read too, and a different key is nobody's business.
	// PINNED by the deny rows above, which name the same key and add a value.
	mustAllow(t, gitCmd+" config core.hooksPath")
	mustAllow(t, gitCmd+" config user.name Ada")
	mustAllow(t, gitCmd+" config -l")
}

// --- hook bypass: the environment ---

// The bypass lives in TWO shapes. A leading `HUSKY=0` is an Assign and never reaches argv, but
// put `env` in front and the same text becomes an ordinary argv WORD — because `env` is the
// program that sets it. Both deny in hooks/guard-bash.sh (measured), so both are asserted on
// every row here: a rule scanning Assigns alone catches half the bypass.
func TestEnvPrefixDenies(t *testing.T) {
	for _, assignment := range []string{
		"HUSKY=0",
		"HUSKY_SKIP_HOOKS=1",
		"SKIP=lint",
		"SKIP=",
		"PRE_COMMIT_ALLOW_NO_CONFIG=1",
	} {
		mustDeny(t, envRule, assignment+" "+gitCmd+" "+commitSub+" -m x")
		mustDeny(t, envRule, "env "+assignment+" "+gitCmd+" "+commitSub+" -m x")
	}

	// GIT_CONFIG_KEY_n is `-c core.hooksPath=` spelled through the environment, and it denies
	// with the hooksPath message rather than the environment one. The VALUE is what tells it
	// apart from an ordinary config key, so both halves are asserted.
	const keys = "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="
	mustDeny(t, hooksPathRule, keys+"core.hooksPath "+gitCmd+" "+commitSub+" -m x")
	mustDeny(t, hooksPathRule, "env "+keys+"core.hooksPath "+gitCmd+" "+commitSub+" -m x")
	mustAllow(t, keys+"user.name "+gitCmd+" "+commitSub+" -m x")

	// The INDEX is part of the bash's pattern (`GIT_CONFIG_KEY_[0-9]*=*`), so a name with no
	// digit after the prefix is an ordinary assignment and allows (measured, both shapes).
	// Denying it would only ever add a deny, but an unplanned divergence — even a safe one — is
	// noise in the differential signal the bash suite exists to provide.
	mustAllow(t, "GIT_CONFIG_KEY_X=core.hooksPath "+gitCmd+" "+commitSub+" -m x")
	mustAllow(t, "env GIT_CONFIG_KEY_X=core.hooksPath "+gitCmd+" "+commitSub+" -m x")

	// An APPEND is not a bypass: `HUSKY+=0` matches neither `HUSKY=0` nor `HUSKY=*` in
	// hooks/guard-bash.sh, and both shapes allow there (measured). PINNED by the deny rows
	// above, which differ from these by one `+`.
	mustAllow(t, "HUSKY+=0 "+gitCmd+" "+commitSub+" -m x")
	mustAllow(t, "env HUSKY+=0 "+gitCmd+" "+commitSub+" -m x")
	mustAllow(t, "SKIP+=lint "+gitCmd+" "+commitSub+" -m x")

	// `GIT_CONFIG_KEY_0+=` is the EXCEPTION, and deliberately so: the bash pattern is
	// `GIT_CONFIG_KEY_[0-9]*=*`, whose `*` swallows the `+`, so the append form matches and
	// DENIES (measured, both shapes). Skipping appends wholesale would lose that.
	mustDeny(t, hooksPathRule, "GIT_CONFIG_KEY_0+=core.hooksPath "+gitCmd+" "+commitSub+" -m x")
	mustDeny(t, hooksPathRule, "env GIT_CONFIG_KEY_0+=core.hooksPath "+gitCmd+" "+commitSub+" -m x")

	// `HUSKY=0` is matched EXACTLY, not as `HUSKY=*`: only the value `0` disables husky.
	// PINNED by the `HUSKY=0` deny row above.
	mustAllow(t, "HUSKY=1 "+gitCmd+" "+commitSub+" -m x")
	mustAllow(t, "HUSKY=0extra "+gitCmd+" "+commitSub+" -m x")

	// The environment arms fire for commit/push/merge only; `config` reads its own flag set.
	// PINNED by the `HUSKY=0 … commit` deny row.
	mustAllow(t, "HUSKY=0 "+gitCmd+" config -l")

	// The bypass var in front of a command that is not git is nobody's business — this is a row
	// of the bash suite (measured allow there too). It is pinned by CONSTRUCTION rather than by
	// assertion: no mutation of rules_git.go can deny it, because the subcommand gate makes any
	// non-git command word unreachable. Carried for parity with the suite, not as a pin.
	mustAllow(t, "HUSKY_SKIP_HOOKS=1 npm test")
}

// --- unleased force-push ---

func TestForcePushDenies(t *testing.T) {
	for _, command := range []string{
		gitCmd + " push --force origin main",
		gitCmd + " push -f origin main",
		gitCmd + " push -ufqv origin main",
		gitCmd + " push -fqqqqqq origin main",
		gitCmd + " push origin +main:main",
		// `d` (--delete) and `o` (--push-option) are in ShortPush precisely so a cluster
		// containing them is still recognised as a cluster; omitting a letter HIDES the `f`
		// sitting next to it.
		gitCmd + " push -fd origin topic",
		gitCmd + " push -df origin topic",
	} {
		mustDeny(t, forceRule, command)
	}

	// PRESERVED PARITY, KNOWN HOLE — not an oversight. ShortPush carries the digits `4` and `6`
	// for `git push -4`/`-6`, but ClusterHas treats a token as a cluster only when EVERY
	// character after the dash is a letter, so `-f4`, `-4f` and `-f6` are not clusters and this
	// rule never sees their `f`. All three ALLOW on the live bash hook while `-f` denies
	// (measured); phase 1's exit criterion is parity, so closing the hole here would manufacture
	// a differential flip at Task 14 that is not a port bug.
	// PINNED by the `-f` deny row above: these differ from it by one trailing digit.
	for _, command := range []string{
		gitCmd + " push -f4 origin main",
		gitCmd + " push -4f origin main",
		gitCmd + " push -f6 origin main",
	} {
		mustAllow(t, command)
	}

	// Those same letters alone are not force-pushes, and `-o` takes its value attached, so
	// `-of` is push-option `f`. PINNED by the cluster deny rows above.
	mustAllow(t, gitCmd+" push -d origin topic")
	mustAllow(t, gitCmd+" push -of origin main")
	mustAllow(t, gitCmd+" push origin main")

	// A VALUE is not a flag: `git push -o --force` sets a push-option string and force-pushes
	// nothing. PINNED by `git push --force origin main`, which denies.
	mustAllow(t, gitCmd+" push -o --force origin main")
	mustDeny(t, forceRule, gitCmd+" push -o ci.skip --force origin main")

	// Everything after a literal `--` is a pathspec, not a flag. PINNED the same way.
	mustAllow(t, gitCmd+" push -- --force origin main")

	// The force flag on another subcommand is not this rule's business, and `+refspec` is only
	// a force on push. PINNED by the push rows above.
	mustAllow(t, gitCmd+" fetch --force origin main")
	mustAllow(t, gitCmd+" "+commitSub+" --force -m x")
}

// A LEASE BEATS A FORCE, and the order is not first-match: hooks/guard-bash.sh collects both
// flags over the whole argv and only then compares, so `--force --force-with-lease` allows
// whichever came first (measured, both orders). A port that denied on the first `--force` it saw
// would break that.
//
// PINNED by TestForcePushDenies: `git push --force origin main` denies, so a rule that stopped
// setting `force` at all would fail there, and these rows differ from it only by the lease flag.
func TestForceWithLeaseAllows(t *testing.T) {
	for _, command := range []string{
		gitCmd + " push --force-with-lease origin main",
		gitCmd + " push --force-with-lease=main origin main",
		gitCmd + " push --force --force-with-lease origin main",
		gitCmd + " push --force-with-lease --force origin main",
		gitCmd + " push --force-with-lease=main --force origin main",
		gitCmd + " push -f --force-with-lease origin main",
	} {
		mustAllow(t, command)
	}

	// A lease in ONE invocation grants nothing to another. checkGit judges one invocation, and
	// precedence is within it — this row is two commands, and the second is an unleased force.
	mustDeny(t, forceRule, gitCmd+" push --force-with-lease origin a; "+gitCmd+" push --force origin b")
}

// ONLY --force-with-lease grants a lease. git-push(1) documents --force-if-includes as an
// ancillary option TO --force-with-lease, and --force explicitly disables the lease checks — so
// `--force --force-if-includes` is a full unleased force push the guard once read as leased
// (GB-055).
func TestForceIfIncludesWithForceDenies(t *testing.T) {
	mustDeny(t, forceRule, gitCmd+" push --force --force-if-includes origin main")
	mustDeny(t, forceRule, gitCmd+" push --force-if-includes --force origin main")

	// On its own it is a no-op and never sets force. PINNED by the two rows above.
	mustAllow(t, gitCmd+" push --force-if-includes origin main")
	mustAllow(t, gitCmd+" push --force-with-lease --force-if-includes origin main")
}

// --- reaching the git binary ---

// An arbitrary leading word is NEVER consumed, so `echo git push --force` — which prints text
// and pushes nothing — stays allowed. This is the row that stops the wrapper loop below from
// being written as "skip anything that is not git".
//
// PINNED by TestForcePushDenies: strip the leading word from any of these and it denies.
func TestEchoPrefixAllows(t *testing.T) {
	for _, command := range []string{
		"echo " + gitCmd + " push --force origin main",
		"echo sudo " + gitCmd + " push --force origin main",
		"echo /usr/bin/" + gitCmd + " push --force origin main",
		"sudo -u deploy echo " + gitCmd + " push --force origin main",
		// A wrapper's own operand is not a command word either: the force-push here is one
		// quoted argv word of `bash`, not a command this guard parses.
		"timeout 60 bash -c \"" + gitCmd + " push --force origin main\"",
		// Neither `mygit` nor `git-foo` is the git binary.
		"my" + gitCmd + " push --force origin main",
		gitCmd + "-foo push --force origin main",
	} {
		mustAllow(t, command)
	}
}

// A wrapper in the fixed set is consumed TOGETHER WITH ITS LEADING OPTIONS: one standard option
// (`sudo -u deploy`, `env -i`, `timeout 60`, `nice -n 10`) used to leave a `-u`/`-i` where the
// git binary was expected and end the search short of it (GB-049..054).
//
// Which short flags take a following word depends on WHICH wrapper — `sudo -p` takes a prompt
// while `command -p` takes nothing — and getting that backwards swallows the git binary itself.
func TestWrapperOptionsConsumed(t *testing.T) {
	for _, command := range []string{
		"sudo " + gitCmd + " push --force origin main",
		"sudo -u deploy " + gitCmd + " push --force origin main",
		"doas -u deploy " + gitCmd + " push --force origin main",
		"env " + gitCmd + " push --force origin main",
		"env -i " + gitCmd + " push --force origin main",
		"env -u PATH " + gitCmd + " push --force origin main",
		"command " + gitCmd + " push --force origin main",
		"command -p " + gitCmd + " push --force origin main",
		"timeout 60 " + gitCmd + " push --force origin main",
		"timeout -s KILL 60 " + gitCmd + " push --force origin main",
		"nice -n 10 " + gitCmd + " push --force origin main",
		"nohup " + gitCmd + " push --force origin main",
		"/usr/bin/sudo " + gitCmd + " push --force origin main",
		// Wrappers stack, and an assignment between them is still the environment bypass.
		"sudo -u deploy env HUSKY=0 " + gitCmd + " " + commitSub + " -m x",
	} {
		if strings.Contains(command, "HUSKY") {
			mustDeny(t, envRule, command)

			continue
		}
		mustDeny(t, forceRule, command)
	}

	// `command` is the one wrapper with NO path form in hooks/guard-bash.sh — it is a shell
	// builtin there — so `/usr/bin/command` stops the scan and allows (measured), while the bare
	// word above denies. PINNED by that row: the two differ only by the path.
	mustAllow(t, "/usr/bin/command "+gitCmd+" push --force origin main")

	// `timeout` is the ONLY wrapper whose bare operand is consumed. `nice 10 …` is `nice` run on
	// the command `10`, not nice-ness 10, so the scan stops at `10` and allows — which is what
	// the live hook does (measured). Consume a leading digit for every wrapper instead and this
	// denies.
	mustAllow(t, "nice 10 "+gitCmd+" push --force origin main")

	// `builtin`, `exec` and `eval` are shell MODIFIERS, not wrappers: they take no options of
	// their own, so the loop consumes the bare word and nothing else. Measured on the AST: these
	// three really do arrive as Args[0], whereas `if`, `!`, `while`, `for`, `case` and `time`
	// never do — syntax.Walk unwraps them into their own node types, so the git call inside
	// `if ! git push --force; then …` arrives with Args[0] == "git" already.
	for _, command := range []string{
		"builtin " + gitCmd + " push --force origin main",
		"exec " + gitCmd + " push --force origin main",
		"eval " + gitCmd + " push --force origin main",
		"if ! " + gitCmd + " push --force origin main; then echo x; fi",
		"while true; do " + gitCmd + " " + commitSub + " --no-verify; done",
		"case 1 in 1) " + gitCmd + " push --force origin main;; esac",
		"time " + gitCmd + " push --force origin main",
		// A modifier CLEARS the wrapper flag but leaves the pending duration alone, exactly as
		// the bash does (it resets `wrapper` and not `wrapper_dur`), so `timeout`'s operand is
		// still consumed across the `eval` and the binary is reached. Measured deny on the live
		// hook; reset the duration here instead and the scan stops at `60`.
		"timeout eval 60 " + gitCmd + " push --force origin main",
	} {
		if strings.Contains(command, "no-verify") {
			mustDeny(t, noVerifyRule, command)

			continue
		}
		mustDeny(t, forceRule, command)
	}

	// Redirections are the one piece of leading plumbing this port does NOT scan for: the AST
	// hands them over on the statement, so they are never argv words and the git binary is
	// already Args[0].
	//
	// WHAT THESE ROWS PROVE, AND WHAT THEY DO NOT. They prove that a redirect can no longer end
	// the hunt for the git binary, or hide a flag behind itself, in any of the five places the
	// bash guard had to step over one. Every one of them puts the redirect where NO value-taking
	// flag precedes it. They do NOT prove that dropping is_redirect lost nothing, and an earlier
	// version of this comment claimed exactly that.
	//
	// The gap is the VALUE SLOT. The bash guard's argv builder left a redirect in argv as an
	// ordinary token, so a value-taking flag ate the redirect; here the redirect is gone before
	// the rules run, so the flag eats the word AFTER it instead. Three shapes, each measured on
	// the live hook and against the real AST, and the divergence runs BOTH ways:
	//
	//	git commit -m 2>out --no-verify             bash deny, here allow   (under-deny)
	//	git push -o >out --force origin main        bash deny, here allow   (under-deny)
	//	git -c 2>out core.hooksPath=/x commit -m y  bash allow, here deny   (over-deny)
	//
	// For the first, the AST is args=[git commit -m --no-verify] with the redirect on the
	// statement, so TakesValue("commit", "-m") drops `--no-verify` as the commit message; bash
	// dropped `2>out` as the message and kept `--no-verify` a flag.
	//
	// THE CLASS IS UNREACHABLE FROM THIS FILE: Invocation.Redirects carries no position, so
	// nothing here can know a redirect once stood between a flag and its value. Closing it means
	// changing what Parse reports, not what these rules do — which is why this is disclosure
	// rather than a fixed bug. In each row the Go answer is what the shell and git actually do,
	// since the shell strips the redirect before execve. No row of the two bash suites has the
	// shape (grepped: every value-taking flag against a following redirect operator, 0 hits), so
	// the gate does not see it either way.
	for _, command := range []string{
		"2>&1 " + gitCmd + " push --force origin main",
		">out.log " + gitCmd + " push --force origin main",
		gitCmd + " 2>&1 push --force origin main",
		gitCmd + ">out push --force origin main",
		gitCmd + " push --force>out origin main",
	} {
		mustDeny(t, forceRule, command)
	}
}

// The shell resolves `/usr/bin/git` and `./bin/git` to the same binary, so requiring the command
// word to be exactly `git` was a two-character bypass.
//
// `git` or `*/git` and nothing else — which is why `mygit` and `git-foo` in TestEchoPrefixAllows
// stay allowed. Two spellings worth stating: `//git` has an empty path segment and still matches
// (`*` matches the empty string, and HasSuffix agrees), while `git/` is a trailing slash and
// matches NEITHER pattern, so it allows. Both measured against the live hook.
func TestPathQualifiedGitDenies(t *testing.T) {
	for _, command := range []string{
		"/usr/bin/" + gitCmd + " push --force origin main",
		"./bin/" + gitCmd + " push --force origin main",
		"//" + gitCmd + " push --force origin main",
		"/" + gitCmd + " push --force origin main",
	} {
		mustDeny(t, forceRule, command)
	}

	mustAllow(t, gitCmd+"/ push --force origin main")
}
