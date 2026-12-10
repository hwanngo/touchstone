// Package blocksecrets is the PreToolUse(Write|Edit|MultiEdit|NotebookEdit) guard: it blocks
// writing real secrets into the repo. Port of hooks/block-secrets.sh, decision for decision.
//
// The tool name is deliberately not examined, exactly as the bash hook does not examine it: the
// matcher in .claude/settings.json decides which tool calls reach the guard, and a payload from
// any other tool carries neither a path nor content and so allows by construction.
//
// Fail-open is the caller's job, not this package's: Decide is pure and cannot fail. gitleaks is
// the backstop for whatever it misses.
package blocksecrets

import (
	"regexp"
	"strings"

	"github.com/hwanngo/touchstone/internal/hookio"
	"github.com/hwanngo/touchstone/internal/secretpath"
)

// The private-key matcher, widened in three directions and anchored in one. (Written as a
// built-up pattern rather than one literal so this file does not itself contain a key header —
// the same reason blocksecrets_test.go assembles its fixtures from fragments.)
//
//   - Four OR five dashes, with or without a space around the label. The standard RFC 4716 /
//     ssh.com header spells it with four dashes and spaces, and matched nothing before.
//   - Digits in the label class, for the same reason (an `SSH2` label).
//   - END as well as BEGIN. Only the BEGIN header was ever examined, so a whole key with a
//     mangled BEGIN and an intact END footer walked straight through.
//
// And anchored to the start of a line (leading blanks allowed, because an embedded key inside
// YAML or JSON is indented): a real key's header BEGINS a line. Security DOCUMENTATION that
// quotes a header mid-sentence, inside backticks, used to deny — which blocked writing the very
// docs this kit ships. `(?m)` is what makes `^` anchor every line the way `grep -E` does, which
// reads each line of its input on its own.
const pemLabel = `[A-Z0-9 ]*PRIVATE KEY( BLOCK)?`

var (
	pemRE = regexp.MustCompile(`(?m)^[[:blank:]]*-{4,5} ?(BEGIN|END) ` + pemLabel + ` ?-{4,5}`)
	// A PuTTY .ppk private key carries no PEM header of any kind; this line is its file magic.
	ppkRE = regexp.MustCompile(`(?m)^[[:blank:]]*PuTTY-User-Key-File-[0-9]+:`)
)

// fixtureDirs are the path components that exempt a file from the private-key content check.
var fixtureDirs = []string{"/fixtures/", "/testdata/", "/test-fixtures/", "/__fixtures__/"}

// Decide reports whether a Write-family tool call must be denied, and with what reason. std is
// where the standards docs live (see internal/stdpath); a deny message's job is to route the
// agent to the rule it just broke, so every reason cites a real path.
//
// Two rules, in this order. The secret-PATH rule runs first and has its own message: a
// `tests/fixtures/.env` must be reported as a secret file, not as a key in content.
//
// The by-value Payload is the signature the hook port's plan publishes. It used to need a
// `//nolint:gocritic` for hugeParam at 88 bytes; dropping the unread ToolName field took it to 72
// and gocritic stopped reporting it, so the directive went too (nolintlint fails an unused one).
// Either way this runs once per tool invocation, where the copy is not a cost worth distorting an
// interface for — and it is NOT an immutability guarantee, since Payload.Content is a slice whose
// backing array the copy shares with the caller.
func Decide(p hookio.Payload, std string) (string, bool) {
	// `.tool_input.file_path // .tool_input.notebook_path`: NotebookEdit carries the path under
	// its own key, and a notebook is as writable a place for a key as any source file.
	path := p.FilePath
	if path == "" {
		path = p.NotebookPath
	}

	// `[ -n "$path" ] && is_secret_path "$path"` in the bash guard; the emptiness test is the
	// predicate's own job here, since secretpath.IsSecret("") is false.
	if secretpath.IsSecret(path) {
		return "touchstone: don't write a real .env/secret file — commit only *.example templates (" +
			std + "/practices/security.md).", true
	}

	if isFixturePath(path) {
		return "", false
	}

	// Content is read in two views of the same bytes. Joined with "\n" is the primary view, and
	// it is what keeps two unrelated edits from being read as one line. Joined with nothing at
	// all is the second view: a single MultiEdit whose edits are `-----BEGIN RSA` and
	// ` PRIVATE KEY-----…` reconstructs a full header on disk while no one field contains it, and
	// in the newline view the two halves never share a line.
	//
	// BOTH views are matched against BOTH patterns. The glued view was tested against pemRE
	// only, so a PuTTY magic line split across two MultiEdit edits (`PuTTY-User-Key-File-` /
	// `2: ssh-rsa`) reconstructed a real .ppk header on disk and was not caught — even though
	// reassembly across edits is the entire reason the glued view exists. One missing
	// alternative, in the one place the second view was supposed to cover.
	for _, view := range []string{strings.Join(p.Content, "\n"), strings.Join(p.Content, "")} {
		if pemRE.MatchString(view) || ppkRE.MatchString(view) {
			return "touchstone: that looks like a private key — never write secrets into the repo (" +
				std + "/practices/security.md).", true
		}
	}

	return "", false
}

// isFixturePath reports a throwaway test key under a fixtures/testdata DIRECTORY. Crypto, TLS
// and SSH suites legitimately commit test keys, and denying those is the same class of defect as
// denying `.env.example`: it blocks the work the repo exists to do and teaches people to switch
// the guard off. Deliberately narrow — a full path COMPONENT, never a substring, so
// `src/fixtures_helper.go` is not exempt. This does NOT relax the .env-family PATH check above;
// a `tests/fixtures/.env` is still a real secret file.
func isFixturePath(path string) bool {
	padded := "/" + path + "/"
	for _, dir := range fixtureDirs {
		if strings.Contains(padded, dir) {
			return true
		}
	}
	return false
}
