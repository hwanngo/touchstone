// This test lives INSIDE package guardbash, like rules_git_test.go and for the same reason:
// checkSecretWrite is unexported, Task 10's Decide is its only production caller, and the plan
// keeps it that way — so there is no exported surface to test through.
package guardbash

import (
	"strings"
	"testing"
)

// secretWriteRule is the fingerprint of the one deny message this rule can produce. Asserted on
// every deny row rather than merely `deny`, so a row cannot pass because some OTHER rule fired —
// and so a reason that lost its standards interpolation fails here rather than at review time.
const secretWriteRule = "don't write a .env-family file from Bash"

// firstWriteDeny runs checkSecretWrite over every invocation of command and returns the first
// deny, which is exactly what Task 10's Decide does with this rule.
//
// It FAILS on a command that yields no invocations at all. That is the non-vacuity guard for the
// allow rows below: for a DENY rule the default answer is "allow", so "no invocations" and "the
// rule ran and found nothing" are indistinguishable from the outside, and an allow row that
// silently stopped exercising the rule would keep passing forever.
func firstWriteDeny(t *testing.T, command string) (string, bool) {
	t.Helper()
	invocations, err := Parse(command)
	if err != nil {
		t.Fatalf("Parse(%q): %v", command, err)
	}
	if len(invocations) == 0 {
		t.Fatalf("Parse(%q): no invocations, so no rule could have run", command)
	}
	for _, invocation := range invocations {
		if reason, deny := checkSecretWrite(invocation, testStd); deny {
			return reason, true
		}
	}

	return "", false
}

func mustDenyWrite(t *testing.T, command string) {
	t.Helper()
	reason, deny := firstWriteDeny(t, command)
	if !deny {
		t.Fatalf("%q: want deny, got allow", command)
	}
	if !strings.Contains(reason, secretWriteRule) {
		t.Fatalf("%q: want the secret-write rule, got %q", command, reason)
	}
	if !strings.Contains(reason, testStd+"/practices/security.md") {
		t.Fatalf("%q: reason does not route to the resolved standards path: %q", command, reason)
	}
}

func mustAllowWrite(t *testing.T, command string) {
	t.Helper()
	if reason, deny := firstWriteDeny(t, command); deny {
		t.Fatalf("%q: want allow, got deny: %q", command, reason)
	}
}

// --- redirects ---

// Every operator that WRITES, each of which the bash guard had to recognize by hand (strip a
// leading `&`, then leading fd digits) and each of which it missed at some point: `&>`/`&>>`
// written apart from their target were not recognized at all, `>|` was read as a pipe, `<>` as
// "not a redirect", and the fd pattern matched a single digit so `10>` escaped. Here the AST
// reports the operator already normalized and this rule only says which ones write.
func TestRedirectToEnvDenies(t *testing.T) {
	for _, command := range []string{
		"cat > .env",
		"cat >> .env",
		"cat >| .env",
		"cat &> .env",
		"cat <> .env",
		"cat &>> .env",
		"cat 10> .env",
		"cat 10>> .env",
		"cat 1<> .env",
		"cat>.env",
		"printf 'K=v' > .env",
		"cat > frontend/.env.production",
		"cat > .envrc",
		"cat secrets.txt >|.envrc",
		"cat secrets.txt >|.env.local",
		// bash expands a redirect target, so `cat > *.env` really does write a .env file, and
		// the literal pattern is what both guards judge — the bash suite asserts it from
		// inside a directory that contains a secret-shaped file.
		"cat > *.env",
	} {
		mustDenyWrite(t, command)
	}

	// `cat >& .env` is bash's other spelling of `&> .env` — when the word after `>&` is not a
	// file descriptor, both stdout and stderr go to that FILE — and the bash suite carries it as
	// a deny row. `>&2` is the fd-dup it is usually written as, and `2` is not a secret name.
	mustDenyWrite(t, "cat >& .env")
	mustAllowWrite(t, "cat >&2")

	// RECORDED DIVERGENCE, DO NOT "FIX" THIS. `cat >&.env` — the same operator with its target
	// ATTACHED — ALLOWS on the live hook (measured) and denies here. The bash guard reads the
	// text after the last `>` and skips a target beginning with `&`, which is how it tells a
	// fd-dup from a filename; the AST has already moved that `&` into the operator, so Op is
	// `>&` and Target is `.env` for BOTH spellings and nothing here can tell them apart. Go's
	// answer is the one the shell gives — `>&.env` writes the file — so the divergence is an
	// over-deny on a shape no bash suite row has (grepped). Asserted so that a later "fix" which
	// started allowing it would turn this row red instead of silently losing `cat >& .env`.
	mustDenyWrite(t, "cat >&.env")
}

