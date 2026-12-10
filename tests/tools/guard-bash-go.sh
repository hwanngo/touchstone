#!/usr/bin/env bash
# Replay shim: run the Go port's `guard-bash` subcommand wherever a hook SCRIPT is expected.
#
# tests/lib/hookcase.sh's hook_decision takes a script path and `bash`es it. Pointing HOOK at
# this file replays the existing 343-row bash decision table against the binary unchanged —
# which is how parity is proven: by the same rows deciding the same way, not by reading a diff.
# `exec` so the binary owns stdin/stdout/stderr directly; the harness turns any stderr byte into
# a failing row, and a wrapper of our own would be one more thing able to produce one.
#
# THE BINARY IS RESOLVED FROM THIS FILE'S OWN LOCATION, never from `.`, and that is load-bearing
# rather than stylistic: three assertions in tests/hooks/guard-bash.test.sh mktemp a directory
# and `cd` into it before calling the hook, to pin that the guard's answer does not depend on
# what the current directory happens to contain. A `./bin/touchstone-hook` here would fail
# exactly those three, and the failure would read as a parity bug in the guard rather than as a
# path bug in the harness.
set -uo pipefail

DIR="$(cd -P "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec "${TOUCHSTONE_HOOK_BIN:-$DIR/../../bin/touchstone-hook}" guard-bash
