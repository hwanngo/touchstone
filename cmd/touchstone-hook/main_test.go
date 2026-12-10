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

// guard runs the block-secrets guard over one payload with a pinned standards location.
func guard(payload string) string {
	var out bytes.Buffer
	blockSecrets(strings.NewReader(payload), &out, "standards")
	return out.String()
}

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

func TestUnknownSubcommandNotices(t *testing.T) {
	wantNotice(t, route("guard-bash"), "unknown subcommand guard-bash")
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