// A quoted or backslash-escaped target is not a bypass. The bash guard needed a whole second view
// of its buffer for this — the redaction pass that stops a commit message mentioning `--no-verify`
// from tripping the git rule also collapses `".env"` to a placeholder, so a parallel whitelisted
// `raw` view had to be built to recover the name. Parse flattens the word instead.
func TestQuotedRedirectTargetDenies(t *testing.T) {
	for _, command := range []string{
		`cat > ".env"`,
		`cat > '.env'`,
		`cat > '.envrc'`,
		`cat > \.env`,
		`cat >> ".env"`,
		`printf 'K=v' > "frontend/.env.production"`,
		`cat > ".e"nv`,
	} {
		mustDenyWrite(t, command)
	}

	mustAllowWrite(t, `cat > ".env.example"`)
}

// RECOGNITION IS POSITIONAL, NEVER A FLAT TOKEN SCAN. A secret-shaped filename can appear in
// ordinary prose, and a writer's NAME can appear as an argument of a command that only reads —
// `grep -l cp .env` is the bash suite's named false-positive row, and it denied for exactly that
// reason until a writer counted only at the command word. Every row here allows on the live hook.
func TestProseMentioningEnvAllows(t *testing.T) {
	for _, command := range []string{
		`echo "update .env" > notes.txt`,
		"grep TODO .env > /dev/null",
		"scp file.txt user@host:.env",
		"grep -l cp .env",
		"grep -rn tee .env",
		"echo mv .env",
		"rg --files-with-matches cp .env",
		"awk /cp/ .env",
	} {
		mustAllowWrite(t, command)
	}
}

// `${HOME}/.env` is a write to a secret file, and the bash guard let it through for a while
// because `{` and `}` were unconditional segment separators: the target landed in a segment of
// its own and the redirect lost it. The bash suite carries the fix as named regression rows
// GB-130..133.
//
// PARITY FALLS OUT HERE RATHER THAN BEING ARRANGED, which is why there is no handling for it in
// rules_write.go to read. A parameter expansion contributes NO text to a flattened word, so
// `${HOME}/.env` becomes `/.env`, whose basename is `.env`; `${HOME}/notes.txt` becomes
// `/notes.txt` and allows. The empty expansion is doing the work. Measured on the live hook:
// `${HOME}/.env`, `$HOME/.env`, `"$HOME/.env"` and `${HOME}/.envrc` all deny, `${HOME}/notes.txt`
// allows.
func TestBraceExpandedTargetDenies(t *testing.T) {
	for _, command := range []string{
		"cat secrets.txt > ${HOME}/.env",
		"cat secrets.txt > $HOME/.env",
		`cat secrets.txt > "$HOME/.env"`,
		"cat secrets.txt > ${HOME}/.envrc",
		"mv secrets.txt ${HOME}/.env",
		`echo "APP_KEY=abc" | tee ${PWD}/.env`,
		"cp secrets.txt ${PWD}/.env",
	} {
		mustDenyWrite(t, command)
	}

	// The same empty expansion on an ordinary name, which is what makes the rows above a
	// discrimination rather than a blanket deny on anything containing an expansion.
	mustAllowWrite(t, "cat secrets.txt > ${HOME}/notes.txt")
	mustAllowWrite(t, "cp secrets.txt ${PWD}/backup/")
}

// --- writers at the command word ---

