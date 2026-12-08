package lexer

import (
	"strings"

	"github.com/gdey/goctave/token"
)

// scanNumber scans a numeric literal: decimal with optional fraction and
// exponent (e, E, d or D), hexadecimal (0x), binary (0b), each with an
// optional imaginary suffix (i, j, I or J).
func (l *Lexer) scanNumber() token.Token {
	i := l.off
	c := l.src[i]
	if c == '0' && (l.at(i+1) == 'x' || l.at(i+1) == 'X') && isHexDigit(l.at(i+2)) {
		i += 2
		for isHexDigit(l.at(i)) || (l.at(i) == '_' && isHexDigit(l.at(i+1))) {
			i++
		}
		return l.emit(token.Number, l.intSuffix(i))
	}
	if c == '0' && (l.at(i+1) == 'b' || l.at(i+1) == 'B') && (l.at(i+2) == '0' || l.at(i+2) == '1') {
		i += 2
		for l.at(i) == '0' || l.at(i) == '1' || (l.at(i) == '_' && (l.at(i+1) == '0' || l.at(i+1) == '1')) {
			i++
		}
		return l.emit(token.Number, l.intSuffix(i))
	}
	// Digits may be grouped with underscores: 1_000.
	for isDigit(l.at(i)) || (i > l.off && l.at(i) == '_' && isDigit(l.at(i+1))) {
		i++
	}
	if l.at(i) == '.' && l.dotBelongsToNumber(i) {
		i++
		for isDigit(l.at(i)) {
			i++
		}
	}
	if e := l.at(i); e == 'e' || e == 'E' || e == 'd' || e == 'D' {
		j := i + 1
		if s := l.at(j); s == '+' || s == '-' {
			j++
		}
		if isDigit(l.at(j)) {
			for isDigit(l.at(j)) {
				j++
			}
			i = j
		}
	}
	if s := l.at(i); (s == 'i' || s == 'j' || s == 'I' || s == 'J') && !isIdentChar(l.at(i+1)) {
		i++
	}
	return l.emit(token.Number, i)
}

// dotBelongsToNumber decides whether the "." at i, which follows the
// integer digits of a number, is its decimal point. It is not when it
// starts an element-wise operator (1.*x, 1./x, 1.^x, 1.') or a
// continuation (1...).
func (l *Lexer) dotBelongsToNumber(i int) bool {
	switch l.at(i + 1) {
	case '*', '/', '\\', '^', '\'':
		return false
	case '.':
		return l.at(i+2) != '.'
	}
	return true
}

// intSuffix consumes an integer-class suffix (u8, s16, ...) after a hex or
// binary literal and returns the new end offset.
func (l *Lexer) intSuffix(i int) int {
	if c := l.at(i); c == 'u' || c == 's' {
		for _, w := range [...]string{"8", "16", "32", "64"} {
			if strings.HasPrefix(l.src[i+1:], w) && !isIdentChar(l.at(i+1+len(w))) {
				return i + 1 + len(w)
			}
		}
	}
	return i
}

// scanSQString scans a single-quoted string, in which the only special
// sequence is a doubled quote standing for one quote character.
func (l *Lexer) scanSQString() token.Token {
	end, val, ok := scanSQ(l.src, l.off)
	t := l.emit(token.String, end)
	t.Value = val
	if !ok {
		l.errorf(t.Span, "unterminated character string constant")
	}
	return t
}

// scanSQ scans the single-quoted string starting at i and returns the
// offset after it, its decoded value and whether it was terminated.
func scanSQ(src string, i int) (end int, val string, ok bool) {
	start := i + 1
	j := start
	simple := true
	for j < len(src) {
		c := src[j]
		if c == '\'' {
			if j+1 < len(src) && src[j+1] == '\'' {
				simple = false
				j += 2
				continue
			}
			val = src[start:j]
			if !simple {
				val = strings.ReplaceAll(val, "''", "'")
			}
			return j + 1, val, true
		}
		if isNewline(c) {
			break
		}
		j++
	}
	val = src[start:j]
	if !simple {
		val = strings.ReplaceAll(val, "''", "'")
	}
	return j, val, false
}

