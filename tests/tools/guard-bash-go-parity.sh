#!/usr/bin/env bash
# THE PARITY GATE for the Go Bash guard: replay the existing bash decision tables against the
# binary and prove the result is the one that was signed off, not merely "about right".
#
# Run it after any change to internal/guardbash or cmd/touchstone-hook:
#   go build -o bin/touchstone-hook ./cmd/touchstone-hook && bash tests/tools/guard-bash-go-parity.sh
#
# Run by `just go-gates` (and the CI `go` job); deliberately not a tests/**/*.test.sh: it needs a built Go binary,
# and the bash suites it drives are already in `just test` against the bash hooks, which is the
# differential baseline those hooks exist to be.
#
# WHAT IT ASSERTS, and why each half is here:
#
#   1. tests/hooks/guard-bash.test.sh fails on EXACTLY the rows listed in
#      guard-bash-go-expected-failures.txt — compared as a set, not counted. A count alone passes
#      when a fourth divergence appears at the same time an expected one is fixed, and passes when
#      a different row flips into the place of an expected one. Both have the same shape: a policy
#      violation now allowed, with a tally that still reads "3 failures, as expected".
#   1b. guard-bash.test.sh still PASSES 343 assertions. Point 1 says nothing about how many
#      assertions ran, so a suite with rows deleted satisfies it at `TS_TALLY 300 3 0`.
#   2. Neither suite reports a `STDERR:` sentinel. The harness turns any stderr byte into a
#      sentinel that matches no decision; the Go side must never write one, on any input.
#   3. Neither suite SKIPS anything. A skip is how an assertion stops running without going red —
#      the multibyte suite's own header says the same thing about its locale arm.
#   4. tests/hooks/guard-bash-multibyte.test.sh goes fully green: zero failures, no exceptions.
#
# HOOK IS PASSED AS AN ABSOLUTE PATH, which is required rather than tidy: three assertions in
# guard-bash.test.sh `cd` into a mktemp directory before invoking the hook, and the harness runs
# `bash "$HOOK"`, so a relative HOOK cannot be found from there. The failure looks like three
# parity bugs in the guard and is really one path bug in the invocation.
set -uo pipefail

DIR="$(cd -P "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd -P "$DIR/../.." && pwd)"
BIN="${TOUCHSTONE_HOOK_BIN:-$ROOT/bin/touchstone-hook}"
EXPECTED_FILE="$DIR/guard-bash-go-expected-failures.txt"

if [ ! -x "$BIN" ]; then
  printf 'guard-bash-go-parity: no binary at %s\n' "$BIN" >&2
  printf '  build it first: go build -o bin/touchstone-hook ./cmd/touchstone-hook\n' >&2
  exit 1
fi

tmp="$(mktemp -d)" || exit 1
trap 'rm -rf "$tmp"' EXIT
status=0

fail() {
  printf 'guard-bash-go-parity: FAIL %s\n' "$1"
  status=1
}

# failure_records <suite-output> -> one record per failing assertion, as
# <label>|<expected>|<actual>, with a newline inside a label written `\n`. Reads the harness's
# own three-line failure block (tests/lib/assert.sh's _ts_bad), so a label spanning several lines
# — which several rows of the suite do — stays one record.
failure_records() {
  awk '
    /^  FAIL / { inside = 1; label = substr($0, 8); next }
    inside && /^    expected: / { want = substr($0, 15); next }
    inside && /^    actual:   / {
      printf "%s|%s|%s\n", label, want, substr($0, 15)
      inside = 0
      next
    }
    inside { label = label "\\n" $0 }
  ' "$1"
}

# tally_field <suite-output> <field> -> pass (2), fail (3) or skip (4) from the TS_TALLY line.
tally_field() {
  awk -v f="$2" '/^TS_TALLY /{print $f}' "$1" | tail -1
}

