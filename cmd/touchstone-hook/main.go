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
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/hwanngo/touchstone/internal/blocksecrets"
	"github.com/hwanngo/touchstone/internal/guardbash"
	"github.com/hwanngo/touchstone/internal/hookio"
	"github.com/hwanngo/touchstone/internal/stdpath"
)

// version is stamped in at build time with -ldflags "-X main.version=<VERSION>", from the kit's
// VERSION file. The default keeps an unstamped `go build` legible rather than printing nothing.
var version = "dev"

// MAKES "ALWAYS EXITS 0" TRUE. Go's runtime does not turn a SIGPIPE on fd 1 or 2 into an EPIPE
// the way it does for every other descriptor: it re-raises the signal, so a write to a stdout
// whose reader has already gone kills the process with rc=141 and a traceback-free death that
// Claude Code reads as a broken hook. Measured: with the reader closed first this binary exited
// 141 where `bash hooks/guard-bash.sh` exited 0.
//
// Ignoring it makes the write return EPIPE instead, which is an error this program already
// discards on purpose at both Deny call sites — see their comments: a failed write has no second
// channel to complain on, and Claude Code reads the absent decision as allow, which is fail-open.
// Only reachable if Claude Code abandons the hook's stdout before reading it, and only this
// one-line invariant repair, not a behaviour change: nothing on the success path is affected.
func main() {
	signal.Ignore(syscall.SIGPIPE)
	dispatch(os.Args[1:], os.Stdin, os.Stdout)
}

// dispatch routes one invocation. Every branch writes its answer to w and returns: there is no
// usage error and no non-zero exit, because to Claude Code those read as a broken hook rather
// than as a decision.
//
// A PANIC IS NOT A DECISION, so it must not be allowed to become one. An unrecovered panic
// writes a traceback to stderr and exits 2, and Claude Code reads a non-zero PreToolUse hook as
// a refusal: the user's tool call is blocked by a guard that never decided anything, with a Go
// traceback where the reason should be. So a panic here becomes an ALLOW plus a notice — the
// same shape as every other case the guard cannot handle, and for the same reason (a guard that
// stopped working must leave a trace, or the one case where it fails is the one case nobody
// finds out about).
//
// Deliberately in dispatch and not in main, so the test suite exercises the real recovery path
// rather than a copy of it; TestPanicBecomesANoticeNotACrash injects a panic through a reader
// that panics on Read, which is a real panic on the path every subcommand takes.
//
// The panic VALUE is not reported: it can carry a fragment of the user's command, and a hook
// message is read back by the agent. The traceback is lost with it, which is the accepted cost —
// the alternative is stderr, which this binary may never write to.
func dispatch(args []string, r io.Reader, w io.Writer) {
	defer func() {
		if recover() != nil {
			notice(w, "touchstone: touchstone-hook hit an internal error — the guard is OFF for this call")
		}
	}()

	if len(args) == 0 {
		notice(w, "touchstone: touchstone-hook called with no subcommand — the guard is OFF")
		return
	}

	switch args[0] {
	case "--version":
		fmt.Fprintln(w, version)
	case "block-secrets":
		blockSecrets(r, w, stdpath.Resolve(hookDir()))
	case "guard-bash":
		guardBash(r, w, stdpath.Resolve(hookDir()))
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

// guardBash runs the Bash guard over one payload. std is passed in rather than resolved here for
// the same reason blockSecrets takes it: a test can then pin the exact deny envelope without its
// answer depending on where the test binary happens to live.
//
// NO tool_name FILTER, which is parity with hooks/guard-bash.sh:101 — it reads
// `.tool_input.command` and exits on an empty one, never looking at the tool name. So a payload
// from another tool carries no command, yields no invocations, and allows in silence; adding a
// filter here would be a behaviour change dressed as a tidy-up.
func guardBash(r io.Reader, w io.Writer, std string) {
	p, err := hookio.Decode(r)
	if err != nil {
		notice(w, "touchstone: unreadable hook payload — the Bash guard is OFF")
		return
	}
	reason, deny, message := guardbash.Decide(p.Command, std)
	switch {
	case deny:
		// A write error has nowhere to go: stderr is not ours to write to, and stdout is the
		// thing that just failed. Claude Code reads the absent decision as allow — fail-open.
		_ = hookio.Deny(w, reason)
	case message != "":
		notice(w, message)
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
