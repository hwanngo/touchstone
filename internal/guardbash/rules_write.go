package guardbash

import (
	"strings"

	"github.com/hwanngo/touchstone/internal/secretpath"
)

// This file holds one deny rule: a Bash command must not write a `.env`-family file. Port of
// hooks/guard-bash.sh:208-451 — check_secret_write and the is_secret_target predicate in front of
// it — decision for decision.
//
// It exists because the policy is a POLICY, not a property of one tool: block-secrets.sh refuses
// those names through Write/Edit, and without this rule the same file is one `cat >` away, so
// switching tools would change the answer. Scope, stated precisely because the deny message once
// overclaimed it: this checks NAMES ONLY, through secretpath.IsSecret. It does not read content
// and has no private-key detection of any kind — only block-secrets.sh inspects content.
//
// The failure mode to read this file against is a SILENT ALLOW. A hole in the deny path does not
// turn a test red; it quietly lets a secret through, and the only thing that would have caught it
// is a row somebody thought to write. So each arm below is a transcription of the bash arm it
// replaces, and every place where the two differ is marked and justified rather than tidied away.
//
// RECOGNITION IS POSITIONAL, NEVER A FLAT TOKEN SCAN, and that is the half that keeps the rule
// usable rather than the half that makes it work. A write target is a redirect's target, or an
// argument of a writer recognised AT THE COMMAND WORD. Scan tokens instead and
// `echo "update .env" > notes.txt` (prose) and `grep -l cp .env` (a read whose argument happens
// to be a writer's name) both deny; the live hook allows both, and the bash suite carries each as
// a named false-positive row.
//
// The AST does three of the bash's jobs for it:
//
//   - REDIRECTS ARE NOT ARGV. The bash guard re-split glued operators (`cat>.env`), then stripped
//     a leading `&` and leading fd digits off every token to tell `10>` from a word, and had to
//     keep `>|` from being read as a pipe. Invocation.Redirects reports the operator already
//     normalized, so this file only has to say which operators WRITE.
//   - A HEREDOC BODY IS NEVER COMMAND TEXT. The bash guard detected and skipped the body by hand,
//     and a `<<` inside `$((1<<3))` once made that skip swallow the rest of the buffer — every
//     rule silently off for every following line. The parser hands the body over as part of the
//     redirect.
//   - A STATEMENT WITH NO COMMAND WORD IS STILL A WRITE. `> .env` truncates the file, and Parse
//     reports it as an invocation with empty Args and a populated Redirects — so the redirect
//     loop must not be guarded by a command word.
//
// Nothing here reads Word.Quoted or Word.Unknowable: phase 1 does not act on them. THAT COSTS A
// WHOLE DIVERGENCE CLASS, in both directions, and the file does not close it: the bash guard's
// raw view (hooks/guard-bash.sh:641) keeps a quoted or backslash-escaped span as its content with
// every byte outside `[A-Za-z0-9._/-]` rewritten to `_`, and that rewrite both CREATES
// secret-shaped names (`'.env{x}'` becomes `.env_x_`, which the `.env_*` arm of
// hooks/lib/secret-paths.sh matches, so the bash denies a write Go allows) and DESTROYS brace
// groups (`'{.env,}'` loses its braces there and keeps them here, so Go denies a write the bash
// allows). Both directions are measured, and the under-deny direction is the one that matters;
// see TestQuotedTargetDivergesBothWays, which also records that `is_secret_path` says none of the
// created names is a protected file, so no secret becomes writable either way.

