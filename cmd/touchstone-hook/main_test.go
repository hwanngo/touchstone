package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// The deny envelope Claude Code reads, compared as a literal below. Field names and nesting are
// an external contract with another program: a renamed or re-nested key turns every deny into a
// decision Claude Code does not recognise, which reads as allow. An assertion on a decoded
// struct would not catch that, because it would be decoding the same renamed shape.
const denyEnvelope = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny",` +
	`"permissionDecisionReason":"touchstone: don't write a real .env/secret file — commit only ` +
	`*.example templates (standards/practices/security.md)."}}` + "\n"

// The deny envelope for the Bash guard, compared as a literal for the same reason: this
// subcommand carries a different reason through the same contract, and only a literal catches a
// shape that stopped being the one Claude Code recognises.
const bashDenyEnvelope = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny",` +
	`"permissionDecisionReason":"touchstone: use 'git push --force-with-lease', never a bare ` +
	`--force/-f or a +refspec (standards/practices/collaboration.md)."}}` + "\n"

// guard runs the block-secrets guard over one payload with a pinned standards location.
func guard(payload string) string {
	var out bytes.Buffer
	blockSecrets(strings.NewReader(payload), &out, "standards")
	return out.String()
}

// bashGuard runs the Bash guard over one payload with the same pinned standards location, so the
// envelope below is a fixed string rather than a function of where the test binary lives.
func bashGuard(payload string) string {
	var out bytes.Buffer
	guardBash(strings.NewReader(payload), &out, "standards")
	return out.String()
}

// bashPayload wraps one Bash command in the payload shape Claude Code sends.
func bashPayload(command string) string {
	encoded, err := json.Marshal(command)
	if err != nil {
		panic(err)
	}
	return `{"tool_name":"Bash","tool_input":{"command":` + string(encoded) + `}}`
}

// panicReader panics on the first Read. It is how the top-level recover() is exercised WITHOUT a
// test-only injection point in production code: hookio.Decode reads stdin, so a reader that
// panics puts a real panic on the real path every subcommand takes.
type panicReader struct{}

func (panicReader) Read([]byte) (int, error) { panic("injected panic from panicReader") }

// route runs one argv through the dispatcher.
func route(args ...string) string {
	var out bytes.Buffer
	dispatch(args, strings.NewReader(""), &out)
	return out.String()
}

// wantNotice asserts the output is exactly one systemMessage line mentioning want, and carries
// no decision: a notice reports a guard that could not act, and must never read as a deny.
func wantNotice(t *testing.T, got, want string) {
	t.Helper()
	if strings.Contains(got, "permissionDecision") {
		t.Fatalf("a notice must not carry a decision: %q", got)
	}
	if strings.Count(got, "\n") != 1 {
		t.Fatalf("want exactly one line, got %q", got)
	}
	var msg struct {
		SystemMessage string `json:"systemMessage"`
	}
	if err := json.Unmarshal([]byte(got), &msg); err != nil {
		t.Fatalf("not valid JSON: %q (%v)", got, err)
	}
	if !strings.Contains(msg.SystemMessage, want) {
		t.Fatalf("systemMessage %q does not mention %q", msg.SystemMessage, want)
	}
}

func TestDenyEnvelopeIsExact(t *testing.T) {
	got := guard(`{"tool_name":"Write","tool_input":{"file_path":".env","content":""}}`)
	if got != denyEnvelope {
		t.Fatalf("deny envelope changed:\n got: %s\nwant: %s", got, denyEnvelope)
	}
}

// Allow is written as nothing at all. A guard with nothing to say must stay silent, so any byte
// here would be a decision Claude Code has to parse.
func TestAllowWritesNothing(t *testing.T) {
	if got := guard(`{"tool_name":"Write","tool_input":{"file_path":"notes.txt","content":"hi"}}`); got != "" {
		t.Fatalf("allow must be empty stdout, got %q", got)
	}
}

// Fail open is not fall silent. The bash hook allows SILENTLY on a payload it cannot read, which
// leaves a guard that is switched off with nothing to show it; this port says so instead. A
// deliberate divergence, pinned here so "restore bash parity by going quiet" has to argue with a
// test. It is still an allow: hookcase.sh's decision reader, and Claude Code, both see no
// permissionDecision.
func TestUnreadablePayloadNoticesAndAllows(t *testing.T) {
	wantNotice(t, guard(""), "unreadable hook payload")
	wantNotice(t, guard("not json at all"), "unreadable hook payload")
}

// The argv here must stay a name no subcommand will ever have. It used to be `guard-bash`, which
// this task turned into a real subcommand — at which point the test was asserting that a WIRED
// guard reports itself unknown, and it would have gone red for the right reason either way.
func TestUnknownSubcommandNotices(t *testing.T) {
	wantNotice(t, route("guard-emacs"), "unknown subcommand guard-emacs")
}

// --- the Bash guard ---

