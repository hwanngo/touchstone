#!/usr/bin/env bash
# Replay shim: run the Go port's `block-secrets` subcommand wherever a hook SCRIPT is expected.
#
# tests/lib/hookcase.sh's write_decision/multiedit_decision/notebook_decision take a script path
# and `bash` it. Pointing HOOK at this file replays the existing bash write-guard suite against
# the binary unchanged — which is how parity is proven: by the same rows deciding the same way,
# not by reading a diff. `exec` so the binary owns stdin/stdout/stderr directly; the harness
# turns any stderr byte into a failing row, and a wrapper of our own would be one more thing
# able to produce one.
set -uo pipefail

DIR="$(cd -P "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec "${TOUCHSTONE_HOOK_BIN:-$DIR/../../bin/touchstone-hook}" block-secrets
