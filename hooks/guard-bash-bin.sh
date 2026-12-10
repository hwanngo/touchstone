#!/usr/bin/env bash
BIN="$(cd -P "$(dirname "${BASH_SOURCE[0]}")" && pwd)/bin/touchstone-hook"
[ -x "$BIN" ] && exec "$BIN" guard-bash
printf '%s\n' '{"systemMessage":"touchstone: the guard-bash hook binary is missing, so the Bash guard is OFF. Build it into .claude/hooks/bin/touchstone-hook (see cmd/touchstone-hook)"}'
exit 0
