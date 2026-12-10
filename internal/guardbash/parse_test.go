package guardbash_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/hwanngo/touchstone/internal/guardbash"
)

// mustParse parses command and fails the test if it does not parse. Every table below states an
// exact invocation COUNT and exact word TEXTS, because the two default answers of a broken
// flattener — no invocations at all, and an empty Text — are what a loosely written assertion
// accepts without noticing. A rule that never fires leaves no trace of its own.
func mustParse(t *testing.T, command string) []guardbash.Invocation {
	t.Helper()
	invocations, err := guardbash.Parse(command)
	if err != nil {
		t.Fatalf("Parse(%q) returned error: %v", command, err)
	}

	return invocations
}

// argTexts is the flattened words of one invocation, in order — the view a deny rule reads.
func argTexts(invocation guardbash.Invocation) []string {
	texts := make([]string, 0, len(invocation.Args))
	for _, arg := range invocation.Args {
		texts = append(texts, arg.Text)
	}

	return texts
}

// wantArgs asserts that command yields exactly one invocation whose words are want, and returns
// it for any further assertion on quoting or redirects.
func wantArgs(t *testing.T, command string, want ...string) guardbash.Invocation {
	t.Helper()
	invocations := mustParse(t, command)
	if len(invocations) != 1 {
		t.Fatalf("Parse(%q) returned %d invocations, want 1: %v", command, len(invocations), invocations)
	}
	if got := argTexts(invocations[0]); !slices.Equal(got, want) {
		t.Fatalf("Parse(%q) args = %q, want %q", command, got, want)
	}

	return invocations[0]
}

func TestFlattensQuotedFlag(t *testing.T) {
	t.Parallel()
	// The whole point of the AST layer: `"--force"` is the word `--force`, and the force-push
	// rule has to see it as one. The quotes used to be part of the token.
	invocation := wantArgs(t, `git push "--force"`, "git", "push", "--force")
	if !invocation.Args[2].Quoted {
		t.Error(`Parse("git push \"--force\"") arg 2 should be Quoted`)
	}
	if invocation.Args[2].Unknowable {
		t.Error(`Parse("git push \"--force\"") arg 2 should not be Unknowable`)
	}
	// Quoted is a property of the WHOLE word and of this word only — an assertion that would
	// pass just as well if Quoted were hardcoded true needs this companion.
	if invocation.Args[0].Quoted || invocation.Args[1].Quoted {
		t.Error("the unquoted words of the same command should not be Quoted")
	}
}

func TestFlattensInWordQuotes(t *testing.T) {
	t.Parallel()
	// Three parts, one word. A tokenizer that splits on quote boundaries sees `--f` and `orce`
	// and no force-push flag anywhere.
	invocation := wantArgs(t, `git push --f""orce`, "git", "push", "--force")
	if !invocation.Args[2].Quoted {
		t.Error(`Parse("git push --f\"\"orce") arg 2 should be Quoted`)
	}
}

func TestDecodesAnsiCFlag(t *testing.T) {
	t.Parallel()
	// mvdan.cc/sh reports `$'…'` precisely but hands the value over UNDECODED, so without
	// ansic.Decode this word arrives as the literal 13 characters `\x2d\x2dforce` and the rule
	// sees a harmless argument. This is the one bypass the bash guard never closed.
	invocation := wantArgs(t, `git push $'\x2d\x2dforce'`, "git", "push", "--force")
	if !invocation.Args[2].Quoted {
		t.Error("an ANSI-C quoted word should be Quoted")
	}
	// `$'…'` next to ordinary text is still one word.
	wantArgs(t, `git push $'\x2d'-force`, "git", "push", "--force")
}

func TestNulEndsTheWholeFlattenedWord(t *testing.T) {
	t.Parallel()
	// Ruling 24. ansic.DecodeTruncated ends its own string at a NUL, but it can only truncate
	// the PART it is handed: `$'-f\x00'orce` is two parts, and concatenating them blindly
	// yields `-force`, a word no program ever receives. execve hands git the two bytes `-f` —
	// a real force-push — so the force-push rule must see `-f` and nothing more.
	wantArgs(t, `git push $'-f\x00'orce`, "git", "push", "-f")
	wantArgs(t, `git push $'--force\x00'`, "git", "push", "--force")
	// A word whose own last character is `X`, the byte an earlier version of this code appended
	// as a probe to find out whether the decoder had truncated. It read the word's own `X` as
	// its probe, dropped it, and concatenated on into `-force`. The decoder now returns the
	// fact instead of having it guessed; this row is what proves it.
	wantArgs(t, `git push $'-fX\x00'orce`, "git", "push", "-fX")
	// A LITERAL NUL byte ends the word too, and the word ONLY: Parse turns it into a word
	// separator, so `--force` is a word of its own and the tail is still analysed. Without
	// that, the parser's habit of silently dropping a literal NUL would glue `--force` to
	// whatever followed and hide the flag; with a truncation instead, the tail — where the
	// violation may be — would be thrown away.
	wantArgs(t, "git push --force\x00X", "git", "push", "--force", "X")
}

