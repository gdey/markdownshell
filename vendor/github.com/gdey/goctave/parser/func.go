package parser

import (
	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/token"
)

// parseFunction parses a function definition. A function ends at "end" or
// "endfunction", or, in files that do not terminate their functions, at
// the next "function" keyword or the end of the file.
func (p *parser) parseFunction() ast.Stmt {
	start := p.cur.Span.Start
	p.next() // function
	fn := &ast.FunctionDef{}
	p.pushScope()
	p.parseSignature(fn)
	headerEnd := p.headerEnd

	savedBlocks, savedIndex := p.blockDepth, p.indexDepth
	p.blockDepth, p.indexDepth = 0, 0
	fn.Body = p.parseBlock()
	p.blockDepth, p.indexDepth = savedBlocks, savedIndex
	p.popScope()

	if p.cur.Kind == token.KwEnd || p.cur.Kind == token.KwEndfunction {
		p.next()
		fn.Terminated = true
		fn.Sp = p.span(start)
		return fn
	}
	// Not terminated: the functions parsed at the tail of the body are
	// really the following top-level functions of the file. Hand them to
	// the enclosing block. (If statements follow an inner function, the
	// inner functions stay nested.)
	first := len(fn.Body)
	for first > 0 {
		if _, ok := fn.Body[first-1].(*ast.FunctionDef); !ok {
			break
		}
		first--
	}
	fn.Sp = p.span(start)
	if first == len(fn.Body) {
		return fn
	}
	for _, s := range fn.Body[first:] {
		p.hoisted = append(p.hoisted, s.(*ast.FunctionDef))
	}
	fn.Body = fn.Body[:first:first]
	// The function now ends where its own last statement ends.
	end := headerEnd
	if first > 0 {
		end = fn.Body[first-1].Span().End
	}
	if end.Offset < start.Offset {
		end = start
	}
	fn.Sp = token.Span{Start: start, End: end}
	return fn
}

// parseSignature parses "[outputs] = name (params)" in all its forms into
// fn and declares the outputs and parameters in the current scope.
func (p *parser) parseSignature(fn *ast.FunctionDef) {
	if p.cur.Kind == token.LBracket {
		p.next()
		for p.cur.Kind == token.Ident {
			fn.Outputs = append(fn.Outputs, &ast.Ident{Sp: p.cur.Span, Name: p.cur.Text})
			p.next()
			if p.cur.Kind == token.Comma || p.cur.Kind == token.ImplicitComma {
				p.next()
			}
		}
		p.expect(token.RBracket)
		p.expect(token.Assign)
	}
	if p.cur.Kind != token.Ident {
		p.errorf(p.cur.Span, "expected function name but found %s", describe(p.cur))
		p.sync()
		p.headerEnd = p.span(p.prevEnd).End
		return
	}
	first := p.cur
	p.next()
	if len(fn.Outputs) == 0 && p.cur.Kind == token.Assign {
		fn.Outputs = []*ast.Ident{{Sp: first.Span, Name: first.Text}}
		p.next()
		if p.cur.Kind != token.Ident {
			p.errorf(p.cur.Span, "expected function name but found %s", describe(p.cur))
			p.headerEnd = p.span(p.prevEnd).End
			return
		}
		first = p.cur
		p.next()
	}
	fn.Name = first.Text
	fn.NameSpan = first.Span
	for p.cur.Kind == token.Dot {
		p.next()
		if p.cur.Kind != token.Ident {
			p.errorf(p.cur.Span, "expected name after '.' but found %s", describe(p.cur))
			break
		}
		fn.Name += "." + p.cur.Text
		fn.NameSpan.End = p.cur.Span.End
		p.next()
	}
	if p.got(token.LParen) {
		fn.Params = p.parseParams()
		p.expect(token.RParen)
	}
	p.headerEnd = p.span(p.prevEnd).End
	for _, o := range fn.Outputs {
		p.declare(o.Name)
	}
	for _, prm := range fn.Params {
		if !prm.Ignored {
			p.declare(prm.Name)
		}
	}
}

