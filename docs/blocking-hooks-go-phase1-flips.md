# Blocking hooks in Go — the phase-1 decision differential

**Date:** 2026-12-10 · **Status:** phase 1 measured · **Spec:** [blocking-hooks-go-design.md](blocking-hooks-go-design.md)

This is the ledger a maintainer reads before deciding whether to trust
`cmd/touchstone-hook` in place of `hooks/guard-bash.sh` and `hooks/block-secrets.sh`. Every number
and every decision below was re-measured on the commit this document lands in, against the live
bash hooks and a freshly built binary. Nothing here is inherited from an earlier round's notes.

In phase 1 the bash hooks are still the installed hooks. The binary is the candidate.

## Read this first

Two things in this document are **not** differences between the two implementations. They are
live bypasses of the policy that **both** guards allow today, and they are the most actionable
items here:

- [`git push -f4 origin main` force-pushes and both guards allow it](#h1-git-push--f4-is-a-live-force-push-bypass-in-both-guards)
- [`git push --forc{e,e} origin main` force-pushes and both guards allow it](#h2-brace-expansion-in-a-flag-and-the-doubled-alternative-that-works)

Both are marked **mandatory phase-2**. Neither is a reason to reject the port: the port reproduces
them faithfully, which is what phase 1 asked for.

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

Two entries below are sensitive to this environment and say so:
[O6](#o6-the-kelvin-sign-fold-locale-dependent) (locale) and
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

### Pre-existing accepted limits

`bash -c '…'`, `sh -c "…"`, `eval '…'`, `git push --$(echo force)`, `X=--force; git push $X` and
`trap '…' EXIT` all allow on both guards (measured). These are command substitution, parameter
expansion and nested interpreters — already enumerated as accepted limits in `hooks/README.md`,
inherent to matching command text rather than executing it, and unchanged by the port. Listed here
only so a reader does not mistake them for something this port introduced.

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

## 8. What this document does not cover

Stated as measurements, not as reassurance:

- **`block-secrets` has no corpus differential at all.** `diff-decisions.sh` builds
  `PreToolUse(Bash)` payloads only; there is no equivalent harness for Write / Edit / MultiEdit /
  NotebookEdit. The evidence for that half of the port is the 71-row replay
  (`TS_TALLY 71 0 0`, no exceptions) plus the 22-name predicate comparison in
  [section 6](#6-one-decision-that-is-not-a-divergence-how-secretpath-matches). No systematic
  sweep of file paths through both write guards has been run.
- **The 659-record corpus is the suites plus one generated cross-product, not a search.** It
  reaches no command over 95 bytes, no NUL, and none of the eleven shapes in sections 2 and 3. The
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
- Of the eleven classes outside the corpus, **ten are either over-denies (six) or non-leaking
  under-denies (four)**. In **seven** of the eleven — U2, U3, U4, U5, O1, O4, O5 — the Go answer is
  what the shell and the real tool actually do and the bash answer is not; in **three** — O2, O3,
  O6 — the Go guard is stricter than the shell warrants, and each of those three is an over-deny.
  U1 is the remaining one, and it is the leak.
- **One divergence is a real leak:** [U1](#u1-the-parser-nesting-limit), the ~80 KB parse-limit
  fail-open. It announces itself with a `systemMessage`. Closing it needs `Parse` to stop treating
  a nesting error as unreadable text — phase 2.
- **Two bypasses are not the port's fault and are worse than any divergence here:**
  [H1](#h1-git-push--f4-is-a-live-force-push-bypass-in-both-guards) and
  [H2](#h2-brace-expansion-in-a-flag-and-the-doubled-alternative-that-works). They are live in
  `hooks/guard-bash.sh` today. Fix them in phase 2, in Go, with the differential flip documented.