// The six commands whose every non-flag argument is a write target. A trailing path component
// counts, exactly as it does for the git binary: `/bin/cp` is cp, and requiring the bare name was
// a four-character bypass (bash suite rows GB-021..023).
func TestTeeCpMvInstallRsyncLnDeny(t *testing.T) {
	for _, command := range []string{
		"tee .env",
		"tee -a .env",
		"cp secrets.txt .env",
		"mv secrets.txt .env",
		"install -m 600 secrets.txt .env",
		"rsync -a secrets.txt .env",
		"ln -sf /run/secrets/app.env .env",
		"cp /tmp/leak.env .env",
		"cp .env .env.bak",
		"/bin/cp secrets.txt .env",
		"./bin/cp secrets.txt .env",
		`echo "APP_KEY=abc" | /usr/bin/tee .env`,
		// A writer is still found after the leading words the bash guard steps over: an
		// assignment (which the AST reports on Assigns, or — behind a wrapper — as an
		// ordinary argv word), and the fixed keyword/wrapper set. Every row measured deny.
		//
		// ONE ROW PER NAME IN THE SET — all 25 — because a name with no deny row behind it can be
		// deleted silently, and the set is the whole of `commandWord`'s reach.
		//
		// Ten names arrive as a command word on their own: the seven wrappers, plus `builtin`,
		// `exec` and `eval`, which are not shell grammar. The other fifteen cannot — syntax.Walk
		// unwraps `if`, `!`, `while`, `for`, `case`, `time` and their friends into their own node
		// types — BUT BEHIND A WRAPPER THEY STAY IN ARGV, which is how they are pinned here.
		// `Parse("sudo time cp secrets.txt .env")` yields `Args == [sudo time cp secrets.txt
		// .env]` (measured against the real AST, all fifteen), and all fifteen deny on the live
		// hook. So `sudo <name> cp secrets.txt .env` pins each one, and deleting any single name
		// from the set turns exactly its own row red.
		//
		// `time cp secrets.txt .env` is kept as well, but for the DECISION and not as a pin: it
		// denies on the live hook and here, through *syntax.TimeClause — Args is already
		// `[cp secrets.txt .env]` (measured) — so deleting `time` from the set leaves that row
		// green. Its `sudo time` neighbour is the row that pins the name.
		"FOO=1 cp secrets.txt .env",
		"env FOO=1 cp secrets.txt .env",
		"sudo cp secrets.txt .env",
		"nohup cp secrets.txt .env",
		"command cp secrets.txt .env",
		"doas cp secrets.txt .env",
		"timeout cp secrets.txt .env",
		"nice cp secrets.txt .env",
		"builtin cp secrets.txt .env",
		"exec cp secrets.txt .env",
		"eval cp secrets.txt .env",
		"time cp secrets.txt .env",
		"sudo time cp secrets.txt .env",
		"sudo ! cp secrets.txt .env",
		"sudo if cp secrets.txt .env",
		"sudo then cp secrets.txt .env",
		"sudo else cp secrets.txt .env",
		"sudo elif cp secrets.txt .env",
		"sudo fi cp secrets.txt .env",
		"sudo while cp secrets.txt .env",
		"sudo until cp secrets.txt .env",
		"sudo for cp secrets.txt .env",
		"sudo do cp secrets.txt .env",
		"sudo done cp secrets.txt .env",
		"sudo case cp secrets.txt .env",
		"sudo esac cp secrets.txt .env",
		"sudo in cp secrets.txt .env",
		// The wrapper in front is not what makes those work: a second one agrees, so the fifteen
		// are pinned to their own membership and not to `sudo`'s. All three measured deny.
		"env if cp secrets.txt .env",
		"env while cp secrets.txt .env",
		"env ! cp secrets.txt .env",
		// A wrapper's OPTION is stepped over, which is the branch the four allow rows below
		// cannot pin: drop it and `sudo -n cp secrets.txt .env` starts allowing while
		// `sudo -u deploy cp secrets.txt .env` goes on allowing for the other reason. Two
		// wrappers, so the branch is not pinned to one name. Both measured deny.
		"sudo -n cp secrets.txt .env",
		"command -p cp secrets.txt .env",
	} {
		mustDenyWrite(t, command)
	}

	// The same writers on ordinary targets, plus the template allowlist: this is what makes the
	// rows above a discrimination of the TARGET and not of the command name.
	for _, command := range []string{
		"/bin/cp secrets.txt backup.txt",
		"install -d build/",
		"install -m 600 secrets.txt vault/creds",
		"rsync -a src/ dist/",
		"ln -sf ../node_modules/.bin/eslint bin/eslint",
		"cp .env.example .env.example.bak",
		"cp .env.sample .env.sample.bak",
		"tee -a .env.example",
		// The deliberate word-splits of the bash guard also performed PATHNAME expansion, so
		// `cp * backup/` denied in a directory that happened to contain a secret-shaped file.
		// Here `*` is a literal word and the answer is the same in every directory.
		"cp * backup/",
	} {
		mustAllowWrite(t, command)
	}

	// PRESERVED PARITY, DELIBERATELY UNLIKE THE GIT PATH. The bash guard's secret-write scan
	// skips a wrapper's OPTIONS but never their VALUES, so the value lands where the command word
	// is expected and the scan stops there: all four of these ALLOW on the live hook (measured),
	// while `sudo cp secrets.txt .env` above denies. checkGit's scanPrefix does consume wrapper
	// values — which is why wrapperOf is deliberately not reused here, and why `/usr/bin/sudo` is
	// not accepted as a wrapper either: the bash's keyword list has no path form.
	for _, command := range []string{
		"sudo -u deploy cp secrets.txt .env",
		"nice -n 10 cp secrets.txt .env",
		"timeout 60 cp secrets.txt .env",
		"/usr/bin/sudo cp secrets.txt .env",
	} {
		mustAllowWrite(t, command)
	}
}

