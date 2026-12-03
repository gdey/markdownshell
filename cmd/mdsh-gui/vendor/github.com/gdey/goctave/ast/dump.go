package ast

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gdey/goctave/token"
)

// Dump returns a stable, indented S-expression rendering of the tree
// rooted at n, intended for tests and debugging. Expressions are written
// on one line; statements nest with two-space indentation. A statement
// whose output is suppressed is followed by ";".
//
//	x = a(1)' + 2;   =>   (assign x (+ (' (index a 1)) 2));
func Dump(n Node) string {
	var d dumper
	d.node(n, 0)
	return d.b.String()
}

type dumper struct {
	b strings.Builder
}

func (d *dumper) indent(depth int) {
	for i := 0; i < depth; i++ {
		d.b.WriteString("  ")
	}
}

// nl starts a new line indented for depth.
func (d *dumper) nl(depth int) {
	d.b.WriteByte('\n')
	d.indent(depth)
}

func (d *dumper) body(list []Stmt, depth int) {
	for _, s := range list {
		d.nl(depth)
		d.node(s, depth)
	}
}

func suffix(suppressed bool) string {
	if suppressed {
		return ";"
	}
	return ""
}

// node writes n; the caller has already written the indentation of the
// first line, and depth is the nesting depth of n itself.
func (d *dumper) node(n Node, depth int) {
	if n == nil || isNilNode(n) {
		d.b.WriteString("nil")
		return
	}
	w := &d.b
	switch n := n.(type) {
	case Expr:
		d.expr(n)
	case *File:
		w.WriteString("(file")
		d.body(n.Body, depth+1)
		w.WriteString(")")
	case *Comment:
		fmt.Fprintf(w, "(comment %s)", strconv.Quote(n.Text))
	case *ExprStmt:
		w.WriteString("(expr ")
		d.expr(n.X)
		w.WriteString(")" + suffix(n.Suppressed))
	case *AssignStmt:
		w.WriteString("(assign ")
		if n.Op != token.Assign {
			w.WriteString(n.Op.String() + " ")
		}
		d.lhs(n.LHS, n.Bracketed)
		w.WriteString(" ")
		d.expr(n.RHS)
		w.WriteString(")" + suffix(n.Suppressed))
	case *IncDecStmt:
		w.WriteString("(incdec ")
		if n.Prefix {
			w.WriteString("pre")
		}
		w.WriteString(n.Op.String() + " ")
		d.expr(n.X)
		w.WriteString(")" + suffix(n.Suppressed))
	case *IfStmt:
		w.WriteString("(if")
		for _, c := range n.Clauses {
			d.nl(depth + 1)
			d.node(c, depth+1)
		}
		if n.HasElse {
			d.nl(depth + 1)
			w.WriteString("(else")
			d.body(n.Else, depth+2)
			w.WriteString(")")
		}
		w.WriteString(")")
	case *IfClause:
		w.WriteString("(clause ")
		d.expr(n.Cond)
		d.body(n.Body, depth+1)
		w.WriteString(")")
	case *WhileStmt:
		w.WriteString("(while ")
		d.expr(n.Cond)
		d.body(n.Body, depth+1)
		w.WriteString(")")
	case *DoUntilStmt:
		w.WriteString("(do")
		d.body(n.Body, depth+1)
		d.nl(depth + 1)
		w.WriteString("(until ")
		d.expr(n.Cond)
		w.WriteString("))")
	case *ForStmt:
		if n.Parallel {
			w.WriteString("(parfor ")
		} else {
			w.WriteString("(for ")
		}
		d.lhs(n.Vars, len(n.Vars) != 1)
		w.WriteString(" ")
		d.expr(n.Iter)
		if n.MaxWorkers != nil {
			w.WriteString(" ")
			d.expr(n.MaxWorkers)
		}
		d.body(n.Body, depth+1)
		w.WriteString(")")
	case *SwitchStmt:
		w.WriteString("(switch ")
		d.expr(n.Subject)
		for _, c := range n.Cases {
			d.nl(depth + 1)
			d.node(c, depth+1)
		}
		if n.HasDefault {
			d.nl(depth + 1)
			w.WriteString("(otherwise")
			d.body(n.Default, depth+2)
			w.WriteString(")")
		}
		w.WriteString(")")
	case *CaseClause:
		w.WriteString("(case ")
		d.expr(n.Value)
		d.body(n.Body, depth+1)
		w.WriteString(")")
	case *BreakStmt:
		w.WriteString("(break)")
	case *ContinueStmt:
		w.WriteString("(continue)")
	case *ReturnStmt:
		w.WriteString("(return)")
	case *DeclStmt:
		w.WriteString("(" + n.Kind.String())
		for _, dc := range n.Decls {
			w.WriteString(" ")
			d.node(dc, depth)
		}
		w.WriteString(")" + suffix(n.Suppressed))
	case *Decl:
		if n.Init == nil {
			d.expr(n.Name)
		} else {
			w.WriteString("(= ")
			d.expr(n.Name)
			w.WriteString(" ")
			d.expr(n.Init)
			w.WriteString(")")
		}
	case *TryStmt:
		w.WriteString("(try")
		d.body(n.Body, depth+1)
		if n.HasCatch {
			d.nl(depth + 1)
			w.WriteString("(catch")
			if n.Ident != nil {
				w.WriteString(" " + n.Ident.Name)
			}
			d.body(n.Catch, depth+2)
			w.WriteString(")")
		}
		w.WriteString(")")
	case *UnwindProtectStmt:
		w.WriteString("(unwind_protect")
		d.body(n.Body, depth+1)
		d.nl(depth + 1)
		w.WriteString("(cleanup")
		d.body(n.Cleanup, depth+2)
		w.WriteString("))")
	case *CommandStmt:
		w.WriteString("(command ")
		d.expr(n.Name)
		for _, a := range n.Args {
			w.WriteString(" ")
			d.node(a, depth)
		}
		w.WriteString(")" + suffix(n.Suppressed))
	case *CommandArg:
		w.WriteString(strconv.Quote(n.Value))
	case *FunctionDef:
		if n.Signature {
			w.WriteString("(signature ")
		} else {
			w.WriteString("(function ")
		}
		w.WriteString(n.Name)
		w.WriteString(" (outputs")
		for _, o := range n.Outputs {
			w.WriteString(" " + o.Name)
		}
		w.WriteString(") ")
		d.params(n.Params)
		d.body(n.Body, depth+1)
		w.WriteString(")")
	case *Param:
		w.WriteString(n.Name)
	case *Classdef:
		w.WriteString("(classdef " + n.Name)
		d.attrs(n.Attrs)
		if len(n.Supers) > 0 {
			w.WriteString(" (supers " + strings.Join(n.Supers, " ") + ")")
		}
		for _, b := range n.Properties {
			d.nl(depth + 1)
			d.node(b, depth+1)
		}
		for _, b := range n.Methods {
			d.nl(depth + 1)
			d.node(b, depth+1)
		}
		for _, b := range n.Events {
			d.nl(depth + 1)
			d.node(b, depth+1)
		}
		for _, b := range n.Enums {
			d.nl(depth + 1)
			d.node(b, depth+1)
		}
		w.WriteString(")")
	case *Attr:
		switch {
		case n.Value != nil:
			w.WriteString("(= " + n.Name + " ")
			d.expr(n.Value)
			w.WriteString(")")
		case n.Negated:
			w.WriteString("(! " + n.Name + ")")
		default:
			w.WriteString(n.Name)
		}
	case *PropertiesBlock:
		w.WriteString("(properties")
		d.attrs(n.Attrs)
		for _, p := range n.Props {
			d.nl(depth + 1)
			d.node(p, depth+1)
		}
		w.WriteString(")")
	case *Property:
		w.WriteString("(prop " + n.Name)
		if n.Default != nil {
			w.WriteString(" ")
			d.expr(n.Default)
		}
		w.WriteString(")")
	case *MethodsBlock:
		w.WriteString("(methods")
		d.attrs(n.Attrs)
		for _, f := range n.Funcs {
			d.nl(depth + 1)
			d.node(f, depth+1)
		}
		w.WriteString(")")
	case *EventsBlock:
		w.WriteString("(events")
		d.attrs(n.Attrs)
		for _, id := range n.Names {
			d.nl(depth + 1)
			w.WriteString("(event " + id.Name + ")")
		}
		w.WriteString(")")
	case *EnumBlock:
		w.WriteString("(enumeration")
		d.attrs(n.Attrs)
		for _, it := range n.Items {
			d.nl(depth + 1)
			d.node(it, depth+1)
		}
		w.WriteString(")")
	case *EnumItem:
		w.WriteString("(enum " + n.Name)
		for _, a := range n.Args {
			w.WriteString(" ")
			d.expr(a)
		}
		w.WriteString(")")
	default:
		fmt.Fprintf(w, "(unknown %T)", n)
	}
}

