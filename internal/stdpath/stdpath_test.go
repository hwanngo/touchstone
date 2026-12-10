package stdpath_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hwanngo/touchstone/internal/stdpath"
)

// layout builds <root>/hooks and the given directories under root, returning the hooks dir.
// A t.TempDir is not a git repo, so Resolve takes its <hookDir>/../.. fallback.
func layout(t *testing.T, dirs ...string) string {
	t.Helper()
	root := t.TempDir()
	hookDir := filepath.Join(root, "hooks")
	for _, d := range append(dirs, "hooks") {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return hookDir
}

func TestResolveKitLayout(t *testing.T) {
	if got := stdpath.Resolve(layout(t, "standards")); got != "standards" {
		t.Fatalf("got %q", got)
	}
}

func TestResolveAdopterLayout(t *testing.T) {
	// The fallback root is <hookDir>/../.., so put the hooks two levels below the repo root.
	root := t.TempDir()
	hookDir := filepath.Join(root, "a", "hooks")
	for _, d := range []string{"a/hooks", ".touchstone/standards"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := stdpath.Resolve(hookDir); got != ".touchstone/standards" {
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