// `dd` names its output with an OPERAND, not a flag, and nothing else in its argv is a target:
// `dd if=.env of=backup.txt` READS the secret and allows (measured).
func TestDdOfDenies(t *testing.T) {
	for _, command := range []string{
		"dd of=.env",
		"dd if=secrets.txt of=.env",
		"/bin/dd if=secrets.txt of=.env",
	} {
		mustDenyWrite(t, command)
	}

	mustAllowWrite(t, "dd if=/dev/zero of=disk.img")
	mustAllowWrite(t, "dd if=.env of=backup.txt")
}

// curl and wget spell the same thing four ways each, and only curl's were handled: wget's long
// form and its attached short form both allowed while the separate-word `wget -O .env` denied —
// the same operator, the same target, the same harm (bash suite row GB-192).
//
// The bare spellings must be tested BEFORE the attached ones, or `-o`/`-O` alone is read as an
// attached target of the empty string and the following word — the real target — is never
// checked.
func TestCurlWgetOutputOptionsDeny(t *testing.T) {
	for _, command := range []string{
		"curl -o .env https://example.com/secrets",
		"curl --output .env https://example.com/secrets",
		"curl --output=.env https://x/y",
		"curl -o.env https://x/y",
		"curl -O .env https://x/y",
		"wget -O .env https://x/y",
		"wget -O.env https://x/y",
		"wget --output-document .env https://x/y",
		"wget --output-document=.env https://x/y",
		"/usr/bin/curl -o .env https://x/y",
	} {
		mustDenyWrite(t, command)
	}

	for _, command := range []string{
		"curl -o out.json https://example.com/x",
		"curl -o notes.txt https://x/y",
		"curl -sSL https://example.com/x",
		"wget -O notes.txt https://x/y",
		"wget --output-document=README.md https://x/y",
		// Only the output option names a target: a bare operand is not one, however it looks
		// (measured allow).
		"curl https://x/y .env",
	} {
		mustAllowWrite(t, command)
	}

	// RECORDED DIVERGENCE, DO NOT "FIX" THIS, and it is the same class rules_git_test.go
	// discloses from the other side: a redirect sitting in a VALUE SLOT. The bash guard left the
	// redirect in argv, so `-o` ate `>out` and `.env` was never read as the target — it ALLOWS
	// (measured). Here the redirect is off argv before the rule runs, so `-o` eats the word after
	// it and this denies. Invocation.Redirects carries no position, so nothing in this file can
	// know a redirect once stood there; closing it means changing what Parse reports. Go's answer
	// is what the shell does — curl really is handed `-o .env` — and no bash suite row has the
	// shape.
	//
	// Two spellings, because the class is about the SLOT and not about one command: in the second
	// the operator is written apart from its target, so bash's `-o` eats the bare `>` and leaves
	// `.env` unread (allow), while here the whole redirect is on the statement and it is the
	// REDIRECT loop — not the fetch arm — that denies. Both measured allow on the live hook.
	for _, command := range []string{
		"curl -o >out .env https://x/y",
		"curl -o > .env",
	} {
		mustDenyWrite(t, command)
	}
}

