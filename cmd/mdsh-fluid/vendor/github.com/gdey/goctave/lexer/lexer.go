// Package lexer implements the context-sensitive scanner for GNU Octave
// source text.
//
// Octave cannot be tokenised without context: a quote is either a transpose
// operator or the start of a string, whitespace separates elements inside
// [] and {}, "end" is an index inside parentheses, and a statement such as
// "hold on" is a command whose arguments are raw words. The Lexer tracks
// the previous significant token and a stack of open brackets to resolve
// all of these. Every byte of the input ends up in exactly one token, so
// the concatenated token texts reproduce the source.
package lexer

import (
	"fmt"

	"github.com/gdey/goctave/token"
)

// Error is a lexical error.
type Error struct {
	Span token.Span
	Msg  string
}

// Error formats the error as "line:col: message".
func (e Error) Error() string { return fmt.Sprintf("%s: %s", e.Span.Start, e.Msg) }

type bracket struct {
	ch   byte // '(', '[' or '{'
	anon bool // parameter list of an anonymous function: @( ... )
}

// Lexer scans Octave source one token at a time.
type Lexer struct {
	// IsVariable, when set, is asked whether an identifier at the start of
	// a statement names a variable; variables never start a command-syntax
	// statement. When nil the lexer uses its own approximation: every name
	// it has seen assigned, declared global/persistent, used as a loop
	// variable or listed in a function header counts as a variable.
	IsVariable func(name string) bool

	src  string
	off  int
	line int
	col  int

	stack     []bracket
	prev      token.Kind // previous significant token
	sawSpace  bool       // trivia seen since the previous significant token
	lineStart bool       // only whitespace so far on the current line
	stmtStart bool       // the next significant token starts a statement
	anonClose bool       // prev is the ")" closing anonymous-function parameters
	cmdMode   bool       // scanning the words of a command-syntax statement

	blocks []token.Kind // open blocks, tracked only inside classdef

	// Built-in variable tracking (used when IsVariable is nil).
	vars    map[string]bool
	hFresh  bool
	hFirst  token.Kind
	hName   string
	hIdents []string
	hDecl   bool
	hFunc   bool
	hFor    bool
	hDone   bool

	errs []Error
}

// New returns a Lexer reading src.
func New(src []byte) *Lexer {
	return &Lexer{
		src:       string(src),
		line:      1,
		col:       1,
		prev:      token.Newline,
		lineStart: true,
		stmtStart: true,
		hFresh:    true,
		vars:      make(map[string]bool),
	}
}

// Tokenize scans all of src and returns every token, trivia included,
// followed by a final EOF token. Concatenating the Text of the tokens
// reproduces src exactly.
func Tokenize(src []byte) ([]token.Token, []Error) {
	l := New(src)
	toks := make([]token.Token, 0, len(src)/3+8)
	for {
		t := l.Next()
		toks = append(toks, t)
		if t.Kind == token.EOF {
			break
		}
	}
	return toks, l.errs
}

// Significant returns the tokens of toks that are not trivia.
func Significant(toks []token.Token) []token.Token {
	out := make([]token.Token, 0, len(toks))
	for _, t := range toks {
		if !t.Kind.IsTrivia() {
			out = append(out, t)
		}
	}
	return out
}

// Errors returns the lexical errors found so far.
func (l *Lexer) Errors() []Error { return l.errs }

// Depth returns the number of currently open brackets.
func (l *Lexer) Depth() int { return len(l.stack) }

// Pos returns the position of the next unread byte.
func (l *Lexer) Pos() token.Pos { return token.Pos{Offset: l.off, Line: l.line, Col: l.col} }

// AddVariable records name as a variable for the built-in command-syntax
// approximation used when IsVariable is nil.
func (l *Lexer) AddVariable(name string) { l.vars[name] = true }

// KnownVariable reports whether the built-in tracking has seen name used
// as a variable.
func (l *Lexer) KnownVariable(name string) bool { return l.vars[name] }

// ClearBrackets forgets all open brackets. Parsers call it while recovering
// from a syntax error so that later newlines end statements again.
func (l *Lexer) ClearBrackets() {
	l.stack = l.stack[:0]
	l.anonClose = false
}

