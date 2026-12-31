package parser

import (
	"math"
	"strconv"
	"strings"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/token"
)

// Binary operator precedence levels, lowest first. The range operator sits
// between comparison and additive operators and is handled separately.
const (
	precNone = iota
	precOrOr
	precAndAnd
	precOr
	precAnd
	precCompare
	precRange
	precAdd
	precMul
	precUnary
)

func binaryPrec(k token.Kind) int {
	switch k {
	case token.OrOr:
		return precOrOr
	case token.AndAnd:
		return precAndAnd
	case token.Or:
		return precOr
	case token.And:
		return precAnd
	case token.Lt, token.Le, token.Eq, token.Ne, token.Ge, token.Gt:
		return precCompare
	case token.Plus, token.Minus:
		return precAdd
	case token.Star, token.Slash, token.Backslash, token.DotStar, token.DotSlash, token.DotBackslash:
		return precMul
	}
	return precNone
}

func (p *parser) bad() ast.Expr {
	p.badPos = p.cur.Span.Start
	return &ast.BadExpr{Sp: token.Span{Start: p.cur.Span.Start, End: p.cur.Span.Start}}
}

// parseExpr parses an expression (without assignment).
func (p *parser) parseExpr() ast.Expr {
	if !p.enter() {
		p.leave()
		return p.bad()
	}
	defer p.leave()
	return p.parseBinary(precOrOr)
}

func (p *parser) parseBinary(level int) ast.Expr {
	switch level {
	case precRange:
		return p.parseRange()
	case precUnary:
		return p.parseUnary()
	}
	left := p.parseBinary(level + 1)
	links := 0
	defer func() { p.unlink(links) }()
	for binaryPrec(p.cur.Kind) == level {
		links++
		if !p.link(maxChain) {
			return left
		}
		op := p.cur.Kind
		p.next()
		right := p.parseBinary(level + 1)
		left = &ast.BinaryExpr{Sp: left.Span().Join(right.Span()), Op: op, X: left, Y: right}
	}
	return left
}

func (p *parser) parseRange() ast.Expr {
	left := p.parseBinary(precAdd)
	links := 0
	defer func() { p.unlink(links) }()
	for p.cur.Kind == token.Colon {
		links++
		if !p.link(maxChain) {
			return left
		}
		p.next()
		second := p.parseBinary(precAdd)
		r := &ast.RangeExpr{Start: left, Stop: second}
		if p.cur.Kind == token.Colon {
			p.next()
			r.Step = second
			r.Stop = p.parseBinary(precAdd)
		}
		r.Sp = left.Span().Join(r.Stop.Span())
		left = r
	}
	return left
}

func (p *parser) parseUnary() ast.Expr {
	switch p.cur.Kind {
	case token.Plus, token.Minus, token.Not, token.Inc, token.Dec:
		if !p.enter() {
			p.leave()
			return p.bad()
		}
		defer p.leave()
		start := p.cur.Span.Start
		op := p.cur.Kind
		p.next()
		x := p.parseUnary()
		return p.makeUnary(start, op, x)
	}
	return p.parsePower()
}

func (p *parser) makeUnary(start token.Pos, op token.Kind, x ast.Expr) ast.Expr {
	sp := token.Span{Start: start, End: x.Span().End}
	if op == token.Inc || op == token.Dec {
		// ++ and -- need something that can be assigned to; Octave
		// reports anything else when it sees the token after the operand.
		if !isLvalueShape(x) {
			if _, bad := x.(*ast.BadExpr); !bad {
				p.errorf(p.cur.Span, "invalid operand of prefix %s", op)
			}
		}
	}
	return &ast.UnaryExpr{Sp: sp, Op: op, X: x}
}

// isLvalueShape reports whether e has the shape of an assignment target:
// an identifier followed by any index and field operations.
func isLvalueShape(e ast.Expr) bool {
	for {
		switch t := e.(type) {
		case *ast.IndexExpr:
			e = t.X
		case *ast.FieldExpr:
			e = t.X
		case *ast.Ident:
			return true
		default:
			return false
		}
	}
}

// startsOperand reports whether a token of kind k can begin an operand.
func startsOperand(k token.Kind) bool {
	switch k {
	case token.Ident, token.Number, token.String, token.LParen, token.LBracket,
		token.LBrace, token.At, token.Not, token.Plus, token.Minus, token.Inc,
		token.Dec, token.EndIndex:
		return true
	}
	return false
}