// secretWriteReason is copied verbatim from hooks/guard-bash.sh:271, the `$STD` interpolation
// included — which is the std argument here. A reason's job is to route the agent to the rule it
// just broke, so the standards path must be the resolved one (see internal/stdpath), never a
// literal `standards/…`: these hooks are byte-copied into adopting repos, where the docs live in
// a vendored submodule and a hard-coded path points into thin air.
//
// Byte-exactness is NOT test-gated — the differential harness asserts only the decision — so this
// was extracted from the bash file with sed and the rendered Go string was diffed against those
// bytes, rather than retyped. The em dash is the one multi-byte character in it; both apostrophes
// are ASCII.
const secretWriteReason = "touchstone: don't write a .env-family file from Bash — " +
	"the Write guard blocks these names and switching tools doesn't change the policy " +
	"(%s/practices/security.md)."

// checkSecretWrite reports whether one invocation writes a `.env`-family file, and with what
// reason. std is where the standards docs live (see internal/stdpath).
//
// ONE invocation, deliberately: Task 10's Decide calls this once per invocation Parse returned
// and takes the first deny, so "the whole command" is not this function's problem. Precedence
// WITHIN the invocation does not arise — there is a single reason, so which target was found
// first cannot change the answer — which is why the redirects are read before argv even though
// the bash guard interleaves the two in one token scan.
func checkSecretWrite(inv Invocation, std string) (string, bool) {
	for _, redirect := range inv.Redirects {
		if writesFile(redirect.Op) && isSecretTarget(redirect.Target.Text) {
			return reason(secretWriteReason, std), true
		}
	}

	if writesSecretArg(inv.Args) {
		return reason(secretWriteReason, std), true
	}

	return "", false
}

// writesFile reports whether a redirection operator OPENS ITS TARGET FOR WRITING.
//
// All seven of these write, and the bash guard missed four of them at some point: `&>` and `&>>`
// written apart from their target were not recognized as redirections at all, `>|` (noclobber
// override) was read as a pipe, and `<>` (open read-write) was read as neither. The read
// operators are the load-bearing exclusions rather than an omission — `<`, `<&`, `<<`, `<<-` and
// `<<<` all carry a target word in the same field, and a source is not a target:
// `cp secretfile < .env` allows, and so does `cat <<.env`, whose `<<` target is a heredoc
// DELIMITER and not a filename at all.
//
// `>&` is here because bash reads `>&word` as `&>word` when word is not a file descriptor, so
// `cat >& .env` really does write the file and the bash suite carries it as a deny row. See the
// divergence recorded in TestRedirectToEnvDenies for the attached spelling.
func writesFile(op string) bool {
	switch op {
	case ">", ">>", ">|", "<>", "&>", "&>>", ">&":
		return true
	default:
		return false
	}
}

// writerKind is what an invocation's command word turned out to be, which decides how its
// ARGUMENTS are read: every non-flag argument of cp is a target, sed's are targets only once an
// in-place flag has armed it, and dd's and curl's only in one named option.
type writerKind int

const (
	// writerNone is a command word this rule has nothing to say about, which is almost all of
	// them: the invocation's arguments are then never examined.
	writerNone writerKind = iota
	// writerFile is tee/cp/mv/install/rsync/ln — every non-flag argument is a write target.
	writerFile
	// writerSed is sed, which writes only under `-i`.
	writerSed
	// writerPerl is perl/ruby, which write only under a switch cluster containing `i`.
	writerPerl
	// writerDd is dd, which names its output in the `of=` operand.
	writerDd
	// writerFetch is curl/wget, which name their output in one of eight option spellings.
	writerFetch
	// writerDispatch is a multi-call shell-utility dispatcher (busybox/toybox): the writer is
	// the NEXT word.
	writerDispatch
)