// Recover restarts scanning at pos, which must be a token boundary
// previously reported by this lexer, as if a new statement started there:
// open brackets are forgotten. It is meant for error recovery.
func (l *Lexer) Recover(pos token.Pos) {
	if pos.Offset < 0 || pos.Offset > len(l.src) {
		return
	}
	l.off, l.line, l.col = pos.Offset, pos.Line, pos.Col
	l.ClearBrackets()
	l.prev = token.Newline
	l.sawSpace = false
	l.stmtStart = true
	l.cmdMode = false
	l.lineStart = l.firstOnLine(l.off)
	l.hFresh, l.hDecl, l.hFunc, l.hFor = true, false, false, false
}

// State is a snapshot of a Lexer taken by Save.
type State struct {
	l     Lexer
	nerrs int
}

// Save returns a snapshot of the scanning state. Passing it to Restore
// rewinds the lexer to this point; a parser uses the pair to undo
// lookahead.
func (l *Lexer) Save() State {
	st := State{l: *l, nerrs: len(l.errs)}
	st.l.stack = append([]bracket(nil), l.stack...)
	st.l.blocks = append([]token.Kind(nil), l.blocks...)
	st.l.hIdents = append([]string(nil), l.hIdents...)
	st.l.errs = nil
	return st
}

// Restore rewinds the lexer to a state returned by Save on the same Lexer.
func (l *Lexer) Restore(st State) {
	errs, vars, isVar := l.errs, l.vars, l.IsVariable
	if st.nerrs <= len(errs) {
		errs = errs[:st.nerrs]
	}
	*l = st.l
	l.stack = append([]bracket(nil), st.l.stack...)
	l.blocks = append([]token.Kind(nil), st.l.blocks...)
	l.hIdents = append([]string(nil), st.l.hIdents...)
	l.errs, l.vars, l.IsVariable = errs, vars, isVar
}

func (l *Lexer) errorf(sp token.Span, format string, args ...any) {
	l.errs = append(l.errs, Error{Span: sp, Msg: fmt.Sprintf(format, args...)})
}

// emit builds the token covering src[l.off:end] and advances past it.
func (l *Lexer) emit(kind token.Kind, end int) token.Token {
	start := l.Pos()
	text := l.src[l.off:end]
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '\n' || (c == '\r' && (l.off+i+1 >= len(l.src) || l.src[l.off+i+1] != '\n')) {
			l.line++
			l.col = 1
		} else {
			l.col++
		}
	}
	l.off = end
	return token.Token{Kind: kind, Span: token.Span{Start: start, End: l.Pos()}, Text: text}
}

func (l *Lexer) at(i int) byte {
	if i < len(l.src) {
		return l.src[i]
	}
	return 0
}

func (l *Lexer) inMatrix() bool {
	n := len(l.stack)
	return n > 0 && l.stack[n-1].ch != '('
}

func (l *Lexer) inParen() bool {
	n := len(l.stack)
	return n > 0 && l.stack[n-1].ch == '('
}