check_no_stderr_sentinel() { # <suite-output> <label>
  local hits
  hits="$(grep -c 'STDERR:' "$1")"
  [ "$hits" = "0" ] || fail "$2 reported $hits STDERR: sentinel(s) — the guard wrote to stderr"
}

check_no_skips() { # <suite-output> <label>
  local skipped
  skipped="$(tally_field "$1" 4)"
  [ "$skipped" = "0" ] || fail "$2 skipped $skipped assertion(s); a skip is an assertion that stopped running"
}

# --- the decision table, which carries the enumerated exception ---

table="$tmp/guard-bash.out"
HOOK="$DIR/guard-bash-go.sh" TOUCHSTONE_HOOK_BIN="$BIN" \
  bash "$ROOT/tests/hooks/guard-bash.test.sh" >"$table" 2>&1

printf 'guard-bash.test.sh      %s\n' "$(grep '^TS_TALLY ' "$table" | tail -1)"
check_no_stderr_sentinel "$table" "guard-bash.test.sh"
check_no_skips "$table" "guard-bash.test.sh"

# THE PASS COUNT IS PINNED, because "exactly these three failures" says nothing about how many
# assertions ran. Delete rows from the suite and every check above still passes at
# `TS_TALLY 300 3 0` — assertions that stopped running, which is the same class check_no_skips
# exists for and which a skip-free deletion slips past. No binary can reach this; only a human
# edit can, which is why one line is the right price.
#
# 343 IS A MEASURED NUMBER, NOT A TARGET: 346 assertions in the suite (292 `check` + 51 `checkid`
# rows + 3 bare assert_eq), minus the 3 enumerated failures. If a row is legitimately added or
# removed, re-measure against the bash hook first (`bash tests/hooks/guard-bash.test.sh`) and
# update this with the new tally, never the other way round.
EXPECTED_PASSES=343
table_passed="$(tally_field "$table" 2)"
if [ "$table_passed" != "$EXPECTED_PASSES" ]; then
  fail "guard-bash.test.sh passed $table_passed assertion(s), expected $EXPECTED_PASSES — rows were added or removed, or assertions stopped running"
fi

# `g``it` for the @GIT@ placeholder, assembled in two pieces for the reason the expectations file
# gives: no file in this repo carries the literal command string the live guard denies.
sed -e 's/^[[:space:]]*#.*$//' -e '/^$/d' -e "s/@GIT@/g""it/g" "$EXPECTED_FILE" |
  LC_ALL=C sort >"$tmp/expected"
failure_records "$table" | LC_ALL=C sort >"$tmp/actual"

if ! diff -u "$tmp/expected" "$tmp/actual" >"$tmp/diff"; then
  fail "guard-bash.test.sh failures are not the enumerated set (-expected +actual):"
  sed 's/^/    /' "$tmp/diff"
fi

# --- the multibyte fixture, which carries no exception at all ---

mb="$tmp/multibyte.out"
HOOK="$DIR/guard-bash-go.sh" TOUCHSTONE_HOOK_BIN="$BIN" \
  bash "$ROOT/tests/hooks/guard-bash-multibyte.test.sh" >"$mb" 2>&1

printf 'guard-bash-multibyte    %s\n' "$(grep '^TS_TALLY ' "$mb" | tail -1)"
check_no_stderr_sentinel "$mb" "guard-bash-multibyte.test.sh"
check_no_skips "$mb" "guard-bash-multibyte.test.sh"

mb_failed="$(tally_field "$mb" 3)"
if [ "$mb_failed" != "0" ]; then
  fail "guard-bash-multibyte.test.sh must be fully green, got $mb_failed failure(s):"
  grep -A2 '^  FAIL ' "$mb" | sed 's/^/    /'
fi

if [ "$status" -eq 0 ]; then
  printf 'guard-bash-go-parity: OK — %s expected failure(s), nothing else\n' "$(wc -l <"$tmp/expected" | tr -d ' ')"
fi
exit "$status"
