# 0001. Go for the blocking agent hooks

- **Status:** Proposed
- **Date:** 2026-12-10
- **Deciders:** hwanngo

## Context

`hooks/guard-bash.sh` is 1117 lines of bash. To decide whether to deny a `Bash` tool call it
implements, by hand, a shell tokenizer: an `awk` pass that tracks quote state across the whole
buffer, splits the command into segments on `; && || | |& &` and on the grouping constructs
`( ) { }`, and builds two parallel views of the same bytes (`out`, redacted; `raw`, whitelisted)
from one scan so that a quoted write target stays recoverable without letting the raw view smuggle
shell structure. `hooks/block-secrets.sh` (107 lines) guards the `Write`/`Edit`/`MultiEdit`/
`NotebookEdit` path, and shares the `.env`-family definition with it through
`hooks/lib/secret-paths.sh` (58 lines).

That design is as careful as bash allows, and its own header records where bash runs out: command
substitution (`$(…)`, backticks) and ANSI-C quoting (`$'\x2d\x2dforce'`) are **not analyzed**,
because the shell decodes them to a different string than the one written. The file says so
plainly and calls itself an advisory guard, not a sandbox.

This is not a new or external judgement. `standards/languages/shell.md` §8 states as a **hard
rule** that a script be rewritten once it exceeds ~100 lines, needs arrays-of-structs, parses
JSON, or requires real error handling with recovery logic. `guard-bash.sh` meets all four at once:
1117 lines; a dual-view segment table that is an array-of-structs in all but name; `jq` used 28
times across `hooks/` to parse the hook payload, far past the "one-liner JSON extraction" that §8
permits; and a fail-open contract with degradation paths. The same section's routing table sends
"CLI tool / daemon / typed config" to `standards/languages/golang.md`.

`.touchstone.toml` already names this as one of the four open L1 conformance failures that hold
the kit at `level = 0`: *"several scripts exceed the ~100-line threshold standards/languages/
shell.md §8 sets for rewriting in Python/Go without being rewritten (hooks/guard-bash.sh alone is
over 1000 lines)"*. The kit therefore fails its own hard rule in the one file whose job is to
enforce rules.

Options considered:

1. **Keep bash, document the limits.** Status quo. Costs nothing, closes nothing, and leaves the
   kit's headline standard violated by the kit's own enforcement code.
2. **Rewrite in Python.** §8 routes JSON parsing to Python. But the hook runs on *every* `Bash`
   tool call, so interpreter start-up is paid on the hot path, and Python needs an environment on
   the adopter's machine at hook time — the problem `format-touched.sh` already documents when it
   has to resolve project-local tooling.
3. **Rewrite in Go against a real shell parser.** `mvdan.cc/sh/v3/syntax` is the parser behind
   `shfmt`. A single static binary, no interpreter, and the two documented gaps become reachable
   because the construct arrives as a typed AST node instead of bytes to be re-scanned.
   Neither the toolchain nor the parser is new to this repo: CI already installs `shfmt`,
   `actionlint`, `gitleaks` and `pinact` with `go install`, and pins `shfmt` at
   `mvdan.cc/sh/v3/cmd/shfmt@v3.13.1` — the same module, already in the kit's trust set.

Option 3 was verified before this record was written, by parsing the exact cases the bash header
gives up on (see the Decision section for what the AST does and does not provide).

## Decision

We will rewrite the two **blocking** `PreToolUse` guards, and the path definition they share, as
one Go binary built from the vendored kit source:

- `hooks/guard-bash.sh` → `internal/guardbash`
- `hooks/block-secrets.sh` → `internal/blocksecrets`
- `hooks/lib/secret-paths.sh` → `internal/secretpath`, the single source for both guards
- payload decode / decision encode → `internal/hookio`, which is what removes `jq` from the
  blocking path
- one entry point, `cmd/touchstone-hook`, dispatching on a subcommand per hook event

The four **warn-only** hooks (`format-touched`, `audit-touched`, `touchstone-context`,
`nudge-ci`) stay in bash for now. The subcommand layout is chosen so that porting them later is
additive and needs no rework.

The binary is built from `.touchstone/` by `scripts/init.sh --with-hooks` into
`.claude/hooks/bin/touchstone-hook`, never inside `.touchstone/` itself, because dirtying the
submodule breaks the pin the whole adoption model rests on. Nothing is downloaded: the source is
already present as a pinned submodule, which keeps the posture `scripts/bootstrap.sh` states
("No `curl | sh` — uses a pinned git submodule, per standards/practices/security.md") and avoids
triggering the L3 publish obligations (signed SBOM + provenance, verified on consumption) that
`standards/practices/security.md` would impose on a released binary — obligations a repo at
`level = 0` should not take on in the same change.

The work lands in two phases, because the goals conflict if attempted at once:

- **Phase 1 — parity.** The Go guards reproduce today's decisions. The existing differential
  harness is the instrument: `tests/tools/diff-decisions.sh` takes two hook *scripts*, so a
  three-line shim that `exec`s the binary lets it compare Go against bash with no change to the
  harness, and `tests/lib/hookcase.sh` replays all 343 decision-table rows against the binary for
  the same reason.
- **Phase 2 — close the gaps.** Command substitution and ANSI-C quoting become analyzable. This
  *changes decisions by design*, so it cannot share a phase with parity.

Phase 1's exit criterion is **not** an empty diff. It is that every flip `diff-decisions.sh`
prints has been triaged and classified, with no flip remaining in the "port bug" class. An AST can
be naturally right where the text scanner was wrong — `git push "--force" origin main` is the
documented example, a deny→allow regression the bash guard fought through nine review rounds — and
forcing the AST to reproduce such a bug would mean deliberately making it worse. Any irreducible
flip is justified and recorded, never hidden.

## Consequences

- **Positive:** the kit stops violating its own §8 hard rule in its enforcement code, closing one
  of the four open L1 failures. The two documented parser gaps become reachable. The `.env`-family
  definition is single-sourced across both guards instead of duplicated across two languages.
  `jq`, `awk`, `sed` and `perl` leave the blocking path. Per-call cost drops from ~41 ms of forks
  to a single process start. Fuzzing the guard (`go test -fuzz`, seeded from `gen-corpus.sh`)
  becomes possible for the first time; the guard's entire job is adversarial input.
- **Negative / trade-offs:** adopters who enable hooks need a Go toolchain where `jq` used to be
  enough — a heavier prerequisite, mitigated only by hooks being opt-in. The kit becomes polyglot,
  so `just ci` grows a Go job and the lint/format surface doubles. Parity is proven empirically
  over a corpus rather than structurally by reading a diff, because an AST walk and a text scan
  cannot be compared line by line. Two implementations coexist for the length of phase 1.
- **Follow-ups:** delete `hooks/guard-bash.sh`, `hooks/block-secrets.sh` and
  `hooks/lib/secret-paths.sh` when phase 2 lands, so the L1 item actually closes. Add the `build`
  recipe the task-runner contract requires and the new CI job to the `ci-required` aggregator — a
  job absent from the aggregator is green and gates nothing. Decide whether to port the four
  warn-only hooks, which is what would remove `jq` from the kit entirely. Prebuilt release
  binaries with SLSA provenance remain available as a later distribution change; the artifact is
  the same, only the delivery differs.
