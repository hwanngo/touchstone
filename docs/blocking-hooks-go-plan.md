# Blocking agent hooks in Go — phase 1 implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the two blocking `PreToolUse` hooks with one Go binary that makes the same allow/deny decisions, leaving the bash hooks in place as the differential baseline.

**Architecture:** One binary, one subcommand per hook event, reading the hook payload as JSON on stdin and writing decision JSON on stdout, always exiting 0. `internal/guardbash` replaces a hand-rolled awk tokenizer with a walk over the `mvdan.cc/sh/v3/syntax` AST; `internal/secretpath` becomes the single `.env`-family predicate both guards call. Parity is proven by replaying the existing 343-row decision table and the existing differential harness against the binary, not by reading a diff.

**Tech Stack:** Go (`go 1.27.0` / `toolchain go1.27.4`), `mvdan.cc/sh/v3 v3.15.0`, the repo's existing bash test harness (`tests/lib/hookcase.sh`, `tests/tools/gen-corpus.sh`, `tests/tools/diff-decisions.sh`).

**Spec:** [docs/blocking-hooks-go-design.md](blocking-hooks-go-design.md) · **Decision:** [ADR-0001](adr/0001-go-for-blocking-agent-hooks.md)

## Global Constraints

- Every subcommand **always exits 0**. A decision is carried in stdout JSON, never in the exit code.
- **Fail open:** malformed payload, unparseable command, or internal error ⇒ allow.
- **Fail open is not fall silent:** a guard that cannot act emits `{"systemMessage": "..."}`.
- Nothing may be written to **stderr** on any input. `tests/lib/hookcase.sh` turns any stderr byte into a `STDERR:<text>` sentinel that fails the row.
- Allow is expressed as **empty stdout**, as the bash hooks do (`hookcase.sh` maps empty output to `allow`).
- Deny JSON shape, exactly: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"<reason>"}}`.
- Deny reason strings are copied **verbatim** from the bash hooks, including the `$STD` interpolation. `hookcase.sh` asserts only `permissionDecision`, so reasons are not corpus-gated — they are carried over by hand and reviewed by eye.
- Build flags: `CGO_ENABLED=0`, `-trimpath`, `-ldflags "-s -w -X main.version=<VERSION>"`, `VERSION` read from the kit's `VERSION` file.
- Go sources must pass `gofumpt -l` (empty output) and `golangci-lint` configured from `templates/golangci.yml`.
- `hooks/guard-bash.sh`, `hooks/block-secrets.sh` and `hooks/lib/secret-paths.sh` are **not modified and not deleted** in phase 1. They are the baseline.

## Review Focus

Five input classes the spec implies, that the 343 golden rows do not reach, ordered by how likely they are to bite someone. Each is pinned by a test in the task that owns the code.

1. **A command that does not parse** (unbalanced quote, `git push --force "`) — must allow *and* emit a `systemMessage`; a silent allow here is the failure mode `hooks/README.md` singles out. → Task 10.
2. **Absent or empty `.tool_input.command`** — must allow, with no panic and no stderr. → Task 1.
3. **Invalid UTF-8 bytes in the command** — must still reach a decision rather than panic; the bash guard had a locale-dependent awk abort in this class. → Task 6.
4. **A payload for the wrong tool** (a `Write` payload handed to `guard-bash`, or a `Bash` payload to `block-secrets`) — must allow, not misread fields. → Task 1.
5. **A very large command string** (1 MiB) — must finish well inside a hook's latency budget and must not allocate without bound. → Task 10.

---

### Task 1: Module scaffold and `internal/hookio`

**Files:**
- Create: `go.mod`, `go.sum`, `internal/hookio/hookio.go`, `internal/hookio/hookio_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces:
  - `type Payload struct { ToolName string; Command string; FilePath string; NotebookPath string; Content []string }` — `Content` holds, in payload order, every non-null value of `.tool_input.content`, `.tool_input.new_string`, `.tool_input.new_source` and `.tool_input.edits[].new_string`.
  - `func Decode(r io.Reader) (Payload, error)`
  - `func Deny(w io.Writer, reason string) error`
  - `func Notice(w io.Writer, message string) error` — writes `{"systemMessage": ...}`.
  - Allow is "write nothing"; there is no `Allow` function.

- [ ] **Step 1: Write the failing tests**

```go
func TestDecodeBashCommand(t *testing.T)        // {"tool_name":"Bash","tool_input":{"command":"git push"}} -> Command=="git push"
func TestDecodeMissingCommandIsEmpty(t *testing.T) // {"tool_name":"Bash","tool_input":{}} -> Command=="", err==nil
func TestDecodeMultiEditOrdersContent(t *testing.T) // edits[].new_string in payload order, nulls dropped
func TestDecodeNotebookPath(t *testing.T)       // .tool_input.notebook_path -> NotebookPath
func TestDecodeMalformedJSONErrors(t *testing.T) // "{" -> err != nil
func TestDecodeWritePayloadHasNoCommand(t *testing.T) // a Write payload -> Command=="", FilePath set
func TestDenyShapeIsExact(t *testing.T)         // compare against the literal JSON in Global Constraints
func TestNoticeShape(t *testing.T)              // {"systemMessage":"x"}
```

`TestDecodeMissingCommandIsEmpty` covers Review Focus 2 and `TestDecodeWritePayloadHasNoCommand` covers Review Focus 4: a field absent from the payload decodes to its zero value rather than an error, so a guard handed another tool's payload sees an empty command and allows.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/hookio/ -v`
Expected: FAIL — package does not compile, `Decode` undefined.