func TestBashDenyEnvelopeIsExact(t *testing.T) {
	got := bashGuard(bashPayload("git push --force origin main"))
	if got != bashDenyEnvelope {
		t.Fatalf("deny envelope changed:\n got: %s\nwant: %s", got, bashDenyEnvelope)
	}
}

func TestBashAllowWritesNothing(t *testing.T) {
	if got := bashGuard(bashPayload("git push origin main")); got != "" {
		t.Fatalf("allow must be empty stdout, got %q", got)
	}
}

// A payload carrying no command at all is what every non-Bash tool call looks like here, and
// hooks/guard-bash.sh exits on it before any rule runs. Silent: a notice on this shape would fire
// on ordinary traffic.
func TestBashEmptyCommandWritesNothing(t *testing.T) {
	for _, payload := range []string{
		`{"tool_name":"Bash","tool_input":{"command":""}}`,
		`{"tool_name":"Write","tool_input":{"file_path":".env"}}`,
	} {
		if got := bashGuard(payload); got != "" {
			t.Fatalf("%s: want empty stdout, got %q", payload, got)
		}
	}
}

func TestBashUnreadablePayloadNoticesAndAllows(t *testing.T) {
	wantNotice(t, bashGuard(""), "unreadable hook payload")
	wantNotice(t, bashGuard("not json at all"), "unreadable hook payload")
}

// Fail open is not fall silent, one layer up: a command the shell parser rejects gets no rule run
// over it, so the guard is off for that call and has to say so.
func TestBashUnparseableCommandNoticesAndAllows(t *testing.T) {
	wantNotice(t, bashGuard(bashPayload("echo 'unbalanced")), "could not be parsed")
}

// dispatch must actually ROUTE the name, which the tests above cannot see: they call guardBash
// directly, so a `case "guard-bash"` that was never added would leave them all green while every
// real hook invocation fell through to the unknown-subcommand notice — an allow on every command.
func TestGuardBashSubcommandIsRouted(t *testing.T) {
	var out bytes.Buffer
	dispatch([]string{"guard-bash"}, strings.NewReader(bashPayload("git push --force origin main")), &out)
	if !strings.Contains(out.String(), `"permissionDecision":"deny"`) {
		t.Fatalf("guard-bash did not route to a deny: %q", out.String())
	}
}

// THE ONE SILENT ALLOW THE WHOLE-BRANCH REVIEW FOUND, pinned end to end rather than only at the
// codec. Two JSON values on stdin: the bash hook reads both (`jq -r` prints one line per value in
// its input) and denies the force-push in the second; this binary used to decode the first value,
// ignore the rest, and allow with COMPLETELY EMPTY STDOUT — no notice, nothing to show a guard had
// been switched off. A codec-level test would not catch a regression here on its own, because the
// failure was the absence of output from the whole subcommand.
func TestBashSecondValueInTheStreamStillDecides(t *testing.T) {
	payload := `{"tool_name":"Bash","tool_input":{"command":"echo a"}}` +
		`{"tool_name":"Bash","tool_input":{"command":"git push --force origin main"}}`
	if got := bashGuard(payload); got != bashDenyEnvelope {
		t.Fatalf("second value in the stream must still deny:\n got: %q\nwant: %q", got, bashDenyEnvelope)
	}
}

// The same hole in the write guard, and the sibling-field half of it: an ill-typed `edits` is a
// field this payload's rule never reads, and it used to fail the whole decode and switch the
// guard off for a `.env` write the bash hook denies.
func TestWriteGuardIgnoresAnIllTypedSiblingField(t *testing.T) {
	if got := guard(`{"tool_name":"MultiEdit","tool_input":{"file_path":".env","edits":{}}}`); got != denyEnvelope {
		t.Fatalf("deny envelope changed:\n got: %s\nwant: %s", got, denyEnvelope)
	}
}

// A PANIC MUST BECOME AN ALLOW PLUS A NOTICE, never a crash and never a deny. A crashed hook
// writes a Go traceback to stderr and exits non-zero, which Claude Code reads as a broken hook —
// so the user's tool call is blocked by a guard that never decided anything. The notice is the
// other half: a guard that was taken out by a bug must not look like a guard that said yes.
func TestPanicBecomesANoticeNotACrash(t *testing.T) {
	var out bytes.Buffer
	dispatch([]string{"guard-bash"}, panicReader{}, &out)
	wantNotice(t, out.String(), "internal error")
}

func TestNoSubcommandNotices(t *testing.T) {
	wantNotice(t, route(), "no subcommand")
}

// --version prints what the build stamped into main.version — the kit's VERSION file, via
// -ldflags. Task 12's install test asserts the two agree, so this pins the plumbing: stdout,
// one line, nothing else.
func TestVersionPrintsTheBuildStamp(t *testing.T) {
	stamped := version
	t.Cleanup(func() { version = stamped })
	version = "9.9.9"
	if got := route("--version"); got != "9.9.9\n" {
		t.Fatalf("got %q, want %q", got, "9.9.9\n")
	}
}