// parseClassdef parses a classdef block into a declaration tree.
func (p *parser) parseClassdef() ast.Stmt {
	open := p.cur
	p.blockDepth++
	p.next()
	c := &ast.Classdef{}
	if p.cur.Kind == token.LParen {
		c.Attrs = p.parseAttrs()
	}
	if p.cur.Kind == token.Ident {
		c.Name = p.cur.Text
		p.next()
	} else {
		p.errorf(p.cur.Span, "expected class name but found %s", describe(p.cur))
	}
	if p.got(token.Lt) {
		for {
			name, ok := p.parseDottedName()
			if !ok {
				break
			}
			c.Supers = append(c.Supers, name)
			if !p.got(token.And) {
				break
			}
		}
	}
	for {
		p.skipSeparators()
		bstart := p.cur
		switch p.cur.Kind {
		case token.KwProperties:
			p.next()
			b := &ast.PropertiesBlock{Attrs: p.parseOptAttrs()}
			b.Props = p.parseProperties()
			p.expectEnd(token.KwEndproperties, bstart)
			b.Sp = p.span(bstart.Span.Start)
			c.Properties = append(c.Properties, b)
			continue
		case token.KwMethods:
			p.next()
			b := &ast.MethodsBlock{Attrs: p.parseOptAttrs()}
			b.Funcs = p.parseMethods()
			p.expectEnd(token.KwEndmethods, bstart)
			b.Sp = p.span(bstart.Span.Start)
			c.Methods = append(c.Methods, b)
			continue
		case token.KwEvents:
			p.next()
			b := &ast.EventsBlock{Attrs: p.parseOptAttrs()}
			for {
				p.skipSeparators()
				if p.cur.Kind != token.Ident {
					break
				}
				b.Names = append(b.Names, &ast.Ident{Sp: p.cur.Span, Name: p.cur.Text})
				p.next()
			}
			p.expectEnd(token.KwEndevents, bstart)
			b.Sp = p.span(bstart.Span.Start)
			c.Events = append(c.Events, b)
			continue
		case token.KwEnumeration:
			p.next()
			b := &ast.EnumBlock{Attrs: p.parseOptAttrs()}
			for {
				p.skipSeparators()
				if p.cur.Kind != token.Ident {
					break
				}
				it := &ast.EnumItem{Name: p.cur.Text}
				istart := p.cur.Span.Start
				p.next()
				if p.got(token.LParen) {
					p.indexDepth++
					it.Args = p.parseArgs(token.RParen)
					p.indexDepth--
					p.expect(token.RParen)
				}
				it.Sp = p.span(istart)
				b.Items = append(b.Items, it)
			}
			p.expectEnd(token.KwEndenumeration, bstart)
			b.Sp = p.span(bstart.Span.Start)
			c.Enums = append(c.Enums, b)
			continue
		}
		if p.cur.Kind == token.EOF || isBlockTerminator(p.cur.Kind) {
			break
		}
		p.errorf(p.cur.Span, "expected 'properties', 'methods', 'events' or 'enumeration' in classdef but found %s", describe(p.cur))
		p.next()
		p.sync()
	}
	p.expectEnd(token.KwEndclassdef, open)
	p.blockDepth--
	c.Sp = p.span(open.Span.Start)
	return c
}

func (p *parser) parseDottedName() (string, bool) {
	if p.cur.Kind != token.Ident {
		p.errorf(p.cur.Span, "expected name but found %s", describe(p.cur))
		return "", false
	}
	name := p.cur.Text
	p.next()
	for p.cur.Kind == token.Dot && p.peek().Kind == token.Ident {
		p.next()
		name += "." + p.cur.Text
		p.next()
	}
	return name, true
}

func (p *parser) parseOptAttrs() []*ast.Attr {
	if p.cur.Kind == token.LParen {
		return p.parseAttrs()
	}
	return nil
}

// parseAttrs parses "(Name, ~Name, Name = value, ...)".
func (p *parser) parseAttrs() []*ast.Attr {
	var attrs []*ast.Attr
	p.next() // (
	for p.cur.Kind != token.RParen {
		start := p.cur.Span.Start
		a := &ast.Attr{}
		if p.got(token.Not) {
			a.Negated = true
		}
		if p.cur.Kind != token.Ident {
			p.errorf(p.cur.Span, "expected attribute name but found %s", describe(p.cur))
			break
		}
		a.Name = p.cur.Text
		p.next()
		if p.got(token.Assign) {
			a.Value = p.parseExpr()
		}
		a.Sp = p.span(start)
		attrs = append(attrs, a)
		if !p.got(token.Comma) {
			break
		}
	}
	p.expect(token.RParen)
	return attrs
}

// parseProperties parses the declarations of a properties block. Size,
// class and validator annotations between the name and "=" are skipped.
func (p *parser) parseProperties() []*ast.Property {
	var props []*ast.Property
	for {
		p.skipSeparators()
		if p.cur.Kind != token.Ident {
			if p.cur.Kind == token.EOF || isBlockTerminator(p.cur.Kind) || p.cur.Kind == token.KwFunction {
				return props
			}
			p.errorf(p.cur.Span, "expected property name but found %s", describe(p.cur))
			p.next()
			p.sync()
			continue
		}
		start := p.cur.Span.Start
		prop := &ast.Property{Name: p.cur.Text}
		p.next()
		for {
			k := p.cur.Kind
			if k == token.Assign || k == token.Newline || k == token.Semicolon || k == token.EOF || k.IsKeyword() {
				break
			}
			p.next()
		}
		if p.got(token.Assign) {
			prop.Default = p.parseExpr()
		}
		prop.Sp = p.span(start)
		props = append(props, prop)
		p.endStatement()
	}
}

// parseMethods parses the functions and bodiless signatures of a methods
// block.
func (p *parser) parseMethods() []*ast.FunctionDef {
	var funcs []*ast.FunctionDef
	for {
		p.skipSeparators()
		switch p.cur.Kind {
		case token.KwFunction:
			saved := p.blockDepth
			p.blockDepth = 0
			if fn, ok := p.parseFunction().(*ast.FunctionDef); ok {
				funcs = append(funcs, fn)
			}
			p.blockDepth = saved
			funcs = append(funcs, p.hoisted...)
			p.hoisted = nil
		case token.Ident, token.LBracket:
			start := p.cur.Span.Start
			fn := &ast.FunctionDef{Signature: true}
			p.pushScope()
			p.parseSignature(fn)
			p.popScope()
			fn.Sp = p.span(start)
			funcs = append(funcs, fn)
			p.endStatement()
		default:
			if p.cur.Kind == token.EOF || isBlockTerminator(p.cur.Kind) {
				return funcs
			}
			p.errorf(p.cur.Span, "expected method definition but found %s", describe(p.cur))
			p.next()
			p.sync()
		}
	}
}