// scanDQString scans a double-quoted string with backslash escapes.
func (l *Lexer) scanDQString() token.Token {
	end, val, ok := scanDQ(l.src, l.off)
	t := l.emit(token.String, end)
	t.Value = val
	if !ok {
		l.errorf(t.Span, "unterminated character string constant")
	}
	return t
}

// scanDQ scans the double-quoted string starting at i and returns the
// offset after it, its decoded value and whether it was terminated.
func scanDQ(src string, i int) (end int, val string, ok bool) {
	j := i + 1
	// Fast path: no escapes.
	for j < len(src) && src[j] != '"' && src[j] != '\\' && !isNewline(src[j]) {
		j++
	}
	if j < len(src) && src[j] == '"' && (j+1 >= len(src) || src[j+1] != '"') {
		return j + 1, src[i+1 : j], true
	}
	var b strings.Builder
	b.WriteString(src[i+1 : j])
	for j < len(src) {
		c := src[j]
		switch {
		case c == '"':
			if j+1 < len(src) && src[j+1] == '"' {
				b.WriteByte('"')
				j += 2
				continue
			}
			return j + 1, b.String(), true
		case isNewline(c):
			return j, b.String(), false
		case c == '\\':
			j++
			if j >= len(src) {
				return j, b.String(), false
			}
			e := src[j]
			switch e {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'a':
				b.WriteByte('\a')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'v':
				b.WriteByte('\v')
			case '0', '1', '2', '3', '4', '5', '6', '7':
				v := 0
				n := 0
				for n < 3 && j < len(src) && src[j] >= '0' && src[j] <= '7' {
					v = v*8 + int(src[j]-'0')
					j++
					n++
				}
				b.WriteByte(byte(v))
				continue
			case 'x':
				v := 0
				n := 0
				k := j + 1
				for n < 2 && k < len(src) && isHexDigit(src[k]) {
					v = v*16 + hexVal(src[k])
					k++
					n++
				}
				if n == 0 {
					b.WriteByte('x')
				} else {
					b.WriteByte(byte(v))
					j = k
					continue
				}
			case '\n':
				// Backslash-newline continues the string on the next line.
			case '\r':
				if j+1 < len(src) && src[j+1] == '\n' {
					j++
				}
			default:
				// \\, \", \' and unknown escapes yield the character itself.
				b.WriteByte(e)
			}
			j++
		default:
			b.WriteByte(c)
			j++
		}
	}
	return j, b.String(), false
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return int(c-'A') + 10
}

// blockMarker reports whether the comment character at i is followed by
// brace ('{' or '}') and then only blanks up to the end of the line.
func (l *Lexer) blockMarker(i int, brace byte) bool {
	return l.at(i+1) == brace && l.blankToEOL(i+2)
}

// scanBlockComment scans a block comment whose opening marker is at l.off.
// The token ends after the matching closing marker (the newline after it
// is not included). Block comments nest.
func (l *Lexer) scanBlockComment() token.Token {
	depth := 1
	i := l.lineEnd(l.off)
	for depth > 0 {
		if i >= len(l.src) {
			t := l.emit(token.BlockComment, i)
			l.errorf(token.Span{Start: t.Span.Start, End: t.Span.Start}, "unterminated block comment")
			return t
		}
		i += l.newlineLen(i)
		j := i
		for j < len(l.src) && isSpace(l.src[j]) {
			j++
		}
		if c := l.at(j); j < len(l.src) && (c == '%' || c == '#') {
			if l.blockMarker(j, '{') {
				depth++
			} else if l.blockMarker(j, '}') {
				depth--
			}
		}
		i = l.lineEnd(j)
	}
	return l.emit(token.BlockComment, i)
}
