# Blocking agent hooks in Go — design

**Date:** 2026-12-10 · **Status:** implemented (phase 1) · **Decision record:** [ADR-0001](adr/0001-go-for-blocking-agent-hooks.md) · **Differential:** [blocking-hooks-go-phase1-flips.md](blocking-hooks-go-phase1-flips.md)

The ADR records *what* was decided and why. This spec is the implementation detail: module
layout, the policy substrate, how parity is proven, and what lands in which phase.

## 1. Scope

| In | Out |
|---|---|
| `hooks/guard-bash.sh` (1117 lines) | `hooks/format-touched.sh` (183) |
| `hooks/block-secrets.sh` (107) | `hooks/audit-touched.sh` (35) |
| `hooks/lib/secret-paths.sh` (58) | `hooks/touchstone-context.sh` (33) |
| | `hooks/nudge-ci.sh` (13) |

1282 lines in, 264 left in bash. The two in-scope hooks are exactly the two that **deny**; the
four out-of-scope hooks only warn. That is the boundary: a wrong decision in a blocking guard
stops the agent or lets a policy violation through, while a wrong decision in a warn-only hook
prints a worse message.

`secret-paths.sh` is in scope because both blocking guards source it. Porting one guard and not
the other would leave the `.env`-family definition duplicated across Go and bash, where the two
can drift silently — and the two guards agreeing on which files are secret is the property that
matters.

## 2. Goals

1. Close the two documented parser gaps: command substitution and ANSI-C quoting.
2. Reproduce today's decisions first, so a port bug is never debugged alongside a deliberate change.
3. Remove `jq`/`awk`/`sed`/`perl` from the blocking path.
4. Stop violating `standards/languages/shell.md` §8 in the kit's own enforcement code.

Non-goals: removing `jq` from the kit entirely (needs the four warn-only hooks, a later decision);
publishing release binaries (a distribution change, with its own L3 obligations); making the guard
a sandbox (it stays advisory — an AST narrows the gap between what is written and what runs, it
does not close it, because the guard still never executes the command).

## 3. Module layout

```text
go.mod                          module path + Go/toolchain pin (§4)
cmd/touchstone-hook/main.go     subcommand dispatch, stdin→stdout, recover() → fail-open
internal/hookio/                payload decode + decision encode; replaces all jq use
internal/secretpath/            the .env-family definition; one source for both guards
internal/guardbash/             Bash-command policy over the mvdan.cc/sh AST
internal/blocksecrets/          Write/Edit/MultiEdit/NotebookEdit path + content policy
```

Invocation, one subcommand per hook event:

```text
touchstone-hook guard-bash       # PreToolUse(Bash)
touchstone-hook block-secrets    # PreToolUse(Write|Edit|MultiEdit|NotebookEdit)
```

The I/O contract is unchanged from the bash hooks: read the hook payload as JSON on stdin, write
decision JSON on stdout, **always exit 0**. Two invariants carry over verbatim from
`hooks/README.md`, and both are load-bearing:

- **Fail open.** A malformed payload, an unparseable command, or an internal error lets the action
  proceed. In Go this means a `recover()` at the `main` boundary: a panic in policy code must
  surface as "allow, and say the guard is off", never as a crash.
- **Fail open is not fall silent.** A guard that cannot act must say so via `systemMessage`.
  `hooks/README.md` records what happens otherwise: `format-touched.sh` was a silent no-op in
  every standards-compliant repo "for exactly as long as nobody checked".

## 4. Dependencies and pinning

- `mvdan.cc/sh/v3 v3.15.0` — the parser behind `shfmt`.
- Go pinned at `go 1.27.0` / `toolchain go1.27.4` in `go.mod`, per
  `standards/languages/golang.md`'s `go get go@X toolchain@goX` pattern. 1.27.4 is the current
  local toolchain; the standard's `go1.24` is example text, not a ceiling. `actions/setup-go`
  reads the directive, so CI and local builds agree by construction, and Dependabot's `gomod`
  ecosystem moves it from then on.
- Build flags are not optional, they are the standard's: `CGO_ENABLED=0`, `-trimpath`,
  `-ldflags "-s -w -X main.version=<VERSION>"`, with `VERSION` read from the kit's `VERSION` file
  so `touchstone-hook --version` matches the submodule pin an adopter vendored.

## 5. Policy substrate: what the AST changes

The bash guard scans bytes and must *reconstruct* structure. The Go guard is handed structure and
must *interpret* it. These are different problems, and the difference is the point.

Verified by parsing the exact cases `guard-bash.sh`'s header gives up on:

| Input | `mvdan.cc/sh` yields | Work left |
|---|---|---|
| `git push $'\x2d\x2dforce' origin main` | `SglQuoted{Dollar:true, Value:"\\x2d\\x2dforce"}` | **Decode needed** — the node is identified, the value is raw |
| `git push "--force" origin main` | `DblQuoted{Parts:[Lit("--force")]}` | none; free |
| `git push --f""orce origin main` | `Lit("--f") + DblQuoted{} + Lit("orce")` | join literal parts |
| `$(echo git) push --force origin main` | command word is `*CmdSubst` | **policy choice** — the guard can now detect "command word unknowable" |
| `cat secrets.txt > ".env"` | redirect is **not** in `CallExpr.Args` | read `Stmt.Redirs`, not argument positions |
| `( git push --force )` | inner `CallExpr` reached by `syntax.Walk` | none; free |
| `sudo -u deploy git push --force` | one flat `CallExpr` | wrapper-skipping logic still needed |

