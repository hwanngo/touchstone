#!/usr/bin/env bash
BIN="$(cd -P "$(dirname "${BASH_SOURCE[0]}")" && pwd)/bin/touchstone-hook"
[ -x "$BIN" ] && exec "$BIN" block-secrets
printf '%s\n' '{"systemMessage":"touchstone: the block-secrets hook binary is missing, so the write guard is OFF. Build it into .claude/hooks/bin/touchstone-hook (see cmd/touchstone-hook)"}'
exit 0
