package lexer

import (
	"strings"

	"github.com/gdey/goctave/token"
)

// IsCommandSyntax reports whether the text of src starting at offset
// after, the first byte following an identifier at the start of a
// statement, makes the statement a command-syntax statement such as
// "hold on" (assuming the identifier is not a variable).
//
// The identifier must be followed by whitespace, and what comes next must
// not be "=", "(" or a binary operator that is itself followed by
// whitespace: "a -1" is a command, "a - 1" and "a = 1" are not.
func IsCommandSyntax(src []byte, after int) bool {
	if after < 0 || after >= len(src) {
		return false
	}
	end := after
	for end < len(src) && !isNewline(src[end]) {
		end++
	}
	return isCommandSyntax(string(src[after:end]), 0)
}

func isCommandSyntax(src string, i int) bool {
	at := func(k int) byte {
		if k < len(src) {
			return src[k]
		}
		return 0
	}
	if !isSpace(at(i)) {
		return false
	}
	for i < len(src) && isSpace(src[i]) {
		i++
	}
	if i >= len(src) {
		return false
	}
	c := src[i]
	// spaceAfter reports whether the operator ending just before k is
	// followed by whitespace, a line end or a continuation.
	spaceAfter := func(k int) bool {
		n := at(k)
		return k >= len(src) || isSpace(n) || isNewline(n) ||
			(n == '.' && at(k+1) == '.' && at(k+2) == '.')
	}
	switch c {
	case '\n', '\r', ';', ',', '%', '#', '(':
		return false
	case '=':
		if at(i+1) == '=' {
			return !spaceAfter(i + 2)
		}
		return false
	case '+', '-':
		if at(i+1) == '=' {
			return false
		}
		if at(i+1) == c { // ++ or --
			return !spaceAfter(i + 2)
		}
		return !spaceAfter(i + 1)
	case '*', '/', '^', '|', '&':
		if at(i+1) == '=' {
			return false
		}
		if at(i+1) == c && c != '/' && c != '^' { // ** && ||
			return !spaceAfter(i + 2)
		}
		return !spaceAfter(i + 1)
	case '\\', ':':
		return !spaceAfter(i + 1)
	case '<', '>':
		if at(i+1) == '=' {
			return !spaceAfter(i + 2)
		}
		return !spaceAfter(i + 1)
	case '!', '~':
		if at(i+1) == '=' {
			return !spaceAfter(i + 2)
		}
		return true
	case '.':
		switch at(i + 1) {
		case '*':
			if at(i+2) == '*' {
				return !spaceAfter(i + 3)
			}
			if at(i+2) == '=' && at(i+3) != '=' {
				return false // .*=
			}
			return !spaceAfter(i + 2)
		case '/', '\\', '^':
			if at(i+2) == '=' && at(i+3) != '=' {
				return false // ./= .\= .^=
			}
			return !spaceAfter(i + 2)
		case '\'':
			return !spaceAfter(i + 2)
		case '.':
			if at(i+2) == '.' {
				return false // continuation: not a command
			}
		}
		return true
	}
	return true
}

// scanCommand returns the next token of a command-syntax statement: a
// CmdWord, whitespace or a continuation. When the command has ended it
// leaves command mode and returns false so that normal scanning resumes.
func (l *Lexer) scanCommand() (token.Token, bool) {
	if l.off >= len(l.src) {
		l.cmdMode = false
		return token.Token{}, false
	}
	c := l.src[l.off]
	switch {
	case isSpace(c):
		i := l.off + 1
		for i < len(l.src) && isSpace(l.src[i]) {
			i++
		}
		return l.emit(token.Whitespace, i), true
	case isNewline(c), c == ';', c == ',', c == '%', c == '#':
		l.cmdMode = false
		return token.Token{}, false
	case c == '.' && l.at(l.off+1) == '.' && l.at(l.off+2) == '.':
		return l.scanContinuation(), true
	}
	end, val, ok := scanCommandWord(l.src, l.off)
	t := l.emit(token.CmdWord, end)
	t.Value = val
	if !ok {
		l.errorf(t.Span, "unterminated character string constant")
	}
	l.prev = token.CmdWord
	l.sawSpace = false
	l.stmtStart = false
	l.lineStart = false
	return t, true
}

// scanCommandWord scans one command word starting at i. Quoted sections
// may contain blanks and separators; brackets group as well. It returns
// the end offset, the word with quotes removed, and whether all quotes
// were terminated.
func scanCommandWord(src string, i int) (end int, val string, ok bool) {
	start := i
	depth := 0
	simple := true
	var b strings.Builder
	ok = true
loop:
	for i < len(src) {
		c := src[i]
		switch {
		case isNewline(c):
			break loop
		case c == '\'' || c == '"':
			if simple {
				simple = false
				b.WriteString(src[start:i])
			}
			var s string
			var fine bool
			if c == '\'' {
				i, s, fine = scanSQ(src, i)
			} else {
				i, s, fine = scanDQ(src, i)
			}
			b.WriteString(s)
			if !fine {
				ok = false
			}
			continue
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			if depth > 0 {
				depth--
			}
		case depth == 0 && (isSpace(c) || c == ',' || c == ';' || c == '%' || c == '#'):
			break loop
		}
		if !simple {
			b.WriteByte(c)
		}
		i++
	}
	if simple {
		return i, src[start:i], ok
	}
	return i, b.String(), ok
}

// ScanCommandWords scans src from start as the argument words of a
// command-syntax statement and returns the tokens (CmdWord, Whitespace and
// Continuation) up to, not including, the end of the command: a newline,
// an unquoted ";" or ",", a comment, or the end of input. start must be a
// position within src.
func ScanCommandWords(src []byte, start token.Pos) []token.Token {
	if start.Offset < 0 || start.Offset > len(src) {
		return nil
	}
	l := New(src)
	l.off, l.line, l.col = start.Offset, start.Line, start.Col
	l.cmdMode = true
	var out []token.Token
	for {
		t, ok := l.scanCommand()
		if !ok {
			return out
		}
		out = append(out, t)
	}
}
