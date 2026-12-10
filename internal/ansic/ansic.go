// Package ansic decodes bash ANSI-C quoted strings — the `$'…'` form.
//
// This is the one piece of logic in the Go port that the bash guard never had.
// hooks/guard-bash.sh lists ANSI-C quoting among its accepted limits: it matches the shell's
// TOKENS and deliberately does not interpret the shell, so `git push $'\x2d\x2dforce'` walked
// past the force-push rule. The Go port parses with mvdan.cc/sh, which reports the construct
// precisely — SglQuoted{Dollar:true} — but hands over the value UNDECODED, so `$'\x2d\x2dforce'`
// arrives as the literal nine characters `\x2d\x2dforce`. Without this package the parser has
// merely relabelled the hole; the deny rules still see a harmless argument.
//
// The decoder's governing rule is that it never drops where the shell does not: an escape it
// cannot decode is left exactly as written. That is a security property, not a cosmetic one.
// Dropping characters shortens a token, and a shortened token can only drift towards something
// the deny rules do not recognise — the failure mode across this whole guard is a silent allow.
// So the decoder must produce the word the PROGRAM receives, and must not shorten it beyond
// that. There is exactly one place where the shell does drop, and it is handled: a NUL, below.
//
// Where the digit count is a range, this package follows bash rather than any tidier rule, for
// the same reason. `\u` and `\U` stop at the first non-hex character, so `$'\u2d-force'` really
// does decode to `--force` in a shell and must decode to it here too; demanding all four digits
// would hand the bypass straight back.
//
// A NUL ENDS THE WORD. `git push $'\x2d\x2dforce\x00'` is a working force-push, because every
// argv word crossing into a real program does so as a NUL-terminated C string: execve hands
// `git` the seven bytes `--force` whatever the shell stored. Do not re-derive this from one
// shell's behaviour, because the shells disagree and only execve is the invariant — measured on
// this machine:
//
//	bash 3.2.57  s=$'--force\x00'          ${#s} -> 7    (bash truncates when it builds the word)
//	zsh 5.9      s=$'--force\x00'          ${#s} -> 8    (zsh does NOT truncate)
//	zsh          printf '%s' $'--force\x00TAIL'  -> 2d2d666f726365 00 5441494c   (in-process: NUL kept)
//	zsh          /bin/echo  $'--force\x00TAIL'  -> 2d2d666f726365               (execve: NUL ends it)
//
// So Decode stops at the first NUL — whether it arrives as `\x00`, `\0`, `\400` (0o400 masked to
// eight bits is zero), `\u0000`, `\U00000000`, or as a literal NUL byte — and returns the prefix
// before it. That is the only case in which it discards input rather than decoding or preserving
// it. (Decoding shortens a string as well — `\x2d` is four characters in and one byte out — but
// it loses nothing the program would have received.)
//
// Two constructs are deliberately not decoded, and both are safe to leave written:
//
//   - `\cX`, the control character. The operation is toupper(X) & 0x1f — an AND, not an XOR, and
//     the distinction carries the whole argument: masking to five bits can only land in
//     0x00–0x1F (plus the `\c?` special case, 0x7f, in bash 4/5), which holds no hyphen and no
//     ASCII letter, so `\cX` cannot spell any flag the deny rules match. Re-derive it as an XOR
//     with 0x40 and you get the opposite answer — `\c0` would be 0x70, the letter `p` — so a
//     maintainer checking this argument must check which operator bash uses. It is AND: `\c0` is
//     0x10.
//   - An escape whose value is not a Unicode scalar — a surrogate, or above U+10FFFF. Bash emits
//     an extended UTF-8 encoding of the raw value; nothing in that range is ASCII either, so
//     leaving the escape written is the consistent choice and loses no reachable byte.
//
// Decode is pure and total: it cannot fail and it cannot panic, so a caller never has to decide
// what to do when decoding "goes wrong".
package ansic

