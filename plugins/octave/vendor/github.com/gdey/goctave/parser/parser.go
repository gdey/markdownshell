// Package parser implements a recursive-descent parser for GNU Octave
// source. It produces an ast.File and a list of errors; it never panics
// and always returns a tree, which is partial when the source has errors.
package parser

import (
	"fmt"
	"sort"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/lexer"
	"github.com/gdey/goctave/token"
)

// Error is a syntax error.
type Error struct {
	File string // file name given to Parse; may be empty
	Span token.Span
	Msg  string
}

// Error formats the error as "parse error: [file:]line:col: message".
func (e *Error) Error() string {
	if e.File != "" {
		return fmt.Sprintf("parse error: %s:%s: %s", e.File, e.Span.Start, e.Msg)
	}
	return fmt.Sprintf("parse error: %s: %s", e.Span.Start, e.Msg)
}

// Options configures ParseWithOptions.
type Options struct {
	// KnownVars lists variables that already exist in the scope the source
	// will run in (for example a REPL workspace). A statement that starts
	// with one of them is never parsed as command syntax.
	KnownVars []string
}

// Parse parses src as an Octave script or function file. filename is used
// only in error messages.
func Parse(filename string, src []byte) (*ast.File, []*Error) {
	return ParseWithOptions(filename, src, Options{})
}

// ParseWithOptions is like Parse with explicit options.
func ParseWithOptions(filename string, src []byte, opts Options) (*ast.File, []*Error) {
	p := &parser{file: filename, lx: lexer.New(src)}
	top := make(map[string]bool, len(opts.KnownVars))
	for _, v := range opts.KnownVars {
		top[v] = true
	}
	p.scopes = []map[string]bool{top}
	p.lx.IsVariable = p.isVar
	p.next()
	f := p.parseFile()
	p.finishErrors()
	return f, p.errs
}

// maxDepth bounds the nesting of expressions and blocks so that hostile
// input cannot exhaust the stack.
const maxDepth = 1000

type parser struct {
	file string
	lx   *lexer.Lexer

	cur   token.Token
	curNL bool // an insignificant line break precedes cur

	hasPeek      bool
	peekTok      token.Token
	peekNL       bool
	peekState    lexer.State
	peekComments int

	prevEnd token.Pos // end of the last consumed significant token

	errs     []*Error
	comments []*ast.Comment

	scopes       []map[string]bool // variables known per function scope
	blockDepth   int               // open blocks inside the current function
	indexDepth   int               // open index expressions
	depth        int               // recursion depth
	chain        int               // links of the operator chains being parsed
	schain       int               // links of the postfix/index chains being parsed
	placeholders int               // "~" elements not yet claimed by an assignment
	hoisted      []*ast.FunctionDef
	aborted      bool
	headerEnd    token.Pos // end of the most recent function signature
	badPos       token.Pos // position of the most recent BadExpr
}

// ----- token handling -----

func (p *parser) scan() (token.Token, bool) {
	nl := false
	for {
		t := p.lx.Next()
		switch t.Kind {
		case token.Whitespace, token.Continuation:
		case token.LineBreak:
			nl = true
		case token.Comment, token.BlockComment:
			p.comments = append(p.comments, &ast.Comment{Sp: t.Span, Text: t.Text, Block: t.Kind == token.BlockComment})
		default:
			return t, nl
		}
	}
}

func (p *parser) next() {
	p.prevEnd = p.cur.Span.End
	if p.aborted {
		p.cur = token.Token{Kind: token.EOF, Span: token.Span{Start: p.prevEnd, End: p.prevEnd}}
		return
	}
	if p.hasPeek {
		p.cur, p.curNL = p.peekTok, p.peekNL
		p.hasPeek = false
		return
	}
	p.cur, p.curNL = p.scan()
}

// peek returns the token after cur without consuming anything.
func (p *parser) peek() token.Token {
	if p.aborted {
		return p.cur
	}
	if !p.hasPeek {
		p.peekState = p.lx.Save()
		p.peekComments = len(p.comments)
		p.peekTok, p.peekNL = p.scan()
		p.hasPeek = true
	}
	return p.peekTok
}

// dropPeek undoes a pending lookahead so the lexer is positioned right
// after cur.
func (p *parser) dropPeek() {
	if p.hasPeek {
		p.lx.Restore(p.peekState)
		p.comments = p.comments[:p.peekComments]
		p.hasPeek = false
	}
}