Three consequences for the implementation:

1. **The segmenter disappears entirely.** `syntax.Walk` over the parsed file reaches every
   `CallExpr` inside pipelines, `&&`/`||` lists, subshells, brace groups, `case` arms, loop bodies
   and background commands. The awk pass, the dual `out`/`raw` views, and the conditional
   separator rules for `&`, `|`, `{` and `}` — all of which exist only to rebuild structure from
   text — have no Go counterpart. This is where most of the 1117 lines go.
2. **Redirect handling moves.** The `.env`-write rule currently reads a positional text view to
   tell a real redirect target from the same word appearing in prose (`echo "update .env" > notes.txt`).
   On the AST a redirect target is a different node from an argument, so the distinction is
   structural rather than positional.
3. **ANSI-C needs a decoder.** `\xNN`, `\NNN`, `\uNNNN`, `\UNNNNNNNN` and the single-character
   escapes, as bash defines them. Bounded, pure, and table-testable — roughly 40 lines plus tests.
   It is the one piece of real new logic the port adds.

The wrapper set (`sudo`, `doas`, `env`, `command`, `timeout`, `nice`, …), the shell-keyword
skipping (`if`, `!`, `while`, …), the path-qualified command word (`/usr/bin/git`, `./bin/git`) and
every rule in the deny set carry over as *policy*, unchanged in meaning. `hooks/README.md`'s deny
table is the specification for that policy and is not re-derived here.

## 6. How parity is proven

The corpus is the specification — not the bash source. Four layers, in increasing breadth:

1. **Go unit tests**, table-driven, per package. `internal/secretpath` is pure functions and is
   the easiest to pin down exhaustively; the ANSI-C decoder likewise.
2. **The existing 343 decision-table rows, replayed unchanged** (196 deny, 147 allow in
   `tests/hooks/guard-bash.test.sh`). `tests/lib/hookcase.sh::hook_decision` pipes a payload into
   a *script* and reads the decision from stdout JSON, so a three-line shim that `exec`s the binary
   makes every existing row exercise the real binary end to end, JSON I/O included. No row is
   copied into Go testdata; a copy is a second source of truth that can drift.
3. **The differential gate.** `just diff-decisions <baseline>` → `tests/tools/diff-decisions.sh`,
   which takes two hook scripts and prints every corpus input where their decisions differ. Its
   three positive controls apply to a Go-vs-bash run exactly as to a bash-vs-bash one, and all
   three matter here: `MIN_CORPUS` (refuse a thin corpus), `MIN_DENIES` (revision B must deny
   something, or `jq` being absent would read as "all allow" and the diff would be vacuously
   empty), and `CONTROL_CMD` (both revisions must deny one fixed input *before* the corpus loop —
   it exists because a baseline that silently was not running once manufactured a rich-looking
   diff out of every corpus deny).
4. **Fuzzing — new, and the reason it is worth listing.** `go test -fuzz` on `internal/guardbash`,
   seeded from `gen-corpus.sh`'s NUL-delimited output. Two invariants: the guard never panics, and
   never allows an input that a rule denies in canonical form. Bash offered no way to do this; the
   guard's entire job is adversarial input.

Per `tests/tools/diff-decisions.sh`'s own GATE comment, the differential run is **human-invoked
before landing**, not a default-path `ci` gate, and that stays true. Layers 1, 2 and 4 run in CI.

### Phase 1 exit criterion

Every flip printed by `diff-decisions.sh` is triaged into exactly one class:

- **Port bug** — the Go guard is wrong. Must be zero to exit phase 1.
- **AST is right, bash was wrong** — recorded, deferred to phase 2, and listed in the phase 2
  change with its corpus input. `git push "--force" origin main` is the known candidate.

An empty diff is the target, not the criterion. Forcing the AST to reproduce a text-scanner bug
would mean deliberately making the guard worse, which is the opposite of the reason for the port.

## 7. CI

A new `go` job in `.github/workflows/ci.yml`, following the conventions the existing six jobs
already set: `step-security/harden-runner`, `actions/checkout` and `actions/setup-go`, **all
pinned by SHA with a version comment** — the repo's own `workflows` job runs zizmor and pinact, so
an unpinned action fails the kit's own gate.

- `golangci-lint` configured from `templates/golangci.yml`, which the kit already ships (standard
  preset: govet, staticcheck, errcheck, ineffassign, unused).
- `gofumpt -l` — not `gofmt`. `hooks/format-touched.sh` already standardises on gofumpt for `.go`.
- `go test ./...` including the replayed decision table and the fuzz seeds (`-run` corpus, not a
  timed fuzz campaign, in per-push CI).
