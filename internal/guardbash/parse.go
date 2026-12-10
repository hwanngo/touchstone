package guardbash

import (
	"fmt"
	"strings"

	"github.com/hwanngo/touchstone/internal/ansic"
	"mvdan.cc/sh/v3/syntax"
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

// Invocation is one command the shell would run: its argv words and the redirections of the
// statement that carries it.
//
// Args excludes leading variable assignments (`HUSKY=0 git commit …` is argv `git commit …`), so
// Args[0] is the command word. It can be EMPTY while Redirects is not: `> .env` truncates the
// file with no command word at all, and losing that statement would be a silent allow.
//
// Redirects always comes from the statement, never from Args — the AST separates the two, which
// is precisely what replaces the bash guard's positional scan over tokens.
type Invocation struct {
	Args      []Word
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
	// THE COMMAND ENDS AT THE FIRST NUL. The command string reaches the shell as one argv word
	// of `bash -c`, and argv words cross execve as NUL-terminated C strings, so no shell ever
	// sees the tail. Truncating here is also the only defence against a hole in the parser's
	// own habits: mvdan.cc/sh silently DROPS a literal NUL byte rather than ending the word at
	// it, which would glue `--force` to whatever followed and hide the flag from the rule.
	if i := strings.IndexByte(command, 0); i >= 0 {
		command = command[:i]
	}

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

// invocationOf collects one statement's argv words and redirections, and reports whether the
// statement carries anything a rule could act on.
//
// A statement whose command is a compound (a pipeline, a list, a subshell, an `if`) contributes
// no words of its own — Walk visits the commands inside it separately — but it may still carry
// REDIRECTIONS, which belong to the compound rather than to any one command in it: `( git push )
// > .env` writes the file. Such a statement is kept, with no args and its redirects, so the
// write is not lost. A statement with neither words nor redirects (the pipeline itself, a bare
// assignment) is dropped, because an empty invocation is noise every rule would have to skip.
func invocationOf(stmt *syntax.Stmt) (Invocation, bool) {
	var invocation Invocation

	// Assigns is deliberately not read: `HUSKY=0 git commit -m x` is argv `git commit -m x`,
	// and the bash guard had to walk past leading assignments by hand to get there.
	if call, isCall := stmt.Cmd.(*syntax.CallExpr); isCall {
		for _, arg := range call.Args {
			invocation.Args = append(invocation.Args, flattenWord(arg))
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
// through ansic.Decode, which is the only way `$'\x2d\x2dforce'` becomes the flag it is.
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
			decoded, nul := decodeANSIC(p.Value)
			text.WriteString(decoded)
			if nul {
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
// check is needed: Parse ended the command at the first NUL, and the parser drops any that
// somehow remains, so a literal cannot carry one.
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

// decodeANSIC decodes one `$'…'` body and reports whether a NUL ended it.
//
// Ruling 24: a NUL ends the whole WORD, not just the part it appears in. ansic.Decode truncates
// its own string at the first NUL — that is the right answer for a part, because execve hands
// `git` the seven bytes `--force` out of `$'--force\x00'` whatever the shell stored — but it can
// only truncate what it is handed. `$'-f\x00'orce` is TWO parts, and concatenating their decoded
// values yields `-force`, a word no program receives, while the force-push rule needs to see the
// `-f` that git actually gets.
//
// Decode returns no flag saying it truncated, so one is derived: a sentinel byte is appended to
// the input, and the two decodes are compared BY LENGTH. A decode that ran to the end gains the
// sentinel and so gains at least one byte; a decode that stopped at a NUL gains nothing, because
// the sentinel sits beyond the NUL and is thrown away with everything else there.
//
// Length, not a suffix test: `$'-fX\x00'` decodes to `-fX` whether or not a sentinel `X` was
// appended, so a decoder that looked for a trailing `X` would read that word's own last
// character as its sentinel, strip it, and report that the word had not ended.
//
// `X` is the sentinel because Decode cannot absorb it into an escape — it is neither a hex digit
// nor an octal digit nor one of the named escape letters, and Decode copies through as written
// anything it does not recognise. A digit would be wrong here: appending `2` to `\x2` yields
// `\x22`, one byte decoded out of both, which is exactly the false "it ended" this test avoids.
func decodeANSIC(value string) (text string, ended bool) {
	const sentinel = "X"

	text = ansic.Decode(value)

	return text, len(ansic.Decode(value+sentinel)) == len(text)
}