- [ ] **Step 3: Write `go.mod`**

Module path `github.com/hwanngo/touchstone`. `go 1.27.0`, `toolchain go1.27.4`. No require block yet.

- [ ] **Step 4: Implement `hookio.go`**

`Decode` unmarshals into an unexported mirror struct and flattens `tool_input` into `Payload`. Field order for `Content` follows the bash `jq` expression's order: `content`, `new_string`, `new_source`, then `edits[].new_string`. `Deny` and `Notice` marshal fixed structs — not string concatenation, so a reason containing a quote or newline stays valid JSON.

- [ ] **Step 5: Run tests to verify they pass**

Run: `go test ./internal/hookio/ -v`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add go.mod internal/hookio/
git commit -m "feat(hooks): add Go module scaffold and the hook payload codec"
```

---

### Task 2: `internal/secretpath`

Port of `hooks/lib/secret-paths.sh`. Pure, filesystem-free, and the single source both guards call.

**Files:**
- Create: `internal/secretpath/secretpath.go`, `internal/secretpath/secretpath_test.go`
- Read for reference: `hooks/lib/secret-paths.sh`

**Interfaces:**
- Produces: `func IsSecret(path string) bool`

Semantics, in order, all matching **case-insensitively**: take the basename; empty ⇒ false; strip **one** trailing `~`; empty ⇒ false; then first match wins across the allow arms, then the deny arms, else false. The arms are listed in `hooks/lib/secret-paths.sh` and are not restated here.

- [ ] **Step 1: Write the failing table test**

One table, every row justified by a sentence in the bash file's comments:

```go
{".env", true}, {".ENV", true}, {".env~", true}, {"README.md~", false},
{".env.example", false}, {".env.example~", false}, {".env.example.bak", false},
{".example.env", false}, {".env-example", false}, {".env_sample", false},
{"examples.env", true}, {"prod-example.env", true}, {"my-example.env", true},
{".env.bak", true}, {".envrc", true}, {".flaskenv", true},
{"env.prod", true}, {"env.local", true},
{"src/env.ts", false}, {"env.d.ts", false}, {"src/env.mjs", false},
{"", false}, {"~", false}, {"tests/fixtures/.env", true},
```

The last row is the one the bash comments call out explicitly: a fixtures exemption applies to key *content*, never to an `.env` **path**.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/secretpath/ -v`
Expected: FAIL — `IsSecret` undefined.

- [ ] **Step 3: Implement `IsSecret(path string) bool`**

Lower-case the basename once, then match with `strings.HasPrefix`/`HasSuffix`/equality rather than `path.Match`, so no glob metacharacter in a filename can alter the test. The dotless `env.<stage>` family is an exact-match set, never a prefix test — `env.ts` and `env.d.ts` must stay allowed.

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/secretpath/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/secretpath/
git commit -m "feat(hooks): port the .env-family predicate to Go"
```

---

### Task 3: `internal/stdpath`

Port of the `STD` resolution both bash guards duplicate: deny messages must point at the standards docs as they exist in an *adopting* repo, where they live under `.touchstone/standards`.

**Files:**
- Create: `internal/stdpath/stdpath.go`, `internal/stdpath/stdpath_test.go`

**Interfaces:**
- Produces: `func Resolve(hookDir string) string` — returns `"standards"` or `".touchstone/standards"`.

Behaviour, from `hooks/block-secrets.sh:26-32`: find the repo root with `git -C <hookDir> rev-parse --show-toplevel`; on failure fall back to `<hookDir>/../..`; if that root has no `standards/` **and** does have `.touchstone/standards/`, return `".touchstone/standards"`, else `"standards"`. Resolved from the hook's own directory, never `$PWD`, so running the agent from a subdirectory cannot flip it.

- [ ] **Step 1: Write the failing tests**

```go
func TestResolveKitLayout(t *testing.T)          // t.TempDir with standards/ -> "standards"
func TestResolveAdopterLayout(t *testing.T)      // .touchstone/standards/ only -> ".touchstone/standards"
func TestResolveNeitherDefaultsToStandards(t *testing.T) // empty dir -> "standards"
func TestResolveIgnoresWorkingDirectory(t *testing.T)    // t.Chdir elsewhere, result unchanged
```

Build the layouts with `os.MkdirAll` under `t.TempDir()`; do not run `git init` — the fallback branch is what these exercise.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/stdpath/ -v`
Expected: FAIL — `Resolve` undefined.