func (d *dumper) attrs(list []*Attr) {
	if len(list) == 0 {
		return
	}
	d.b.WriteString(" (attrs")
	for _, a := range list {
		d.b.WriteString(" ")
		d.node(a, 0)
	}
	d.b.WriteString(")")
}

func (d *dumper) params(list []*Param) {
	d.b.WriteString("(params")
	for _, p := range list {
		d.b.WriteString(" " + p.Name)
		if p.Default != nil {
			d.b.WriteString("=")
			d.expr(p.Default)
		}
	}
	d.b.WriteString(")")
}

func (d *dumper) lhs(list []Expr, bracketed bool) {
	if !bracketed && len(list) == 1 {
		d.expr(list[0])
		return
	}
	d.b.WriteString("[")
	for i, e := range list {
		if i > 0 {
			d.b.WriteString(" ")
		}
		d.expr(e)
	}
	d.b.WriteString("]")
}

func (d *dumper) list(head string, list []Expr) {
	d.b.WriteString("(" + head)
	for _, e := range list {
		d.b.WriteString(" ")
		d.expr(e)
	}
	d.b.WriteString(")")
}

func (d *dumper) rows(head string, rows [][]Expr) {
	d.b.WriteString("(" + head)
	for _, r := range rows {
		d.b.WriteString(" ")
		d.list("row", r)
	}
	d.b.WriteString(")")
}