func (p *parser) got(k token.Kind) bool {
	if p.cur.Kind == k {
		p.next()
		return true
	}
	return false
}

func (p *parser) expect(k token.Kind) bool {
	if p.cur.Kind == k {
		p.next()
		return true
	}
	p.errorf(p.cur.Span, "expected %s but found %s", describeKind(k), describe(p.cur))
	return false
}

func (p *parser) span(start token.Pos) token.Span {
	end := p.prevEnd
	if p.badPos.Offset > end.Offset {
		end = p.badPos // include a zero-width BadExpr at the current token
	}
	if end.Offset < start.Offset {
		end = start
	}
	return token.Span{Start: start, End: end}
}

// ----- errors -----

func (p *parser) errorf(sp token.Span, format string, args ...any) {
	if p.cur.Kind == token.Illegal && sp.Start.Offset == p.cur.Span.Start.Offset {
		return // the lexer has already reported the invalid character
	}
	// One error per source position is enough; later ones are follow-ups.
	if n := len(p.errs); n > 0 && p.errs[n-1].Span.Start.Offset == sp.Start.Offset {
		return
	}
	p.errs = append(p.errs, &Error{File: p.file, Span: sp, Msg: fmt.Sprintf(format, args...)})
}

// finishErrors merges the lexer's errors into the list and orders it by
// position.
func (p *parser) finishErrors() {
	for _, e := range p.lx.Errors() {
		p.errs = append(p.errs, &Error{File: p.file, Span: e.Span, Msg: e.Msg})
	}
	sort.SliceStable(p.errs, func(i, j int) bool {
		return p.errs[i].Span.Start.Offset < p.errs[j].Span.Start.Offset
	})
	out := p.errs[:0]
	for i, e := range p.errs {
		if i > 0 && e.Span.Start.Offset == p.errs[i-1].Span.Start.Offset && e.Msg == p.errs[i-1].Msg {
			continue
		}
		out = append(out, e)
	}
	p.errs = out
}

func describeKind(k token.Kind) string {
	switch k {
	case token.EOF:
		return "end of input"
	case token.Newline:
		return "end of line"
	case token.Ident:
		return "identifier"
	case token.Number:
		return "number"
	case token.String:
		return "string"
	case token.ImplicitComma:
		return "element separator"
	case token.EndIndex:
		return "'end'"
	}
	return "'" + k.String() + "'"
}

func describe(t token.Token) string {
	switch t.Kind {
	case token.Ident:
		return "identifier '" + t.Text + "'"
	case token.Number:
		return "number " + t.Text
	case token.String:
		return "string " + t.Text
	case token.CmdWord:
		return "word '" + t.Text + "'"
	case token.Illegal:
		return fmt.Sprintf("invalid character %q", t.Text)
	case token.ImplicitComma:
		return "whitespace separating elements"
	}
	if t.Kind.IsKeyword() {
		return "keyword '" + t.Text + "'"
	}
	return describeKind(t.Kind)
}

// enter guards against runaway recursion. When the limit is reached the
// parser reports one error and behaves as if the input ended.
func (p *parser) enter() bool {
	p.depth++
	if p.depth > maxDepth && !p.aborted {
		p.errorf(p.cur.Span, "nesting too deep")
		p.dropPeek()
		p.aborted = true
		p.cur = token.Token{Kind: token.EOF, Span: token.Span{Start: p.cur.Span.Start, End: p.cur.Span.Start}}
	}
	return !p.aborted
}

func (p *parser) leave() { p.depth-- }

// maxChain bounds the length of a left-associative operator, postfix or
// index chain (a+b+c+..., repeated transposes, f(1)(1)(1)..., s.a.a.a...).
// Such chains are parsed iteratively but form a tree as deep as the chain
// is long, which every recursive consumer of the tree (the evaluator first
// of all) would have to descend.
const maxChain = 100000

// maxSuffixChain is the tighter bound for chains of postfix operators,
// index operations and field accesses: nobody writes ten thousand of
// them, and their evaluation looks at the root of the chain at every link.
const maxSuffixChain = 10000

// link accounts for one more link of a left-associative chain; like enter
// it reports one error and ends the input when the limit is reached. The
// caller gives the links back with unlink when its chain is complete.
func (p *parser) link(limit int) bool {
	n := &p.chain
	if limit == maxSuffixChain {
		n = &p.schain
	}
	*n++
	if *n > limit && !p.aborted {
		p.errorf(p.cur.Span, "expression too long: more than %d chained operators", limit)
		p.dropPeek()
		p.aborted = true
		p.cur = token.Token{Kind: token.EOF, Span: token.Span{Start: p.cur.Span.Start, End: p.cur.Span.Start}}
	}
	return !p.aborted
}