// TestNulKeepsBothSidesOfTheCommand covers the other half of the NUL rule, in a test of its own
// so that one failing row cannot hide the rest: the rows below are the only pins this class will
// ever have, because a NUL cannot travel through the bash harness's shell variables and the
// differential replay is therefore blind to all of it.
func TestNulKeepsBothSidesOfTheCommand(t *testing.T) {
	t.Parallel()
	// A violation BEHIND the NUL is analysed — a truncating Parse would have read `echo hi` and
	// stopped.
	invocations := mustParse(t, "echo hi\x00; git push --force")
	if len(invocations) != 2 {
		t.Fatalf("Parse returned %d invocations, want 2: %v", len(invocations), invocations)
	}
	if got := argTexts(invocations[1]); !slices.Equal(got, []string{"git", "push", "--force"}) {
		t.Errorf("args = %q, want the force-push behind the NUL to be analysed", got)
	}
	// …and a violation IN FRONT of one is not lost to a parse error. A newline separator fails
	// exactly here, with "`;` can only immediately follow a statement", which allows and takes
	// the force-push with it; a space keeps the command's own separator working.
	for _, command := range []string{
		"git push --force\x00; echo hi",
		"git push --force\x00&& echo hi",
		"git push --force\x00| cat",
	} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			invocations := mustParse(t, command)
			if len(invocations) != 2 {
				t.Fatalf("returned %d invocations, want 2: %v", len(invocations), invocations)
			}
			if got := argTexts(invocations[0]); !slices.Equal(got, []string{"git", "push", "--force"}) {
				t.Errorf("args = %q, want the force-push in front of the NUL", got)
			}
		})
	}
	wantArgs(t, "\x00git push --force", "git", "push", "--force")
	// And the counter-case, recorded so it cannot change unnoticed: an IN-TOKEN NUL splits the
	// token, where the bash guard's pipeline deletes the NUL and rejoins the halves. These
	// three commands DENY on the live hook and are allowed by this reading. That is not the
	// policy anyone would choose — it is the faithful reading, because execve hands git only
	// `--fo`, which git itself rejects as ambiguous. See Parse's comment; the row is here so a
	// future edit to the substitution shows up as a changed expectation rather than silence.
	wantArgs(t, "git push --fo\x00rce origin main", "git", "push", "--fo", "rce", "origin", "main")
	wantArgs(t, "git commit --no-ve\x00rify -m x", "git", "commit", "--no-ve", "rify", "-m", "x")
	invocation := wantArgs(t, "cat > .e\x00nv", "cat", "nv")
	if len(invocation.Redirects) != 1 || invocation.Redirects[0].Target.Text != ".e" {
		t.Errorf("redirects = %+v, want one targeting `.e`", invocation.Redirects)
	}
}

func TestCommandSubstIsUnknowable(t *testing.T) {
	t.Parallel()
	// `$(echo git) push` really may be a git command, and nothing in the text says so. The flag
	// is recorded for phase 2; phase 1 only needs the word to carry no invented text.
	invocations := mustParse(t, `$(echo git) push`)
	if len(invocations) != 2 {
		t.Fatalf("Parse returned %d invocations, want 2 (the outer call and the substitution body): %v",
			len(invocations), invocations)
	}
	outer := invocations[0]
	if got := argTexts(outer); !slices.Equal(got, []string{"", "push"}) {
		t.Errorf("outer args = %q, want the substitution to contribute no text", got)
	}
	if !outer.Args[0].Unknowable {
		t.Error("a word containing $(…) should be Unknowable")
	}
	if outer.Args[1].Unknowable {
		t.Error("the plain word of the same command should not be Unknowable")
	}
	// The body of the substitution is a command that runs, so it is walked like any other.
	if got := argTexts(invocations[1]); !slices.Equal(got, []string{"echo", "git"}) {
		t.Errorf("substitution body args = %q, want [echo git]", got)
	}
	// Backquotes are command substitution too, and were a documented hole in token matching.
	invocations = mustParse(t, "git push `echo -f`")
	if len(invocations) != 2 {
		t.Fatalf("backquotes: %d invocations, want 2: %v", len(invocations), invocations)
	}
	if !invocations[0].Args[2].Unknowable {
		t.Error("a word containing `…` should be Unknowable")
	}
	if got := argTexts(invocations[1]); !slices.Equal(got, []string{"echo", "-f"}) {
		t.Errorf("backquote body args = %q, want [echo -f]", got)
	}
}

