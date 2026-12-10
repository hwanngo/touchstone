package guardbash

import (
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/hwanngo/touchstone/internal/ansic"
)

// Word is one argv word of one command, flattened to the text a program would receive.
//
// Text is that flattened literal value, with quotes and escapes resolved and with anything the
// source cannot tell us left out. Quoted records that quoting or escaping was involved anywhere
// in the word — a property of the WHOLE word, not of a part, so `--f""orce` is quoted and
// `--force` is not. Unknowable marks a word that contains a substitution or expansion whose
// runtime value cannot be known: a command substitution, a parameter expansion, arithmetic, a
// process substitution.
//
// Quoted and Unknowable are RECORDED but not acted on in phase 1. They exist because the two
// of them explain most of the decision differences between this port and hooks/guard-bash.sh,
// and the triage of those differences reads them. Recording one wrongly plants a bug for the
// phase that does act on them, so they are computed as carefully as Text.
type Word struct {
	Text       string
	Quoted     bool
	Unknowable bool
}

// Redirect is one redirection of one statement: the operator as written (minus any file
// descriptor number, which belongs to the plumbing and not to the decision) and the word it
// points at.
//
// Op keeps every operator distinct — `>`, `>>`, `>|`, `<>`, `&>`, `&>>`, `>&`, `<`, `<&`, `<<`,
// `<<-`, `<<<` — because a rule has to tell a write from a read, and the bash guard needed a
// hand-written normalizer (strip a leading `&`, then leading fd digits) to get the same answer.
type Redirect struct {
	Op     string
	Target Word
}

// Assign is one variable assignment made in front of a command: `HUSKY=0 git commit -m x`
// assigns HUSKY for the duration of that git command.
//
// It is reported SEPARATELY from Args because it is not argv — git never sees it — and it is
// reported AT ALL because a deny rule reads it. Four env vars disable git hooks as surely as
// `--no-verify` does (`HUSKY=0`, `HUSKY_SKIP_HOOKS`, `SKIP`, `PRE_COMMIT_ALLOW_NO_CONFIG`), and
// `GIT_CONFIG_KEY_n=core.hooksPath` is the `-c core.hooksPath=` bypass spelled through the
// environment. Name and Value are both needed, not merely the presence of an assignment:
// hooks/guard-bash.sh denies `GIT_CONFIG_KEY_0=core.hooksPath` and allows
// `GIT_CONFIG_KEY_0=user.name`, which only the value tells apart.
//
// THIS IS ONE OF THE TWO SHAPES THAT BYPASS, so a rule must read Args as well. Put a wrapper in
// front and the assignment stops being an assignment: in `env HUSKY=0 git commit -m x` the
// command word is `env` and `HUSKY=0` is an ordinary argv WORD, because `env` is the program
// that sets it. The AST is right about that, and the bash guard denies that command too
// (measured), so a rule that scans Assigns alone catches only half of the bypass.
//
// Append distinguishes `HUSKY+=0` from `HUSKY=0`, which Name and Value cannot. It is recorded
// because it is a DECISION, not decoration: the bash guard's env-bypass arm matches neither
// `HUSKY=0` nor `HUSKY=*` against the append form, so `HUSKY+=0 git commit -m x` and
// `SKIP+=lint git commit -m x` are both allowed there (measured). A rule built on
// `Name + "=" + Value` would deny them instead — the safe direction, but a divergence this type
// would otherwise be making on the rule's behalf.
//
// DO NOT READ THAT AS "SKIP APPENDS", which this comment used to say and which is measurably
// wrong. The bash guard's GIT_CONFIG_KEY_n arm is the glob `GIT_CONFIG_KEY_[0-9]*=*`, whose `*`
// swallows the `+`, so `GIT_CONFIG_KEY_0+=core.hooksPath git commit -m x` DENIES there
// (measured) while `HUSKY+=0` allows. A rule that dropped every append would lose that deny.
// Append exists so a rule can RE-SPELL the word the bash guard matched — `Name + "+=" + Value`
// when it is set, `Name + "=" + Value` when it is not — and run one matcher over it, rather than
// case-analysing the append form per variable. See applyAssign and assignToken in rules_git.go,
// which is also what keeps the Assigns path and the `env NAME=value` Args path from drifting.
type Assign struct {
	Name   string
	Value  Word
	Append bool
}