func (p *parser) unlink(n int) { p.chain -= n }

func (p *parser) sunlink(n int) { p.schain -= n }

// sync skips to the next statement boundary after a syntax error.
func (p *parser) sync() {
	p.dropPeek()
	for {
		switch p.cur.Kind {
		case token.EOF:
			return
		case token.Newline, token.Semicolon:
			// Forget unbalanced brackets so later lines are statements.
			p.lx.Recover(p.cur.Span.End)
			return
		}
		if p.curNL {
			// A line break inside an unclosed parenthesis: assume the
			// closing bracket is missing and a new statement starts here.
			if !p.cur.Kind.IsKeyword() {
				p.lx.Recover(p.cur.Span.Start)
				p.cur, p.curNL = p.scan()
			}
			p.curNL = false
			return
		}
		p.next()
	}
}

// ----- scopes -----

func (p *parser) isVar(name string) bool { return p.scopes[len(p.scopes)-1][name] }

func (p *parser) declare(name string) {
	if name != "" {
		p.scopes[len(p.scopes)-1][name] = true
	}
}

func (p *parser) pushScope() { p.scopes = append(p.scopes, make(map[string]bool)) }
func (p *parser) popScope()  { p.scopes = p.scopes[:len(p.scopes)-1] }

// ----- file and blocks -----

func (p *parser) parseFile() *ast.File {
	f := &ast.File{Name: p.file}
	start := token.Pos{Offset: 0, Line: 1, Col: 1}
	for {
		f.Body = append(f.Body, p.parseBlock()...)
		if p.cur.Kind == token.EOF {
			break
		}
		// A block terminator with no open block.
		p.errorf(p.cur.Span, "unexpected %s", describe(p.cur))
		p.next()
	}
	for _, s := range f.Body {
		if fn, ok := s.(*ast.FunctionDef); ok {
			f.Functions = append(f.Functions, fn)
		}
	}
	f.Comments = p.comments
	f.Sp = token.Span{Start: start, End: p.cur.Span.End}
	return f
}

// isBlockTerminator reports whether k ends a statement list.
func isBlockTerminator(k token.Kind) bool {
	switch k {
	case token.KwElse, token.KwElseif, token.KwCase, token.KwOtherwise,
		token.KwCatch, token.KwUntil, token.KwUnwindProtectCleanup:
		return true
	}
	return k.IsBlockEnd()
}

func (p *parser) skipSeparators() {
	for p.cur.Kind == token.Newline || p.cur.Kind == token.Semicolon || p.cur.Kind == token.Comma {
		p.next()
	}
}

// parseBlock parses statements up to a block terminator keyword or the end
// of input, which is left unconsumed.
func (p *parser) parseBlock() []ast.Stmt {
	var list []ast.Stmt
	for {
		p.skipSeparators()
		k := p.cur.Kind
		if k == token.EOF || isBlockTerminator(k) {
			return list
		}
		if k == token.KwFunction && p.blockDepth > 0 {
			// A function cannot start inside an open block: the block's
			// "end" is missing. Let the block report it.
			return list
		}
		before := p.cur.Span.Start.Offset
		s := p.parseStatement()
		if s != nil {
			list = append(list, s)
		}
		for _, fn := range p.hoisted {
			list = append(list, fn)
		}
		p.hoisted = nil
		if p.cur.Span.Start.Offset == before && p.cur.Kind != token.EOF {
			// No progress: skip the offending token.
			p.errorf(p.cur.Span, "unexpected %s", describe(p.cur))
			p.next()
		}
	}
}

// endStatement consumes the statement terminator and reports whether it
// was ";".
func (p *parser) endStatement() bool {
	switch p.cur.Kind {
	case token.Semicolon:
		p.next()
		return true
	case token.Comma, token.Newline:
		p.next()
		return false
	case token.EOF:
		return false
	}
	if isBlockTerminator(p.cur.Kind) {
		return false
	}
	p.errorf(p.cur.Span, "unexpected %s", describe(p.cur))
	p.sync()
	return false
}