func TestParamExpIsUnknowable(t *testing.T) {
	t.Parallel()
	// All three spellings are parameter expansion, and none of their runtime values is in the
	// text. `${x:-y}` in particular looks like it carries a literal `y`; it contributes nothing.
	for _, command := range []string{`git push ${HOME}`, `git push $HOME`, `git push ${x:-y}`} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			invocation := wantArgs(t, command, "git", "push", "")
			if !invocation.Args[2].Unknowable {
				t.Error("arg 2 should be Unknowable")
			}
		})
	}
	// A redirect target is flattened by the same code, so the expansion drops out of the path
	// and leaves the basename the .env rule reads.
	invocation := wantArgs(t, `cat > $HOME/.env`, "cat")
	if len(invocation.Redirects) != 1 {
		t.Fatalf("redirects = %v, want one", invocation.Redirects)
	}
	if got := invocation.Redirects[0].Target; got.Text != "/.env" || !got.Unknowable {
		t.Errorf("redirect target = %+v, want Text=/.env and Unknowable", got)
	}
}

func TestArithmeticExpansionIsUnknowable(t *testing.T) {
	t.Parallel()
	// Arithmetic expansion is the third expansion form, and it is treated exactly like the
	// other two: no text, Unknowable. See the doc comment on flattenParts for why every part
	// whose runtime value is not in the source is handled the same way.
	invocation := wantArgs(t, `git push $((1+1))`, "git", "push", "")
	if !invocation.Args[2].Unknowable {
		t.Error("a word containing $((…)) should be Unknowable")
	}
	// Recorded as a deliberate flip for Task 14: hooks/guard-bash.sh ALLOWS this (its raw view
	// keeps the arithmetic text, so the word is not `--force`), and so does bash itself, which
	// expands it to `--for0ce`. Dropping the expansion rejoins the word into `--force` and the
	// force-push rule will deny. Over-denying is the safe direction, and it is the same
	// behaviour the brief prescribes for `--f${x}orce`.
	invocation = wantArgs(t, `git push --for$((0))ce`, "git", "push", "--force")
	if !invocation.Args[2].Unknowable {
		t.Error("the rejoined word should still be Unknowable")
	}
}

func TestProcessSubstitutionIsUnknowable(t *testing.T) {
	t.Parallel()
	// `<(…)` expands to a /dev/fd path invented at runtime, and the command inside it runs.
	invocations := mustParse(t, `cat <(git push -f) > out`)
	if len(invocations) != 2 {
		t.Fatalf("Parse returned %d invocations, want 2: %v", len(invocations), invocations)
	}
	if got := argTexts(invocations[0]); !slices.Equal(got, []string{"cat", ""}) {
		t.Errorf("outer args = %q, want the process substitution to contribute no text", got)
	}
	if !invocations[0].Args[1].Unknowable {
		t.Error("a word containing <(…) should be Unknowable")
	}
	if got := argTexts(invocations[1]); !slices.Equal(got, []string{"git", "push", "-f"}) {
		t.Errorf("inner args = %q, want [git push -f]", got)
	}
}