- **The new job must be added to the `ci-required` aggregator.** A job absent from it is green and
  gates nothing — the exact silent-no-op class this repo's comments warn about repeatedly.

`justfile` grows `build` (and `fmt`/`setup` while there), which is also what
`standards/practices/collaboration.md` §5's task-runner contract requires of every repo and which
`.touchstone.toml` lists as an open L1 failure. `.github/dependabot.yml` gains the `gomod`
ecosystem; because the kit's dependabot config is a declared `diverge` entry against the adopter
template, that change must be re-declared with `scripts/check-sync.sh --print-diverge`.

## 8. Install and distribution

`scripts/init.sh --with-hooks` currently copies `hooks/*.sh` and `hooks/lib/*.sh` into the
adopter's `.claude/hooks/`. It gains a build step:

```text
.touchstone/ (pinned submodule, source)  →  go build  →  .claude/hooks/bin/touchstone-hook
```

Four requirements on that step, each for a stated reason:

- **Output never goes inside `.touchstone/`.** Writing into the submodule dirties the pin the
  adoption model rests on — the same reason `format-touched.sh` refuses to format files there.
- **`.claude/hooks/bin/` is gitignored in the adopter repo.** It is a build artifact.
- **Go missing is a warning, not a failure.** `init.sh` prints the exact install command and
  continues; hooks are opt-in and the rest of `init.sh` is still useful. This mirrors
  `format-touched.sh`'s existing "says `go install mvdan.cc/gofumpt@latest`" behaviour.
- **A shim stays, for one reason only.** `settings.json` could point straight at the binary, and
  that is where the per-call saving lands — no shell on the hot path at all. But a missing binary
  would then hand Claude Code nothing: fail-open *and* silent, which `hooks/README.md` rejects
  outright. So a four-line shim remains whose sole job is: binary present → `exec` it; absent →
  emit the fixed `systemMessage` that the guard is OFF, exit 0. The message is a constant JSON
  string, so no `jq` re-enters the blocking path.

## 9. What this closes, and what it does not

`.touchstone.toml` names four open L1 conformance failures holding the kit at `level = 0`:

| L1 failure | Effect of this work |
|---|---|
| scripts over ~100 lines not rewritten (*"guard-bash.sh alone is over 1000 lines"*) | closed **when phase 2 lands and the bash files are deleted**, not before |
| no `docs/adr/` record for significant decisions, *including "bash-only architecture"* | ADR-0001 starts the record; this port reverses that very decision |
| `justfile` lacks `setup`/`fmt`/`build` | `build` is required by this work anyway; add all three |
| tracked scripts omit `-e` in the safety preamble — **55 of 62** today (the kit's note records 52 of 61, measured 2026-08-17; the tree has grown since) | **not addressed.** Two of the three files removed here are `-e`-less, so the ratio improves by two; the convention in the scripts that remain is untouched |

The first item is worth stating precisely: keeping the bash guards alive past phase 2 would leave
the failure open. The deletion is the closure, not the port.

## 10. Risks

- **Parity cannot be read off a diff.** An AST walk and a text scan have no line-by-line
  correspondence, so confidence comes only from corpus breadth. Mitigation: `gen-corpus.sh`
  already generates a cross-product over quoting, redirection, fd spellings, multibyte forms,
  flag-quoting styles and command-word variants — the axes nine review rounds converged on — and
  fuzzing extends beyond it.
- **The ANSI-C decoder is new logic in a security-relevant path.** It is the one place where the
  port can introduce a vulnerability that bash never had, precisely because bash never looked.
  Mitigation: pure function, exhaustive table tests, fuzzed.
- **Go becomes a prerequisite for hooks.** Heavier than `jq` by two orders of magnitude.
  Accepted for now; hooks are opt-in, and prebuilt binaries remain a later option that needs no
  rework of anything in this spec.
- **The kit gains Go *source*, not a Go *dependency*.** CI already installs four Go tools
  (`shfmt`, `actionlint`, `gitleaks`, `pinact`) with `go install`, and `mvdan.cc/sh` is
  already in that trust set as shfmt — `.github/workflows/ci.yml` says so in as many words:
  "Installed with `go install`, like shfmt above and pinact below: no new action in the trust
  set." So the toolchain and the parser's provenance are both already accepted here. What is
  new is Go code the kit must lint, format and keep standards-compliant in a second language,
  and Go on an *adopter's* machine at `--with-hooks` time — which CI's use of it does not
  establish.

## 11. Phasing summary

**Phase 1** — module skeleton, `hookio`, `secretpath`, `guardbash` and `blocksecrets` at parity;
shim; `init.sh` build step; CI job wired into the aggregator; 343 rows replaying green; fuzz
targets committed; `diff-decisions.sh` run and every flip triaged with zero port bugs.
The bash hooks remain, as the differential baseline.

**Phase 2** — command substitution and ANSI-C quoting analyzed; the deferred flips from phase 1
landed as intended changes, each documented with its corpus input; `hooks/README.md`'s "NOT
analyzed" paragraph rewritten to say what *is* now analyzed and what still is not; the three bash
files deleted; `.touchstone.toml` re-derived.