// expectEnd consumes the keyword closing a block: "end" or the specific
// spelling. It reports an error and consumes nothing when it is missing.
func (p *parser) expectEnd(specific token.Kind, open token.Token) bool {
	if p.cur.Kind == token.KwEnd || p.cur.Kind == specific {
		p.next()
		return true
	}
	p.errorf(p.cur.Span, "expected 'end' or '%s' to close '%s' from line %d but found %s",
		specific, open.Text, open.Span.Start.Line, describe(p.cur))
	return false
}

// ----- statements -----

func (p *parser) parseStatement() ast.Stmt {
	if !p.enter() {
		p.leave()
		return nil
	}
	defer p.leave()
	start := p.cur.Span.Start
	switch p.cur.Kind {
	case token.KwIf:
		return p.parseIf()
	case token.KwWhile:
		return p.parseWhile()
	case token.KwDo:
		return p.parseDo()
	case token.KwFor, token.KwParfor:
		return p.parseFor()
	case token.KwSwitch:
		return p.parseSwitch()
	case token.KwTry:
		return p.parseTry()
	case token.KwUnwindProtect:
		return p.parseUnwindProtect()
	case token.KwFunction:
		return p.parseFunction()
	case token.KwClassdef:
		return p.parseClassdef()
	case token.KwBreak:
		p.next()
		s := &ast.BreakStmt{Sp: p.span(start)}
		p.endStatement()
		return s
	case token.KwContinue:
		p.next()
		s := &ast.ContinueStmt{Sp: p.span(start)}
		p.endStatement()
		return s
	case token.KwReturn:
		p.next()
		s := &ast.ReturnStmt{Sp: p.span(start)}
		p.endStatement()
		return s
	case token.KwGlobal, token.KwPersistent:
		return p.parseDecl()
	case token.Ident:
		if p.peek().Kind == token.CmdWord {
			return p.parseCommand()
		}
	}
	return p.parseSimpleStatement()
}

func (p *parser) parseCommand() ast.Stmt {
	start := p.cur.Span.Start
	s := &ast.CommandStmt{Name: &ast.Ident{Sp: p.cur.Span, Name: p.cur.Text}}
	p.next()
	for p.cur.Kind == token.CmdWord {
		s.Args = append(s.Args, &ast.CommandArg{Sp: p.cur.Span, Value: p.cur.Value, Raw: p.cur.Text})
		p.next()
	}
	s.Sp = p.span(start)
	s.Suppressed = p.endStatement()
	return s
}

// parseSimpleStatement parses an expression statement, an assignment or an
// increment/decrement statement.
func (p *parser) parseSimpleStatement() ast.Stmt {
	start := p.cur.Span.Start
	p.placeholders = 0
	x := p.parseExpr()
	if p.cur.Kind.IsAssignOp() {
		op := p.cur.Kind
		lhs, bracketed := p.toLHS(x)
		p.next()
		rhs := p.parseAssignRHS()
		a := &ast.AssignStmt{LHS: lhs, Bracketed: bracketed, Op: op, RHS: rhs}
		p.checkPlaceholders(start)
		a.Sp = p.span(start)
		a.Suppressed = p.endStatement()
		return a
	}
	p.checkPlaceholders(start)
	switch e := x.(type) {
	case *ast.PostfixExpr:
		if e.Op == token.Inc || e.Op == token.Dec {
			st := &ast.IncDecStmt{Sp: p.span(start), X: e.X, Op: e.Op}
			st.Suppressed = p.endStatement()
			return st
		}
	case *ast.UnaryExpr:
		if e.Op == token.Inc || e.Op == token.Dec {
			st := &ast.IncDecStmt{Sp: p.span(start), X: e.X, Op: e.Op, Prefix: true}
			st.Suppressed = p.endStatement()
			return st
		}
	}
	es := &ast.ExprStmt{Sp: p.span(start), X: x}
	es.Suppressed = p.endStatement()
	return es
}

func (p *parser) checkPlaceholders(start token.Pos) {
	if p.placeholders > 0 {
		p.errorf(token.Span{Start: start, End: start}, "'~' is only valid as an ignored output in an assignment such as [~, i] = f (x)")
	}
	p.placeholders = 0
}

// parseAssignRHS parses the right side of an assignment, which may itself
// be an assignment ("a = b = 1").
func (p *parser) parseAssignRHS() ast.Expr {
	start := p.cur.Span.Start
	nerr := len(p.errs)
	x := p.parseExpr()
	if p.cur.Kind.IsAssignOp() && len(p.errs) == nerr {
		if !p.enter() {
			p.leave()
			return x
		}
		defer p.leave()
		op := p.cur.Kind
		lhs, bracketed := p.toLHS(x)
		p.next()
		rhs := p.parseAssignRHS()
		return &ast.AssignExpr{Sp: p.span(start), LHS: lhs, Bracketed: bracketed, Op: op, RHS: rhs}
	}
	return x
}

