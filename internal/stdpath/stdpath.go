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
func Resolve(hookDir string) string {
	root := repoRoot(hookDir)
	if !isDir(filepath.Join(root, "standards")) && isDir(filepath.Join(root, ".touchstone", "standards")) {
		return ".touchstone/standards"
	}
	return "standards"
}

// repoRoot asks git for the toplevel containing hookDir, falling back to <hookDir>/../.. when
// git is absent or hookDir is not in a repo. git's stderr is discarded: nothing may reach
// stderr on any input.
func repoRoot(hookDir string) string {
	cmd := exec.Command("git", "-C", hookDir, "rev-parse", "--show-toplevel")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = nil // nil sends it to os.DevNull
	if err := cmd.Run(); err == nil {
		if root := strings.TrimSpace(out.String()); root != "" {
			return root
		}
	}
	return filepath.Join(hookDir, "..", "..")
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
