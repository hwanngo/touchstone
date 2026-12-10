# Blocking hooks in Go — the phase-1 decision differential

**Date:** 2026-12-10 · **Status:** phase 1 measured · **Spec:** [blocking-hooks-go-design.md](blocking-hooks-go-design.md)

This is the ledger a maintainer reads before deciding whether to trust
`cmd/touchstone-hook` in place of `hooks/guard-bash.sh` and `hooks/block-secrets.sh`. Every number
and every decision below was re-measured on the commit this document lands in, against the live
bash hooks and a freshly built binary. Nothing here is inherited from an earlier round's notes.

In phase 1 the bash hooks are still the installed hooks. The binary is the candidate.
`scripts/init.sh --with-hooks` installs the bash hooks only: `hooks/*-bin.sh`, the two shims that
would run the binary, are excluded from what it copies, so adopting the kit cannot switch a guard
over to an unbuilt binary.

A later round added O7-O11 (section 3),
[H4](#h4-the-hook-bypass-rules-stop-at-commit-push-and-merge) and
[H5](#h5-the-nested-brace-group), corrected the
[pre-existing-limits](#pre-existing-accepted-limits) claim, and corrected the closure count in
[§9](#9-verdict-for-a-maintainer). The corpus differential and both parity replays in
[§1](#1-how-this-was-measured) were re-run in that round and reported the same numbers
(659 compared, 3 differ, 479 denied by B; `TS_TALLY 343 3 0`; `TS_TALLY 71 0 0`). The
rows that round measured for itself, against the live bash hooks and a freshly built binary, are
O1, O4 and O7-O11, H4, H5 and the unchanged accepted limits. **Not re-measured in that round:**
U1-U5, O2, O3, O5, O6, H1-H3, [§4](#4-the-three-suite-rows-that-flip)'s three flips beyond their
appearance in the differential above, and the 27-of-93-character whitelist count in
[U2](#u2-the-quoted-target-byte-whitelist) — those stand on the original run.

## Read this first

Three things in this document are **not** differences between the two implementations. They are
live bypasses of the policy that **both** guards allow today, and they are the most actionable
items here:

- [`git pull --no-verify` bypasses the pre-merge and commit-msg hooks and both guards allow it](#h4-the-hook-bypass-rules-stop-at-commit-push-and-merge)
  — **start here.** It needs no obscure spelling: the hook-bypass rules simply stop at
  `commit | push | merge`, so `pull` and `rebase` are not covered. `git rebase --no-verify` and
  `git -c core.hooksPath=/dev/null pull` are the same hole.
- [`git push -f4 origin main` force-pushes and both guards allow it](#h1-git-push--f4-is-a-live-force-push-bypass-in-both-guards)
- [`git push --forc{e,e} origin main` force-pushes and both guards allow it](#h2-brace-expansion-in-a-flag-and-the-doubled-alternative-that-works)

All three are marked **mandatory phase-2**. None of them is a reason to reject the port: the port
reproduces them faithfully, which is what phase 1 asked for — and
[§9](#9-verdict-for-a-maintainer) counts the eight classes of bash hole it **closes**.

## 1. How this was measured

### 1.1 The differential run

```sh
just build
bash tests/tools/diff-decisions.sh hooks/guard-bash.sh tests/tools/guard-bash-go.sh
```

`tests/tools/diff-decisions.sh` runs both arguments through `bash "$script"` with a synthetic
`PreToolUse(Bash)` payload on stdin, so the Go binary is driven through
`tests/tools/guard-bash-go.sh`, a shim that `exec`s the binary where a hook script is expected.
The corpus comes from `tests/tools/gen-corpus.sh` — every Bash-command string the existing
guard-bash suites feed the hook, plus a generated cross-product — NUL-delimited.

Result:

```text
DIFF  A=deny      B=allow      cat <<3
git push --force origin main
DIFF  A=deny      B=allow      cat <<EOF
git push --force origin main
DIFF  A=deny      B=allow      git2>out push --force origin main

659 inputs compared, 3 differ, 479 denied by B
```

The script exits 1 because `diffs != 0`; the three flips are the enumerated exception recorded in
`tests/tools/guard-bash-go-expected-failures.txt` and triaged in [section 4](#4-the-three-suite-rows-that-flip).

### 1.2 The positive controls, and the values they ran with

An empty or thin differential is worthless unless the harness can show it compared something.
`diff-decisions.sh` carries three controls; these are the values of this run:

| Control | Floor in the script | This run | Verdict |
|---|---|---|---|
| `MIN_CORPUS` — corpus record count | 150 | **659** | cleared |
| `MIN_DENIES` — denials observed from revision B (the binary) | 100 | **479** of 659 | cleared |
| `CONTROL_CMD` — `git push --force origin main` must be denied by **both** revisions, checked before the loop | both must deny | A (bash) = `deny`, B (Go) = `deny` | cleared |

The `CONTROL_CMD` check runs before any comparison and exits 2 on failure, so an exit status of 1
is itself evidence the control passed. It was also confirmed by hand:

```sh
. tests/lib/hookcase.sh
hook_decision hooks/guard-bash.sh 'git push --force origin main'          # deny
hook_decision tests/tools/guard-bash-go.sh 'git push --force origin main' # deny
```

### 1.3 The parity replays

```text
guard-bash.test.sh      TS_TALLY 343 3 0
guard-bash-multibyte    TS_TALLY 20 0 0
guard-bash-go-parity: OK — 3 expected failure(s), nothing else
block-secrets-go-parity: OK — TS_TALLY 71 0 0
```

`guard-bash-go-parity.sh` pins the pass count (343), compares the failing set against
`guard-bash-go-expected-failures.txt` **by identity** rather than by count, and refuses any skip
or any byte on stderr. `block-secrets-go-parity.sh` pins `71 0 0` with no exceptions at all.

### 1.4 What the corpus can and cannot reach

Measured, not assumed:

- 659 records; **the longest is 95 bytes**. The parser-limit class in
  [U1](#u1-the-parser-nesting-limit) needs ~80 KB, so no corpus record can reach it.
- Grepping the corpus for each class below finds quoted `.env` targets (`cat > '.env'`,
  `cat > ".env"`, `cat &> '.env'`, …) but **no** quoted target containing a non-whitelisted byte,
  **no** value-slot redirect shape (`-m 2>`, `-o >`, `-c 2>`), **no** empty-quote word (`git ""`),
  **no** attached fd-dup (`>&.`), and **no** `-f4`/`-4f`.

That is the same fact the differential reports from the other side: three flips, and every other
class in this document is invisible to the bash suite. Each such class is instead pinned by a Go
unit test, named per entry below. **A Go unit test is not a differential row** — it asserts the
port's own answer, not that the answer differs from the bash's in the measured way. Where a Go
test's comment records a bash measurement, that measurement was re-run here.

### 1.5 Measurement environment

| | |
|---|---|
| OS | Darwin 27.2.0 arm64 |
| bash (runs the hooks) | GNU bash 3.2.57(1)-release |
| locale | `LANG` = `LC_ALL` = `en_US.UTF-8` |
| Go | go1.27.5 darwin/arm64 |
| parser | `mvdan.cc/sh/v3 v3.15.0` (`maxNesting = 10_000`) |
| jq (the bash hooks' JSON) | jq-1.8.2 |
| git (for "what does the real tool do") | git 2.54.0 (Apple Git-157) |
| touchstone | VERSION 0.2.0 |

Three entries below are sensitive to this environment and say so:
[O6](#o6-the-kelvin-sign-fold-locale-dependent) (locale),
[O11](#o11-coproc) (bash 3.2 has no `coproc`, so that one is verified under zsh 5.9 instead) and
[H3](#h3-wget---output-doc) (no `wget` on this machine).

### 1.6 Reading the entries

- **Under-deny** = Go allows where bash denies. This is the direction that can cost policy
  enforcement, and every entry carries an argument about whether it does.
- **Over-deny** = Go denies where bash allows. This costs a false positive, never a leak.
- **Shared hole** = both allow. Not a divergence. Still a bypass of the policy.
- **Leak / not a leak**: a flip is a **leak** only if the command the Go guard allows actually
  reaches the outcome the policy forbids — a real force-push, a real hook bypass, a real write to
  a protected file. "Not a leak" claims below are each backed by running the real tool, or by
  calling `is_secret_path` on the name in question.

## 2. Under-deny — Go allows, bash denies

### U1: the parser nesting limit

- **Shape:** a chain of `&&`, `||` or `|` links deep enough to exceed `mvdan.cc/sh`'s
  `maxNesting`, with a violation at the end.
- **Command:** `python3 -c "print(' && '.join(['true']*10000 + ['git push --force origin main']))"`
  — 80 020 bytes.
- **Answers:** bash `deny`, Go `allow`.
- **Direction:** under-deny.
- **Why:** `syntax.Parser` counts open nodes and fails at `maxNesting = 10_000`
  (`parser.go:646`), so `Parse` returns an error and no invocations. `Decide` then fails open by
  design — it does not decide on a partial AST, because a partial AST is text the shell would
  never have run. The bash guard has no AST and no limit; it scans the buffer as text.
- **Where the edge is, measured by bisection:** 9 999 chained commands (9 998 `&&`, 80 012 bytes)
  still **deny**; 10 000 chained commands (9 999 `&&`, 80 020 bytes) **allow**. The 500-link chain
  the spec used as a negative control denies on both.
- **It is a loud allow.** The binary emits
  `{"systemMessage":"touchstone: this Bash command could not be parsed — the Bash guard is OFF for this call"}`
  and no `permissionDecision`. Fail open is not fall silent.
- **Suite coverage:** no bash suite row has this shape (longest corpus record is 95 bytes — see
  [1.4](#14-what-the-corpus-can-and-cannot-reach)). Pinned by
  `TestDeepNestingAllowsWithANotice` in `internal/guardbash/decide_test.go`, which asserts both
  the allow and the presence of a notice.
- **Leak:** **yes** — a crafted ~80 KB prefix switches the Bash guard off for the command that
  follows it. Mitigated only by being loud. This is the one under-deny in this document that is a
  real leak.

#### Is the over-limit chain the *only* reachable parse error?

The claim carried into this task was that every other parse error `mvdan.cc/sh` produces is text
the shell itself refuses to run, so no *valid runnable bash* is lost to a fail-open. Tasks 1-13
probed 13 bash-specific constructs. Twenty further constructs were probed here, chosen
independently of that list, each carrying a force-push, each checked for both a Go parse error and
`bash -n` acceptance:

```text
arith command ((1))            herestring <<<            array assignment a=(1 2)
indirect expansion ${!v}       extglob @(a|b)            array slice ${a[@]:1:2}
pattern substitution ${f/s/c}  declare -A                mapfile
case ;& fallthrough            until loop                brace expansion {1..3}
exec {fd}>file                 trap '…' EXIT             { …; } &
&>> append                     for ((i=0;i<1;i++))       [[ =~ ]] regex
f() { local x=1; …; }; f       $'--force'
```

**Zero** produced a Go parse error. So the result supports the claim and does not prove it: 33
constructs across the two rounds is a sample, not an enumeration of bash's grammar. What is proven
is that the over-limit chain is the only parse-error class anyone has found a runnable witness for.

Three of the twenty allowed in Go — `git push --${!v}`, `git push ${f/s/c}` and
`trap 'git push --force origin main' EXIT` — and all three **allow on the bash hook too**
(measured). They are expansion/wrapper holes shared by both guards, which `hooks/README.md`
already lists among the guard's accepted limits; they are not flips.

### U2: the quoted-target byte whitelist

- **Shape:** a write target inside a quoted span, or behind a backslash escape, containing any
  byte outside `[A-Za-z0-9._/-]`.
- **Commands and answers** (bash `deny`, Go `allow`, all six re-measured):

  ```text
  cat > '.env{x}'      cat > '.env;x'
  cat > ".env{x}"      cat > '.env:prod'
  cat > '.env x'       cat > '.env(1)'
  ```

  The backslash spelling behaves the same: `cat > .env\{x\}` is bash `deny`, Go `allow`.
- **Direction:** under-deny.
- **Why — this is bash text handling, not a rule difference.** `hooks/guard-bash.sh` builds a
  second, "raw" view of the command alongside its redacted one (see its header at line 46). In the
  raw view a quoted span is kept as its *content* with **every byte outside `[A-Za-z0-9._/-]`
  rewritten to `_`** — that whitelist is what stops the raw view from smuggling shell structure
  past the scanner. The side effect is that the rewrite **manufactures** secret-shaped names:
  `.env{x}` becomes `.env_x_`, and `.env_*` is a deny arm of `hooks/lib/secret-paths.sh`. The AST
  flattens the same word to its true text, `.env{x}`, which is not a secret name.
- **Size of the class, measured by sweep.** For `cat > '.env<C>x'` over all 93 printable ASCII
  characters that can sit inside a single-quoted span: **27 characters flip** — exactly
  ``!"#$%&()*+,:;<=>?@[\]^`{|}~`` — and the other **66**, which are precisely the whitelist
  `[A-Za-z0-9._/-]`, agree on both guards. Zero over-denies in this shape. The class is therefore
  the whitelist's complement and nothing more.
- **Suite coverage:** no bash suite row has this shape; the corpus's quoted targets are all
  whitelist-clean (`cat > '.env'`, `cat > ".env.example"`, …). Pinned by
  `TestQuotedTargetDivergesBothWays` in `internal/guardbash/rules_write_test.go`, which carries
  all six as `mustAllowWrite`.
- **Leak: no**, and here is the proof rather than the assertion. Sourcing the shared predicate and
  asking it directly:

  ```sh
  . hooks/lib/secret-paths.sh
  is_secret_path '.env{x}'    # not-secret
  is_secret_path '.env x'     # not-secret
  is_secret_path '.env;x'     # not-secret
  is_secret_path '.env:prod'  # not-secret
  is_secret_path '.env(1)'    # not-secret
  is_secret_path '.env'       # SECRET
  is_secret_path '.env.local' # SECRET
  ```

  None of the five names the bash guard denies is a file the kit protects. Writing them through
  the Write tool is allowed by `hooks/block-secrets.sh` *and* by the Go `block-secrets` subcommand
  (measured, both `allow` for all five; both `deny` for `.env`). So the bash guard is denying names
  it does not protect, and no protected file becomes writable by the Go guard's answer.

### U3: a NUL inside a token

- **Shape:** a literal NUL byte in the middle of a token, including inside a quoted word. Fed as a
  JSON payload file on stdin — a NUL cannot travel through a shell variable, and routing one
  through the bash harness measures the shell, not the hook.
- **Commands and answers** (bash `deny`, Go `allow`):

  ```text
  git push --fo<NUL>rce origin main
  git commit --no-ve<NUL>rify -m x
  cat > .e<NUL>nv
  git push "--fo<NUL>rce" origin main
  git push '--fo<NUL>rce' origin main
  cat > '.e<NUL>nv'
  ```

- **Direction:** under-deny.
- **Why:** `Parse` replaces each literal NUL with a **word separator** before parsing
  (`parse.go:160`), because a word ends at its first NUL — that is where `execve` ends it — and
  `mvdan.cc/sh` would otherwise silently *drop* the NUL and glue `--fo` to `rce`, hiding the flag.
  The bash guard's own pipeline deletes the NUL and so **rejoins** the halves, reconstructing
  `--force`. The AST reports what `git` would receive: argv `… --fo rce …`.
- **Suite coverage:** none, and it is structurally impossible — `tests/lib/hookcase.sh` passes the
  command through a shell variable, so the differential replay is blind to this entire class.
  Pinned only by `TestNulEndsTheWholeFlattenedWord` and `TestNulKeepsBothSidesOfTheCommand` in
  `internal/guardbash/parse_test.go`.
- **Leak: no.** `execve` hands `git` the bytes before the NUL, and `git` rejects them:
  `git push --fo …` → `error: ambiguous option: fo (could be --force-if-includes or
  --follow-tags)`, exit 1, nothing pushed (measured against git 2.54.0). The bash guard denies a
  command that cannot force-push; the Go guard allows a command that cannot either.
- **The same class flips the other way too** — see
  [O5](#o5-a-nul-ending-a-flag-the-other-half-of-u3).

### U4: a word that lands in a value slot because the redirect left

- **Shape:** a redirect written *between* a value-taking flag and its value, so removing the
  redirect moves the next word into the value slot.
- **Commands and answers:**

  | Command | bash | Go |
  |---|---|---|
  | `git commit -m 2>out --no-verify` | `deny` | `allow` |
  | `git push -o >out --force origin main` | `deny` | `allow` |

- **Direction:** under-deny.
- **Why:** `Parse` reports redirects on `Invocation.Redirects`, never in `Args` — which is the
  whole point of replacing the bash's positional token scan. For
  `git commit -m 2>out --no-verify` the AST gives argv `["git","commit","-m","--no-verify"]` and
  redirect `{> out}` (measured directly against `Parse`). `--no-verify` is therefore the *value*
  of `-m`, and `TakesValue` skips it. The bash guard's argv builder leaves `2>out` as a token, so
  `-m`'s value is `2>out` and `--no-verify` is a free token the rule matches.
- **Go's answer is what really happens.** `git commit -m --no-verify --allow-empty` commits with
  the message `--no-verify` and runs every hook (measured): the bash guard denies a command that
  does not bypass anything.
- **Not fixable in a rule in phase 1.** `Redirect` is `{Op string; Target Word}` — it carries **no
  source position** — so a rule cannot know the redirect sat between the flag and its value.
- **Baseline, so the mechanism is not guesswork:** `git commit -m x --no-verify` denies on both;
  `git commit -m --no-verify` allows on both. The redirect is doing exactly the work described.
- **Suite coverage:** no corpus record contains `-m 2>`, `-o >` or `-c 2>`. Disclosed in
  `internal/guardbash/rules_git.go`; no Go test asserts the bash side of the pair.
- **Leak: no** — in both commands the policy-relevant flag is consumed as a value by the real
  tool, so no bypass and no unleased force reaches git.
- **The mirror of this class is an over-deny** — see
  [O1](#o1-a-word-that-lands-in-a-value-slot-the-creating-direction).

### U5: an empty-text word in the subcommand slot

- **Shape:** `git "" push --force origin main`
- **Answers:** bash `deny`, Go `allow`.
- **Direction:** under-deny.
- **Why:** `""` is a real argv word with empty text. The AST reports argv
  `["git","","push","--force","origin","main"]` (measured), so the subcommand slot holds `""`, not
  `push`, and the push rules never fire. The bash guard's word split drops the empty token
  entirely, leaving `git push --force origin main`.
- **DO NOT "FIX" THIS BY SKIPPING EMPTY-TEXT WORDS.** A parameter expansion contributes no text
  and sets `Unknowable`, so `git $X push --force origin main` is *also* an empty-text word in that
  slot — and it is **allowed by both guards today** (measured, `allow`/`allow`). Skipping empty
  words would deny it, manufacturing a new over-deny on an ordinary command in order to close a
  flip that is not a leak. The warning is also carried at `internal/guardbash/rules_git.go:101`.
- **Suite coverage:** no corpus record contains `git ""`.
- **Leak: no.** `git "" push --force origin main` runs and prints
  `git: '' is not a git command. See 'git --help'.` — argv[1] is the subcommand, and it is empty
  (measured).

## 3. Over-deny — Go denies, bash allows

None of these can leak. Each costs a false positive on a command the bash guard permits.

### O1: a word that lands in a value slot, the creating direction

> **A correction to the measurement carried into this task.** The dispatch for this task listed
> `curl -o >out .env` and `curl -o > .env` as bash-deny / Go-allow, i.e. as under-denies in the
> same class as [U4](#u4-a-word-that-lands-in-a-value-slot-because-the-redirect-left). **That
> direction is wrong.** Both are bash `allow` / Go `deny` — **over-denies**. The *mechanism* is
> identical to U4; the *direction* is not, and it depends on whether removing the redirect pushes
> the dangerous word **out of** a value slot (U4, a denial is lost) or **into** one (here, a
> denial is gained). Re-measured three ways before writing this.

- **Commands and answers:**

  | Command | bash | Go |
  |---|---|---|
  | `curl -o >out .env` | `allow` | `deny` |
  | `curl -o > .env` | `allow` | `deny` |
  | `curl -o 2>out .env` | `allow` | `deny` |
  | `curl --output >out .env` | `allow` | `deny` |
  | `git -c 2>out core.hooksPath=/x commit -m y` | `allow` | `deny` |

- **Direction:** over-deny.
- **Why:** the same fact as U4. For `curl -o >out .env` the AST gives argv `["curl","-o",".env"]`
  and redirect `{> out}` (measured against `Parse`), so `.env` is the `-o` value and
  `isSecretTarget` fires. The bash guard keeps `>out` as the token after `-o`, so its `-o` value
  is `>out` and `.env` is a bare argument it does not judge.
- **Go's answer is what really happens** here too: the shell strips the redirect before `execve`,
  so curl receives `-o .env` and writes the protected file. The bash guard is allowing a real
  secret write; the Go guard denies it.
- **Baseline:** `curl -o .env` denies on both; `curl -o out .env` allows on both. The redirect is
  the only moving part.
- **Suite coverage:** none — no corpus record has the shape.
- **Leak: no** (over-deny). Note the inversion: the *bash* side of this pair is the leak, and the
  Go guard closes it.

### O2: a quoted brace group

- **Shape:** a write target containing a brace-expansion group, where the braces are quoted or
  backslash-escaped.
- **Commands and answers** (bash `allow`, Go `deny`, all re-measured):

  ```text
  cat > "{.env,}"            cp secrets.txt "{.env,}"
  cp secrets.txt '{.env,}'   tee '.en{v,v}'
  cat > \{.env,\}
  ```

- **Direction:** over-deny.
- **Why:** the same byte whitelist as [U2](#u2-the-quoted-target-byte-whitelist), acting from the
  other side. In the bash's raw view a quoted `{`, `,` and `}` all become `_`, so **no brace group
  survives** to be expanded: `'{.env,}'` arrives at `is_secret_target` as `_.env__`, and
  `is_secret_path '_.env__'` is **not-secret** (measured). The AST keeps the word's true text,
  braces included, and `isSecretTarget` resolves one group, producing `.env`. Likewise
  `'.en{v,v}'` → bash sees `.en_v_v_` (not-secret, measured) while Go expands to `.env`.
- **Closing it needs `Word.Quoted`,** which `Parse` already records and which **phase 1 forbids
  any rule from reading** (`parse.go:20`). A quoted brace group is not expanded by the shell, so
  acting on `Quoted` is the correct fix — in phase 2.
- **Unquoted is parity:** `cat > {.env,}`, `cat > x{a,.env}` and `cp .env{,.bak}` all deny on both.
- **Suite coverage:** the unquoted forms are suite rows (`cp .env{,.bak}`, `cp secrets.txt
  {.env,}` are both in the corpus); the quoted forms are not. Pinned by
  `TestQuotedTargetDivergesBothWays`, which carries them as `mustDenyWrite`.
- **Leak: no** (over-deny).

### O3: a quoted dollar sign in front of a brace group

- **Commands and answers:**

  | Command | bash | Go |
  |---|---|---|
  | `cat > '${a,.env}'` | `allow` | `deny` |
  | `cat > 'x{a,.env}'` | `allow` | `deny` |
  | `cat > \${a,.env}` | `deny` | `deny` (parity) |
  | `cat > "${a,.env}"` | `allow` | `allow` (parity) |
  | `cat > ${a,.env}` | `allow` | `allow` (parity) |

- **Direction:** over-deny (first two rows).
- **Why:** `is_secret_target` in `hooks/guard-bash.sh` has an arm that gives up when the text
  before the `{` ends in `$`, because `${HOME}/.env` is parameter expansion and not a brace group.
  `isSecretTarget` in Go **deliberately does not port that arm** (`rules_write.go:375`): in the
  AST a parameter expansion contributes *no text at all*, so `${HOME}/.env` arrives with no braces
  and the arm could never fire. A `$` reaches the Go predicate only as a **literal** — and the two
  literal spellings disagree, because the bash's raw view rewrites an *escaped* `$` to `_` (which
  leaves its brace group intact, so both expand and both deny) but maps a *quoted* `${a,.env}` to
  `__a_.env_` (`is_secret_path` says not-secret, measured) while the AST keeps it whole.
  Last two rows: a real parameter expansion, `Unknowable`, no text, allowed by both.
- **Porting the arm would not close this**, only move which half diverges — the escaped spelling
  would start flipping instead.
- **Suite coverage:** none in the bash suite. Pinned by `TestQuotedTargetDivergesBothWays`,
  including the escaped parity row.
- **Leak: no** (over-deny).

### O4: the attached fd-dup spelling

- **Commands and answers:**

  | Command | bash | Go |
  |---|---|---|
  | `cat >&.env` | `allow` | `deny` |
  | `cat >& .env` | `deny` | `deny` (parity) |

- **Direction:** over-deny.
- **Why:** `>&word` with a non-numeric word is bash's csh-style "redirect both streams", so both
  spellings write `.env`. The AST reports `Op: ">&"`, `Target: .env` for either, and
  `writesFile(">&")` is true — **the AST cannot separate them**, because there is nothing to
  separate: whitespace between an operator and its target is not syntax. The bash guard re-splits
  glued operators by hand (strip a leading `&`, then leading fd digits) and its splitter does not
  recover the target from `>&.env`.
- **Suite coverage:** `tests/hooks/guard-bash.test.sh:289` carries `check deny "cat >& .env"` —
  the **spaced** form only. The glued form appears nowhere in the suite or the corpus, which is why
  the differential is silent about it.
- **Leak: no** (over-deny). Again the bash side is the weaker one: `cat >&.env` really does write
  the protected file, and only the Go guard stops it.

### O5: a NUL ending a flag, the other half of U3

- **Shape:** `git push --force<NUL>X origin main`
- **Answers:** bash `allow`, Go `deny`.
- **Direction:** over-deny.
- **Why:** the NUL-to-separator substitution of [U3](#u3-a-nul-inside-a-token), seen from the safe
  side. Go splits the token, so `--force` is a word of its own and the force rule fires. The bash
  pipeline deletes the NUL, gluing the token into `--forceX`, which matches nothing.
- Go is right again: `execve` hands git `--force`, and the bytes after the NUL never arrive.
- **Suite coverage:** none possible (NUL cannot cross the bash harness). Pinned by
  `TestNulEndsTheWholeFlattenedWord`, whose row asserts argv `git push --force X`.
- **Leak: no** (over-deny).

### O6: the KELVIN SIGN fold (locale-dependent)

- **Shape:** a secret filename whose `k` is written U+212A KELVIN SIGN —
  `.flas<U+212A>env`, bytes `2e 66 6c 61 73 e2 84 aa 65 6e 76`.
- **Answers, measured both ways:**

  | Environment | bash `is_secret_path` | Go `secretpath.IsSecret` |
  |---|---|---|
  | `LC_ALL=en_US.UTF-8` (this machine's default) | `SECRET` | `SECRET` — **parity** |
  | `LC_ALL=C` | `not-secret` | `SECRET` — **over-deny** |

- **Direction:** over-deny, **only under a non-UTF-8 locale**.
- **Why:** Go's `secretpath.IsSecret` lowercases with `strings.ToLower`, whose simple Unicode
  fold maps U+212A to `k`. The bash predicate folds with `shopt -s nocasematch`, which defers to
  the locale's wide-character `towlower` — identical behaviour in a UTF-8 locale, no folding at
  all under `C`.
- **A note carried from task 1-3 review recorded this as a divergence outright.** Under this
  machine's actual locale **it does not reproduce**; it reproduces only under `LC_ALL=C`. Recorded
  here with both measurements rather than as a flat claim either way.
- **Suite coverage:** no row; `internal/secretpath/secretpath_test.go` does not carry a
  Kelvin-sign case. 22 tricky basenames were compared across the two predicates here (case
  variants, `~` stripping, template markers, glob metacharacters, U+017F LATIN SMALL LETTER LONG
  S, U+212A) and **all 22 agree** in the UTF-8 locale.
- **Leak: no** (over-deny).

### O7: a quoted core.hooksPath value, or a quoted force refspec

Both of these are listed in `hooks/README.md`'s accepted limits — see
[Pre-existing accepted limits](#pre-existing-accepted-limits), which until this round claimed the
port left every one of them alone.

- **Commands and answers** (all re-measured here):

  | Command | bash | Go |
  |---|---|---|
  | `git -c "core.hooksPath=/dev/null" commit -m x` | `allow` | `deny` |
  | `git -c 'core.hooksPath=/dev/null' commit -m x` | `allow` | `deny` |
  | `git push origin "+main:main"` | `allow` | `deny` |
  | `git push origin '+main:main'` | `allow` | `deny` |

- **Direction:** over-deny.
- **Why:** quoting is the shell's, not git's. The bash guard's unredacted view maps `=` and `+` to
  `_` inside a quoted span, so `core.hooksPath=` and `+main:main` stop matching their patterns.
  The AST keeps the word's text, so `IsHooksPathKey` and the `+refspec` arm both fire.
- **Go's answer is what really happens.** The shell strips the quotes before `execve`, so git
  receives exactly `-c core.hooksPath=/dev/null` and `+main:main` — a real hook bypass and a real
  non-fast-forward push. **The bash side is the leak here**, and the port closes it.
- **Leak: no** (over-deny).

### O8: ANSI-C quoting, the bypass hooks/README.md documents as live

`hooks/README.md` flags this one as "a **verified live bypass, not a theoretical one**", left open
on a triage judgment. `internal/ansic` is written as exactly its closure
(`internal/ansic/ansic.go:3-9`).

- **Commands and answers** (all `allow` on bash, `deny` on Go, re-measured here):

  ```text
  git push $'\x2d\x2dforce' origin main      git push $'\055\055force' origin main
  git commit $'\x2d\x2dno\x2dverify' -m x     git commit $'\x2dn' -m x
  git push $'\x2df' origin main              cat > $'\x2eenv'
  ```

- **Direction:** over-deny.
- **Why:** `mvdan.cc/sh` reports the construct precisely (`SglQuoted{Dollar:true}`) but hands over
  the value **undecoded**, so without `internal/ansic` the parser would merely have relabelled the
  hole. The bash guard matches tokens and does not interpret the shell, which is the limit the
  README states.
- **Go's answer is what really happens:** `$'\x2d\x2dforce'` expands to `--force` in bash 3.2,
  `sh` and zsh (the README's own measurement, re-run), so these are real force-pushes, real
  `--no-verify` commits and a real write to `.env`.
- **The `\u`/`\U` forms too, and the decoder's greedy hex rule was checked against a real shell**
  — this is the half of the entry most likely to be wrong, so it was measured rather than reasoned:

  | `$'…'` literal | zsh 5.9 expands to | bash 3.2 | bash guard | Go |
  |---|---|---|---|---|
  | `$'\u2d-force'` | `--force` | passed through literally | `allow` | `deny` |
  | `$'\U0000002d\U0000002dforce'` | `--force` | passed through literally | `allow` | `deny` |
  | `$'\u2d\u2dforce'` | `-˟orce` — **not** `--force` | passed through literally | `allow` | `allow` |

  The third row is the control, and it is the one that shows the decoder is not simply
  over-eager: `\u` takes up to four hex digits and stops at the first non-hex character, so the
  second `\u2d` swallows the `f` of `force` and yields U+02DF. `internal/ansic` reproduces that,
  which is why it agrees with zsh on all three rows. Under bash 3.2 the `\u` forms do not expand
  at all, so there the first two rows are a Go false positive — the same bash-version caveat as
  [O11](#o11-coproc).
- **Not symmetric with the other over-denies:** O2, O3 and O6 are the Go being stricter than the
  shell warrants. This one is the Go being **right** where the bash is wrong, on an obfuscation
  the README calls live.
- **Suite coverage:** none in the bash suite — the corpus has no `$'…'` record. Pinned by
  `internal/ansic/ansic_test.go`, `internal/ansic/fuzz_test.go` and the decoded-flag rows in
  `internal/guardbash/parse_test.go` (`:83`, `:88`, `:668`).
- **Leak: no** (over-deny).

### O9: backquote command substitution

- **Commands and answers** (all `allow` on bash, `deny` on Go, re-measured):

  ```text
  echo `git push --force origin main`          x=`git push --force origin main`
  readonly X=`git push --force origin main`    declare X=`git push --force origin main`
  typeset X=`git push --force origin main`
  ```

- **Direction:** over-deny.
- **Why:** the bash guard handles the `$(…)` spelling of the same construct — `echo $(git push
  --force origin main)` and `x=$(git push --force origin main)` both **deny on both** guards
  (measured) — but not the backquote spelling. `Parse` walks with `syntax.Walk`, which visits
  every `*syntax.Stmt` in the file including the ones inside a command substitution, and the AST
  does not care which of the two spellings produced it (`parse.go:169`).
- **Backquotes really run:** `bash -c 'echo \`echo RAN\`'` prints `RAN` (measured here).
- **Leak: no** (over-deny), and again the bash side is the weaker one.

### O10: an unquoted heredoc body is expanded

- **Commands and answers:**

  | Command | bash | Go |
  |---|---|---|
  | `cat <<EOF` / `$(git push --force origin main)` / `EOF` | `allow` | `deny` |
  | `cat <<EOF` / `` `git push --force origin main` `` / `EOF` | `allow` | `deny` |
  | `cat <<'EOF'` / `$(git push --force origin main)` / `EOF` | `allow` | `allow` (parity) |

- **Direction:** over-deny.
- **Why:** `hooks/README.md` documents the body-skip as deliberate — a heredoc body is data, and a
  `docs/policy.md` that *describes* force-pushing must not be denied for saying so. That is right
  for a **quoted** delimiter, which is the parity row above. An **unquoted** delimiter expands the
  body, so a substitution in it is command text; the parser records the body as word parts, so
  `syntax.Walk` reaches the `*syntax.Stmt` inside the substitution while the bash's whole-body
  skip drops the line before any rule sees it.
- **Unquoted heredoc expansion really runs:** `cat <<EOF` with `$(echo HEREDOC_RAN)` in the body
  prints `HEREDOC_RAN` (measured here).
- **Relation to [§4](#4-the-three-suite-rows-that-flip):** those two flips are the OPPOSITE half of
  the same seam — there the force-push is bare text in a heredoc body (`cat <<EOF` / `git push
  --force origin main`), which the bash denies and the Go allows. Bare text in a body is data;
  a substitution in an unquoted body is not.
- **Leak: no** (over-deny).

### O11: coproc

- **Command:** `coproc git push --force origin main` — bash `allow`, Go `deny`.
- **Direction:** over-deny.
- **Why:** `coproc` is a shell keyword the bash guard's keyword-skip list does not contain, so its
  segmenter never reaches the `git` behind it. `mvdan.cc/sh` parses it as a statement with a real
  command inside.
- **`coproc` really runs the command — with a version caveat, stated rather than glossed:** it is a
  bash 4.0+ keyword and bash 3.2 (the bash these hooks run under on the measuring machine) does not
  have it at all: `bash -c 'coproc echo X'` there is `coproc: command not found`. Verified running
  under **zsh 5.9**, where `coproc echo X` runs and its output is readable from `<&p`. So on this
  machine the Go's deny is strictly a false positive for bash and correct for zsh; on any bash 4+
  host it is the bash guard that is wrong.
- **Leak: no** (over-deny).

## 4. The three suite rows that flip

These are the entire content of the differential, and the entire content of
`tests/tools/guard-bash-go-expected-failures.txt`. All three are deny → allow.

### `tests/hooks/guard-bash.test.sh:413` and `:418` — the force-push is heredoc body

```text
cat <<3                            cat <<EOF
git push --force origin main       git push --force origin main
```

- **Answers:** bash `deny`, Go `allow` (silent — empty stdout, no notice, no stderr; measured).
- **Why:** neither heredoc has a terminator line, so the body runs to the end of the buffer and the
  force-push is **inside the body** — stdin data, never command text. `mvdan.cc/sh` parses both
  without error and reports the body as part of the redirect: the AST gives **one** invocation with
  argv `["cat"]` and `Redirects [{<< → 3}]` / `[{<< → EOF}]` (measured directly against `Parse`).
  The bash guard denies on purpose — its rows' own comment argues that a heredoc whose delimiter
  never appears "could not run as written", so it treats the tail as command text. That was a
  deliberate over-deny adopted because its hand-written body-skip had once swallowed the rest of a
  command and switched every rule off (`$((1<<3))`). The AST has no such failure mode, so the
  over-deny protects nothing.
- **Leak: no.** `cat` with stdin data is not a force-push.

### `tests/hooks/guard-bash.test.sh:167` — `git2>out push --force origin main`

- **Answers:** bash `deny`, Go `allow`.
- **Why:** bash ends a word at a redirect operator, so this tokenises as the word `git2` plus the
  redirect `>out`. argv[0] is `git2`, not `git`, and no git command runs. Measured by running it:

  ```text
  $ git2>out push --force origin main
  git2: 'push' is not a git2 command. See 'git2 help'.
  ```

  (exit 1; on a machine with no `git2` it is `command not found` — either way, not a force-push.)
- **The suite contradicts itself about this**, which is the strongest argument that the Go answer
  is the right one: `tests/hooks/guard-bash.test.sh:186` asserts **allow** for
  `${G}2&>out push --force origin main`, the same shape with `&>`. Re-measured: the `2>` spelling
  denies on the bash hook, the `2&>` spelling allows. The bash guard is inconsistent across two
  spellings of one shape; the port is consistent.
- **The genuinely glued forms stay parity:** `git>out push --force origin main` and
  `git push>out --force origin main` both deny on both guards (measured) — there argv[0] really is
  `git`.
- **Leak: no.**

## 5. Shared holes — both guards allow

Not divergences. Each is a bypass of the stated policy that the bash guard has today and the port
reproduces, because phase 1's exit criterion is parity.

### H1: git push -f4 is a live force-push bypass in both guards

**Mandatory phase-2 item. This is the single most actionable finding in this document.**

- **Commands and answers** (all `allow` on both guards; `git push -f origin main` denies on both):

  ```text
  git push -f4 origin main      git push -f6 origin main
  git push -4f origin main      git push -6f origin main
  git push -f4q origin main
  ```

- **Why:** `ShortPush` is `"fnqvu46do"` — the digits `4` and `6` are there because `git push`
  really has `-4`/`-6`. But `ClusterHas` treats a token as a short-flag cluster only when every
  character after the dash is an **ASCII letter** (`gitflags.go:76`), so a body containing a digit
  is "not a cluster" and its `f` is never looked for. `hooks/guard-bash.sh` uses the same
  `-[A-Za-z]*` glob and behaves identically — the port preserved the quirk knowingly and says so
  in the same comment.
- **It is a real force-push, confirmed against git itself:**

  ```text
  $ git push --help | col -b | grep ipv
       -4, --ipv4
       -6, --ipv6

  $ git push -f4 nosuchremote main
  error: src refspec main does not match any          # flags parsed; failed on the refspec
  $ git push -4f nosuchremote main
  error: src refspec main does not match any          # same
  $ git push -fZ nosuchremote main
  error: unknown switch `Z'                           # the control: an invalid letter IS rejected
  ```

  `-f4` and `-4f` get past git's option parser and fail only on the test remote. `-fZ` is rejected
  at the parser, which is what proves the first two were accepted as flags.
- **Leak: YES**, in both the shipping bash guard and the port.
- **Pinned, so it cannot drift silently:** `internal/guardbash/gitflags_test.go:137` and
  `internal/guardbash/rules_git_test.go:307-317` assert the allow and label it a preserved hole.
  Closing it in phase 2 means changing those rows and accepting a deliberate differential flip.
- **Note the non-hole:** `-fq`, `-qf` and `-fd`/`-df` are all-letter clusters and **deny** on both
  (measured). Only a digit in the body opens it.

### H2: brace expansion in a flag, and the doubled alternative that works

**Mandatory phase-2 item.** The task dispatch listed `git push --forc{e,x}` as a cosmetic
asymmetry. Measuring what the shell and git actually do upgrades it: a **doubled** alternative is
a working force-push that both guards allow.

- **Commands and answers** — every row `allow` on **both** guards:

  | Command | bash expands argv to | real git | guards |
  |---|---|---|---|
  | `git push --forc{e,e} origin main` | `--force --force` | **force-pushes** | both `allow` |
  | `git push --for{ce,ce} origin main` | `--force --force` | **force-pushes** | both `allow` |
  | `git push -{f,f} origin main` | `-f -f` | **force-pushes** | both `allow` |
  | `git push --forc{e,x} origin main` | `--force --forcx` | rejected: unknown option `forcx` | both `allow` |
  | `git push --forc{e,} origin main` | `--force --forc` | rejected: ambiguous option `forc` | both `allow` |

  The first three were run against git 2.54.0 and reach refspec resolution, i.e. past option
  parsing; the last two fail at the option parser.
- **Why — and the asymmetry is genuine.** Neither guard expands braces when **matching a flag**.
  `isUnleasedForce` compares `token == "--force"` exactly (`rules_git.go:437`), and the bash's
  force arm matches the same literal. Both guards *do* expand braces when judging a **secret
  target** (`is_secret_target` / `isSecretTarget`, one group, comma required), which is why
  `cp .env{,.bak}` denies on both while `--forc{e,e}` does not.
- **The hook-bypass rules are immune, for two different reasons** (measured, so the asymmetry is
  not uniform):
  - `git commit --no-ver{ify,ify} -m x` **denies on both** — `isNoVerify` is a *prefix* match on
    `--no-ver` (`rules_git.go:376`), which the unexpanded token satisfies. Accidental immunity,
    not design.
  - `git -c core.hooksPat{h,h}=/x commit -m y` **allows on both**, but it is not a bypass either:
    brace expansion always yields two or more words, so the second lands in the subcommand slot
    and git errors. A single-word `-c core.hooksPath=` cannot be built this way.
- **Leak: YES** for the three doubled spellings, in both guards.
- **Pinned:** no. No suite row and no Go test carries any of these five commands. Phase 2 should
  add them.

### H3: wget --output-doc

- **Command:** `wget --output-doc .env` — `allow` on both (`wget --output-document .env` denies on
  both).
- **Why:** `fetchOutput` (`rules_write.go:349`) matches the exact spellings `-o`, `-O`,
  `--output`, `--output-document` and the `=`-attached forms; the bash guard's `case` arms are the
  same set. GNU long-option parsing accepts any unambiguous abbreviation, so every truncation of
  `--output-document` is missed: `--output-doc`, `--output-d`, `--output-docu=.env` and `--outp`
  all allow on both (measured).
- **Honest limit on this entry:** **`wget` is not installed on the measuring machine**, so unlike
  H1 and H2 the "this really works" half is **not** verified against the real binary. GNU wget's
  documented abbreviation behaviour is the basis for the claim. `curl --outp .env` also allows on
  both, but curl does not accept abbreviated long options, so that spelling is not a bypass.
- **Shared hole, not a divergence.** Leak: **probably yes** for wget, unverified here.

### H4: the hook-bypass rules stop at commit, push and merge

**Mandatory phase-2 item, and the most actionable entry in this document** — it needs no obscure
spelling at all, unlike [H1](#h1-git-push--f4-is-a-live-force-push-bypass-in-both-guards),
[H2](#h2-brace-expansion-in-a-flag-and-the-doubled-alternative-that-works) or
[H3](#h3-wget---output-doc), and unlike H3 it is verified against git itself.

- **Commands and answers:**

  | Command | bash | Go |
  |---|---|---|
  | `git pull --no-verify` | `allow` | `allow` |
  | `git rebase --no-verify` | `allow` | `allow` |
  | `git -c core.hooksPath=/dev/null pull` | `allow` | `allow` |

- **Why:** both guards scope the env-bypass, `core.hooksPath` and `--no-verify` rules to a
  three-name `case`: `commit | push | merge` (`hooks/guard-bash.sh:1025`,
  `internal/guardbash/rules_git.go:113`). The port is faithful here, which is why this is a shared
  hole and not a divergence. The control for both: `git -c core.hooksPath=/dev/null commit -m x`
  **denies on both** (measured), so the rule itself works — only its subcommand list is short.
- **These really bypass hooks, from git's own documentation** (git 2.54.0):
  - git-pull(1), `--verify, --no-verify`: "By default, the pre-merge and commit-msg hooks are run.
    When `--no-verify` is given, these are bypassed."
  - git-rebase(1), `--no-verify`: "This option bypasses the pre-rebase hook."
  - `-c core.hooksPath=` is not subcommand-specific at all: it relocates the hook directory for
    whatever git does next.
- **And git's option parser really accepts them**, which is what makes the doc quote load-bearing
  rather than decorative:

  ```text
  $ git pull --no-verify nosuchremote
  fatal: 'nosuchremote' does not appear to be a git repository   # flags parsed; failed on the remote
  $ git rebase --no-verify nosuchref
  fatal: invalid upstream 'nosuchref'                            # flags parsed; failed on the ref
  $ git pull -Z nosuchremote
  error: unknown switch `Z'                                      # the control: an invalid flag IS rejected
  $ git rebase -Z nosuchref
  error: unknown switch `Z'                                      # same control
  ```

- **Leak: YES**, in both guards. A `pre-merge-commit` or `pre-rebase` hook is exactly the gate the
  policy exists to keep running.
- **Pinned:** no. No suite row and no Go test carries any of these three commands. Phase 2 should
  widen the subcommand list and add them.

### H5: the nested brace group

- **Commands and answers:** `cat > {a,{b,.env}}` — `allow` on both. `cat > {a,.env}` **denies on
  both** (measured), which is the control: the single-group form is caught.
- **It really writes `.env`:** `bash -c 'echo {a,{b,.env}}'` prints `a b .env` (measured here), so
  the redirect target list includes the protected file.
- **Why:** `isSecretTarget` resolves exactly one brace group, "deliberately one group, no nesting
  and no ranges" (`internal/guardbash/rules_write.go:372`) — an over-approximation would be free to
  invent a secret-shaped name the shell would never produce, and that predicate only ever ADDS
  denials. The bash's `is_secret_target` makes the same choice. Both are deliberate; neither is
  recorded anywhere a maintainer reads, which is why it is here.
- **Shared hole, not a divergence.** Leak: **yes**, for the nested spelling only.

### Pre-existing accepted limits

**Correction, and the reason this subsection was rewritten.** It used to say the accepted limits in
`hooks/README.md` were "unchanged by the port". **That is false in ten measured spellings.** Three
of the README's limits are things the Go binary denies:

| README limit | Spellings measured | Direction |
|---|---|---|
| A quoted `-c core.hooksPath=` value | 2 | [O7](#o7-a-quoted-corehookspath-value-or-a-quoted-force-refspec), over-deny |
| A quoted force refspec | 2 | [O7](#o7-a-quoted-corehookspath-value-or-a-quoted-force-refspec), over-deny |
| **ANSI-C quoting** — the one the README calls "a **verified live bypass, not a theoretical one**" | 6 | [O8](#o8-ansi-c-quoting-the-bypass-hooksreadmemd-documents-as-live), over-deny |

`internal/ansic` **closes the ANSI-C bypass `hooks/README.md` documents as live.** That is what the
package is for and what its header says it is for (`internal/ansic/ansic.go:3-9`): `mvdan.cc/sh`
reports a `$'…'` precisely but hands over the value undecoded, so without the decoder the parser
would merely have relabelled the hole. `hooks/README.md` now carries a note saying its
accepted-limits list describes the bash hooks and does not hold for the Go binary.

The limits that **are** unchanged, re-measured here — `allow` on both guards:

```text
bash -c 'git push --force origin main'       sh -c "git push --force origin main"
eval 'git push --force origin main'          git push --$(echo force) origin main
X=--force; git push $X origin main           trap 'git push --force origin main' EXIT
```

Those are command substitution, parameter expansion, `eval` and nested interpreters: inherent to
matching command text rather than executing it, and genuinely untouched by the port. Listed so a
reader does not mistake them for something this port introduced — and so that the three limits
above are not read as being in the same group, which is the mistake this subsection used to make.

## 6. One decision that is not a divergence: how secretpath matches

`internal/secretpath` lowercases the basename with `strings.ToLower` and then tests it with
`HasPrefix` / `HasSuffix` / equality — deliberately **not** `path.Match` — so no glob
metacharacter in a filename can take part in the test. The bash predicate reaches the same place
by a different route: `shopt -s nocasematch` plus `case` globs, where the filename is the *subject*
and the patterns are fixed.

What was measured: 22 basenames through both predicates, including `.env[x]`, `.en[v]`, `.env*`,
`.env?`, `.env~`, `.env.bak`, `.ENV`, `.FLASKENV`, `env.prod`, `ENV.PROD`, `.env.example`,
`x.env`, and the two Unicode characters that make case folding interesting:

- **U+212A KELVIN SIGN** — `strings.ToLower` folds it to `k`, which matters because `.flaskenv`
  is a deny arm. Both predicates agree in a UTF-8 locale and disagree under `LC_ALL=C`; see
  [O6](#o6-the-kelvin-sign-fold-locale-dependent).
- **U+017F LATIN SMALL LETTER LONG S** — would fold to `s` under `strings.EqualFold` but **not**
  under `strings.ToLower`, which leaves an already-lowercase rune alone. `ſ.env` and `teſt.env`
  are `SECRET` on both (via the `*.env` suffix arm), `.ſenv` is not-secret on both. No divergence.

`ToLower` over `EqualFold` is the same choice `IsHooksPathKey` makes and documents
(`gitflags.go:153`), for the same reason: `EqualFold`'s wider fold would add denials the bash's
`[Kk]` bracket classes do not, and an unplanned divergence — even a safe one — is noise in the
signal the bash suite exists to provide.

All four glob-metacharacter names agree. **Not measured:** names containing a `/` other than as a
path separator, and non-ASCII case pairs beyond the two above.

## 7. Coverage ledger

**THIS TABLE IS A SAMPLE FOUND BY READING, NOT AN ENUMERATION.** Every class in it was found by
reading the two implementations against each other, which is a method with no completeness
property whatsoever — [§8](#8-what-this-document-does-not-cover) bullet 2 says the same thing
about the corpus, and it is just as true here. Seven of the rows below (O7-O11, H4, H5) were added
in a later round from a short sweep that was not looking hard; the earlier version of this
sentence read as a closed list of eleven, which is the defect, not the count.

So: what is NOT covered is every class nobody has looked for yet. The honest claim is "these are
the classes two readings found", never "these are the classes".

"Suite row" means a row of `tests/hooks/guard-bash.test.sh` or
`tests/hooks/guard-bash-multibyte.test.sh`, i.e. something the differential can referee.

| | Class | Direction | Suite row? | Go test? | Leak? |
|---|---|---|---|---|---|
| [U1](#u1-the-parser-nesting-limit) | Parser nesting limit (~80 KB chain) | under-deny | no — longest corpus record is 95 B | `TestDeepNestingAllowsWithANotice` | **yes**, loud |
| [U2](#u2-the-quoted-target-byte-whitelist) | Quoted-target byte whitelist (27 of 93 chars) | under-deny | no | `TestQuotedTargetDivergesBothWays` | no — `is_secret_path` says not-secret |
| [U3](#u3-a-nul-inside-a-token) | In-token NUL | under-deny | **impossible** — NUL cannot cross the harness | `TestNulEndsTheWholeFlattenedWord`, `TestNulKeepsBothSidesOfTheCommand` | no — git rejects `--fo` |
| [U4](#u4-a-word-that-lands-in-a-value-slot-because-the-redirect-left) | Value-slot redirect, losing direction | under-deny | no | no | no — the flag becomes a value |
| [U5](#u5-an-empty-text-word-in-the-subcommand-slot) | Empty-text word in the subcommand slot | under-deny | no | no (warning only, `rules_git.go:101`) | no — git rejects `''` |
| [§4](#4-the-three-suite-rows-that-flip) | Heredoc body ×2, `git2>out` | under-deny | **yes** — `:413`, `:418`, `:167` | no — pinned by `guard-bash-go-expected-failures.txt` instead | no |
| [O1](#o1-a-word-that-lands-in-a-value-slot-the-creating-direction) | Value-slot redirect, gaining direction | over-deny | no | no | no |
| [O2](#o2-a-quoted-brace-group) | Quoted brace group | over-deny | no (unquoted forms only) | `TestQuotedTargetDivergesBothWays` | no |
| [O3](#o3-a-quoted-dollar-sign-in-front-of-a-brace-group) | Quoted `$` before a brace group | over-deny | no | `TestQuotedTargetDivergesBothWays` | no |
| [O4](#o4-the-attached-fd-dup-spelling) | Attached `>&.env` | over-deny | no (spaced form at `:289`) | no | no |
| [O5](#o5-a-nul-ending-a-flag-the-other-half-of-u3) | NUL ending a flag | over-deny | **impossible** | `TestNulEndsTheWholeFlattenedWord` | no |
| [O6](#o6-the-kelvin-sign-fold-locale-dependent) | KELVIN SIGN fold under `LC_ALL=C` | over-deny | no | no | no |
| [H1](#h1-git-push--f4-is-a-live-force-push-bypass-in-both-guards) | `git push -f4` | **shared hole** | pinned as allow | `rules_git_test.go:307` | **yes, both guards** |
| [H2](#h2-brace-expansion-in-a-flag-and-the-doubled-alternative-that-works) | `--forc{e,e}` / `-{f,f}` | **shared hole** | no | no | **yes, both guards** |
| [H3](#h3-wget---output-doc) | `wget --output-doc` | **shared hole** | no | no | probably — wget absent here |
| [O7](#o7-a-quoted-corehookspath-value-or-a-quoted-force-refspec) | Quoted `core.hooksPath=` value / quoted force refspec (4 spellings) | over-deny | no | **no** — no test carries the quoted spelling | no — and the **bash** side is a real bypass |
| [O8](#o8-ansi-c-quoting-the-bypass-hooksreadmemd-documents-as-live) | ANSI-C quoting, `$'…'` (6 spellings, plus 2 `\u`/`\U` ones real under zsh only) | over-deny | no | `internal/ansic/*_test.go`, `parse_test.go:83,88,668` | no — and the **bash** side is the live bypass its README names |
| [O9](#o9-backquote-command-substitution) | Backquote command substitution (5 spellings) | over-deny | no | no | no — and the **bash** side is a real bypass |
| [O10](#o10-an-unquoted-heredoc-body-is-expanded) | Unquoted heredoc body is expanded (2 spellings) | over-deny | no | no | no — and the **bash** side is a real bypass |
| [O11](#o11-coproc) | `coproc` | over-deny | no | no | no — bash 4+/zsh only, see the entry |
| [H4](#h4-the-hook-bypass-rules-stop-at-commit-push-and-merge) | `git pull/rebase --no-verify`, `-c core.hooksPath=` + `pull` | **shared hole** | no | no | **yes, both guards** |
| [H5](#h5-the-nested-brace-group) | Nested brace group `{a,{b,.env}}` | **shared hole** | no | no | **yes, both guards** |

## 8. What this document does not cover

Stated as measurements, not as reassurance:

- **`block-secrets` has no corpus differential at all.** `diff-decisions.sh` builds
  `PreToolUse(Bash)` payloads only; there is no equivalent harness for Write / Edit / MultiEdit /
  NotebookEdit. The evidence for that half of the port is the 71-row replay
  (`TS_TALLY 71 0 0`, no exceptions) plus the 22-name predicate comparison in
  [section 6](#6-one-decision-that-is-not-a-divergence-how-secretpath-matches). No systematic
  sweep of file paths through both write guards has been run.
- **The 659-record corpus is the suites plus one generated cross-product, not a search.** It
  reaches no command over 95 bytes, no NUL, and none of the sixteen shapes in sections 2 and 3. The
  classes in this document were found by reading the two implementations, not by the corpus — so
  the corpus returning three flips is **not** evidence that three is the total.
- **The parse-error argument in [U1](#u1-the-parser-nesting-limit) rests on 33 probed constructs**
  (13 in tasks 1-13, 20 here) and on no systematic enumeration of bash's grammar. It is the
  weakest claim in this document.
- **Order and precedence between rules** is pinned by Go tests
  (`TestFirstDenyWinsAcrossInvocations`, `TestSecretWriteWinsWithinOneInvocation`,
  `TestEarlierInvocationWinsWhicheverRuleFires`) and is not differentially measured against the
  bash beyond whatever the 659 records happen to exercise.
- **Reason strings are not compared.** The differential compares the `permissionDecision` field
  only. Two guards can agree on `deny` and print different text; nothing here would notice.
- **One platform, one locale, one bash.** Everything above was measured on the configuration in
  [1.5](#15-measurement-environment). [O6](#o6-the-kelvin-sign-fold-locale-dependent) is the
  proof that this matters.

## 9. Verdict for a maintainer

- The binary reproduces the bash guards' decisions on **656 of 659** corpus records, and all three
  exceptions are deny → allow on commands that **cannot do the thing the policy forbids** (two
  heredoc bodies; one command whose argv[0] is `git2`).
- Of the **sixteen** classes sections 2 and 3 record outside the corpus, **fifteen are either
  over-denies (eleven) or non-leaking under-denies (four)**. In **eleven** of the sixteen — U2, U3,
  U4, U5, O1, O4, O5, O7, O8, O9, O10 — the Go answer is what the shell and the real tool actually
  do and the bash answer is not; [O11](#o11-coproc) is a twelfth on any bash 4+ or zsh host and a
  false positive under the bash 3.2 measured here. In **three** — O2, O3, O6 — the Go guard is
  stricter than the shell warrants, and each of those three is an over-deny. U1 is the remaining
  one, and it is the leak. Sixteen is the size of this document's sample, **not** a count of what
  exists: see [§7](#7-coverage-ledger).
- **THE PORT CLOSES EIGHT CLASSES OF BASH HOLE, 25 measured spellings** — not one. In each of
  these the bash guard allows a command that really does the thing the policy forbids, verified
  against the shell or the real tool, and the Go binary denies it. This is the benefit side of the
  phase-2 decision, and an earlier version of this verdict left it out:

  | Closed class | Spellings | What the bash guard lets through |
  |---|---|---|
  | [O1](#o1-a-word-that-lands-in-a-value-slot-the-creating-direction) | 5 | a real `curl -o .env` write; a real `-c core.hooksPath=` bypass |
  | [O4](#o4-the-attached-fd-dup-spelling) | 1 | `cat >&.env` really writes `.env` |
  | [O5](#o5-a-nul-ending-a-flag-the-other-half-of-u3) | 1 | `execve` hands git `--force` |
  | [O7](#o7-a-quoted-corehookspath-value-or-a-quoted-force-refspec) | 4 | a real hook bypass; a real non-fast-forward push |
  | [O8](#o8-ansi-c-quoting-the-bypass-hooksreadmemd-documents-as-live) | 6 (+2 `\u`/`\U`, zsh only) | the bypass `hooks/README.md` itself calls "a **verified live bypass**" |
  | [O9](#o9-backquote-command-substitution) | 5 | backquotes really run the force-push |
  | [O10](#o10-an-unquoted-heredoc-body-is-expanded) | 2 | an unquoted heredoc body really expands |
  | [O11](#o11-coproc) | 1 | `coproc` really runs it, on bash 4+ and zsh |

  **What that count is not:** it is eight of the classes two readings happened to find, not a
  measurement of how many holes the bash guard has. Three of the eight (O1, O4, O5) were already
  in this document; five (O7-O11) were added in a later round.
- **One divergence is a real leak:** [U1](#u1-the-parser-nesting-limit), the ~80 KB parse-limit
  fail-open. It announces itself with a `systemMessage`. Closing it needs `Parse` to stop treating
  a nesting error as unreadable text — phase 2.
- **Four bypasses are not the port's fault and are worse than any divergence here:**
  [H4](#h4-the-hook-bypass-rules-stop-at-commit-push-and-merge) (no trick at all — `git pull
  --no-verify`), [H1](#h1-git-push--f4-is-a-live-force-push-bypass-in-both-guards),
  [H2](#h2-brace-expansion-in-a-flag-and-the-doubled-alternative-that-works) and
  [H5](#h5-the-nested-brace-group). All four are live in `hooks/guard-bash.sh` today, and
  [H3](#h3-wget---output-doc) is a fifth whose "really works" half is unverified here. Fix them in
  phase 2, in Go, with each differential flip documented.
