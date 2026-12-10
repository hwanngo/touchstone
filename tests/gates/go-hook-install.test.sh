#!/usr/bin/env bash
# Gate: the Go hook binary builds, the two *-bin.sh shims behave, and the install path does not
# ship them.
#
#   - `just build` produces a binary whose `--version` is the VERSION file's contents
#   - a shim with the binary absent allows (empty stdout is NOT enough: it must emit a
#     systemMessage saying the guard is OFF) and exits 0
#   - a shim with the binary present decides exactly as the binary does
#   - the binary still exits 0 when its stdout reader is already gone (SIGPIPE ignored)
#   - `scripts/init.sh --with-hooks` installs the bash hooks and NOT the *-bin.sh shims
#
# THE INSTALL ROW IS THE PHASE-1 DECISION MADE ENFORCEABLE. This header used to say install-time
# wiring was "NOT COVERED… deliberately untouched in phase 1", which was an assertion about a file
# nothing here read: `scripts/init.sh` globbed `hooks/*.sh`, so BOTH shims were installed into
# every `--with-hooks` adopter's `.claude/hooks/` with no binary beside them. The row below reads
# the install path instead of claiming a property of it.
#
# NOT COVERED, measured rather than assumed: `templates/claude-settings.json` is untouched in
# phase 1 and no row here asserts which hook it names.
#
# The build rows need a BINARY, not `just`. They used to be gated on `command -v just`, and `just`
# is not on `ubuntu-latest`, so in CI every row below SKIPPED and tests/run.sh counts a skip
# without failing: nothing in CI asserted that the shims work or that `--version` equals VERSION.
# justfile:28 states the principle they were skipping past. They now run against
# $TOUCHSTONE_HOOK_BIN or $KIT/bin/touchstone-hook — which CI's `go` job has already built by the
# time it runs this file — and build it with `just` when `just` and `go` are both present.
set -uo pipefail

DIR="$(cd -P "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091 # resolved relative to this file at runtime, same as every other test file
. "$DIR/../lib/assert.sh"
KIT="$(cd -P "$DIR/../.." && pwd)"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Shims resolve the binary relative to themselves (<dir>/bin/touchstone-hook), so copy each into
# a scratch dir: that gives an "absent" arm and a "present" arm without touching the real tree.
mkdir -p "$tmp/absent" "$tmp/present/bin"
for s in guard-bash block-secrets; do
  cp "$KIT/hooks/$s-bin.sh" "$tmp/absent/" && cp "$KIT/hooks/$s-bin.sh" "$tmp/present/"
done

# --- absent binary: fixed systemMessage, exit 0 ---
for s in guard-bash block-secrets; do
  out="$(printf '{"tool_name":"Bash","tool_input":{"command":"ls"}}' | bash "$tmp/absent/$s-bin.sh" 2>"$tmp/err")"
  rc=$?
  assert_eq "$s shim, binary absent: exit 0" "0" "$rc"
  assert_contains "$s shim, binary absent: systemMessage says OFF" '"systemMessage"' "$out"
  assert_contains "$s shim, binary absent: names the guard as OFF" 'is OFF' "$out"
  assert_eq "$s shim, binary absent: stderr empty" "" "$(cat "$tmp/err")"
done

# --- the install path: `--with-hooks` ships the bash hooks, not the shims ---
# Deliberately the real init.sh against a real target directory rather than --dry-run: the claim
# is about what lands on an adopter's disk. No `git init` needed — init.sh does not require one.
adopt="$tmp/adopt"
mkdir -p "$adopt"
bash "$KIT/scripts/init.sh" --target "$adopt" --with-hooks >"$tmp/init.log" 2>&1
assert_eq "init.sh --with-hooks exits 0" "0" "$?"
installed="$(cd "$adopt/.claude/hooks" 2>/dev/null && ls)"
# Positive control FIRST: without it, an init.sh that installed no hooks at all would satisfy
# every "not installed" row below and this gate would pass having verified nothing.
assert_contains "init.sh installs the bash Bash guard" "guard-bash.sh" "$installed"
assert_contains "init.sh installs the bash write guard" "block-secrets.sh" "$installed"
assert_contains "init.sh installs the shared lib" "secret-paths.sh" "$(ls "$adopt/.claude/hooks/lib" 2>/dev/null)"
for s in guard-bash block-secrets; do
  assert_eq "init.sh does NOT install the $s shim" "" \
    "$(ls "$adopt/.claude/hooks/$s-bin.sh" 2>/dev/null)"