// toLHS converts a parsed expression into assignment targets, reporting
// invalid targets and declaring the assigned variables.
func (p *parser) toLHS(x ast.Expr) (lhs []ast.Expr, bracketed bool) {
	if m, ok := x.(*ast.MatrixExpr); ok {
		if len(m.Rows) != 1 {
			p.errorf(m.Sp, "invalid assignment target list")
		}
		for _, r := range m.Rows {
			lhs = append(lhs, r...)
		}
		bracketed = true
	} else {
		lhs = []ast.Expr{x}
	}
	for _, e := range lhs {
		if _, ok := e.(*ast.Placeholder); ok {
			if bracketed && p.placeholders > 0 {
				p.placeholders--
			}
			continue
		}
		p.checkTarget(e)
	}
	return lhs, bracketed
}

// checkTarget verifies that e can be assigned to and declares its base
// variable.
func (p *parser) checkTarget(e ast.Expr) {
	base := e
	for {
		switch b := base.(type) {
		case *ast.IndexExpr:
			base = b.X
			continue
		case *ast.FieldExpr:
			base = b.X
			continue
		}
		break
	}
	switch b := base.(type) {
	case *ast.Ident:
		p.declare(b.Name)
	case *ast.BadExpr:
		// already reported
	case *ast.Number, *ast.String:
		if base == e {
			p.errorf(p.cur.Span, "invalid constant left hand side of assignment")
		}
	default:
		// Any other target (an indexed literal, a parenthesised
		// expression, ...) is accepted here and rejected when the
		// assignment runs: "invalid lvalue function called in
		// expression".
	}
}

func (p *parser) parseDecl() ast.Stmt {
	start := p.cur.Span.Start
	s := &ast.DeclStmt{Kind: p.cur.Kind}
	p.next()
	if p.cur.Kind != token.Ident {
		p.errorf(p.cur.Span, "expected variable name after '%s' but found %s", s.Kind, describe(p.cur))
	}
	for p.cur.Kind == token.Ident {
		d := &ast.Decl{Name: &ast.Ident{Sp: p.cur.Span, Name: p.cur.Text}}
		dstart := p.cur.Span.Start
		p.declare(p.cur.Text)
		p.next()
		if p.got(token.Assign) {
			d.Init = p.parseExpr()
		}
		d.Sp = p.span(dstart)
		s.Decls = append(s.Decls, d)
	}
	s.Sp = p.span(start)
	s.Suppressed = p.endStatement()
	return s
}

func (p *parser) parseIf() ast.Stmt {
	open := p.cur
	s := &ast.IfStmt{}
	p.blockDepth++
	for {
		cstart := p.cur.Span.Start
		p.next() // if or elseif
		c := &ast.IfClause{Cond: p.parseExpr()}
		c.Body = p.parseBlock()
		c.Sp = p.span(cstart)
		s.Clauses = append(s.Clauses, c)
		if p.cur.Kind != token.KwElseif {
			break
		}
	}
	if p.got(token.KwElse) {
		s.HasElse = true
		s.Else = p.parseBlock()
	}
	p.expectEnd(token.KwEndif, open)
	p.blockDepth--
	s.Sp = p.span(open.Span.Start)
	return s
}

func (p *parser) parseWhile() ast.Stmt {
	open := p.cur
	p.blockDepth++
	p.next()
	s := &ast.WhileStmt{Cond: p.parseExpr()}
	s.Body = p.parseBlock()
	p.expectEnd(token.KwEndwhile, open)
	p.blockDepth--
	s.Sp = p.span(open.Span.Start)
	return s
}

func (p *parser) parseDo() ast.Stmt {
	open := p.cur
	p.blockDepth++
	p.next()
	s := &ast.DoUntilStmt{}
	s.Body = p.parseBlock()
	if p.cur.Kind == token.KwUntil {
		p.next()
		s.Cond = p.parseExpr()
	} else {
		p.errorf(p.cur.Span, "expected 'until' to close 'do' from line %d but found %s", open.Span.Start.Line, describe(p.cur))
		s.Cond = p.bad()
	}
	p.blockDepth--
	s.Sp = p.span(open.Span.Start)
	if _, bad := s.Cond.(*ast.BadExpr); !bad {
		p.endStatement()
	}
	return s
}

