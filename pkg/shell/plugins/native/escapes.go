package native

import (
	"strings"
)

// escapeMode selects which of bash's three backslash-escape dialects
// expandEscapes follows.
type escapeMode int

const (
	// escFormat is a printf format string: \NNN is octal (one to three
	// digits), \" \' and \? are the plain characters, and \c is literal.
	escFormat escapeMode = iota
	// escArg is a printf %b argument: octal is \0NNN or \NNN, and \c ends
	// all output.
	escArg
	// escEcho is echo -e: like escArg, but octal needs the leading zero.
	escEcho
)

// expandEscapes expands the backslash escapes in s the way bash does in the
// given mode, and reports whether \c asked to stop all output. An unknown
// escape, or one without its digits, is kept as written.
func expandEscapes(s string, mode escapeMode) (string, bool) {
	if !strings.Contains(s, `\`) {
		return s, false
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		e := s[i]
		switch e {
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
		case '\\':
			b.WriteByte('\\')
		case '"', '\'', '?':
			if mode != escFormat {
				b.WriteByte('\\')
			}
			b.WriteByte(e)
		case 'c':
			if mode != escFormat {
				return b.String(), true
			}
			b.WriteString(`\c`)
		case 'x', 'u', 'U':
			width := 2
			switch e {
			case 'u':
				width = 4
			case 'U':
				width = 8
			}
			n, v := leadingDigits(s[i+1:], 16, width)
			if n == 0 {
				b.WriteByte('\\')
				b.WriteByte(e)
				continue
			}
			if e == 'x' {
				b.WriteByte(byte(v))
			} else {
				b.WriteRune(rune(v)) // invalid code points become U+FFFD
			}
			i += n
		case '0', '1', '2', '3', '4', '5', '6', '7':
			start := i // escFormat: \NNN, the first digit included
			if mode != escFormat {
				if e != '0' {
					if mode == escEcho { // echo -e has no \NNN
						b.WriteByte('\\')
						b.WriteByte(e)
						continue
					}
				} else {
					start = i + 1 // \0NNN: up to three digits after the 0
				}
			}
			n, v := leadingDigits(s[start:], 8, 3)
			b.WriteByte(byte(v))
			i = start + n - 1
		default:
			b.WriteByte('\\')
			b.WriteByte(e)
		}
	}
	return b.String(), false
}

// leadingDigits parses up to max digits of the given base at the start of s,
// returning how many it used and their value.
func leadingDigits(s string, base, max int) (int, uint32) {
	var v uint32
	n := 0
	for n < len(s) && n < max {
		d, ok := digitValue(s[n])
		if !ok || d >= base {
			break
		}
		v = v*uint32(base) + uint32(d)
		n++
	}
	return n, v
}

func digitValue(c byte) (int, bool) {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), true
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10, true
	}
	return 0, false
}
