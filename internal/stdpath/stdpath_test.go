package stdpath_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hwanngo/touchstone/internal/stdpath"
)

// layout builds <root>/a/hooks plus the given directories directly under <root>, and returns
// the hooks dir. Resolve's fallback root is <hookDir>/../.., which is <root> only because the
// hooks sit two levels down; a t.TempDir is not a git repo, so that fallback is what runs.
func layout(t *testing.T, dirs ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range append(dirs, "a/hooks") {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, "a", "hooks")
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