func TestRedirectIsNotAnArgument(t *testing.T) {
	t.Parallel()
	// The AST separates redirections from arguments, which is what replaces the bash guard's
	// positional scan over tokens. `.env` here is a write target, not an argument to cat.
	invocation := wantArgs(t, `cat x > ".env"`, "cat", "x")
	if len(invocation.Redirects) != 1 {
		t.Fatalf("redirects = %v, want one", invocation.Redirects)
	}
	if got := invocation.Redirects[0]; got.Op != ">" || got.Target.Text != ".env" || !got.Target.Quoted {
		t.Errorf("redirect = %+v, want Op=> Target=.env Quoted", got)
	}
	// Every operator keeps its own spelling, because a rule has to tell a write from a read.
	// The fd number is deliberately not part of Op: the bash guard strips leading fd digits
	// too, so `2>` and `>` are the same operator here.
	invocation = wantArgs(t, `cat > a >> b < c <> d >| e &> f 2>&1 <<<x`, "cat")
	wantOps := []string{">", ">>", "<", "<>", ">|", "&>", ">&", "<<<"}
	gotOps := make([]string, 0, len(invocation.Redirects))
	for _, redirect := range invocation.Redirects {
		gotOps = append(gotOps, redirect.Op)
	}
	if !slices.Equal(gotOps, wantOps) {
		t.Errorf("redirect ops = %q, want %q", gotOps, wantOps)
	}
	// A prose argument that merely CONTAINS a filename is not a redirect target, which is the
	// false positive the positional read exists to prevent.
	invocation = wantArgs(t, `echo "update .env" > notes.txt`, "echo", "update .env")
	if len(invocation.Redirects) != 1 || invocation.Redirects[0].Target.Text != "notes.txt" {
		t.Errorf("redirects = %+v, want one targeting notes.txt", invocation.Redirects)
	}
}

func TestRedirectWithoutCommandWordIsStillSeen(t *testing.T) {
	t.Parallel()
	// `> .env` truncates the file with no command word at all: mvdan.cc/sh gives a Stmt whose
	// Cmd is nil and whose Redirs are populated, so an invocation collected only from CallExpr
	// nodes would lose the write entirely. hooks/guard-bash.sh DENIES this row (verified
	// against the live hook), so losing it would be a silent allow, not a divergence.
	invocation := wantArgs(t, `> .env`)
	if len(invocation.Redirects) != 1 || invocation.Redirects[0].Op != ">" ||
		invocation.Redirects[0].Target.Text != ".env" {
		t.Fatalf("redirects = %+v, want one `>` targeting .env", invocation.Redirects)
	}
	// `: > .env` is the same truncation with a no-op command word.
	invocation = wantArgs(t, `: > .env`, ":")
	if len(invocation.Redirects) != 1 || invocation.Redirects[0].Target.Text != ".env" {
		t.Fatalf("redirects = %+v, want one targeting .env", invocation.Redirects)
	}
	// A heredoc and a write on one statement: both redirects are reported, in order, and the
	// heredoc delimiter is not mistaken for a file.
	invocation = wantArgs(t, "cat <<EOF > .env\nbody\nEOF\n", "cat")
	if len(invocation.Redirects) != 2 {
		t.Fatalf("redirects = %+v, want two", invocation.Redirects)
	}
	if got := invocation.Redirects[0]; got.Op != "<<" || got.Target.Text != "EOF" {
		t.Errorf("redirect 0 = %+v, want the heredoc delimiter", got)
	}
	if got := invocation.Redirects[1]; got.Op != ">" || got.Target.Text != ".env" {
		t.Errorf("redirect 1 = %+v, want Op=> Target=.env", got)
	}
	// A redirect on a compound statement belongs to the compound, not to any one command inside
	// it, and is reported on an invocation of its own rather than dropped.
	invocations := mustParse(t, `( git push -f ) > .env`)
	if len(invocations) != 2 {
		t.Fatalf("Parse returned %d invocations, want 2: %v", len(invocations), invocations)
	}
	if len(invocations[0].Args) != 0 || len(invocations[0].Redirects) != 1 ||
		invocations[0].Redirects[0].Target.Text != ".env" {
		t.Errorf("subshell invocation = %+v, want no args and the .env redirect", invocations[0])
	}
	if got := argTexts(invocations[1]); !slices.Equal(got, []string{"git", "push", "-f"}) {
		t.Errorf("inner args = %q, want [git push -f]", got)
	}
}

