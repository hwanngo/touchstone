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
// The decoder's governing rule is that an escape it cannot decode is left exactly as written,
// never dropped. That is a security property, not a cosmetic one. Dropping characters shortens a
// token, and a shortened token can only drift towards something the deny rules do not recognise
// — the failure mode across this whole guard is a silent allow, so the decoder must never make a
// token smaller than the shell would have.
//
// Where the digit count is a range, this package follows bash rather than any tidier rule, for
// the same reason. `\u` and `\U` stop at the first non-hex character, so `$'\u2d-force'` really
// does decode to `--force` in a shell and must decode to it here too; demanding all four digits
// would hand the bypass straight back.
//
// Two constructs are deliberately not decoded, and both are safe to leave written:
//
//   - `\cX`, the control character. toupper(X)^0x40 lands in 0x00–0x1F or 0x7F, so `\cX` can
//     never produce a hyphen or an ASCII letter and therefore cannot spell any flag the deny
//     rules look for.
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

// Decode interprets the escape sequences bash expands inside `$'…'` and returns the resulting
// string. Input that contains no backslash is returned unchanged.
//
// Recognised: the named escapes `\a \b \e \E \f \n \r \t \v \\ \' \" \?`; `\x` with one or two
// hex digits; `\0`–`\7` with up to three octal digits; `\u` with up to four and `\U` with up to
// eight. Anything else — an unknown letter, an escape with no digits at all, a value outside the
// Unicode scalar range, or a lone backslash at the end of the input — is copied through as
// written.
//
// `\x` and the octal escapes produce a single eight-bit BYTE, as bash does, so the result is not
// necessarily valid UTF-8; `\u` and `\U` produce the UTF-8 encoding of the scalar. The caller
// compares decoded tokens for equality, which byte strings support fine.
func Decode(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			i++
			continue
		}
		if n := writeEscape(&b, s[i:]); n > 0 {
			i += n
			continue
		}
		// Not an escape this package decodes. Emit the backslash and move on by ONE, so the
		// character it introduced is re-examined as ordinary text on the next pass. That is
		// what keeps `\q` as `\q` and a trailing `\` as `\`.
		b.WriteByte('\\')
		i++
	}
	return b.String()
}

// writeEscape decodes the escape at the start of s (which always begins with a backslash),
// appends its value to b and returns the number of input bytes consumed. It returns 0, having
// written nothing, when s does not begin with an escape this package decodes — the signal for
// Decode to leave it as written.
func writeEscape(b *strings.Builder, s string) int {
	if len(s) < 2 {
		return 0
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
			return 0
		}
		// Two hex digits cannot exceed 0xff, so the mask is a no-op here; it is written
		// anyway to say out loud that an \x escape names an eight-bit character.
		b.WriteByte(byte(v & 0xff))
		return 2 + n

	case '0', '1', '2', '3', '4', '5', '6', '7':
		// The leading digit is part of the value, so the scan starts at s[1] and three digits
		// may run to 0o777. Bash masks that to eight bits; so does the conversion below.
		v, n := scanDigits(s[1:], 8, 3)
		b.WriteByte(byte(v & 0xff))
		return 1 + n

	case 'u':
		return writeRuneEscape(b, s, 4)
	case 'U':
		return writeRuneEscape(b, s, 8)

	default:
		return 0
	}
	return 2
}

// writeRuneEscape handles \u and \U, which differ only in how many hex digits they may take.
func writeRuneEscape(b *strings.Builder, s string, maxDigits int) int {
	v, n := scanDigits(s[2:], 16, maxDigits)
	if n == 0 {
		return 0
	}

	// Eight hex digits run to 0xffffffff, which does not fit a rune, so the range is checked
	// BEFORE the conversion rather than left to ValidRune after a silent truncation. The lower
	// bound cannot trip — scanDigits only ever accumulates upwards — but stating both ends is
	// what makes the conversion provably in range to a reader and to gosec alike.
	if v < 0 || v > utf8.MaxRune {
		return 0
	}
	r := rune(v)
	if !utf8.ValidRune(r) {
		// A surrogate: in range, but not a scalar. Left as written; see the package comment.
		return 0
	}
	b.WriteRune(r)
	return 2 + n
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