// Invocation is one command the shell would run: its argv words, the assignments made in front
// of it, and the redirections of the statement that carries it.
//
// Args excludes leading variable assignments (`HUSKY=0 git commit …` is argv `git commit …`), so
// Args[0] is the command word. It can be EMPTY while Redirects is not: `> .env` truncates the
// file with no command word at all, and losing that statement would be a silent allow.
//
// Redirects always comes from the statement, never from Args — the AST separates the two, which
// is precisely what replaces the bash guard's positional scan over tokens.
type Invocation struct {
	Args      []Word
	Assigns   []Assign
	Redirects []Redirect
}

// Parse turns a Bash command string into the invocations a deny rule can read.
//
// This replaces the awk tokenizer of hooks/guard-bash.sh with a walk over a real shell AST, and
// the point of the change is the class of bug the tokenizer kept producing: it had to decide by
// hand where one command ended and the next began, which quotes were open, which `&` was a
// separator and which half of a `2>&1`, and which `<<` was a heredoc rather than a left shift.
// Every one of those decisions was a place a crafted — or merely ordinary — command could hide a
// policy violation from the rule that was written to catch it. syntax.Walk reaches every command
// inside pipelines, lists, subshells, brace groups, case arms, loop bodies, background commands,
// command substitutions and process substitutions, so this package writes NO segmenter.
//
// A parse error yields an error and NO invocations. Task 10 turns that into a systemMessage and
// an allow: the guard that cannot read a command says so rather than guessing, and partial
// results would mean deciding on text the shell would never have run.
//
// Invocations come back in source order (the Walk is depth-first and pre-order), and a command
// substitution's body follows the word that contains it.
func Parse(command string) ([]Invocation, error) {
	// A LITERAL NUL BYTE ENDS A WORD, so it becomes a WORD SEPARATOR here.
	//
	// Ruling 24 says a word ends at its first NUL, because that is where execve ends it, and
	// mvdan.cc/sh does not help: it silently DROPS a literal NUL rather than ending anything at
	// it, which would glue `--force` to whatever followed and hide the flag from the rule.
	//
	// Not a truncation, because the TAIL may hold the violation and whether it runs is a
	// property of the host executor rather than of this repo: `echo hi\x00; git push --force`
	// truncates to `echo hi` and the force-push is never analysed. The differential replay
	// cannot referee any of this — a NUL survives a JSON payload but not the bash harness's
	// shell variables — so it has to be right by construction, and the honest accounting is
	// that a space moves the decision in BOTH directions, not just the safe one:
	//
	//   - A separator-adjacent NUL GAINS a denial. `echo hi\x00; git push --force` is analysed
	//     whole here; a truncation would have stopped at `echo hi`.
	//   - An IN-TOKEN NUL LOSES one, against the bash baseline: the bash guard's own pipeline
	//     deletes the NUL and so REJOINS the halves of a split token, where a space does not.
	//     Measured on the live hook with real-NUL payloads — bash denies all three, this
	//     reading allows all three:
	//
	//	git push --fo\x00rce origin main   bash deny;  here `--fo` `rce`
	//	git commit --no-ve\x00rify -m x    bash deny;  here `--no-ve` `rify`
	//	cat > .e\x00nv                     bash deny;  here `.e` `nv`
	//
	// The split reading is nevertheless the faithful one, and that is the reason to keep it
	// rather than a consolation: execve hands the program only the bytes BEFORE the NUL, so
	// what git receives really is `--fo`, which is not `--force` and which git's own
	// parse-options rejects as ambiguous (`--force`, `--force-with-lease`,
	// `--force-if-includes`, `--follow-tags`). The bash guard denies a command that cannot
	// force-push; this one allows a command that cannot either. Do not read the gain above as a
	// general property: it is specific to a NUL beside a separator.
	//
	// A space and not a newline, which is the other obvious separator, because a newline ends a
	// STATEMENT and so cannot stand wherever a statement cannot end. Measured on v3.15.0, a NUL
	// in front of an ordinary separator then stops the command parsing at all — and a parse
	// error allows, losing the part BEFORE the NUL as well:
	//
	//	git push --force\x00; echo hi   ->  "2:1: `;` can only immediately follow a statement"
	//	git push --force\x00&& echo hi  ->  "2:1: `&&` can only immediately follow a statement"
	//	git push --force\x00| cat       ->  "2:1: `|` can only immediately follow a statement"
	//
	// A space is only a WORD terminator, so each of those parses, keeps its own separator, and
	// denies. Its one weakness is the mirror of the newline's strength: a tail that begins a new
	// command with no separator of its own (`echo hi\x00git push --force`) becomes argv of the
	// first command instead of a second command. No host runs a force-push there — one that
	// ends the string at the NUL runs `echo hi`, one that strips NULs runs `echo higit …` — so
	// the shape where the space reads less is a shape where nothing dangerous executes.
	command = strings.ReplaceAll(command, "\x00", " ")

	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return nil, fmt.Errorf("parse bash command: %w", err)
	}

	var invocations []Invocation
	syntax.Walk(file, func(node syntax.Node) bool {
		stmt, isStmt := node.(*syntax.Stmt)
		if !isStmt {
			return true
		}
		if invocation, ok := invocationOf(stmt); ok {
			invocations = append(invocations, invocation)
		}

		return true
	})

	return invocations, nil
}

