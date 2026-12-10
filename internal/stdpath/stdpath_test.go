package stdpath_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hwanngo/touchstone/internal/stdpath"
)

// layoutAt builds <root>/<hookPath> plus the given directories directly under <root>, and returns
// the hook dir. A t.TempDir is not a git repo, so Resolve's git lookup fails and its ancestor
// fallback is what runs — which is the whole point of these rows.
//
// hookPath is passed in because THE TWO INSTALLED DEPTHS DIFFER, and a helper that hard-codes one
// of them hides the other from every gate. A hook SCRIPT sits at .claude/hooks/x.sh, two levels
// below the repo root (hooks/block-secrets.sh's own `HOOK_DIR/../..`); the BINARY sits at
// .claude/hooks/bin/touchstone-hook, THREE levels below it (docs/adr/0001-go-for-blocking-agent-
// hooks.md). The fallback was ported from the bash at two levels and answered `standards` for a
// vendored adopter, where the bash hook beside it answered `.touchstone/standards`.
func layoutAt(t *testing.T, hookPath string, dirs ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range append(dirs, hookPath) {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, filepath.FromSlash(hookPath))
}

// layout is layoutAt at the hook-SCRIPT depth, which every row below but the binary ones uses.
func layout(t *testing.T, dirs ...string) string {
	t.Helper()
	return layoutAt(t, ".claude/hooks", dirs...)
}

// The rows that would have caught the depth bug: the binary one level deeper than the scripts.
// Reproduced in a built adopter layout with no resolvable git root before it was fixed — the
// binary cited `standards/practices/collaboration.md` in its deny messages while the bash hook
// in the directory above cited `.touchstone/standards/practices/collaboration.md`.
func TestResolveFromTheBinaryDirThreeLevelsDown(t *testing.T) {
	for _, tc := range []struct {
		name string
		dirs []string
		want string
	}{
		{"adopter: vendored submodule only", []string{".touchstone/standards"}, ".touchstone/standards"},
		{"kit: root standards only", []string{"standards"}, "standards"},
		{"both present prefers standards", []string{"standards", ".touchstone/standards"}, "standards"},
		{"neither present defaults to standards", nil, "standards"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stdpath.Resolve(layoutAt(t, ".claude/hooks/bin", tc.dirs...)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveKitLayout(t *testing.T) {
	if got := stdpath.Resolve(layout(t, "standards")); got != "standards" {
		t.Fatalf("got %q", got)
	}
}

func TestResolveAdopterLayout(t *testing.T) {
	if got := stdpath.Resolve(layout(t, ".touchstone/standards")); got != ".touchstone/standards" {
		t.Fatalf("got %q", got)
	}
}

func TestResolveBothPresentPrefersStandards(t *testing.T) {
	if got := stdpath.Resolve(layout(t, "standards", ".touchstone/standards")); got != "standards" {
		t.Fatalf("got %q", got)
	}
}

func TestResolveNeitherDefaultsToStandards(t *testing.T) {
	if got := stdpath.Resolve(layout(t)); got != "standards" {
		t.Fatalf("got %q", got)
	}
}

func TestResolveIgnoresWorkingDirectory(t *testing.T) {
	hookDir := layout(t, "standards")
	elsewhere := t.TempDir()
	if err := os.MkdirAll(filepath.Join(elsewhere, ".touchstone", "standards"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(elsewhere)
	if got := stdpath.Resolve(hookDir); got != "standards" {
		t.Fatalf("got %q", got)
	}
}