// wget's stdout spelling. `-O-` is an attached target of `-`, which is not a filename, and a port
// that treated any `-O` as a deny would turn an ordinary download into a false denial. This row
// and TestProseMentioningEnvAllows are the two the bash suite already carries as the careless
// port's false positives.
func TestWgetStdoutAllows(t *testing.T) {
	mustAllowWrite(t, "wget -q -O- https://x/y")
	mustAllowWrite(t, "curl -o- https://x/y")
}

// In-place editing writes the file it reads, and ONLY in-place editing does: `sed s/a/b/ .env`
// prints to stdout and allows (measured).
//
// Both quirks of the two spellings are preserved. BSD sed takes a mandatory backup SUFFIX
// (`sed -i "" …`) and GNU sed takes none, so the arming test is `-i` plus anything — which also
// catches `-i.bak` and the glued `-ie`, the spelling that let `sed -ie "s/a/b/" .env` through.
// perl and ruby CLUSTER their switches (`-pi`, `-pi.bak`, `-w -i -e`), so any single-dash cluster
// containing an `i` arms the check; over-approximating there only arms it, and a secret-shaped
// name still has to follow for anything to be denied.
func TestSedInPlaceDenies(t *testing.T) {
	for _, command := range []string{
		`sed -i '' s/a/b/ .env`,
		`sed -ie "s/a/b/" .env`,
		"sed -i.bak s/a/b/ .env",
		"sed --in-place s/a/b/ .env",
		"/usr/bin/sed -i.bak s/a/b/ .env",
		`perl -pi -e "s/a/b/" .env`,
		"perl --in-place -e s/a/b/ .env",
		"ruby -pi -e s/a/b/ .env",
	} {
		mustDenyWrite(t, command)
	}

	for _, command := range []string{
		`sed -ie "s/a/b/" README.md`,
		`sed -i '' s/a/b/ notes.txt`,
		"sed s/a/b/ .env",
		"sed -n p .env",
		`perl -pi -e "s/a/b/" README.md`,
		"perl -e print .env",
		"perl -ne print .env",
	} {
		mustAllowWrite(t, command)
	}
}

// A heredoc is TWO redirects on one statement, and only one of them writes. Measured against the
// real AST: `cat <<EOF > .env` is Redirects [`<<` → `EOF`, `>` → `.env`], so the delimiter word
// arrives in exactly the same shape as a write target and a rule that read every redirect's
// target would judge `EOF` as a filename. `cat <<.env` — a heredoc whose DELIMITER is secret
// shaped — is the row that catches that, and it allows on the live hook.
//
// The heredoc BODY never reaches this rule at all: the bash guard had to detect and skip it by
// hand (and a `<<` inside `$((1<<3))` once made that skip swallow the rest of the buffer, turning
// every rule off), while the parser hands over the body as part of the redirect, never as command
// text.
func TestHeredocToEnvDenies(t *testing.T) {
	for _, command := range []string{
		"cat <<EOF > .env\nK=v\nEOF",
		"cat <<'EOF' > .env\nK=v\nEOF",
		"cat <<A <<B > .env\none\nA\ntwo\nB",
	} {
		mustDenyWrite(t, command)
	}

	for _, command := range []string{
		"cat <<EOF > docs/policy.md\nprose\nEOF",
		"cat <<A <<B > docs/p.md\none\nA\ntwo\nB",
		"cat <<.env",
		"cat <<<.env",
		// A read source is not a target, in either spelling.
		"cp secretfile < .env",
		"cat < .env",
	} {
		mustAllowWrite(t, command)
	}
}

