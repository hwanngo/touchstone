// Package stdpath resolves where the standards docs live, for deny messages to cite.
//
// A deny message's job is to route the agent to the rule it just broke. In the kit itself the
// docs are at `standards/`; in an adopting repo they sit in the vendored submodule at
// `.touchstone/standards/` with no root `standards/`, so a hard-coded path points into thin air
// in the one environment the hooks are installed for. Port of hooks/block-secrets.sh's STD.
package stdpath

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Resolve returns "standards" or ".touchstone/standards". It is resolved from hookDir — the
// hook's own location — never the working directory, so running the agent from a subdirectory
// cannot flip it.
//
// The first candidate root that carries either location answers; a root with both answers
// "standards", as the bash hook's `[ ! -d root/standards ] && [ -d root/.touchstone/standards ]`
// does. When git answered there is exactly one candidate, so that path is unchanged.
func Resolve(hookDir string) string {
	for _, root := range candidateRoots(hookDir) {
		if isDir(filepath.Join(root, "standards")) {
			return "standards"
		}
		if isDir(filepath.Join(root, ".touchstone", "standards")) {
			return ".touchstone/standards"
		}
	}
	return "standards"
}

// candidateRoots asks git for the toplevel containing hookDir and, when git can answer, that is
// the only candidate. git's stderr is discarded: nothing may reach stderr on any input.
//
// THE FALLBACK TRIES TWO DEPTHS BECAUSE THE TWO INSTALLED DEPTHS DIFFER, and this is the branch
// that runs when git is absent or hookDir is not in a repo — "git absent / not a repo" being
// exactly what a fallback is for, so it is not a theoretical path. The bash hooks compute
// `HOOK_DIR/../..` from a script at `.claude/hooks/x.sh`, two levels below the repo root. The
// binary is installed one level deeper, at `.claude/hooks/bin/touchstone-hook` (see
// docs/adr/0001-go-for-blocking-agent-hooks.md), where two levels up is `.claude/` — a directory
// that carries neither standards location, so a straight port of the bash's depth cited
// `standards/…` in an adopter whose docs are at `.touchstone/standards/…`, while the bash hook
// in the directory above it cited the right path. Measured in a built adopter layout.
//
// Nearest-first, and it stops at the first root that carries a standards location, so a deeper
// candidate can only be consulted when the shallower one has neither — never override it.
func candidateRoots(hookDir string) []string {
	cmd := exec.Command("git", "-C", hookDir, "rev-parse", "--show-toplevel")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = nil // nil sends it to os.DevNull
	if err := cmd.Run(); err == nil {
		if root := strings.TrimSpace(out.String()); root != "" {
			return []string{root}
		}
	}
	return []string{
		filepath.Join(hookDir, "..", ".."),       // a hook script: .claude/hooks/
		filepath.Join(hookDir, "..", "..", ".."), // the binary:    .claude/hooks/bin/
	}
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
