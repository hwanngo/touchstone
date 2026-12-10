#!/usr/bin/env bash
# THE PARITY GATE for the Go write guard: replay tests/hooks/block-secrets.test.sh against the
# binary through tests/tools/block-secrets-go.sh, and require the signed-off tally exactly.
#
# Run it after any change to internal/blocksecrets or cmd/touchstone-hook:
#   just build && bash tests/tools/block-secrets-go-parity.sh
#
# WHY A PINNED TALLY AND NOT JUST AN EXIT CODE: a suite with rows deleted, or one that stopped
# invoking the binary, still exits 0. The tally must read exactly `TS_TALLY 71 0 0` (71 pass,
# 0 fail, 0 skip). Update EXPECTED_PASS in the same commit as any deliberate change to the row count.
#
# NOT COVERED: this proves the suite's rows decide identically. It does not compare against
# the bash hook on inputs outside the suite; that is tests/tools/diff-decisions.sh's job.
set -uo pipefail

DIR="$(cd -P "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd -P "$DIR/../.." && pwd)"
BIN="${TOUCHSTONE_HOOK_BIN:-$ROOT/bin/touchstone-hook}"
EXPECTED_PASS=71

if [ ! -x "$BIN" ]; then
  printf 'block-secrets-go-parity: no binary at %s\n' "$BIN" >&2
  printf '  build it first: just build\n' >&2
  exit 1
fi

# HOOK as an absolute path: the harness runs `bash "$HOOK"` from varying directories.
out="$(HOOK="$DIR/block-secrets-go.sh" TOUCHSTONE_HOOK_BIN="$BIN" bash "$ROOT/tests/hooks/block-secrets.test.sh" 2>&1)"
tally="$(printf '%s\n' "$out" | grep '^TS_TALLY ' | tail -1)"
if [ "$tally" != "TS_TALLY $EXPECTED_PASS 0 0" ]; then
  printf '%s\n' "$out" | grep -A3 '^  FAIL ' | head -40
  printf 'block-secrets-go-parity: FAIL — want "TS_TALLY %s 0 0", got "%s"\n' "$EXPECTED_PASS" "${tally:-<none>}"
  exit 1
fi
printf 'block-secrets-go-parity: OK — %s\n' "$tally"