// The template allowlist is the whole reason this rule can be lived with: `.env.example` is
// checked in and a guard that denied it would be turned off.
func TestExampleTargetAllows(t *testing.T) {
	for _, command := range []string{
		"cat > .env.example",
		"cat > .env.sample",
		"cat > README.md",
		"echo hi > /tmp/notes.txt",
		"cat &> .env.example",
		"cat secrets.txt >| notes.txt",
		"echo hi 1<> notes.txt",
		"cat > src/env.ts",
	} {
		mustAllowWrite(t, command)
	}
}

// A STATEMENT CAN CARRY REDIRECTS WITH NO COMMAND WORD, and it still truncates the file.
// `> .env`, `>.env` and `: > .env` all deny on the live hook (measured), and Parse reports the
// first two as an invocation with EMPTY Args and a populated Redirects — so the redirect loop
// must not be guarded by a command word, and `len(inv.Args) == 0` must not short-circuit the
// rule. Losing this statement is a silent allow on the shortest write there is.
func TestRedirectWithoutCommandWordDenies(t *testing.T) {
	for _, command := range []string{
		"> .env",
		">.env",
		": > .env",
		">> .env",
	} {
		mustDenyWrite(t, command)
	}

	mustAllowWrite(t, "> notes.txt")
}

// A multi-call SHELL-UTILITY dispatcher runs the writer named by its NEXT word, so
// `busybox cp secrets.txt .env` really is cp (bash suite row GB-032). It denied before only by
// accident, because a writer name ANYWHERE in the segment used to arm the check — the same defect
// that wrongly denied `grep -l cp .env`.
//
// `git` is deliberately NOT a dispatcher, though it was at first: `git mv` renames a file git
// already TRACKS, so no secret content enters the repo that was not already in it, and
// `git mv old.env new.env` was denied with a message claiming a .env-family file was being
// written from Bash. The bash suite asserts the allow as GB-150.
func TestDispatcherWriterDenies(t *testing.T) {
	for _, command := range []string{
		"busybox cp secrets.txt .env",
		"busybox mv secrets.txt .env",
		"toybox cp secrets.txt .env",
		"/bin/busybox cp secrets.txt .env",
		// A dispatcher consumes one word and re-arms, so nesting resolves to cp — measured
		// deny on the live hook, where the busybox arm sets the same flag it just cleared.
		"busybox busybox cp secrets.txt .env",
	} {
		mustDenyWrite(t, command)
	}

	for _, command := range []string{
		"busybox ls",
		"busybox cat .env",
		gitCmd + " mv a.env b.env",
		gitCmd + " mv notes.txt .env",
	} {
		mustAllowWrite(t, command)
	}
}

// ONE brace-expansion group is resolved before the target is judged, because `cp .env{,.bak}` is
// everyday shell and really does write a .env-family file (bash suite rows GB-085 and GB-101).
// Deliberately one group, no nesting and no ranges: an over-approximation would be free to invent
// a secret-shaped name the shell would never produce, and this predicate only ever ADDS denials.
//
// The UNEXPANDED token is never judged. `.env.example{,.bak}` matches `.env.*` with the brace text
// still attached but misses the `*.example.*` allowlist, so testing it as written would deny a
// template-to-backup copy — the exact false positive the allowlist exists to prevent.
func TestBraceGroupResolvesOneExpansion(t *testing.T) {
	for _, command := range []string{
		"cp .env{,.bak}",
		"cp secrets.txt {.env,}",
		`echo "APP_KEY=abc" | tee .en{v,v}`,
		"cat > .env{,.bak}",
	} {
		mustDenyWrite(t, command)
	}

	for _, command := range []string{
		"cp notes.txt {out.txt,}",
		"cp README.md{,.bak}",
		"cp .env.example{,.bak}",
		// Every alternative is empty, so the group expands to the stem alone.
		"cat > .env.example{,}",
		// NO COMMA, so the shell expands nothing and the token is judged as written: both of
		// these allow on the live hook (measured), and both would deny if the comma were not
		// required. The bash's own reason for requiring it is `${HOME}`, which cannot reach
		// this predicate with its braces intact — a parameter expansion contributes no text —
		// so a literal brace is the only way in.
		"cat > .env{x}",
		"cat > .env{}",
	} {
		mustAllowWrite(t, command)
	}

	// A QUOTED brace group is not expanded by the shell, so `cat > "{.env,}"` writes a file
	// literally named `{.env,}` — and the two guards disagree about that, along with five other
	// shapes. TestQuotedTargetDivergesBothWays carries the class and its measurements in both
	// directions, including the quoted rows that reach this arm; they are asserted there and not
	// duplicated here.
}