func TestBackslashEscapeIsRemoved(t *testing.T) {
	t.Parallel()
	// mvdan.cc/sh keeps backslash escapes in the literal it hands over, so `--f\orce` arrives
	// as eight characters with the backslash still in them. Leaving it there is a silent allow:
	// the existing bash suite DENIES `git commit --n\o-verify -m x` and `\git push --force
	// origin main`, so these rows are baseline, not speculation.
	for _, c := range []struct {
		command string
		want    []string
		escaped int // the index of the word whose escape was removed
	}{
		{`git push --f\orce`, []string{"git", "push", "--force"}, 2},
		{`git commit --n\o-verify -m x`, []string{"git", "commit", "--no-verify", "-m", "x"}, 2},
		{`\git push --force`, []string{"git", "push", "--force"}, 0},
		// Inside double quotes the bash guard's scanner also drops the backslash, and this
		// port makes the same decisions as that file rather than better ones. (Real bash
		// keeps it here, so this over-approximates — the safe direction.)
		{`git push "--f\orce"`, []string{"git", "push", "--force"}, 2},
		// A trailing backslash contributes nothing, again matching the bash guard.
		{`git push --force\`, []string{"git", "push", "--force"}, 2},
	} {
		t.Run(c.command, func(t *testing.T) {
			t.Parallel()
			invocation := wantArgs(t, c.command, c.want...)
			// Escaping counts as quoting: it is the same fact about the word, that its
			// text is not what the source says.
			if !invocation.Args[c.escaped].Quoted {
				t.Error("the escaped word should be Quoted")
			}
		})
	}
	// A redirect target is unescaped by the same code.
	invocation := wantArgs(t, `cat > \.env`, "cat")
	if len(invocation.Redirects) != 1 || invocation.Redirects[0].Target.Text != ".env" {
		t.Errorf("redirects = %+v, want one targeting .env", invocation.Redirects)
	}
}

func TestSingleQuotesKeepTheirBackslash(t *testing.T) {
	t.Parallel()
	// Inside plain `'…'` a backslash is an ordinary character in every shell, and in the bash
	// guard's scanner too. Unescaping here would invent a flag the program never receives.
	invocation := wantArgs(t, `git push '--f\orce'`, "git", "push", `--f\orce`)
	if !invocation.Args[2].Quoted {
		t.Error("a single-quoted word should be Quoted")
	}
	// And the ANSI-C decoder must not run on a plain `'…'`, which is what the Dollar check on
	// the part is for. The row above cannot show that: `\o` is unrecognised, so Decode re-emits
	// it unchanged and the word is a fixed point of the decoder. `\x2d` is not — decoding it
	// here would turn an argument bash passes through literally into a force-push flag and deny
	// a command the baseline allows.
	wantArgs(t, `git push '\x2d\x2dforce'`, "git", "push", `\x2d\x2dforce`)
}

func TestPlainWordIsNeitherQuotedNorUnknowable(t *testing.T) {
	t.Parallel()
	// The companion every flag assertion above needs: nothing marks a word by default.
	invocation := wantArgs(t, `git push --force`, "git", "push", "--force")
	for i, arg := range invocation.Args {
		if arg.Quoted || arg.Unknowable {
			t.Errorf("arg %d = %+v, want neither flag set", i, arg)
		}
	}
	if len(invocation.Redirects) != 0 {
		t.Errorf("redirects = %+v, want none", invocation.Redirects)
	}
}

func TestReachesSubshellAndBraceGroup(t *testing.T) {
	t.Parallel()
	// No segmenter. Walk already descends into the grouping constructs that used to need one,
	// and the group itself contributes no invocation of its own.
	invocations := mustParse(t, `( git push -f ) && { git commit -n -m x; }`)
	if len(invocations) != 2 {
		t.Fatalf("Parse returned %d invocations, want 2: %v", len(invocations), invocations)
	}
	if got := argTexts(invocations[0]); !slices.Equal(got, []string{"git", "push", "-f"}) {
		t.Errorf("subshell args = %q, want [git push -f]", got)
	}
	if got := argTexts(invocations[1]); !slices.Equal(got, []string{"git", "commit", "-n", "-m", "x"}) {
		t.Errorf("brace group args = %q, want [git commit -n -m x]", got)
	}
}

func TestReachesListAndPipelineMembers(t *testing.T) {
	t.Parallel()
	// Both halves of a list, and both halves of a pipeline, in source order.
	for _, c := range []struct {
		command string
		want    [][]string
	}{
		{`rm -rf dist && git push`, [][]string{{"rm", "-rf", "dist"}, {"git", "push"}}},
		{`sort -n nums.txt | git commit -n -m x`, [][]string{
			{"sort", "-n", "nums.txt"}, {"git", "commit", "-n", "-m", "x"},
		}},
		{`git log -n 5 ; git push -f &`, [][]string{{"git", "log", "-n", "5"}, {"git", "push", "-f"}}},
		{`if git diff --quiet; then git push -f; fi`, [][]string{
			{"git", "diff", "--quiet"}, {"git", "push", "-f"},
		}},
		{`for f in a b; do git push -f; done`, [][]string{{"git", "push", "-f"}}},
		{`case x in y) git push -f;; esac`, [][]string{{"git", "push", "-f"}}},
	} {
		t.Run(c.command, func(t *testing.T) {
			t.Parallel()
			invocations := mustParse(t, c.command)
			if len(invocations) != len(c.want) {
				t.Fatalf("returned %d invocations, want %d: %v",
					len(invocations), len(c.want), invocations)
			}
			for i, want := range c.want {
				if got := argTexts(invocations[i]); !slices.Equal(got, want) {
					t.Errorf("invocation %d args = %q, want %q", i, got, want)
				}
			}
		})
	}
}

func TestLineContinuationJoins(t *testing.T) {
	t.Parallel()
	// A row the bash suite already carries, which cost that guard a normalization pass of its
	// own: the parser folds the continuation, so `git` and `push` are one command.
	wantArgs(t, "git \\\n push --force", "git", "push", "--force")
	// Inside a word, a continuation vanishes entirely and the halves join.
	wantArgs(t, "git push --fo\\\nrce", "git", "push", "--force")
}

// assignPairs is one invocation's assignments as `NAME=value` strings, for comparison.
func assignPairs(invocation guardbash.Invocation) []string {
	pairs := make([]string, 0, len(invocation.Assigns))
	for _, assign := range invocation.Assigns {
		pairs = append(pairs, assign.Name+"="+assign.Value.Text)
	}

	return pairs
}

func TestAssignmentsAreNotArgumentsButAreReported(t *testing.T) {
	t.Parallel()
	// A leading assignment is not argv — git never sees it — and the AST already says so, where
	// the bash guard had to walk past assignments by hand. But it is not thrown away: four env
	// vars disable git hooks as surely as `--no-verify`, and the deny rule needs each
	// assignment's NAME AND VALUE. The bash suite denies rows 1-3 below and allows rows 4-5,
	// which only the value tells apart — so a shape missing from Assigns is a rule that cannot
	// be written at all.
	for _, c := range []struct {
		command string
		args    []string
		assigns []string
	}{
		{`HUSKY=0 git commit -m x`, []string{"git", "commit", "-m", "x"}, []string{"HUSKY=0"}},
		{
			`GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git commit -m x`,
			[]string{"git", "commit", "-m", "x"},
			[]string{
				"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath",
				"GIT_CONFIG_VALUE_0=/dev/null",
			},
		},
		{`HUSKY_SKIP_HOOKS=1 git commit -m x`, []string{"git", "commit", "-m", "x"}, []string{"HUSKY_SKIP_HOOKS=1"}},
		{
			`GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=user.name GIT_CONFIG_VALUE_0=x git commit -m x`,
			[]string{"git", "commit", "-m", "x"},
			[]string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=x"},
		},
		{`HUSKY_SKIP_HOOKS=1 npm test`, []string{"npm", "test"}, []string{"HUSKY_SKIP_HOOKS=1"}},
		// A quoted or escaped value is the same assignment. The bash guard compares the token
		// `HUSKY=0` after its own unquoting, and so must this.
		{`HUSKY="0" git commit -m x`, []string{"git", "commit", "-m", "x"}, []string{"HUSKY=0"}},
		{`SKIP=lint\,test git commit -m x`, []string{"git", "commit", "-m", "x"}, []string{"SKIP=lint,test"}},
	} {
		t.Run(c.command, func(t *testing.T) {
			t.Parallel()
			invocation := wantArgs(t, c.command, c.args...)
			if got := assignPairs(invocation); !slices.Equal(got, c.assigns) {
				t.Errorf("assigns = %q, want %q", got, c.assigns)
			}
		})
	}
	// A command with no assignments has none — the companion that stops the above from passing
	// on an implementation that invents them.
	if got := assignPairs(wantArgs(t, `git commit -m x`, "git", "commit", "-m", "x")); len(got) != 0 {
		t.Errorf("assigns = %q, want none", got)
	}
}

func TestAppendAssignmentIsMarked(t *testing.T) {
	t.Parallel()
	// `HUSKY+=0` APPENDS to HUSKY; it does not set it to 0. Name and Value alone cannot tell it
	// from `HUSKY=0`, and the difference is a decision: hooks/guard-bash.sh matches neither
	// `HUSKY=0` nor `HUSKY=*` against the append form, so `HUSKY+=0 git commit -m x` and
	// `SKIP+=lint git commit -m x` are both ALLOWED (verified against the live hook). A rule
	// built on `Name + "=" + Value` would deny them — safe direction, but a divergence this
	// type would be creating silently. The flag hands the choice to the rule.
	invocation := wantArgs(t, `HUSKY+=0 git commit -m x`, "git", "commit", "-m", "x")
	if len(invocation.Assigns) != 1 {
		t.Fatalf("assigns = %+v, want one", invocation.Assigns)
	}
	if got := invocation.Assigns[0]; got.Name != "HUSKY" || got.Value.Text != "0" || !got.Append {
		t.Errorf("assign = %+v, want Name=HUSKY Value=0 Append=true", got)
	}
	// The companion: a plain assignment is not an append.
	invocation = wantArgs(t, `HUSKY=0 git commit -m x`, "git", "commit", "-m", "x")
	if invocation.Assigns[0].Append {
		t.Error("`HUSKY=0` is not an append")
	}
}

func TestWrappedAssignmentIsAnArgumentNotAnAssign(t *testing.T) {
	t.Parallel()
	// The env bypass has TWO shapes and only one of them is an Assign. With a wrapper in front,
	// `env` is the command word and the assignment is an ordinary argv word — the AST is right
	// about that, because `env` really does take `HUSKY=0` as an argument and set it itself.
	// hooks/guard-bash.sh DENIES `env HUSKY=0 git commit -m x` (verified against the live
	// hook), so a rule that reads Assigns alone misses it. This row exists to keep that fact
	// attached to the types rather than only to a comment.
	invocation := wantArgs(t, `env HUSKY=0 git commit -m x`, "env", "HUSKY=0", "git", "commit", "-m", "x")
	if len(invocation.Assigns) != 0 {
		t.Errorf("assigns = %+v, want none: with a wrapper the assignment is argv", invocation.Assigns)
	}
	// And the mirror: an assignment in front of the wrapper is an Assign again.
	invocation = wantArgs(t, `HUSKY=0 env git commit -m x`, "env", "git", "commit", "-m", "x")
	if got := assignPairs(invocation); !slices.Equal(got, []string{"HUSKY=0"}) {
		t.Errorf("assigns = %q, want [HUSKY=0]", got)
	}
}

func TestAssignmentOnlyStatementIsNoInvocation(t *testing.T) {
	t.Parallel()
	// Nothing is RUN, so there is nothing to judge, and no rule could act anyway: the
	// env-bypass deny needs a git subcommand, so hooks/guard-bash.sh allows a bare
	// `HUSKY_SKIP_HOOKS=1` too. What the assignment assigns is still walked, so a force-push
	// hiding in the substitution is not lost.
	invocations := mustParse(t, `x=$(git push -f)`)
	if len(invocations) != 1 {
		t.Fatalf("Parse returned %d invocations, want 1: %v", len(invocations), invocations)
	}
	if got := argTexts(invocations[0]); !slices.Equal(got, []string{"git", "push", "-f"}) {
		t.Errorf("args = %q, want [git push -f]", got)
	}
	if invocations := mustParse(t, `HUSKY=0`); len(invocations) != 0 {
		t.Errorf("Parse(\"HUSKY=0\") = %v, want no invocation for a statement that runs nothing", invocations)
	}
	// `export HUSKY=0` is a declaration, not a call, and contributes nothing — which is parity:
	// the bash guard breaks out of its scan at `export` and allows that segment.
	if invocations := mustParse(t, `export HUSKY=0`); len(invocations) != 0 {
		t.Errorf("Parse(\"export HUSKY=0\") = %v, want no invocation", invocations)
	}
}

func TestEmptyCommandYieldsNoInvocations(t *testing.T) {
	t.Parallel()
	// "No invocations" is the answer a broken flattener gives to everything, so these rows mean
	// nothing on their own; they are here because every other test in this file states an exact
	// non-zero count, which is what pins them.
	for _, command := range []string{"", "   ", "\n", "# just a comment"} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			invocations, err := guardbash.Parse(command)
			if err != nil {
				t.Errorf("returned error: %v", err)
			}
			if len(invocations) != 0 {
				t.Errorf("= %v, want no invocations", invocations)
			}
		})
	}
}

func TestParseErrorReturnsError(t *testing.T) {
	t.Parallel()
	// Task 10 turns the error into a systemMessage and allows, so there must be no partial
	// result alongside it: a half-parsed command analysed as if whole is a decision made on
	// text the shell would never have run.
	for _, command := range []string{`git push --force "`, `git push --force $(`, `if git push; then`} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			invocations, err := guardbash.Parse(command)
			if err == nil {
				t.Error("returned no error")
			}
			if invocations != nil {
				t.Errorf("returned %v alongside its error, want none", invocations)
			}
		})
	}
}

