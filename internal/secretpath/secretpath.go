// Package secretpath decides whether a path names a real secret file (.env and its family).
// It is the single predicate both guards call — a file blocked through the Write tools must not
// be writable through a Bash redirect — and a port of hooks/lib/secret-paths.sh.
//
// Pure and filesystem-free: only the basename is examined, and it is matched with
// HasPrefix/HasSuffix/equality rather than path.Match, so no glob metacharacter in a filename
// can alter the test. Case-insensitive on purpose — macOS filesystems are case-insensitive by
// default, so a write to `.ENV` lands in `.env`.
package secretpath

import (
	"path"
	"strings"
)

// IsSecret reports whether the basename of p looks like a real secret file.
//
// Template markers (example, sample, template) allow a name only as a full dot-delimited
// component, so `.env.example.bak` is allowed while `examples.env` — "example" as a mere
// substring — still denies. Backup suffixes are deliberately not allowlisted: `.env.bak` must
// keep denying. A single trailing `~` (editor backup) is stripped first, so `.env~` denies and
// `.env.example~` stays allowed.
func IsSecret(p string) bool {
	if p == "" {
		return false
	}
	base := strings.ToLower(path.Base(p))
	base = strings.TrimSuffix(base, "~")
	if base == "" {
		return false
	}

	if isTemplate(base) {
		return false
	}

	switch {
	case base == ".env",
		strings.HasPrefix(base, ".env."),
		strings.HasPrefix(base, ".env-"),
		strings.HasPrefix(base, ".env_"),
		base == ".envrc",
		strings.HasPrefix(base, ".envrc."),
		base == ".flaskenv",
		strings.HasSuffix(base, ".env"):
		return true
	}

	// The dotless env.<stage> family is a fixed set of deployment-stage words, never a prefix
	// test: src/env.ts, env.d.ts and env.mjs (the @t3-oss/env and Vite conventions) are ordinary
	// application source and must stay writable.
	switch base {
	case "env.prod", "env.production", "env.stage", "env.staging", "env.dev",
		"env.development", "env.local", "env.test", "env.ci", "env.qa", "env.preview":
		return true
	}
	return false
}

var templateMarkers = []string{"example", "sample", "template"}

// isTemplate reports whether base carries a template marker as a whole component. The
// `.env-<marker>` and `.env_<marker>` forms are allowed too, since the deny side treats those
// separators as equivalent to `.`; they are anchored to the `.env` prefix so `prod-example.env`
// keeps denying.
func isTemplate(base string) bool {
	for _, m := range templateMarkers {
		if strings.HasSuffix(base, "."+m) || strings.Contains(base, "."+m+".") {
			return true
		}
		for _, sep := range []string{"-", "_"} {
			stem := ".env" + sep + m
			if base == stem || strings.HasPrefix(base, stem+".") {
				return true
			}
		}
	}
	return false
}