// writesSecretArg reports whether one invocation's argv writes a `.env`-family file.
//
// WRITER RECOGNITION IS POSITIONAL. A bare `cp`/`mv`/`tee` appearing as an ARGUMENT used to arm
// the check for the rest of the bash guard's segment, so `grep -l cp .env` — a read — denied. A
// writer counts at the command word and nowhere else.
func writesSecretArg(args []Word) bool {
	cursor := commandWord(args)
	if cursor >= len(args) {
		return false
	}

	writer := writerOf(args[cursor].Text)
	cursor++
	// A dispatcher consumes one word and re-arms, which is what the bash does too (it clears its
	// `subwriter` flag before testing the word, and the busybox arm sets it again), so
	// `busybox busybox cp secrets.txt .env` resolves to cp.
	for writer == writerDispatch {
		if cursor >= len(args) {
			return false
		}
		writer = writerOf(args[cursor].Text)
		cursor++
	}

	// checking is the bash's latch of the same name: once armed, every later non-flag argument is
	// a candidate target. The bash's separate `in_place` flag is not reproduced, because it is a
	// second latch for the one fact this one already records.
	checking := writer == writerFile
	awaitingTarget := false

	for ; cursor < len(args); cursor++ {
		token := args[cursor].Text

		if awaitingTarget {
			awaitingTarget = false
			if isSecretTarget(token) {
				return true
			}

			continue
		}

		switch writer {
		case writerSed:
			checking = checking || isSedInPlace(token)
		case writerPerl:
			checking = checking || isPerlInPlace(token)
		case writerDd:
			if target, isOutput := strings.CutPrefix(token, "of="); isOutput && isSecretTarget(target) {
				return true
			}

			continue
		case writerFetch:
			target, awaits := fetchOutput(token)
			if awaits {
				awaitingTarget = true

				continue
			}
			if isSecretTarget(target) {
				return true
			}

			continue
		case writerNone, writerFile, writerDispatch:
		}

		if !checking || strings.HasPrefix(token, "-") {
			continue
		}
		if isSecretTarget(token) {
			return true
		}
	}

	return false
}

// commandWord returns the index of the word that names the program to run, stepping over the
// three kinds of leading word the bash guard steps over.
//
// An ASSIGNMENT is skipped because the command word is still ahead. Parse reports a true leading
// assignment on Invocation.Assigns rather than in argv, so what reaches here is the spelling that
// stays argv: `env FOO=1 cp secrets.txt .env`, where `env` is the program that sets it. The test
// is the bash's own `*=*`, any `=` anywhere in the word.
//
// A KEYWORD OR WRAPPER from the fixed set is skipped, together with its OPTIONS but NOT their
// VALUES — and that restraint is parity, not an oversight. `sudo -u deploy cp secrets.txt .env`,
// `nice -n 10 cp secrets.txt .env` and `timeout 60 cp secrets.txt .env` all ALLOW on the live hook
// (measured), because the wrapper's value lands where the command word is expected and the scan
// stops there. checkGit's scanPrefix consumes those values; this scan must not, which is why
// wrapperOf is not reused here.
//
// EVERYTHING ELSE STOPS THE SCAN, and that is the load-bearing half: an arbitrary leading word is
// never skipped, so `echo mv .env` — which prints text and moves nothing — is left alone. An
// option is only stepped over while a keyword actually precedes it, for the same reason.
func commandWord(args []Word) int {
	cursor, afterKeyword := 0, false

	for cursor < len(args) {
		token := args[cursor].Text
		switch {
		case strings.Contains(token, "="):
		case isWriteScanKeyword(token):
			afterKeyword = true
		case afterKeyword && strings.HasPrefix(token, "-"):
		default:
			return cursor
		}
		cursor++
	}

	return cursor
}

// isWriteScanKeyword reports whether token is one of the shell keywords, modifiers and command
// wrappers that can stand in front of the command word without being it.
//
// The set is the bash guard's own flat list, which is exactly isShellModifier's 18 names plus
// these 7. Spelled this way rather than through wrapperOf for two reasons, both measured:
// wrapperOf accepts a PATH FORM and this list does not (`/usr/bin/sudo cp secrets.txt .env`
// allows on the live hook, while `sudo cp secrets.txt .env` denies), and a wrapper there carries
// which of its options take a value, which commandWord must not consume.
func isWriteScanKeyword(token string) bool {
	switch token {
	case "command", "nohup", "sudo", "doas", "env", "timeout", "nice":
		return true
	default:
		return isShellModifier(token)
	}
}