- [ ] **Step 3: Implement `Resolve`**

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/stdpath/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/stdpath/
git commit -m "feat(hooks): resolve the standards docs path for deny messages"
```

---

### Task 4: `internal/blocksecrets` and its subcommand

**Files:**
- Create: `internal/blocksecrets/blocksecrets.go`, `internal/blocksecrets/blocksecrets_test.go`, `cmd/touchstone-hook/main.go`
- Create: `tests/tools/block-secrets-go.sh`
- Read for reference: `hooks/block-secrets.sh`, `tests/hooks/block-secrets.test.sh`

**Interfaces:**
- Consumes: `hookio.Payload`, `hookio.Deny`, `secretpath.IsSecret`, `stdpath.Resolve`.
- Produces:
  - `func Decide(p hookio.Payload, std string) (reason string, deny bool)`
  - `cmd/touchstone-hook` dispatching `block-secrets`; unknown subcommand ⇒ `hookio.Notice` and exit 0.
  - `--version`, printing the `main.version` value the build stamps in. Task 12's install test asserts it matches the `VERSION` file, so it must exist here.

Two rules, in order. First: a secret **path** (`.tool_input.file_path` or `.notebook_path`) denies with the `security.md` message from `hooks/block-secrets.sh:68`. Second: unless the path has a `fixtures`/`testdata`/`test-fixtures`/`__fixtures__` **path component**, a private key in the content denies with the message from `hooks/block-secrets.sh:106`. Content is matched in two views of `Payload.Content` — joined with `"\n"` and joined with `""` — and **both views against both patterns**. Testing the glued view against only one pattern was a live defect; `hooks/block-secrets.sh` records it.

Patterns, verbatim:
- `^[[:blank:]]*-{4,5} ?(BEGIN|END) [A-Z0-9 ]*PRIVATE KEY( BLOCK)? ?-{4,5}`
- `^[[:blank:]]*PuTTY-User-Key-File-[0-9]+:`

Compile both with `regexp.MustCompile` at package level, in multi-line mode so `^` anchors each line as `grep -E` does.

- [ ] **Step 1: Write the failing tests**

```go
func TestSecretPathDenies(t *testing.T)                  // file_path ".env"
func TestExampleTemplateAllows(t *testing.T)             // ".env.example"
func TestPEMHeaderInContentDenies(t *testing.T)          // assembled from fragments, as the bash suite does
func TestPEMFooterOnlyDenies(t *testing.T)               // END with a mangled BEGIN
func TestFourDashSSHComHeaderDenies(t *testing.T)
func TestPEMSplitAcrossMultiEditDenies(t *testing.T)     // two edits, neither containing the header
func TestPPKSplitAcrossMultiEditDenies(t *testing.T)     // the defect the bash comments name
func TestHeaderQuotedMidSentenceAllows(t *testing.T)     // "see `-----BEGIN RSA PRIVATE KEY-----` for" inline
func TestFixtureDirKeyAllows(t *testing.T)               // tests/fixtures/id_rsa
func TestFixtureSubstringNotExempt(t *testing.T)         // src/fixtures_helper.go denies
func TestFixtureDirEnvStillDenies(t *testing.T)          // tests/fixtures/.env
```

Assemble every key fixture from fragments so this file does not itself contain a key header — the same constraint `tests/hooks/block-secrets.test.sh` works under.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/blocksecrets/ -v`
Expected: FAIL — `Decide` undefined.