// parsePower parses the highest binary level: power operators, transposes
// and postfix increments, all left-associative, on top of indexing.
func (p *parser) parsePower() ast.Expr {
	left := p.parsePostfixBase()
	links := 0
	defer func() { p.sunlink(links) }()
	for {
		links++
		if !p.link(maxSuffixChain) {
			return left
		}
		switch p.cur.Kind {
		case token.Caret, token.Pow, token.DotCaret, token.DotPow:
			op := p.cur.Kind
			// ** and .** are alternative spellings of ^ and .^.
			if op == token.Pow {
				op = token.Caret
			} else if op == token.DotPow {
				op = token.DotCaret
			}
			p.next()
			right := p.parsePowerOperand()
			left = &ast.BinaryExpr{Sp: left.Span().Join(right.Span()), Op: op, X: left, Y: right}
		case token.Transpose, token.DotTranspose:
			sp := left.Span()
			sp.End = p.cur.Span.End
			left = &ast.PostfixExpr{Sp: sp, Op: p.cur.Kind, X: left}
			p.next()
		case token.Inc, token.Dec:
			// After an operand ++ and -- are always the postfix
			// operators ("x++1" is an error, not x + +1).
			sp := left.Span()
			sp.End = p.cur.Span.End
			left = &ast.PostfixExpr{Sp: sp, Op: p.cur.Kind, X: left}
			p.next()
		case token.LParen, token.LBrace, token.Dot:
			left = p.parseSuffix(left)
		default:
			return left
		}
	}
}

// parsePowerOperand parses the right operand of a power operator, which
// may carry prefix operators (2^-1) but no trailing power or transpose.
func (p *parser) parsePowerOperand() ast.Expr {
	switch p.cur.Kind {
	case token.Plus, token.Minus, token.Not, token.Inc, token.Dec:
		if !p.enter() {
			p.leave()
			return p.bad()
		}
		defer p.leave()
		start := p.cur.Span.Start
		op := p.cur.Kind
		p.next()
		return p.makeUnary(start, op, p.parsePowerOperand())
	}
	return p.parsePostfixBase()
}

// parsePostfixBase parses a primary expression followed by any number of
// index and field-access suffixes.
func (p *parser) parsePostfixBase() ast.Expr {
	x := p.parsePrimary()
	links := 0
	for p.cur.Kind == token.LParen || p.cur.Kind == token.LBrace || p.cur.Kind == token.Dot {
		links++
		if !p.link(maxSuffixChain) {
			break
		}
		x = p.parseSuffix(x)
	}
	p.sunlink(links)
	return x
}

// parseSuffix parses one "(args)", "{args}", ".name" or ".(expr)" applied
// to x. The current token is "(", "{" or ".".
func (p *parser) parseSuffix(x ast.Expr) ast.Expr {
	start := x.Span().Start
	switch p.cur.Kind {
	case token.LParen:
		p.next()
		p.indexDepth++
		args := p.parseArgs(token.RParen)
		p.indexDepth--
		p.expect(token.RParen)
		return &ast.IndexExpr{Sp: p.span(start), X: x, Kind: ast.IndexParen, Args: args}
	case token.LBrace:
		p.next()
		p.indexDepth++
		args := p.parseArgs(token.RBrace)
		p.indexDepth--
		p.expect(token.RBrace)
		return &ast.IndexExpr{Sp: p.span(start), X: x, Kind: ast.IndexBrace, Args: args}
	}
	// token.Dot
	p.next()
	switch p.cur.Kind {
	case token.Ident:
		f := &ast.FieldExpr{X: x, Name: p.cur.Text, NameSpan: p.cur.Span}
		p.next()
		f.Sp = p.span(start)
		return f
	case token.LParen:
		p.next()
		saved := p.indexDepth
		p.indexDepth = 0
		dyn := p.parseExpr()
		p.indexDepth = saved
		p.expect(token.RParen)
		return &ast.FieldExpr{Sp: p.span(start), X: x, Dyn: dyn}
	}
	p.errorf(p.cur.Span, "expected field name after '.' but found %s", describe(p.cur))
	dyn := p.bad()
	return &ast.FieldExpr{Sp: p.span(start), X: x, Dyn: dyn}
}