// DISCLOSED DIVERGENCE CLASS, NOT A CLOSURE CLAIM: a QUOTED or BACKSLASH-ESCAPED target whose
// bytes leave the bash guard's raw-view whitelist. It runs in BOTH directions, so it cannot be
// dismissed as the safe one, and it is not reachable from this file — telling a quoted word from a
// bare one needs Word.Quoted, which phase 1 does not read.
//
// hooks/guard-bash.sh:641 keeps a quoted span in the raw view as its content with every byte
// outside `[A-Za-z0-9._/-]` rewritten to `_`. That rewrite CREATES secret-shaped names:
// `.env{x}` becomes `.env_x_`, which hits the `.env_*` arm of hooks/lib/secret-paths.sh. So the
// bash denies these six writes because of its own byte mapping, not because the target is
// protected — sourcing hooks/lib/secret-paths.sh and calling the authoritative predicate directly
// says so:
//
//	is_secret_path .env{x}    -> no        is_secret_path .env      -> SECRET
//	is_secret_path '.env x'   -> no        is_secret_path .env_prod -> SECRET
//	is_secret_path .env;x     -> no        is_secret_path .env_x_   -> SECRET
//	is_secret_path .env:prod  -> no
//
// No file the policy protects becomes writable here: block-secrets.sh would allow every one of
// these names through Write/Edit too, so Go is semantically right and the bash over-denies. It is
// still an UNDER-DENY against the baseline, which is the direction that matters, and it is stated
// as such rather than filed under "the safe direction". No bash suite row is in the class (every
// write-target row was grepped: the only non-whitelist bytes in them are unquoted `{ } * |`,
// which both guards treat identically). Task 14's ledger.
func TestQuotedTargetDivergesBothWays(t *testing.T) {
	// UNDER-DENY: bash denies all six (measured on the live hook), this allows all six.
	for _, command := range []string{
		`cat > '.env{x}'`,
		`cat > ".env{x}"`,
		`cat > '.env x'`,
		`cat > '.env;x'`,
		`cat > '.env:prod'`,
		`cat > '.env(1)'`,
	} {
		mustAllowWrite(t, command)
	}

	// OVER-DENY: bash allows all six (measured), this denies all six. The same byte mapping is
	// doing it from the other side — a quoted `{`, `,` and `}` are mapped out of the bash's view,
	// so no brace group remains there to expand, while the flattened word keeps them.
	//
	// The last two are also where the bash's `$`-before-brace arm would have applied, which
	// isSecretTarget deliberately does not port: a quoted `$` reaches the predicate intact.
	for _, command := range []string{
		`cp secrets.txt '{.env,}'`,
		`cp secrets.txt "{.env,}"`,
		`tee '.en{v,v}'`,
		`cat > "{.env,}"`,
		`cat > '${a,.env}'`,
		`cat > 'x{a,.env}'`,
	} {
		mustDenyWrite(t, command)
	}

	// The ESCAPED spelling of that last pair is PARITY, and only because the arm is absent: the
	// bash's raw view rewrites the escaped `$` to `_`, which leaves its brace group intact and
	// takes the expansion branch too. Both guards deny (measured).
	mustDenyWrite(t, `cat > \${a,.env}`)
}