// writerOf classifies a command word as a writer this rule knows how to read.
//
// A trailing path component counts, exactly as it does for the git binary: `/bin/cp` is cp, and
// requiring the bare name was a four-character bypass. Still deliberately narrow — `mycp` and
// `cp-foo` match nothing, and a trailing slash (`cp/`) matches nothing either, which is the same
// answer the bash's `*/cp` glob gives.
//
// `git` is deliberately NOT a dispatcher, though it was at first. `git mv` is not cp: it renames a
// file git already TRACKS, so no secret content enters the repo that was not already in it, and
// `git mv old.env new.env` was denied with a message claiming a .env-family file was being written
// from Bash. It is not. The rule that motivated examining git-led commands at all is the REDIRECT
// rule above — `git status > .env` and `git config -l > .env`, a plausible credential dump — and
// that path never ran through here.
func writerOf(token string) writerKind {
	name := token
	if slash := strings.LastIndexByte(token, '/'); slash >= 0 {
		name = token[slash+1:]
	}

	switch name {
	case "tee", "cp", "mv", "install", "rsync", "ln":
		return writerFile
	case "sed":
		return writerSed
	case "perl", "ruby":
		return writerPerl
	case "dd":
		return writerDd
	case "curl", "wget":
		return writerFetch
	case "busybox", "toybox":
		return writerDispatch
	default:
		return writerNone
	}
}

// isSedInPlace reports whether a sed argument turns on in-place editing, which is the only mode in
// which sed writes the file it reads.
//
// BSD sed takes a MANDATORY backup suffix (`sed -i "" s/a/b/ f`) and GNU sed takes none, so the
// short test is `-i` plus anything: that is one arm for both platforms, and it is also what
// catches `-i.bak` and the glued `-ie` — the spelling that let `sed -ie "s/a/b/" .env` through.
// `--in-place` cannot be reached by that arm, since its second character is a dash.
func isSedInPlace(token string) bool {
	return strings.HasPrefix(token, "-i") ||
		token == "--in-place" ||
		strings.HasPrefix(token, "--in-place=")
}

// isPerlInPlace reports whether a perl or ruby argument turns on in-place editing.
//
// Both CLUSTER their switches (`-pi`, `-pi.bak`, `-w -i -e`), so any single-dash cluster
// containing an `i` counts. Over-approximating here only ARMS the check; a secret-shaped filename
// still has to follow for anything to be denied. A long option is excluded from that test, or
// `--include` would arm it.
func isPerlInPlace(token string) bool {
	switch {
	case token == "--in-place", strings.HasPrefix(token, "--in-place="):
		return true
	case strings.HasPrefix(token, "--"):
		return false
	default:
		return strings.HasPrefix(token, "-") && strings.Contains(token[1:], "i")
	}
}

// fetchOutput reads one curl or wget argument as its output option: the target it names, and
// whether the target is instead the NEXT word.
//
// curl and wget spell the same thing four ways each, and only curl's were handled: wget's long
// form (`--output-document=.env`) and its attached short form (`-O.env`) both allowed while the
// separate-word `wget -O .env` denied. Same operator, same target, same harm.
//
// The bare spellings are tested FIRST, in the bash's own order: reached by the attached arms
// instead, `-o` alone would be read as an attached target of the empty string and the following
// word — the real target — would never be checked. `-o` and `-O` stay distinct options throughout,
// since `-O-` is wget's spelling of "write to stdout" and `-` is not a filename.
func fetchOutput(token string) (target string, awaits bool) {
	switch token {
	case "-o", "-O", "--output", "--output-document":
		return "", true
	}

	for _, option := range []string{"--output=", "--output-document=", "-o", "-O"} {
		if value, ok := strings.CutPrefix(token, option); ok {
			return value, false
		}
	}

	return "", false
}