// parseArgs parses index or call arguments up to, not including, closer.
func (p *parser) parseArgs(closer token.Kind) []ast.Expr {
	var args []ast.Expr
	brace := closer == token.RBrace
	for brace && p.cur.Kind == token.Newline {
		p.next()
	}
	if p.cur.Kind == closer {
		return nil
	}
	for {
		if p.cur.Kind == token.Colon && p.isArgEnd(p.peek().Kind, closer) {
			args = append(args, &ast.MagicColon{Sp: p.cur.Span})
			p.next()
		} else {
			args = append(args, p.parseExpr())
		}
		for brace && p.cur.Kind == token.Newline {
			p.next()
		}
		if p.cur.Kind == token.Comma || (brace && p.cur.Kind == token.ImplicitComma) {
			p.next()
			for brace && p.cur.Kind == token.Newline {
				p.next()
			}
			continue
		}
		return args
	}
}

func (p *parser) isArgEnd(k, closer token.Kind) bool {
	return k == token.Comma || k == closer || (closer == token.RBrace && k == token.ImplicitComma)
}

func (p *parser) parsePrimary() ast.Expr {
	if !p.enter() {
		p.leave()
		return p.bad()
	}
	defer p.leave()
	t := p.cur
	switch t.Kind {
	case token.Ident:
		p.next()
		return &ast.Ident{Sp: t.Span, Name: t.Text}
	case token.Number:
		p.next()
		return parseNumber(t)
	case token.String:
		p.next()
		return &ast.String{Sp: t.Span, Value: t.Value, DoubleQuoted: strings.HasPrefix(t.Text, `"`)}
	case token.EndIndex:
		p.next()
		if p.indexDepth == 0 {
			// Octave notices when it reads the token after "end".
			p.errorf(p.cur.Span, "'end' is only valid inside an index expression")
		}
		return &ast.EndExpr{Sp: t.Span}
	case token.LParen:
		p.next()
		x := p.parseExpr()
		if p.cur.Kind.IsAssignOp() {
			// Assignment used as a value: (x = expr).
			op := p.cur.Kind
			lhs, bracketed := p.toLHS(x)
			p.next()
			rhs := p.parseAssignRHS()
			x = &ast.AssignExpr{Sp: x.Span().Join(rhs.Span()), LHS: lhs, Bracketed: bracketed, Op: op, RHS: rhs}
		}
		p.expect(token.RParen)
		return &ast.ParenExpr{Sp: p.span(t.Span.Start), X: x}
	case token.LBracket:
		p.next()
		rows := p.parseRows(token.RBracket)
		return &ast.MatrixExpr{Sp: p.span(t.Span.Start), Rows: rows}
	case token.LBrace:
		p.next()
		rows := p.parseRows(token.RBrace)
		return &ast.CellExpr{Sp: p.span(t.Span.Start), Rows: rows}
	case token.At:
		return p.parseHandle()
	}
	p.errorf(t.Span, "unexpected %s", describe(t))
	return p.bad()
}

// parseRows parses the rows of a matrix or cell literal and consumes the
// closing bracket.
func (p *parser) parseRows(closer token.Kind) [][]ast.Expr {
	var rows [][]ast.Expr
	var row []ast.Expr
	sawNewline := false
	flush := func() {
		if len(row) > 0 {
			rows = append(rows, row)
			row = nil
		}
	}
	for {
		switch p.cur.Kind {
		case closer:
			p.next()
			flush()
			return rows
		case token.EOF:
			p.errorf(p.cur.Span, "expected %s but found %s", describeKind(closer), describe(p.cur))
			flush()
			return rows
		case token.Semicolon, token.Newline:
			if p.cur.Kind == token.Newline {
				sawNewline = true
			}
			p.next()
			flush()
			continue
		case token.Comma, token.ImplicitComma:
			// A comma before the first element of a row is ignored.
			if len(row) > 0 {
				p.errorf(p.cur.Span, "unexpected %s", describe(p.cur))
			}
			p.next()
			continue
		}
		var elem ast.Expr
		if p.cur.Kind == token.Not && closer == token.RBracket {
			if k := p.peek().Kind; k == token.Comma || k == token.ImplicitComma || k == closer {
				elem = &ast.Placeholder{Sp: p.cur.Span}
				p.placeholders++
				p.next()
			}
		}
		if elem == nil {
			elem = p.parseExpr()
			if p.cur.Kind.IsAssignOp() && !sawNewline {
				// Assignment used as an element: [w = 2, 3]. After a line
				// break an "=" far more likely belongs to the statement
				// following an unclosed bracket, which is reported.
				op := p.cur.Kind
				lhs, bracketed := p.toLHS(elem)
				p.next()
				rhs := p.parseAssignRHS()
				elem = &ast.AssignExpr{Sp: elem.Span().Join(rhs.Span()), LHS: lhs, Bracketed: bracketed, Op: op, RHS: rhs}
			}
		}
		row = append(row, elem)
		switch p.cur.Kind {
		case token.Comma, token.ImplicitComma:
			p.next()
			// A trailing separator before the end of a row is allowed.
		case token.Semicolon, token.Newline, closer:
		default:
			p.errorf(p.cur.Span, "expected ',', ';' or %s but found %s", describeKind(closer), describe(p.cur))
			flush()
			return rows
		}
	}
}