- [ ] **Step 3: Implement `Decide` and the `cmd` dispatcher**

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/blocksecrets/ -v`
Expected: PASS

- [ ] **Step 5: Write the replay shim `tests/tools/block-secrets-go.sh`**

Three lines: locate the built binary relative to the script, `exec` it with `block-secrets`. It exists so `tests/lib/hookcase.sh`'s `write_decision`, `multiedit_decision` and `notebook_decision` drive the binary unchanged.

- [ ] **Step 6: Replay the existing bash suite against the binary**

Run: `go build -o /tmp/th ./cmd/touchstone-hook && HOOK=tests/tools/block-secrets-go.sh bash tests/hooks/block-secrets.test.sh`
Expected: every row passes. Any row that does not is a port bug, not a finding.

- [ ] **Step 7: Commit**

```bash
git add internal/blocksecrets/ cmd/ tests/tools/block-secrets-go.sh
git commit -m "feat(hooks): port the Write/Edit secret guard to Go"
```

---

### Task 5: `internal/ansic` — ANSI-C escape decoding

The one piece of genuinely new logic. `mvdan.cc/sh` reports `SglQuoted{Dollar:true}` but leaves the value **undecoded**, so `$'\x2d\x2dforce'` arrives as the literal nine characters `\x2d\x2dforce`.

**Files:**
- Create: `internal/ansic/ansic.go`, `internal/ansic/ansic_test.go`, `internal/ansic/fuzz_test.go`

**Interfaces:**
- Produces: `func Decode(s string) string` — decodes bash `$'…'` escapes; an unrecognised escape is left as written, never dropped.

- [ ] **Step 1: Write the failing table test**

```go
{`\x2d\x2dforce`, "--force"}, {`\055\055force`, "--force"},
{`--force`, "--force"}, {`\U0000002d-force`, "--force"},
{`\n`, "\n"}, {`\t`, "\t"}, {`\\`, `\`}, {`\'`, "'"},
{`\x`, `\x`},            // incomplete: left as written
{`\q`, `\q`},            // unrecognised: left as written
{`plain`, "plain"}, {``, ``},
{`\x2dx`, "-x"},         // two hex digits max, the third is literal
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/ansic/ -v`
Expected: FAIL — `Decode` undefined.

- [ ] **Step 3: Implement `Decode`**

Single left-to-right pass with a `strings.Builder`. `\x` takes **one or two** hex digits; `\0`–`\7` take up to three octal digits; `\u` four and `\U` eight hex digits. Leaving an incomplete escape as written is deliberate: dropping it could turn a denied token into an allowed one.

- [ ] **Step 4: Add the fuzz target**

```go
func FuzzDecodeNeverPanics(f *testing.F)  // seeds: every input from the table above
```

- [ ] **Step 5: Run tests to verify they pass**

Run: `go test ./internal/ansic/ -v && go test ./internal/ansic/ -run Fuzz -fuzz FuzzDecodeNeverPanics -fuzztime 30s`
Expected: PASS, no crashers.

- [ ] **Step 6: Commit**

```bash
git add internal/ansic/
git commit -m "feat(hooks): decode ANSI-C quoted strings"
```

---

### Task 6: `internal/guardbash` — the AST layer

Turns a command string into the invocations a rule can read. Write **no segmenter**: `syntax.Walk` already reaches every `CallExpr` inside pipelines, lists, subshells, brace groups, `case` arms, loop bodies and background commands.

**Files:**
- Create: `internal/guardbash/parse.go`, `internal/guardbash/parse_test.go`

**Interfaces:**
- Consumes: `ansic.Decode`.
- Produces:
  - `type Word struct { Text string; Quoted bool; Unknowable bool }` — `Text` is the flattened literal value; `Quoted` records that quoting or escaping was involved; `Unknowable` marks a word containing a command substitution or a parameter expansion, whose runtime value cannot be known.
  - `type Invocation struct { Args []Word; Redirects []Redirect }`
  - `type Redirect struct { Op string; Target Word }`
  - `func Parse(command string) ([]Invocation, error)`

Flattening rules: concatenate `*syntax.Lit`, `*syntax.DblQuoted` and `*syntax.SglQuoted` parts into one `Text`; a `SglQuoted` with `Dollar` set runs through `ansic.Decode`; `*syntax.CmdSubst` and `*syntax.ParamExp` contribute no text and set `Unknowable`. Redirects come from `Stmt.Redirs`, never from `Args` — the AST separates them, which is what replaces the bash guard's positional scan.

Phase 1 ignores `Unknowable` and `Quoted` at the rule layer; they are recorded now because Task 14 triages the flips they cause and phase 2 consumes them.

- [ ] **Step 1: Write the failing tests**

```go
func TestFlattensQuotedFlag(t *testing.T)        // git push "--force" -> Text=="--force", Quoted
func TestFlattensInWordQuotes(t *testing.T)      // --f""orce -> "--force"
func TestDecodesAnsiCFlag(t *testing.T)          // $'\x2d\x2dforce' -> "--force"
func TestCommandSubstIsUnknowable(t *testing.T)  // $(echo git) push -> Args[0].Unknowable
func TestRedirectIsNotAnArgument(t *testing.T)   // cat x > ".env" -> len(Args)==2, Redirects[0].Target.Text==".env"
func TestReachesSubshellAndBraceGroup(t *testing.T)
func TestReachesListAndPipelineMembers(t *testing.T) // rm -rf dist && git push -> 2 invocations
func TestLineContinuationJoins(t *testing.T)     // "git \\\n push --force"
func TestParseErrorReturnsError(t *testing.T)    // `git push --force "` -> err != nil
func TestInvalidUTF8DoesNotPanic(t *testing.T)   // Review Focus 3: \xff bytes, any outcome but a panic
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/guardbash/ -run 'TestFlattens|TestDecodes|TestCommand|TestRedirect|TestReaches|TestLine|TestParse|TestInvalid' -v`
Expected: FAIL — `Parse` undefined.

- [ ] **Step 3: Add the dependency and implement `Parse`**

`go get mvdan.cc/sh/v3@v3.15.0`, then parse with `syntax.NewParser()` and collect via `syntax.Walk`.

- [ ] **Step 4: Run tests to verify they pass**

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add go.mod go.sum internal/guardbash/parse.go internal/guardbash/parse_test.go
git commit -m "feat(hooks): read Bash commands from a real shell AST"
```

---

### Task 7: `internal/guardbash` — the git flag model

**Files:**
- Create: `internal/guardbash/gitflags.go`, `internal/guardbash/gitflags_test.go`
- Read for reference: `hooks/guard-bash.sh:112-228`

**Interfaces:**
- Produces:
  - `func ClusterHas(token, valid, want, valueTaking string) bool`
  - `func TakesValue(subcommand, token string) bool`
  - `func IsHooksPathKey(token string) bool`
  - Constants `ShortCommit = "amneqvsFCcpuSoizt"`, `ShortPush = "fnqvu46do"`, `ValueCommit = "mCcFtS"`, `ValuePush = "o"` — copied from the bash file, whose comments explain why each letter is present.

`ClusterHas` treats a token as a cluster only if **every** letter is valid for the subcommand, and stops scanning at the first value-taking letter because everything after it is that flag's attached value.

- [ ] **Step 1: Write the failing tests**

```go
func TestClusterRecognisesEveryLetterValid(t *testing.T)  // -nq on commit contains n
func TestClusterRejectsUnknownLetter(t *testing.T)        // -standards is a word, not a cluster
func TestClusterStopsAtValueTakingLetter(t *testing.T)    // -mnote is -m note, not a cluster with n
func TestClusterAmnote(t *testing.T)                      // -amnote: -am note, no n
func TestPushForceDeleteCluster(t *testing.T)             // -fd on push contains f
func TestPushOptionAttachedValue(t *testing.T)            // -of is push-option f, not force
func TestHooksPathKeyIsCaseInsensitive(t *testing.T)      // core.hookspath and core.HooksPath=X
func TestTakesValueExcludesForceWithLease(t *testing.T)   // --force-with-lease never consumes the next word
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/guardbash/ -run 'TestCluster|TestPush|TestHooksPath|TestTakesValue' -v`
Expected: FAIL — undefined.

- [ ] **Step 3: Implement the three functions and the four constants**

- [ ] **Step 4: Run tests to verify they pass**

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/guardbash/gitflags.go internal/guardbash/gitflags_test.go
git commit -m "feat(hooks): model git's short-flag clusters and valued flags"
```

---

### Task 8: `internal/guardbash` — hook-bypass and force-push rules

**Files:**
- Create: `internal/guardbash/rules_git.go`, `internal/guardbash/rules_git_test.go`
- Read for reference: `hooks/README.md` deny table; `hooks/guard-bash.sh:1020-1115`

**Interfaces:**
- Consumes: `Invocation`, `Word`, the Task 7 functions, `stdpath.Resolve`.
- Produces: `func checkGit(inv Invocation, std string) (reason string, deny bool)` — unexported; Task 10's `Decide` is the only caller.

Four rules, with the deny reasons copied verbatim from the line numbers above: environment-prefixed hook disables (`HUSKY=0`, `HUSKY_SKIP_HOOKS`, `SKIP`, `PRE_COMMIT_ALLOW_NO_CONFIG`, `GIT_CONFIG_KEY_n=core.hooksPath`); `core.hooksPath` via `-c`/`-ccore.hooksPath=`/`--config-env=`; `--no-verify` and its prefixes plus `-n` clusters; and unleased force-push including `+refspec`. Before testing for `git`, consume shell keywords and the fixed wrapper set — and, for wrappers only, their leading options — so `sudo -u deploy git push --force` is still reached while `echo git push --force` is not. A command word matching `git` or `*/git` is the git binary.

- [ ] **Step 1: Write the failing tests**

Mirror the decision table's section headings, assembling `git` from fragments as `tests/hooks/guard-bash.test.sh` does:

```go
func TestNoVerifyDenies(t *testing.T)              // and --no-veri, --no-ver
func TestNoVerbosePrefixAllows(t *testing.T)       // --no-verb..., --no-verify-...
func TestShortNClusterDenies(t *testing.T)         // -n, -nq
func TestHooksPathViaDashCDenies(t *testing.T)     // -c, -ccore.hooksPath=, --config-env=
func TestGitConfigSetHooksPathDenies(t *testing.T) // and --get/--list/--unset allow
func TestEnvPrefixDenies(t *testing.T)             // HUSKY=0, SKIP=, GIT_CONFIG_KEY_0=
func TestForcePushDenies(t *testing.T)             // --force, -f, -ufqv, origin +main:main
func TestForceWithLeaseAllows(t *testing.T)
func TestForceIfIncludesWithForceDenies(t *testing.T)
func TestEchoPrefixAllows(t *testing.T)            // echo git push --force
func TestWrapperOptionsConsumed(t *testing.T)      // sudo -u deploy, env -i, timeout 60, nice -n 10
func TestPathQualifiedGitDenies(t *testing.T)      // /usr/bin/git, ./bin/git
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/guardbash/ -run 'TestNoVer|TestShortN|TestHooksPathVia|TestGitConfig|TestEnvPrefix|TestForce|TestEcho|TestWrapper|TestPathQualified' -v`
Expected: FAIL — `checkGit` undefined.

- [ ] **Step 3: Implement `checkGit`**

- [ ] **Step 4: Run tests to verify they pass**

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/guardbash/rules_git.go internal/guardbash/rules_git_test.go
git commit -m "feat(hooks): port the hook-bypass and force-push rules"
```

---

### Task 9: `internal/guardbash` — the secret-write rule

**Files:**
- Create: `internal/guardbash/rules_write.go`, `internal/guardbash/rules_write_test.go`
- Read for reference: `hooks/guard-bash.sh:229-510`

**Interfaces:**
- Consumes: `Invocation`, `Redirect`, `secretpath.IsSecret`.
- Produces: `func checkSecretWrite(inv Invocation, std string) (reason string, deny bool)` — unexported.

Denies a write to an `.env`-family target through: a redirect (`>`, `>>`, `>|`, `&>`, `<>`), or a writer recognised **at the command word** — `tee`, `cp`, `mv`, `install`, `rsync`, `ln`, `dd of=`, `curl`/`wget` output options in every spelling (`-o`, `-O`, attached `-o.env`, `--output=`, `--output-document=`), and in-place `sed -i` / `perl -pi`. Reason verbatim from `hooks/guard-bash.sh:271`. Recognition is positional — a redirect target or a recognised writer's argument — never a flat token scan, so prose mentioning a filename does not deny.

- [ ] **Step 1: Write the failing tests**

```go
func TestRedirectToEnvDenies(t *testing.T)          // > .env, >> .env, >| .env, &> .env, <> .env
func TestQuotedRedirectTargetDenies(t *testing.T)   // > ".env"
func TestProseMentioningEnvAllows(t *testing.T)     // echo "update .env" > notes.txt
func TestBraceExpandedTargetAllows(t *testing.T)    // > ${HOME}/.env is not a literal .env target
func TestTeeCpMvInstallRsyncLnDeny(t *testing.T)
func TestDdOfDenies(t *testing.T)                   // dd of=.env
func TestCurlWgetOutputOptionsDeny(t *testing.T)    // -o, -O, -o.env, --output=, --output-document=
func TestWgetStdoutAllows(t *testing.T)             // wget -q -O- https://x/y
func TestSedInPlaceDenies(t *testing.T)             // sed -i, perl -pi
func TestHeredocToEnvDenies(t *testing.T)           // cat <<EOF > .env
func TestExampleTargetAllows(t *testing.T)          // > .env.example
```

`TestWgetStdoutAllows` and `TestProseMentioningEnvAllows` are rows the bash suite already carries; they are the two that a careless port turns into false denials.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/guardbash/ -run 'TestRedirect|TestQuoted|TestProse|TestBrace|TestTee|TestDd|TestCurl|TestWget|TestSed|TestHeredoc|TestExampleTarget' -v`
Expected: FAIL — `checkSecretWrite` undefined.

- [ ] **Step 3: Implement `checkSecretWrite`**

- [ ] **Step 4: Run tests to verify they pass**

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/guardbash/rules_write.go internal/guardbash/rules_write_test.go
git commit -m "feat(hooks): port the .env-write rule to the AST"
```

---

### Task 10: Wire `guard-bash` and replay all 343 rows

The parity gate.

**Files:**
- Create: `internal/guardbash/decide.go`, `internal/guardbash/decide_test.go`, `tests/tools/guard-bash-go.sh`
- Modify: `cmd/touchstone-hook/main.go`

**Interfaces:**
- Produces: `func Decide(command string, std string) (reason string, deny bool, notice string)` — `notice` is non-empty when the command could not be parsed.

`Decide` parses once, then runs `checkSecretWrite` and `checkGit` over every invocation; the first deny wins. A parse error produces `notice` and no deny.

- [ ] **Step 1: Write the failing tests**

```go
func TestUnparseableCommandAllowsAndNotices(t *testing.T) // Review Focus 1: deny==false, notice != ""
func TestEmptyCommandAllowsSilently(t *testing.T)         // notice == "", deny == false
func TestFirstDenyWinsAcrossInvocations(t *testing.T)     // rm -rf dist && git push --force
func TestOneMiBCommandIsBounded(t *testing.T)             // Review Focus 5: 1 MiB input under a 2s deadline
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/guardbash/ -run 'TestUnparseable|TestEmptyCommand|TestFirstDeny|TestOneMiB' -v`
Expected: FAIL — `Decide` undefined.

- [ ] **Step 3: Implement `Decide` and add the `guard-bash` subcommand**

- [ ] **Step 4: Write the replay shim `tests/tools/guard-bash-go.sh`**

Same three-line shape as Task 4's shim, with `guard-bash`.

- [ ] **Step 5: Replay the full decision table against the binary**

Run: `go build -o /tmp/th ./cmd/touchstone-hook && HOOK=tests/tools/guard-bash-go.sh bash tests/hooks/guard-bash.test.sh`
Expected: all 343 rows pass (196 deny, 147 allow), and no row reports a `STDERR:` sentinel.

Any failing row is a port bug. Do not reclassify one as an intended improvement here — Task 14 is where flips are triaged, against the whole corpus rather than one row.

- [ ] **Step 6: Run the multibyte suite too**

Run: `HOOK=tests/tools/guard-bash-go.sh bash tests/hooks/guard-bash-multibyte.test.sh`
Expected: all rows pass.

- [ ] **Step 7: Commit**

```bash
git add internal/guardbash/decide.go internal/guardbash/decide_test.go cmd/ tests/tools/guard-bash-go.sh
git commit -m "feat(hooks): decide Bash tool calls in Go at parity with the bash guard"
```

---

### Task 11: Fuzz the guard

The capability bash never offered.

**Files:**
- Create: `internal/guardbash/fuzz_test.go`, `internal/guardbash/testdata/fuzz/FuzzDecide/` seeds

The seed directory name must match the target name exactly, or `go test` ignores every seed and the fuzzer starts from nothing.

**Interfaces:**
- Consumes: `Decide`, `gen-corpus.sh`.

- [ ] **Step 1: Write the fuzz target**

```go
func FuzzDecide(f *testing.F)
```

Two invariants: `Decide` never panics, and for any input it returns either a deny with a non-empty reason or an allow — never a deny with an empty reason.

- [ ] **Step 2: Seed the corpus from the existing generator**

Run: `bash tests/tools/gen-corpus.sh | tr '\0' '\n' > /tmp/seeds.txt`, then write one seed file per line into `internal/guardbash/testdata/fuzz/FuzzDecide/`.

- [ ] **Step 3: Run the fuzzer**

Run: `go test ./internal/guardbash/ -run FuzzDecide -fuzz FuzzDecide -fuzztime 120s`
Expected: no crashers. Any crasher is committed as a seed with its fix.

- [ ] **Step 4: Verify the seeds run as ordinary tests**

Run: `go test ./internal/guardbash/ -run FuzzDecide -v`
Expected: PASS — this is the form CI runs; CI does not run a timed campaign.

- [ ] **Step 5: Commit**

```bash
git add internal/guardbash/fuzz_test.go internal/guardbash/testdata/
git commit -m "test(hooks): fuzz the Bash guard from the existing corpus"
```

---

### Task 12: Build and install wiring

**Files:**
- Modify: `scripts/init.sh:200-215`, `justfile`, `templates/gitignore`
- Create: `hooks/guard-bash-bin.sh`, `hooks/block-secrets-bin.sh`

**Interfaces:**
- Consumes: `cmd/touchstone-hook`.

`justfile` gains `build` (and `fmt` and `setup` while there, which `standards/practices/collaboration.md` §5 requires and `.touchstone.toml` lists as an open L1 failure). `build` runs `go build` with the flags from Global Constraints.

`init.sh --with-hooks` builds the binary from the kit into `.claude/hooks/bin/touchstone-hook` — never inside `.touchstone/`, because dirtying the submodule breaks the pin the adoption model rests on. Go missing is a **warning that names the install command**, and `init.sh` continues: hooks are opt-in and the rest of init is still useful.

The two `*-bin.sh` shims are what `settings.json` points at, and they exist for exactly one reason: a missing binary must not hand Claude Code silence. Each is four lines — binary present ⇒ `exec` it with its subcommand; absent ⇒ print the fixed `systemMessage` that the guard is OFF, exit 0. The message is a constant string, so no `jq` re-enters the blocking path.

- [ ] **Step 1: Write the failing test**

```bash
# tests/gates/go-hook-install.test.sh
#   - `just build` produces a binary that answers `--version` with the VERSION file's contents
#   - the shim allows (empty stdout, exit 0) and emits a systemMessage when the binary is absent
#   - the shim's decision matches the binary's when it is present
#   - init.sh --with-hooks --dry-run never names a path inside .touchstone/
```

- [ ] **Step 2: Run it to verify it fails**

Run: `bash tests/gates/go-hook-install.test.sh`
Expected: FAIL — no `build` recipe, no shims.

- [ ] **Step 3: Add the `build`, `fmt` and `setup` recipes to `justfile`**

- [ ] **Step 4: Write the two shims and add the build step to `init.sh`**

- [ ] **Step 5: Add `.claude/hooks/bin/` to `templates/gitignore`**

- [ ] **Step 6: Run the test and the kit's own gates**

Run: `bash tests/gates/go-hook-install.test.sh && just lint && bash scripts/check-sync.sh`
Expected: the new test passes; `check-sync` reports no undeclared drift. `just lint` has pre-existing SC2337 findings on files this task does not touch — the new shims must add none of their own.

- [ ] **Step 7: Commit**

```bash
git add justfile scripts/init.sh templates/gitignore hooks/*-bin.sh tests/gates/go-hook-install.test.sh
git commit -m "build(hooks): build the hook binary during adoption"
```

---

### Task 13: CI

**Files:**
- Modify: `.github/workflows/ci.yml`, `.github/dependabot.yml`, `.touchstone.toml`

A `go` job following the six existing jobs' conventions exactly: `step-security/harden-runner`, `actions/checkout` and `actions/setup-go`, **each pinned by SHA with a trailing version comment** — the repo's own `workflows` job runs zizmor and pinact, so an unpinned action fails the kit's own gate. `setup-go` takes its version from `go.mod`, so CI and local builds agree by construction.

Steps: `gofumpt -l` (empty output), `golangci-lint` from `templates/golangci.yml`, `go test ./...`, and the replay of both bash suites against the built binary.

Two changes that are easy to miss and silent when missed:
- Add `go` to `ci-required`'s `needs:` **and** bump its `EXPECTED: 6` to `7`. The counter exists so a stale value fails loudly; a job absent from `needs:` is green and gates nothing.
- `.github/dependabot.yml` gains the `gomod` ecosystem. That file is a declared `diverge` entry against the adopter template, so re-declare it with `bash scripts/check-sync.sh --print-diverge .github/dependabot.yml` and paste the emitted line into `.touchstone.toml`. The same applies to `ci.yml` and `justfile`.

- [ ] **Step 1: Add the `go` job to `.github/workflows/ci.yml`**

Four steps in the job: `gofumpt -l`, `golangci-lint`, `go test ./...`, and the two bash-suite replays against the built binary.

- [ ] **Step 2: Add `go` to `ci-required`'s `needs:` and bump `EXPECTED: 6` to `7`**

- [ ] **Step 3: Add the `gomod` ecosystem to `.github/dependabot.yml`, then re-declare its divergence**

Run: `bash scripts/check-sync.sh --print-diverge .github/dependabot.yml` and paste the emitted line into `.touchstone.toml`, replacing the stale entry. Do the same for `ci.yml`.

- [ ] **Step 4: Verify the aggregator count locally**

Run: `bash tests/gates/workflow-pinning.test.sh && bash tests/gates/ci-required-aggregator.test.sh`
Expected: PASS — these are the repo's own gates for exactly this mistake.

- [ ] **Step 5: Verify drift is declared**

Run: `bash scripts/check-sync.sh`
Expected: `(none undeclared)`

- [ ] **Step 6: Commit and push, then confirm CI is green**

```bash
git add .github/ .touchstone.toml
git commit -m "ci(hooks): lint, test and replay the Go hook binary"
git push
```

Run: `gh run watch --exit-status`
Expected: all seven jobs succeed, `ci-required` among them.

---

### Task 14: Differential run and flip triage

The phase-1 exit gate. Everything before this proves the Go guard passes the tests that exist; this measures it against the bash guard over the whole generated corpus.

**Files:**
- Create: `docs/blocking-hooks-go-phase1-flips.md`
- Modify: `docs/blocking-hooks-go-design.md` (status line only)

- [ ] **Step 1: Run the differential harness**

Run: `go build -o /tmp/th ./cmd/touchstone-hook && bash tests/tools/diff-decisions.sh hooks/guard-bash.sh tests/tools/guard-bash-go.sh`
Expected: a list of inputs whose decisions differ — possibly empty.

Confirm the harness's own positive controls fired: it must report a corpus above `MIN_CORPUS`, at least `MIN_DENIES` denials from revision B, and a `CONTROL_CMD` denied by **both**. A run that reports none of these compared nothing, and an empty diff from it is vacuous.

- [ ] **Step 2: Triage every flip into exactly one class**

Write `docs/blocking-hooks-go-phase1-flips.md` with one row per flip: the corpus input, bash's decision, Go's decision, and the class — **port bug** or **AST is right, bash was wrong**. `git push "--force" origin main` is the expected member of the second class; `hooks/guard-bash.sh`'s own corpus header records it as a deny→allow regression the bash guard fought through nine review rounds.

- [ ] **Step 3: Fix every port bug and re-run**

Repeat steps 1–2 until the port-bug class is empty. Each fix lands with the corpus input as a regression test in the owning task's test file.

- [ ] **Step 4: Verify the full suite is still green**

Run: `go test ./... && just test && just gates`
Expected: PASS, with `just test` still at 1510 passing.

- [ ] **Step 5: Mark the spec reviewed and phase 1 complete**

Change the spec's status line to `implemented (phase 1)` and link the flips document.

- [ ] **Step 6: Commit and push**

```bash
git add docs/
git commit -m "docs(hooks): record the phase-1 decision differential"
git push
```

---

## Phase 1 exit criteria

- All 343 decision-table rows pass against the binary, plus the multibyte suite.
- `docs/blocking-hooks-go-phase1-flips.md` exists, every flip classified, the port-bug class empty.
- `go test ./...`, `just test` and `just gates` green; CI's seven jobs green.
- The three bash files are **unmodified** — they are still the baseline, and deleting them is phase 2's job, which is what actually closes the L1 item.