// isSecretTarget is secretpath.IsSecret, plus ONE brace-expansion group resolved.
//
// `cp .env{,.bak}` and `cp secrets.txt {.env,}` really do write a .env-family file, and
// `cp file{,.bak}` is everyday shell rather than an exotic construct — the bash suite carries both
// as named bypass rows (GB-085, GB-101). The braces survive into the flattened word because
// mvdan.cc/sh does not expand them (syntax.SplitBraces is a separate, deliberate step), so
// `.env{,.bak}` arrives with its brace text attached and IsSecret alone answers no.
//
// Deliberately one group, no nesting and no ranges: an over-approximation would be free to invent
// a secret-shaped name the shell would never produce, and this predicate only ever ADDS denials.
//
// THE BASH'S `$`-BEFORE-BRACE ARM IS NOT PORTED, and that is parity for one spelling and a
// DIVERGENCE for another — not the closure an earlier version of this comment claimed. There the
// arm distinguishes `${HOME}` from a real brace group. Here a parameter expansion contributes no
// text at all, so `${HOME}/.env` arrives with no braces and the arm would never fire on it; a `$`
// reaches this function only as a LITERAL, in two spellings that do not agree:
//
//	cat > \${a,.env}    bash deny,  here deny    parity, and only because the arm is absent:
//	                                             the raw view rewrites the escaped `$` to `_`,
//	                                             which leaves the group intact there too
//	cat > '${a,.env}'   bash allow, here deny    over-deny: a QUOTED `$` reaches this predicate
//	                                             intact, while the raw view maps the whole group
//	                                             out of existence
//
// Both measured on the live hook. The second belongs to the quoted-word class disclosed in the
// file comment above and in TestQuotedTargetDivergesBothWays; porting the arm would not close it,
// it would only move which half diverges.
func isSecretTarget(target string) bool {
	group, pre, post, expands := braceGroup(target)
	if !expands {
		return secretpath.IsSecret(target)
	}

	// The UNEXPANDED token is never judged. `.env.example{,.bak}` matches `.env.*` with the brace
	// text still attached but misses the `*.example.*` allowlist, so testing it as written would
	// deny a template-to-backup copy — the exact false positive the allowlist exists to prevent.
	// Only what the shell would actually produce is judged, and an EMPTY alternative is the whole
	// point of the `{,.bak}` idiom, so `pre+post` is tested on its own.
	if secretpath.IsSecret(pre + post) {
		return true
	}
	for _, alternative := range strings.Split(group, ",") {
		if alternative == "" {
			continue
		}
		if secretpath.IsSecret(pre + alternative + post) {
			return true
		}
	}

	return false
}

// braceGroup splits a target around its first brace-expansion group, and reports whether it has
// one at all.
//
// A group only expands when it contains a COMMA, which is the bash's `*{*,*}*` glob: a `{`, then a
// `,` after it, then a `}` after that. The three pieces are cut exactly where the bash cuts them —
// pre is everything before the FIRST `{`, post is everything after the FIRST `}` in the whole
// string, and the group is what lies between the first `{` and the first `}` that follows it. Those
// two closing braces are the same one in every ordinary target; keeping them separate is what makes
// this a transcription rather than a reconstruction.
func braceGroup(target string) (group, pre, post string, expands bool) {
	open := strings.IndexByte(target, '{')
	if open < 0 {
		return "", "", "", false
	}
	comma := strings.IndexByte(target[open:], ',')
	if comma < 0 || !strings.Contains(target[open+comma:], "}") {
		return "", "", "", false
	}

	// The `}` found above lies after the comma, which lies after the `{`, so this cannot be -1.
	closing := open + strings.IndexByte(target[open:], '}')

	return target[open+1 : closing], target[:open], target[strings.IndexByte(target, '}')+1:], true
}