import (
	"strings"
	"unicode/utf8"
)

// Decode interprets the escape sequences bash expands inside `$'…'` and returns the argv word a
// program would receive. Input with no backslash and no NUL is returned unchanged.
//
// Recognised: the named escapes `\a \b \e \E \f \n \r \t \v \\ \' \" \?`; `\x` with one or two
// hex digits; `\0`–`\7` with up to three octal digits; `\u` with up to four and `\U` with up to
// eight. Anything else — an unknown letter, an escape with no digits at all, a value outside the
// Unicode scalar range, or a lone backslash at the end of the input — is copied through as
// written.
//
// A NUL, however it is spelled, ends the word: see the package comment for why execve and not
// any one shell is the authority for that. It is the only case in which Decode DISCARDS input —
// decoding an escape shortens the string too, but loses nothing the program would have seen.
//
// `\x` and the octal escapes produce a single eight-bit BYTE, as bash does, so the result is not
// necessarily valid UTF-8; `\u` and `\U` produce the UTF-8 encoding of the scalar. The caller
// compares decoded tokens for equality, which byte strings support fine.
//
// A caller that needs to know whether a NUL ended the word — because the `$'…'` it decoded is
// only one PART of a larger word, and no later part belongs to a word that has ended — wants
// DecodeTruncated instead.
//
// NO PRODUCTION CALLER, deliberately: internal/guardbash's only call site is DecodeTruncated
// (parse.go:291), because every `$'…'` it decodes is one part of a possibly larger word. Decode
// stays as this package's documented simple form — the two-line definition above is also the
// clearest statement of what the truncation flag is FOR — and the test suite and fuzz target
// both exercise it. Keeping it costs one wrapper; deleting it would move that explanation into a
// comment nobody can run.
func Decode(s string) string {
	text, _ := DecodeTruncated(s)

	return text
}

// DecodeTruncated is Decode, and additionally reports whether a NUL ended the word: whether
// input was DISCARDED rather than decoded.
//
// The fact is returned rather than left for the caller to deduce, because it cannot be deduced
// from the string. A shell word is a sequence of PARTS — `$'-f\x00'orce` is two of them — and a
// word that ended inside one part must not pick up the next, or the caller assembles `-force`,
// a word no program ever receives, out of the `-f` that execve really hands over. Decode can
// only truncate the part it is given, so only it knows where the word stopped.
//
// The deduction a caller would otherwise attempt — append a sentinel byte and see whether it
// survives — is both subtle and fragile. Subtle: a value whose own last byte IS the sentinel
// (`$'-fX\x00'`) defeats a suffix test, which silently shortens the word by one character.
// Fragile: it leans on this package never dropping an unrecognised escape, which is true and
// deliberate but is a property of the implementation, not of the signature. A security decoder
// should hand back what it knows.
func DecodeTruncated(s string) (text string, truncated bool) {
	if !strings.ContainsRune(s, '\\') {
		// Nothing to decode, but the NUL rule still applies: a literal NUL byte terminates the
		// word just as an escaped one does.
		if i := strings.IndexByte(s, 0); i >= 0 {
			return s[:i], true
		}

		return s, false
	}

	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); {
		if s[i] != '\\' {
			if s[i] == 0 {
				return b.String(), true
			}
			b.WriteByte(s[i])
			i++
			continue
		}
		n, nul := writeEscape(&b, s[i:])
		if nul {
			// The escape evaluated to NUL. Everything after it is beyond the end of the
			// word the program will see, so stop here and keep what came before.
			return b.String(), true
		}
		if n > 0 {
			i += n
			continue
		}
		// Not an escape this package decodes. Emit the backslash and move on by ONE, so the
		// character it introduced is re-examined as ordinary text on the next pass. That is
		// what keeps `\q` as `\q` and a trailing `\` as `\`.
		b.WriteByte('\\')
		i++
	}

	return b.String(), false
}