func TestInvalidUTF8DoesNotPanic(t *testing.T) {
	t.Parallel()
	// Review Focus 3. The requirement is only that a payload carrying raw bytes must not panic
	// — a hook that panics renders no decision, which the harness reads as allow. The OBSERVED
	// behaviour of mvdan.cc/sh v3.15.0 is a parse error ("invalid UTF-8 encoding"), and it is
	// pinned here so a dependency bump that starts returning a best-effort parse instead shows
	// up as a failing test rather than as a change nobody noticed.
	for _, command := range []string{
		"git push \xff\xfe --force",
		"\xff",
		"git push --force \xc3",
		"git push '\xff'",
	} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			invocations, err := guardbash.Parse(command)
			if err == nil {
				t.Errorf("= %v, want the invalid-UTF-8 parse error", invocations)
			}
			if invocations != nil {
				t.Errorf("returned %v alongside its error, want none", invocations)
			}
		})
	}
	// Valid multi-byte text is not an error, and is carried through byte for byte.
	wantArgs(t, "git commit -m 'héllo wörld'", "git", "commit", "-m", "héllo wörld")
}

// FuzzParseNeverPanicsOrKeepsNul guards the two properties the AST layer must have on EVERY
// input, including bytes no shell would ever produce.
//
// Parse runs inside a PreToolUse hook. A panic there is not a crash a user reads and works
// around: it is the guard rendering no decision at all, which the harness takes as "no opinion"
// — a silent allow, and one that applies to every rule at once. The hand-written rows above
// cover the shapes that were reasoned about; this covers the ones that were not.
//
// The second property is that no flattened word may CONTAIN a NUL. Ruling 24 says a word ends at
// its first NUL, because that is where execve ends it, and the flattener assembles words out of
// parts decoded separately — so "ends at" has to hold across the seam between two parts, not just
// inside one. A NUL surviving into Text is the signature of that seam leaking.
//
// Note what this does not pin, because "no panic" reads like more than it is: a flattener that
// returned nothing at all would satisfy both invariants. What the word actually says is pinned
// row by row above, where every expectation states an exact count and exact text.
func FuzzParseNeverPanicsOrKeepsNul(f *testing.F) {
	for _, seed := range []string{
		`git push "--force"`,
		`git push $'\x2d\x2dforce'`,
		`git push $'-f\x00'orce`,
		`$(echo git) push ${x:-y} $((1+1))`,
		`HUSKY=0 SKIP+=$'\x00' env GIT_CONFIG_KEY_0=core.hooksPath git commit -m x`,
		`cat x > ".env" 2>&1 <<<x`,
		"cat <<EOF > .env\nbody\nEOF\n",
		`( git push -f ) && { git commit -n -m x; } | tee \.env`,
		"git \\\n push --force\\",
		"git push \xff --force",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, command string) {
		invocations, err := guardbash.Parse(command)
		if err != nil {
			if invocations != nil {
				t.Fatalf("Parse(%q) returned %v alongside its error", command, invocations)
			}

			return
		}
		for i, invocation := range invocations {
			// EVERY text the types expose, not just the obvious ones. An invariant that
			// skipped a field would be worth exactly as much as the belief that the field
			// cannot reach it — and the point of asserting it here is not to need that
			// belief. An assignment's NAME is a text the rule layer compares too.
			words := append([]guardbash.Word(nil), invocation.Args...)
			for _, redirect := range invocation.Redirects {
				words = append(words, redirect.Target)
			}
			for _, assign := range invocation.Assigns {
				words = append(words, assign.Value, guardbash.Word{Text: assign.Name})
			}
			for _, word := range words {
				if strings.ContainsRune(word.Text, 0) {
					t.Fatalf("Parse(%q) invocation %d: word %q contains a NUL", command, i, word.Text)
				}
			}
		}
	})
}