func isSpace(c byte) bool      { return c == ' ' || c == '\t' || c == '\f' || c == '\v' }
func isNewline(c byte) bool    { return c == '\n' || c == '\r' }
func isDigit(c byte) bool      { return c >= '0' && c <= '9' }
func isIdentStart(c byte) bool { return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isIdentChar(c byte) bool  { return isIdentStart(c) || isDigit(c) }
func isHexDigit(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// lineEnd returns the offset of the first newline byte at or after i.
func (l *Lexer) lineEnd(i int) int {
	for i < len(l.src) && !isNewline(l.src[i]) {
		i++
	}
	return i
}

// newlineLen returns the length of the line terminator at i (0 at EOF).
func (l *Lexer) newlineLen(i int) int {
	if i >= len(l.src) {
		return 0
	}
	if l.src[i] == '\r' && l.at(i+1) == '\n' {
		return 2
	}
	return 1
}

// Next returns the next token. At the end of input it returns EOF tokens
// forever.
func (l *Lexer) Next() token.Token {
	if l.cmdMode {
		if t, ok := l.scanCommand(); ok {
			return t
		}
	}
	if l.off >= len(l.src) {
		return l.emit(token.EOF, l.off)
	}
	c := l.src[l.off]
	switch {
	case isSpace(c):
		i := l.off + 1
		for i < len(l.src) && isSpace(l.src[i]) {
			i++
		}
		l.sawSpace = true
		return l.emit(token.Whitespace, i)
	case isNewline(c):
		end := l.off + l.newlineLen(l.off)
		l.lineStart = true
		if l.inParen() {
			l.sawSpace = true
			return l.emit(token.LineBreak, end)
		}
		t := l.emit(token.Newline, end)
		l.anonClose = false
		l.significant(t)
		return t
	case c == '%' || c == '#':
		if l.lineStart && l.blockMarker(l.off, '{') {
			l.lineStart = false
			return l.scanBlockComment()
		}
		l.lineStart = false
		l.sawSpace = true
		return l.emit(token.Comment, l.lineEnd(l.off))
	case c == '.' && l.at(l.off+1) == '.' && l.at(l.off+2) == '.':
		return l.scanContinuation()
	case c == '\\' && l.blankToEOL(l.off+1) && l.lineEnd(l.off) < len(l.src):
		return l.scanContinuation()
	}
	l.lineStart = false

	if l.inMatrix() && l.sawSpace && !l.anonClose && endsOperand(l.prev) && l.startsOperand(l.off) {
		t := l.emit(token.ImplicitComma, l.off)
		l.prev = token.ImplicitComma
		l.sawSpace = false
		return t
	}
	wasStmtStart := l.stmtStart
	t := l.scanToken()
	l.significant(t)
	if t.Kind == token.Ident && wasStmtStart && len(l.stack) == 0 && l.commandAllowed() {
		// A word known to be a variable (assigned earlier in the same
		// source text, or named by the IsVariable oracle) never starts a
		// command. A variable the lexer cannot know about (one defined
		// outside an eval string, say) does: Octave reports that when the
		// statement runs.
		if isSpace(l.at(l.off)) && isCommandSyntax(l.src, l.off) && !l.isVar(t.Text) {
			l.cmdMode = true
		}
	}
	return t
}

func (l *Lexer) isVar(name string) bool {
	if l.IsVariable != nil {
		return l.IsVariable(name)
	}
	return l.vars[name]
}

// blankToEOL reports whether only spaces and tabs lie between i and the end
// of the line.
func (l *Lexer) blankToEOL(i int) bool {
	for i < len(l.src) && isSpace(l.src[i]) {
		i++
	}
	return i >= len(l.src) || isNewline(l.src[i])
}

func (l *Lexer) scanContinuation() token.Token {
	end := l.lineEnd(l.off)
	end += l.newlineLen(end)
	l.sawSpace = true
	l.lineStart = true
	return l.emit(token.Continuation, end)
}

// endsOperand reports whether a token of kind k can end an operand, so that
// what follows is either a binary operator or a new matrix element.
func endsOperand(k token.Kind) bool {
	switch k {
	case token.Ident, token.Number, token.String, token.RParen, token.RBracket,
		token.RBrace, token.Transpose, token.DotTranspose, token.EndIndex:
		return true
	}
	return false
}

// startsOperand reports whether the text at i, which follows whitespace
// inside [] or {} after a complete operand, begins a new element rather
// than continuing the current expression.
func (l *Lexer) startsOperand(i int) bool {
	c := l.at(i)
	switch {
	case isIdentChar(c), c == '"', c == '\'', c == '(', c == '[', c == '{', c == '@':
		return true
	case c == '.':
		return isDigit(l.at(i + 1))
	case c == '!' || c == '~':
		return l.at(i+1) != '='
	case c == '+' || c == '-':
		j := i + 1
		if l.at(j) == c {
			// "[a ++ b]" and "[a ++b]" are [a, ++b]: after white space
			// ++ and -- are prefix operators of a new element.
			return true
		}
		n := l.at(j)
		if j >= len(l.src) || isSpace(n) || isNewline(n) || n == '=' {
			return false
		}
		if n == '.' && l.at(j+1) == '.' && l.at(j+2) == '.' {
			return false
		}
		return true
	}
	return false
}

// significant updates the context after a non-trivia token.
func (l *Lexer) significant(t token.Token) {
	k := t.Kind
	if l.IsVariable == nil {
		l.track(t)
	}
	if len(l.blocks) > 0 || k == token.KwClassdef {
		l.trackBlock(k)
	}
	l.prev = k
	l.sawSpace = false
	switch k {
	case token.Newline, token.Semicolon, token.Comma:
		l.stmtStart = len(l.stack) == 0
	case token.KwElse, token.KwTry, token.KwDo, token.KwOtherwise,
		token.KwUnwindProtect, token.KwUnwindProtectCleanup:
		l.stmtStart = true
	default:
		l.stmtStart = false
	}
}

// trackBlock maintains the stack of open blocks while inside a classdef so
// that the section words (properties, methods, ...) are reserved only
// directly inside the classdef body.
func (l *Lexer) trackBlock(k token.Kind) {
	switch k {
	case token.KwClassdef, token.KwIf, token.KwWhile, token.KwFor, token.KwParfor,
		token.KwDo, token.KwSwitch, token.KwFunction, token.KwTry, token.KwUnwindProtect,
		token.KwProperties, token.KwMethods, token.KwEvents, token.KwEnumeration:
		l.blocks = append(l.blocks, k)
	case token.KwUntil:
		l.blocks = l.blocks[:len(l.blocks)-1]
	default:
		if k.IsBlockEnd() {
			l.blocks = l.blocks[:len(l.blocks)-1]
		}
	}
}

// commandAllowed reports whether command syntax can occur here; it cannot
// in the declaration sections of a classdef.
func (l *Lexer) commandAllowed() bool {
	n := len(l.blocks)
	if n == 0 {
		return true
	}
	switch l.blocks[n-1] {
	case token.KwClassdef, token.KwProperties, token.KwMethods, token.KwEvents, token.KwEnumeration:
		return false
	}
	return true
}

// track is the built-in approximation of "which names are variables".
func (l *Lexer) track(t token.Token) {
	k := t.Kind
	depth := len(l.stack)
	if k == token.Newline || ((k == token.Semicolon || k == token.Comma) && depth == 0) {
		if depth == 0 {
			l.hFresh, l.hDecl, l.hFor = true, false, false
			if k == token.Newline {
				l.hFunc = false
			}
		}
		return
	}
	if l.hFunc {
		// Function header: outputs and parameters are variables, the
		// function name is not.
		switch {
		case k == token.Ident && depth > 0:
			l.vars[t.Text] = true
		case k == token.Ident:
			l.hName = t.Text
		case k == token.Assign && depth == 0 && l.hName != "":
			l.vars[l.hName] = true
		}
		return
	}
	if l.hFresh {
		l.hFresh = false
		l.hFirst = k
		l.hName = ""
		l.hIdents = l.hIdents[:0]
		l.hDone = false
		switch k {
		case token.KwGlobal, token.KwPersistent:
			l.hDecl = true
		case token.KwFunction:
			l.hFunc = true
			l.hName = ""
		case token.KwFor, token.KwParfor:
			l.hFor = true
			l.hFresh = true
		}
	}
	if k == token.Ident && l.prev != token.Dot {
		if l.hDecl && depth == 0 {
			l.vars[t.Text] = true
		}
		if l.hFor {
			l.vars[t.Text] = true
			l.hFor = false
		}
		if l.hName == "" {
			l.hName = t.Text
		}
		if l.hFirst == token.LBracket && !l.hDone && len(l.hIdents) < 64 {
			l.hIdents = append(l.hIdents, t.Text)
		}
	}
	if !l.hDone && depth == 0 && (k.IsAssignOp() || k == token.Inc || k == token.Dec) {
		l.hDone = true
		switch l.hFirst {
		case token.LBracket:
			for _, n := range l.hIdents {
				l.vars[n] = true
			}
		case token.Ident:
			l.vars[l.hName] = true
		}
	}
}

// scanToken scans one significant token starting at l.off.
func (l *Lexer) scanToken() token.Token {
	c := l.src[l.off]
	// anonClose describes the previous significant token only; closeBracket
	// sets it again when this token is the ")" of "@(...)".
	afterAnon := l.anonClose
	l.anonClose = false
	switch {
	case isIdentStart(c):
		return l.scanWord()
	case isDigit(c), c == '.' && isDigit(l.at(l.off+1)):
		return l.scanNumber()
	case c == '"':
		return l.scanDQString()
	case c == '\'':
		// A quote right after the parameter list of an anonymous function
		// opens a string: "@(x) 'str'" and "@(x)'str'". A parameter list
		// is not an operand, so it cannot be transposed.
		if endsOperand(l.prev) && !afterAnon && !(l.sawSpace && l.inMatrix()) {
			return l.emit(token.Transpose, l.off+1)
		}
		return l.scanSQString()
	}
	kind, n := l.operator()
	if kind == token.Illegal {
		// Consume a whole UTF-8 sequence so the error covers one character.
		n = 1
		if c >= 0xC0 {
			for l.off+n < len(l.src) && n < 4 && l.src[l.off+n]&0xC0 == 0x80 {
				n++
			}
		}
		t := l.emit(token.Illegal, l.off+n)
		l.errorf(t.Span, "invalid character %q", t.Text)
		return t
	}
	switch kind {
	case token.LParen:
		l.stack = append(l.stack, bracket{ch: '(', anon: l.prev == token.At})
	case token.LBracket:
		l.stack = append(l.stack, bracket{ch: '['})
	case token.LBrace:
		l.stack = append(l.stack, bracket{ch: '{'})
	case token.RParen:
		l.closeBracket('(')
	case token.RBracket:
		l.closeBracket('[')
	case token.RBrace:
		l.closeBracket('{')
	}
	return l.emit(kind, l.off+n)
}

// closeBracket pops the innermost bracket opened with open. Brackets left
// open above it (a syntax error) are dropped too; a closer with no matching
// opener is left for the parser to report.
func (l *Lexer) closeBracket(open byte) {
	for i := len(l.stack) - 1; i >= 0; i-- {
		if l.stack[i].ch == open {
			l.anonClose = l.stack[i].anon
			l.stack = l.stack[:i]
			return
		}
	}
}

// operator returns the kind and length of the operator at l.off.
func (l *Lexer) operator() (token.Kind, int) {
	c, c1, c2 := l.src[l.off], l.at(l.off+1), l.at(l.off+2)
	switch c {
	case '+':
		if c1 == '+' {
			return token.Inc, 2
		}
		if c1 == '=' {
			return token.AddAssign, 2
		}
		return token.Plus, 1
	case '-':
		if c1 == '-' {
			return token.Dec, 2
		}
		if c1 == '=' {
			return token.SubAssign, 2
		}
		return token.Minus, 1
	case '*':
		if c1 == '*' {
			return token.Pow, 2
		}
		if c1 == '=' {
			return token.MulAssign, 2
		}
		return token.Star, 1
	case '/':
		if c1 == '=' {
			return token.DivAssign, 2
		}
		return token.Slash, 1
	case '\\':
		return token.Backslash, 1
	case '^':
		if c1 == '=' {
			return token.PowAssign, 2
		}
		return token.Caret, 1
	case '.':
		switch c1 {
		case '*':
			if c2 == '*' {
				return token.DotPow, 3
			}
			if c2 == '=' && l.at(l.off+3) != '=' {
				return token.ElMulAssign, 3
			}
			return token.DotStar, 2
		case '/':
			if c2 == '=' && l.at(l.off+3) != '=' {
				return token.ElDivAssign, 3
			}
			return token.DotSlash, 2
		case '\\':
			if c2 == '=' && l.at(l.off+3) != '=' {
				return token.ElLDivAssign, 3
			}
			return token.DotBackslash, 2
		case '^':
			if c2 == '=' && l.at(l.off+3) != '=' {
				return token.ElPowAssign, 3
			}
			return token.DotCaret, 2
		case '\'':
			return token.DotTranspose, 2
		}
		return token.Dot, 1
	case '=':
		if c1 == '=' {
			return token.Eq, 2
		}
		return token.Assign, 1
	case '!', '~':
		if c1 == '=' {
			return token.Ne, 2
		}
		return token.Not, 1
	case '<':
		if c1 == '=' {
			return token.Le, 2
		}
		return token.Lt, 1
	case '>':
		if c1 == '=' {
			return token.Ge, 2
		}
		return token.Gt, 1
	case '&':
		if c1 == '&' {
			return token.AndAnd, 2
		}
		if c1 == '=' {
			return token.AndAssign, 2
		}
		return token.And, 1
	case '|':
		if c1 == '|' {
			return token.OrOr, 2
		}
		if c1 == '=' {
			return token.OrAssign, 2
		}
		return token.Or, 1
	case '@':
		return token.At, 1
	case ':':
		return token.Colon, 1
	case ',':
		return token.Comma, 1
	case ';':
		return token.Semicolon, 1
	case '(':
		return token.LParen, 1
	case ')':
		return token.RParen, 1
	case '[':
		return token.LBracket, 1
	case ']':
		return token.RBracket, 1
	case '{':
		return token.LBrace, 1
	case '}':
		return token.RBrace, 1
	}
	return token.Illegal, 1
}

// scanWord scans an identifier, keyword or index "end".
func (l *Lexer) scanWord() token.Token {
	i := l.off + 1
	for i < len(l.src) && isIdentChar(l.src[i]) {
		i++
	}
	name := l.src[l.off:i]
	if l.prev == token.Dot {
		return l.emit(token.Ident, i) // field name: s.end, s.if
	}
	k := token.Lookup(name)
	if k == token.Ident {
		return l.emit(token.Ident, i)
	}
	if k.IsClassdefSection() {
		if !l.sectionReserved(k) {
			return l.emit(token.Ident, i)
		}
	}
	if len(l.stack) > 0 {
		if k == token.KwEnd && !(l.firstOnLine(l.off) && l.endsStatement(i)) {
			return l.emit(token.EndIndex, i)
		}
		// A keyword cannot occur inside brackets: a closing bracket is
		// missing. Drop the open brackets so the rest of the file is
		// scanned at statement level.
		l.ClearBrackets()
	}
	return l.emit(k, i)
}

// sectionReserved reports whether the classdef section word k is a keyword
// at the current position.
func (l *Lexer) sectionReserved(k token.Kind) bool {
	n := len(l.blocks)
	if n == 0 || len(l.stack) > 0 {
		return false
	}
	switch k {
	case token.KwProperties, token.KwMethods, token.KwEvents, token.KwEnumeration:
		return n == 1 && l.stmtStart
	case token.KwEndproperties:
		return l.blocks[n-1] == token.KwProperties
	case token.KwEndmethods:
		return l.blocks[n-1] == token.KwMethods
	case token.KwEndevents:
		return l.blocks[n-1] == token.KwEvents
	case token.KwEndenumeration:
		return l.blocks[n-1] == token.KwEnumeration
	}
	return false
}

// firstOnLine reports whether only whitespace precedes offset i on its line.
// It is called only for an "end" inside brackets, so the backward scan is
// bounded by the indentation of that line.
func (l *Lexer) firstOnLine(i int) bool {
	for i > 0 && isSpace(l.src[i-1]) {
		i--
	}
	return i == 0 || isNewline(l.src[i-1])
}

// endsStatement reports whether the text at i is the end of a statement:
// optional blanks, an optional ";" or ",", then a comment or line end.
func (l *Lexer) endsStatement(i int) bool {
	for i < len(l.src) && isSpace(l.src[i]) {
		i++
	}
	if c := l.at(i); c == ';' || c == ',' {
		i++
		for i < len(l.src) && isSpace(l.src[i]) {
			i++
		}
	}
	c := l.at(i)
	return i >= len(l.src) || isNewline(c) || c == '%' || c == '#'
}