done

# --- the binary ---
# $TOUCHSTONE_HOOK_BIN is the same override tests/tools/*-go.sh honour, so one environment
# variable points every Go replay at one binary.
BIN="${TOUCHSTONE_HOOK_BIN:-$KIT/bin/touchstone-hook}"
if command -v go >/dev/null 2>&1 && command -v just >/dev/null 2>&1; then
  (cd "$KIT" && just build >"$tmp/build.log" 2>&1)
  assert_eq "just build exits 0" "0" "$?"
elif [ ! -x "$BIN" ]; then
  # Nothing to check and no way to make it: skip loudly (hard rule 4). Note what is NOT being
  # claimed — this is the one path on which the rows below verify nothing.
  ts_skip "binary rows" "no executable $BIN, and go+just are not both installed to build one"
  ts_report
  exit $?
fi
assert_eq "binary --version is the VERSION file" "$(tr -d '[:space:]' <"$KIT/VERSION")" "$("$BIN" --version 2>/dev/null)"

# SIGPIPE: main.go claims every subcommand ALWAYS exits 0, and Go re-raises SIGPIPE for fd 1
# rather than returning EPIPE, so a write to a stdout whose reader has gone killed the binary with
# rc=141 until main() ignored the signal. `bash hooks/guard-bash.sh` exits 0 on the same shape.
# `| true` makes the reader exit at once; the binary's own startup is orders of magnitude slower,
# which is why the reader is reliably gone first (rc=141 every time before the fix). The deny rows
# below are what keep this from being a vacuous pass: they prove the binary writes on this input.
printf '%s' '{"tool_input":{"command":"git push --force origin main"}}' | "$BIN" guard-bash | true
assert_eq "binary exits 0 when its stdout reader is already gone" "0" "${PIPESTATUS[1]}"

# --- present binary: shim decision == binary decision ---
cp "$BIN" "$tmp/present/bin/touchstone-hook"
deny_cmd='{"tool_name":"Bash","tool_input":{"command":"git push --force origin main"}}'
allow_cmd='{"tool_name":"Bash","tool_input":{"command":"ls"}}'
for input in "$deny_cmd" "$allow_cmd"; do
  want="$(printf '%s' "$input" | "$BIN" guard-bash 2>&1)"
  got="$(printf '%s' "$input" | bash "$tmp/present/guard-bash-bin.sh" 2>&1)"
  assert_eq "guard-bash shim == binary on $input" "$want" "$got"
done
# the deny arm must really deny, else the equality above holds trivially for two empty strings
assert_contains "guard-bash binary denies force-push to main" '"permissionDecision":"deny"' "$(printf '%s' "$deny_cmd" | "$BIN" guard-bash 2>&1)"
w_deny='{"tool_name":"Write","tool_input":{"file_path":".env","content":"x"}}'
assert_eq "block-secrets shim == binary on .env write" \
  "$(printf '%s' "$w_deny" | "$BIN" block-secrets 2>&1)" \
  "$(printf '%s' "$w_deny" | bash "$tmp/present/block-secrets-bin.sh" 2>&1)"
assert_contains "block-secrets binary denies .env write" '"permissionDecision":"deny"' "$(printf '%s' "$w_deny" | "$BIN" block-secrets 2>&1)"

ts_report
