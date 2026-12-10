// Command touchstone-hook is the single binary behind touchstone's blocking Claude Code
// PreToolUse hooks. One subcommand per guard; the decision is carried in stdout JSON.
//
// Every subcommand ALWAYS exits 0 and never writes to stderr. A hook that exits non-zero or
// chatters on stderr is read by Claude Code as a broken hook, and a broken guard is worse than
// no guard: it trains people to switch it off. Fail open on anything the guard cannot handle —
// but fail open is not fall silent, so a guard that cannot act says so in a systemMessage.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hwanngo/touchstone/internal/blocksecrets"
	"github.com/hwanngo/touchstone/internal/hookio"
	"github.com/hwanngo/touchstone/internal/stdpath"
)

// version is stamped in at build time with -ldflags "-X main.version=<VERSION>", from the kit's
// VERSION file. The default keeps an unstamped `go build` legible rather than printing nothing.
var version = "dev"

func main() {
	dispatch(os.Args[1:], os.Stdin, os.Stdout)
}

// dispatch routes one invocation. Every branch writes its answer to w and returns: there is no
// usage error and no non-zero exit, because to Claude Code those read as a broken hook rather
// than as a decision.
func dispatch(args []string, r io.Reader, w io.Writer) {
	if len(args) == 0 {
		notice(w, "touchstone: touchstone-hook called with no subcommand — the guard is OFF")
		return
	}

	switch args[0] {
	case "--version":
		fmt.Fprintln(w, version)
	case "block-secrets":
		blockSecrets(r, w, stdpath.Resolve(hookDir()))
	default:
		notice(w, "touchstone: touchstone-hook: unknown subcommand "+args[0]+" — the guard is OFF")
	}
}

// blockSecrets runs the Write/Edit/MultiEdit/NotebookEdit secret guard over one payload. std is
// passed in rather than resolved here so a test can pin the exact deny envelope without its
// answer depending on where the test binary happens to live.
func blockSecrets(r io.Reader, w io.Writer, std string) {
	p, err := hookio.Decode(r)
	if err != nil {
		notice(w, "touchstone: unreadable hook payload — the Write guard is OFF")
		return
	}
	if reason, deny := blocksecrets.Decide(p, std); deny {
		// A write error has nowhere to go: stderr is not ours to write to, and stdout is the
		// thing that just failed. Claude Code reads the absent decision as allow — fail-open.
		_ = hookio.Deny(w, reason)
	}
}

// notice reports a guard that could not act. Its own error is dropped for the same reason
// Deny's is: there is no second channel to complain on.
func notice(w io.Writer, message string) {
	_ = hookio.Notice(w, message)
}

// hookDir returns the directory the running binary lives in, for stdpath.Resolve. Derived from
// the executable and never from $PWD, so running the agent from a subdirectory cannot flip which
// standards path the deny messages cite. Symlinks are resolved physically, as the bash hooks'
// `cd -P` does — a lexical clean would leave the symlink's directory, which is not where the
// repo is. Every failure falls back rather than erroring: a guard must not be taken out by not
// knowing where it lives.
func hookDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Dir(exe)
}