func (d *dumper) expr(e Expr) {
	w := &d.b
	if e == nil || isNilNode(e) {
		w.WriteString("nil")
		return
	}
	switch e := e.(type) {
	case *Ident:
		w.WriteString(e.Name)
	case *Number:
		w.WriteString(e.Text)
	case *String:
		q := strconv.Quote(e.Value)
		if e.DoubleQuoted {
			w.WriteString(q)
		} else {
			w.WriteString("'" + q[1:len(q)-1] + "'")
		}
	case *BinaryExpr:
		w.WriteString("(" + e.Op.String() + " ")
		d.expr(e.X)
		w.WriteString(" ")
		d.expr(e.Y)
		w.WriteString(")")
	case *UnaryExpr:
		op := e.Op.String()
		if e.Op == token.Inc || e.Op == token.Dec {
			op = "pre" + op
		}
		w.WriteString("(" + op + " ")
		d.expr(e.X)
		w.WriteString(")")
	case *PostfixExpr:
		op := e.Op.String()
		if e.Op == token.Inc || e.Op == token.Dec {
			op = "post" + op
		}
		w.WriteString("(" + op + " ")
		d.expr(e.X)
		w.WriteString(")")
	case *ParenExpr:
		w.WriteString("(paren ")
		d.expr(e.X)
		w.WriteString(")")
	case *IndexExpr:
		head := "index"
		if e.Kind == IndexBrace {
			head = "cellindex"
		}
		w.WriteString("(" + head + " ")
		d.expr(e.X)
		for _, a := range e.Args {
			w.WriteString(" ")
			d.expr(a)
		}
		w.WriteString(")")
	case *FieldExpr:
		if e.Dyn != nil {
			w.WriteString("(dynfield ")
			d.expr(e.X)
			w.WriteString(" ")
			d.expr(e.Dyn)
		} else {
			w.WriteString("(field ")
			d.expr(e.X)
			w.WriteString(" " + e.Name)
		}
		w.WriteString(")")
	case *RangeExpr:
		w.WriteString("(range ")
		d.expr(e.Start)
		if e.Step != nil {
			w.WriteString(" ")
			d.expr(e.Step)
		}
		w.WriteString(" ")
		d.expr(e.Stop)
		w.WriteString(")")
	case *MatrixExpr:
		d.rows("matrix", e.Rows)
	case *CellExpr:
		d.rows("cell", e.Rows)
	case *AnonFunc:
		w.WriteString("(anon ")
		d.params(e.Params)
		w.WriteString(" ")
		d.expr(e.Body)
		w.WriteString(")")
	case *FuncHandle:
		w.WriteString("(handle " + e.Name + ")")
	case *MagicColon:
		w.WriteString(":")
	case *EndExpr:
		w.WriteString("end")
	case *Placeholder:
		w.WriteString("~")
	case *BadExpr:
		w.WriteString("(bad)")
	case *AssignExpr:
		w.WriteString("(" + e.Op.String() + " ")
		d.lhs(e.LHS, e.Bracketed)
		w.WriteString(" ")
		d.expr(e.RHS)
		w.WriteString(")")
	default:
		fmt.Fprintf(w, "(unknown %T)", e)
	}
}