// invocationOf collects one statement's argv words, leading assignments and redirections, and
// reports whether the statement carries anything a rule could act on.
//
// A statement whose command is a compound (a pipeline, a list, a subshell, an `if`) contributes
// no words of its own — Walk visits the commands inside it separately — but it may still carry
// REDIRECTIONS, which belong to the compound rather than to any one command in it: `( git push )
// > .env` writes the file. Such a statement is kept, with no args and its redirects, so the
// write is not lost.
//
// A statement with neither words nor redirects is dropped, and that includes a statement that is
// ONLY assignments (`x=$(git push -f)`): nothing is run, so there is no invocation to judge, and
// no rule can act on it — the env-bypass deny needs a git subcommand to fire, so
// `HUSKY_SKIP_HOOKS=1` with no command is allowed by hooks/guard-bash.sh too. What such a
// statement ASSIGNS is still walked, so the force-push inside that substitution is not lost.
//
// `export HUSKY=0` is a *syntax.DeclClause rather than a CallExpr and so contributes nothing
// here. That is parity, not an oversight: the bash guard breaks out of its own scan at `export`
// and allows the segment.
func invocationOf(stmt *syntax.Stmt) (Invocation, bool) {
	var invocation Invocation

	if call, isCall := stmt.Cmd.(*syntax.CallExpr); isCall {
		for _, arg := range call.Args {
			invocation.Args = append(invocation.Args, flattenWord(arg))
		}
		for _, assign := range call.Assigns {
			if assign.Name == nil {
				// Not reachable through a leading `NAME=value`, but a nil dereference
				// inside a hook is not a crash anyone reads: it is the guard rendering no
				// decision, which the harness takes as allow — for every rule at once.
				continue
			}
			// An array assignment (`x=(a b)`) has no Value word; flattenWord renders a nil
			// word as the empty one, which is what it is worth to a rule reading the value.
			invocation.Assigns = append(invocation.Assigns, Assign{
				Name:   assign.Name.Value,
				Value:  flattenWord(assign.Value),
				Append: assign.Append,
			})
		}
	}

	for _, redirect := range stmt.Redirs {
		invocation.Redirects = append(invocation.Redirects, Redirect{
			Op:     redirect.Op.String(),
			Target: flattenWord(redirect.Word),
		})
	}

	if len(invocation.Args) == 0 && len(invocation.Redirects) == 0 {
		return Invocation{}, false
	}

	return invocation, true
}

// flattenWord renders one AST word as the single argv word a program would receive.
func flattenWord(word *syntax.Word) Word {
	var (
		flat Word
		text strings.Builder
	)
	if word == nil {
		return flat
	}
	flattenParts(word.Parts, &text, &flat)
	flat.Text = text.String()

	return flat
}