func (p *parser) parseFor() ast.Stmt {
	open := p.cur
	s := &ast.ForStmt{Parallel: p.cur.Kind == token.KwParfor}
	p.blockDepth++
	p.next()
	paren := false
	if p.cur.Kind == token.LParen {
		// "for (i = range)": the parenthesis encloses the whole header.
		paren = true
		p.next()
	}
	v := p.parseExpr()
	s.Vars, _ = p.toLHS(v)
	if len(s.Vars) > 2 {
		p.errorf(v.Span(), "too many loop variables")
	}
	if p.expect(token.Assign) {
		s.Iter = p.parseExpr()
	} else {
		s.Iter = p.bad()
	}
	if paren {
		if s.Parallel && p.got(token.Comma) {
			s.MaxWorkers = p.parseExpr()
		}
		p.expect(token.RParen)
	}
	s.Body = p.parseBlock()
	if s.Parallel {
		p.expectEnd(token.KwEndparfor, open)
	} else {
		p.expectEnd(token.KwEndfor, open)
	}
	p.blockDepth--
	s.Sp = p.span(open.Span.Start)
	return s
}

func (p *parser) parseSwitch() ast.Stmt {
	open := p.cur
	p.blockDepth++
	p.next()
	s := &ast.SwitchStmt{Subject: p.parseExpr()}
	for {
		p.skipSeparators()
		if p.cur.Kind == token.KwCase {
			cstart := p.cur.Span.Start
			p.next()
			c := &ast.CaseClause{Value: p.parseExpr()}
			c.Body = p.parseBlock()
			c.Sp = p.span(cstart)
			s.Cases = append(s.Cases, c)
			continue
		}
		if p.cur.Kind == token.KwOtherwise {
			if s.HasDefault {
				p.errorf(p.cur.Span, "duplicate 'otherwise' in switch")
			}
			p.next()
			s.HasDefault = true
			s.Default = append(s.Default, p.parseBlock()...)
			continue
		}
		if p.cur.Kind == token.EOF || isBlockTerminator(p.cur.Kind) ||
			(p.cur.Kind == token.KwFunction && p.blockDepth > 0) {
			break
		}
		p.errorf(p.cur.Span, "expected 'case' or 'otherwise' in switch but found %s", describe(p.cur))
		before := p.cur.Span.Start.Offset
		p.parseBlock()
		if p.cur.Span.Start.Offset == before {
			break
		}
	}
	p.expectEnd(token.KwEndswitch, open)
	p.blockDepth--
	s.Sp = p.span(open.Span.Start)
	return s
}

func isStatementEnd(k token.Kind) bool {
	return k == token.Newline || k == token.Semicolon || k == token.Comma || k == token.EOF || isBlockTerminator(k)
}

func (p *parser) parseTry() ast.Stmt {
	open := p.cur
	p.blockDepth++
	p.next()
	s := &ast.TryStmt{}
	s.Body = p.parseBlock()
	if p.got(token.KwCatch) {
		s.HasCatch = true
		// "catch err" names the error variable when the identifier is alone
		// on the rest of the catch line; "catch, stmt" starts the handler.
		if p.cur.Kind == token.Ident && isStatementEnd(p.peek().Kind) {
			s.Ident = &ast.Ident{Sp: p.cur.Span, Name: p.cur.Text}
			p.declare(p.cur.Text)
			p.next()
		}
		s.Catch = p.parseBlock()
	}
	p.expectEnd(token.KwEndTryCatch, open)
	p.blockDepth--
	s.Sp = p.span(open.Span.Start)
	return s
}

func (p *parser) parseUnwindProtect() ast.Stmt {
	open := p.cur
	p.blockDepth++
	p.next()
	s := &ast.UnwindProtectStmt{}
	s.Body = p.parseBlock()
	if p.cur.Kind == token.KwUnwindProtectCleanup {
		p.next()
		s.Cleanup = p.parseBlock()
	} else {
		p.errorf(p.cur.Span, "expected 'unwind_protect_cleanup' for 'unwind_protect' from line %d but found %s",
			open.Span.Start.Line, describe(p.cur))
	}
	p.expectEnd(token.KwEndUnwindProtect, open)
	p.blockDepth--
	s.Sp = p.span(open.Span.Start)
	return s
}
