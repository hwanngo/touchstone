#!/usr/bin/env bash
# PreToolUse(Write|Edit|MultiEdit|NotebookEdit) shim: exec the Go hook binary, or announce that
# the guard is OFF.
#
# NOT THE INSTALLED HOOK IN PHASE 1. The installed hook is hooks/block-secrets.sh, the bash guard.
# scripts/init.sh excludes hooks/*-bin.sh from the files it copies into .claude/hooks/, and
# templates/claude-settings.json wires the bash hook. The Go binary is phase 1's CANDIDATE: it is
# measured against the bash hooks (docs/blocking-hooks-go-phase1-flips.md) and not yet trusted.
#
# WHY IT EXISTS AT ALL: a wired hook whose binary is absent must not hand Claude Code silence.
# Claude Code reads an empty hook output as allow, so a missing binary would switch the guard off
# with nothing anywhere to show it. This file turns that into one systemMessage instead.
#
# WIRING .claude/settings.json AT THIS FILE DISABLES THE GUARD FOR ANY ADOPTER WHO NEVER BUILDS
# THE BINARY. Nothing in adoption builds it: `just build` does, and init.sh does not run it, so
# an adopter who switched the wiring over today would get this message in place of a guard. That
# switch is a phase-2 step, and building the binary during adoption has to come first.
BIN="$(cd -P "$(dirname "${BASH_SOURCE[0]}")" && pwd)/bin/touchstone-hook"
[ -x "$BIN" ] && exec "$BIN" block-secrets
printf '%s\n' '{"systemMessage":"touchstone: the block-secrets hook binary is missing, so the write guard is OFF. Build it into .claude/hooks/bin/touchstone-hook (see cmd/touchstone-hook)"}'
exit 0