// writeEscape decodes the escape at the start of s (which always begins with a backslash),
// appends its value to b and returns the number of input bytes consumed. It returns 0 consumed,
// having written nothing, when s does not begin with an escape this package decodes — the signal
// for DecodeTruncated to leave it as written. It returns nul when the escape evaluates to a NUL
// byte, again having written nothing: that byte is not part of the word and neither is anything
// after it, so DecodeTruncated stops instead of consuming, and reports that it did.
func writeEscape(b *strings.Builder, s string) (consumed int, nul bool) {
	if len(s) < 2 {
		return 0, false
	}

	switch c := s[1]; c {
	case 'a':
		b.WriteByte('\a')
	case 'b':
		b.WriteByte('\b')
	case 'e', 'E':
		b.WriteByte(0x1b)
	case 'f':
		b.WriteByte('\f')
	case 'n':
		b.WriteByte('\n')
	case 'r':
		b.WriteByte('\r')
	case 't':
		b.WriteByte('\t')
	case 'v':
		b.WriteByte('\v')
	case '\\', '\'', '"', '?':
		b.WriteByte(c)

	case 'x':
		v, n := scanDigits(s[2:], 16, 2)
		if n == 0 {
			return 0, false
		}
		// Two hex digits cannot exceed 0xff, so the mask is a no-op here; it is written
		// anyway to say out loud that an \x escape names an eight-bit character.
		if v&0xff == 0 {
			return 0, true
		}
		b.WriteByte(byte(v & 0xff))
		return 2 + n, false

	case '0', '1', '2', '3', '4', '5', '6', '7':
		// The leading digit is part of the value, so the scan starts at s[1] and three digits
		// may run to 0o777. Bash masks that to eight bits; so does the conversion below —
		// which is why `\400` is a NUL and not the byte 0x01.
		v, n := scanDigits(s[1:], 8, 3)
		if v&0xff == 0 {
			return 0, true
		}
		b.WriteByte(byte(v & 0xff))
		return 1 + n, false

	case 'u':
		return writeRuneEscape(b, s, 4)
	case 'U':
		return writeRuneEscape(b, s, 8)

	default:
		return 0, false
	}
	return 2, false
}

// writeRuneEscape handles \u and \U, which differ only in how many hex digits they may take.
func writeRuneEscape(b *strings.Builder, s string, maxDigits int) (consumed int, nul bool) {
	v, n := scanDigits(s[2:], 16, maxDigits)
	if n == 0 {
		return 0, false
	}
	if v == 0 {
		return 0, true
	}

	// Eight hex digits run to 0xffffffff, which does not fit a rune, so the range is checked
	// BEFORE the conversion rather than left to ValidRune after a silent truncation.
	//
	// The `v < 0` half cannot trip: scanDigits only accumulates upwards. It is here because
	// gosec's G115 does not accept a one-sided bound as proof that the conversion is in range
	// — deleting it was tried, and `golangci-lint run` failed with G115 on the line below.
	if v < 0 || v > utf8.MaxRune {
		return 0, false
	}
	r := rune(v)
	if !utf8.ValidRune(r) {
		// A surrogate: in range, but not a scalar. Left as written; see the package comment.
		return 0, false
	}
	b.WriteRune(r)
	return 2 + n, false
}

// scanDigits reads up to maxDigits leading digits of the given base from s, returning their
// value and how many it consumed. A count of zero means s did not start with a digit at all,
// which for \x, \u and \U is an incomplete escape.
func scanDigits(s string, base, maxDigits int) (value, count int) {
	for count < maxDigits && count < len(s) {
		d := digitValue(s[count])
		if d < 0 || d >= base {
			break
		}
		value = value*base + d
		count++
	}
	return value, count
}

// digitValue returns the value of c as a hexadecimal digit — the widest digit set this package
// needs — or -1 if c is not one. scanDigits is what narrows it to the requested base.
func digitValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	default:
		return -1
	}
}