// flattenParts appends the literal text of each part to text and records the word's flags in
// flat. It reports whether a NUL ended the word, in which case no later part belongs to it.
//
// A word is a sequence of parts, and `--f""orce` is three of them — which is the whole reason
// the token-matching guard could not see the flag. The parts that carry literal text are
// concatenated: a *syntax.Lit with its backslash escapes resolved, a *syntax.SglQuoted verbatim
// (a backslash inside `'…'` is an ordinary character in every shell), and the contents of a
// *syntax.DblQuoted flattened by these same rules. A `$'…'` — SglQuoted with Dollar set — goes
// through ansic.DecodeTruncated, which is the only way `$'\x2d\x2dforce'` becomes the flag it is.
//
// Ruling 24 lives in that one branch: a NUL ends the whole WORD, not just the part it sits in,
// because execve hands `git` the two bytes `-f` out of `$'-f\x00'orce` whatever the shell stored.
// So a truncated part stops the loop and the remaining parts are dropped — concatenating them
// would assemble `-force`, a word no program ever receives, and the force-push rule would be
// reading text that does not exist.
//
// EVERY OTHER PART CONTRIBUTES NO TEXT AND SETS Unknowable. That covers command substitution
// (both the `$(…)` and the backquoted form), parameter expansion (`$HOME`, `${HOME}`,
// `${x:-y}`), arithmetic expansion (`$((…))`), process substitution (`<(…)`), extended globs —
// and any node type a future version of the parser introduces. They are all the same fact: the
// text does not say what the word will be. Contributing nothing makes the word shorter, which
// rejoins the literal text around it (`--for${x}ce` flattens to `--force`) and can therefore
// only ever ADD a denial, never hide one; the flag is what lets a later phase tell such a word
// from a plain one.
func flattenParts(parts []syntax.WordPart, text *strings.Builder, flat *Word) (ended bool) {
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.Lit:
			unescapeLit(p.Value, text, flat)
		case *syntax.SglQuoted:
			flat.Quoted = true
			if !p.Dollar {
				text.WriteString(p.Value)

				continue
			}
			decoded, truncated := ansic.DecodeTruncated(p.Value)
			text.WriteString(decoded)
			if truncated {
				return true
			}
		case *syntax.DblQuoted:
			flat.Quoted = true
			if flattenParts(p.Parts, text, flat) {
				return true
			}
		default:
			flat.Unknowable = true
		}
	}

	return false
}

// unescapeLit appends s to text with backslash escapes resolved, and marks the word Quoted if
// there was one.
//
// mvdan.cc/sh hands over a literal with its escapes STILL IN IT: `--f\orce` arrives as eight
// characters. Leaving them there is a silent allow — `git push --f\orce` is a force-push and
// `cat > \.env` is a write to a secret file, and hooks/guard-bash.sh denies both (its scanner
// drops the backslash and keeps the escaped character, and the existing bash suite carries
// `git commit --n\o-verify -m x` and `\git push --force origin main` as deny rows).
//
// So the backslash goes and the next byte stays, inside double quotes as well as outside. Real
// bash is narrower inside `"…"` — there a backslash only escapes `$`, a backtick, `"`, `\` and a
// newline — but the bash guard is not, and this port exists to make the same decisions as that
// file rather than better ones. The difference only ever over-approximates a word towards a flag
// that does not reach the program, which adds a denial instead of hiding one.
//
// A trailing backslash contributes nothing at all, which is the bash guard's answer too. No NUL
// check is needed: Parse turned every literal NUL into a statement separator before parsing, and
// the parser drops any that somehow remains, so a literal cannot carry one.
func unescapeLit(s string, text *strings.Builder, flat *Word) {
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			text.WriteByte(s[i])

			continue
		}
		flat.Quoted = true
		// Step over the backslash. The byte after it, if any, is literal text; a multi-byte
		// character survives because its continuation bytes are never a backslash and so pass
		// through the branch above on later turns of the loop.
		i++
		if i < len(s) {
			text.WriteByte(s[i])
		}
	}
}