// parseHandle parses "@name", "@pkg.name" or an anonymous function.
func (p *parser) parseHandle() ast.Expr {
	start := p.cur.Span.Start
	p.next() // @
	switch p.cur.Kind {
	case token.LParen:
		p.next()
		fn := &ast.AnonFunc{Params: p.parseParams()}
		p.expect(token.RParen)
		saved := p.indexDepth
		p.indexDepth = 0
		fn.Body = p.parseExpr()
		p.indexDepth = saved
		fn.Sp = p.span(start)
		return fn
	case token.Ident:
		name := p.cur.Text
		p.next()
		for p.cur.Kind == token.Dot && p.peek().Kind == token.Ident {
			p.next()
			name += "." + p.cur.Text
			p.next()
		}
		return &ast.FuncHandle{Sp: p.span(start), Name: name}
	}
	p.errorf(p.cur.Span, "expected function name or '(' after '@' but found %s", describe(p.cur))
	return p.bad()
}

// parseParams parses a parameter list up to, not including, ")".
func (p *parser) parseParams() []*ast.Param {
	var params []*ast.Param
	for {
		switch p.cur.Kind {
		case token.Ident:
			prm := &ast.Param{Sp: p.cur.Span, Name: p.cur.Text}
			p.next()
			if p.cur.Kind == token.Assign {
				p.next()
				prm.Default = p.parseExpr()
				prm.Sp = p.span(prm.Sp.Start)
			}
			params = append(params, prm)
		case token.Not:
			params = append(params, &ast.Param{Sp: p.cur.Span, Name: "~", Ignored: true})
			p.next()
		case token.RParen:
			return params
		default:
			p.errorf(p.cur.Span, "invalid parameter list")
			return params
		}
		if !p.got(token.Comma) {
			if p.cur.Kind != token.RParen {
				p.errorf(p.cur.Span, "invalid parameter list")
			}
			return params
		}
	}
}

// parseNumber converts a Number token into its node.
func parseNumber(t token.Token) *ast.Number {
	n := &ast.Number{Sp: t.Span, Text: t.Text, Base: 10}
	s := strings.ReplaceAll(t.Text, "_", "")
	if len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X' || s[1] == 'b' || s[1] == 'B') {
		n.Base = 16
		if s[1] == 'b' || s[1] == 'B' {
			n.Base = 2
		}
		digits := s[2:]
		if i := strings.IndexAny(digits, "us"); i >= 0 {
			n.Suffix = digits[i:]
			digits = digits[:i]
		}
		n.IsInt = true
		v := 0.0
		for i := 0; i < len(digits); i++ {
			v = v*float64(n.Base) + float64(hexDigit(digits[i]))
		}
		n.Value = v
		if u, err := strconv.ParseUint(digits, n.Base, 64); err == nil {
			n.Uint, n.Exact = u, true
		}
		return n
	}
	if c := s[len(s)-1]; c == 'i' || c == 'j' || c == 'I' || c == 'J' {
		n.IsImag = true
		s = s[:len(s)-1]
	}
	n.IsInt = !strings.ContainsAny(s, ".eEdD")
	if strings.ContainsAny(s, "dD") {
		s = strings.Map(func(r rune) rune {
			if r == 'd' || r == 'D' {
				return 'e'
			}
			return r
		}, s)
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil && !math.IsInf(v, 0) {
		v = math.NaN()
	}
	if v == 0 && underflows(s) {
		// Octave reports a literal too small for a double as Inf.
		v = math.Inf(1)
	}
	n.Value = v
	if n.IsInt {
		if u, err := strconv.ParseUint(s, 10, 64); err == nil {
			n.Uint, n.Exact = u, true
		}
	}
	return n
}

// underflows reports whether the decimal literal s, which converted to
// zero, has a nonzero digit in its mantissa.
func underflows(s string) bool {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == 'e' || c == 'E':
			return false
		case c >= '1' && c <= '9':
			return true
		}
	}
	return false
}

func hexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return 0
}
