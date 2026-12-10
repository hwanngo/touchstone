#!/usr/bin/env bash
# Gate: the Go hook binary builds from `just build` and the two *-bin.sh shims behave.
#
#   - `just build` produces a binary whose `--version` is the VERSION file's contents
#   - a shim with the binary absent allows (empty stdout is NOT enough: it must emit a
#     systemMessage saying the guard is OFF) and exits 0
#   - a shim with the binary present decides exactly as the binary does
#
# NOT COVERED: scripts/init.sh and templates/claude-settings.json are deliberately untouched in
# phase 1 (the installed hooks stay bash), so no row here asserts install-time wiring.
# `just build` and go are required for the build rows; absent, those rows SKIP loudly rather than
# pass.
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

if ! command -v go >/dev/null 2>&1 || ! command -v just >/dev/null 2>&1; then
  ts_skip "just build rows" "go or just not installed"
  ts_report
  exit $?
fi

# --- just build ---
(cd "$KIT" && just build >"$tmp/build.log" 2>&1)
assert_eq "just build exits 0" "0" "$?"
BIN="$KIT/bin/touchstone-hook"
assert_eq "binary --version is the VERSION file" "$(tr -d '[:space:]' <"$KIT/VERSION")" "$("$BIN" --version 2>/dev/null)"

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
