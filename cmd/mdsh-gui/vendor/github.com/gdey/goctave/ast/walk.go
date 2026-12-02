package ast

// Visitor is called by Walk for each node. If Visit returns a non-nil
// Visitor w, Walk visits the children of the node with w and then calls
// w.Visit(nil).
type Visitor interface {
	Visit(n Node) (w Visitor)
}

// Walk traverses the tree rooted at n in depth-first source order. Comments
// are not part of the traversal; they are available from File.Comments.
func Walk(v Visitor, n Node) {
	if n == nil || isNilNode(n) {
		return
	}
	if v = v.Visit(n); v == nil {
		return
	}
	for _, c := range Children(n) {
		Walk(v, c)
	}
	v.Visit(nil)
}

type inspector func(Node) bool

func (f inspector) Visit(n Node) Visitor {
	if f(n) {
		return f
	}
	return nil
}

// Inspect traverses the tree rooted at n in depth-first order, calling
// f(node) for each node. If f returns true, Inspect visits the children and
// then calls f(nil).
func Inspect(n Node, f func(Node) bool) {
	Walk(inspector(f), n)
}

// Children returns the direct child nodes of n in source order.
func Children(n Node) []Node {
	var out []Node
	add := func(c Node) {
		if c != nil && !isNilNode(c) {
			out = append(out, c)
		}
	}
	exprs := func(list []Expr) {
		for _, e := range list {
			add(e)
		}
	}
	stmts := func(list []Stmt) {
		for _, s := range list {
			add(s)
		}
	}
	attrs := func(list []*Attr) {
		for _, a := range list {
			add(a)
		}
	}
	params := func(list []*Param) {
		for _, p := range list {
			add(p)
		}
	}
	switch n := n.(type) {
	case *File:
		stmts(n.Body)
	case *ExprStmt:
		add(n.X)
	case *AssignStmt:
		exprs(n.LHS)
		add(n.RHS)
	case *IncDecStmt:
		add(n.X)
	case *IfStmt:
		for _, c := range n.Clauses {
			add(c)
		}
		stmts(n.Else)
	case *IfClause:
		add(n.Cond)
		stmts(n.Body)
	case *WhileStmt:
		add(n.Cond)
		stmts(n.Body)
	case *DoUntilStmt:
		stmts(n.Body)
		add(n.Cond)
	case *ForStmt:
		exprs(n.Vars)
		add(n.Iter)
		add(n.MaxWorkers)
		stmts(n.Body)
	case *SwitchStmt:
		add(n.Subject)
		for _, c := range n.Cases {
			add(c)
		}
		stmts(n.Default)
	case *CaseClause:
		add(n.Value)
		stmts(n.Body)
	case *DeclStmt:
		for _, d := range n.Decls {
			add(d)
		}
	case *Decl:
		add(n.Name)
		add(n.Init)
	case *TryStmt:
		stmts(n.Body)
		add(n.Ident)
		stmts(n.Catch)
	case *UnwindProtectStmt:
		stmts(n.Body)
		stmts(n.Cleanup)
	case *CommandStmt:
		add(n.Name)
		for _, a := range n.Args {
			add(a)
		}
	case *FunctionDef:
		for _, o := range n.Outputs {
			add(o)
		}
		params(n.Params)
		stmts(n.Body)
	case *Param:
		add(n.Default)
	case *Classdef:
		attrs(n.Attrs)
		for _, b := range n.Properties {
			add(b)
		}
		for _, b := range n.Methods {
			add(b)
		}
		for _, b := range n.Events {
			add(b)
		}
		for _, b := range n.Enums {
			add(b)
		}
	case *Attr:
		add(n.Value)
	case *PropertiesBlock:
		attrs(n.Attrs)
		for _, p := range n.Props {
			add(p)
		}
	case *Property:
		add(n.Default)
	case *MethodsBlock:
		attrs(n.Attrs)
		for _, f := range n.Funcs {
			add(f)
		}
	case *EventsBlock:
		attrs(n.Attrs)
		for _, id := range n.Names {
			add(id)
		}
	case *EnumBlock:
		attrs(n.Attrs)
		for _, it := range n.Items {
			add(it)
		}
	case *EnumItem:
		exprs(n.Args)
	case *BinaryExpr:
		add(n.X)
		add(n.Y)
	case *UnaryExpr:
		add(n.X)
	case *PostfixExpr:
		add(n.X)
	case *ParenExpr:
		add(n.X)
	case *IndexExpr:
		add(n.X)
		exprs(n.Args)
	case *FieldExpr:
		add(n.X)
		add(n.Dyn)
	case *RangeExpr:
		add(n.Start)
		add(n.Step)
		add(n.Stop)
	case *MatrixExpr:
		for _, r := range n.Rows {
			exprs(r)
		}
	case *CellExpr:
		for _, r := range n.Rows {
			exprs(r)
		}
	case *AnonFunc:
		params(n.Params)
		add(n.Body)
	case *AssignExpr:
		exprs(n.LHS)
		add(n.RHS)
	}
	return out
}

// isNilNode reports whether n is an interface holding a nil pointer.
func isNilNode(n Node) bool {
	switch n := n.(type) {
	case *File:
		return n == nil
	case *Comment:
		return n == nil
	case *ExprStmt:
		return n == nil
	case *AssignStmt:
		return n == nil
	case *IncDecStmt:
		return n == nil
	case *IfStmt:
		return n == nil
	case *IfClause:
		return n == nil
	case *WhileStmt:
		return n == nil
	case *DoUntilStmt:
		return n == nil
	case *ForStmt:
		return n == nil
	case *SwitchStmt:
		return n == nil
	case *CaseClause:
		return n == nil
	case *BreakStmt:
		return n == nil
	case *ContinueStmt:
		return n == nil
	case *ReturnStmt:
		return n == nil
	case *DeclStmt:
		return n == nil
	case *Decl:
		return n == nil
	case *TryStmt:
		return n == nil
	case *UnwindProtectStmt:
		return n == nil
	case *CommandStmt:
		return n == nil
	case *CommandArg:
		return n == nil
	case *FunctionDef:
		return n == nil
	case *Param:
		return n == nil
	case *Classdef:
		return n == nil
	case *Attr:
		return n == nil
	case *PropertiesBlock:
		return n == nil
	case *Property:
		return n == nil
	case *MethodsBlock:
		return n == nil
	case *EventsBlock:
		return n == nil
	case *EnumBlock:
		return n == nil
	case *EnumItem:
		return n == nil
	case *Ident:
		return n == nil
	case *Number:
		return n == nil
	case *String:
		return n == nil
	case *BinaryExpr:
		return n == nil
	case *UnaryExpr:
		return n == nil
	case *PostfixExpr:
		return n == nil
	case *ParenExpr:
		return n == nil
	case *IndexExpr:
		return n == nil
	case *FieldExpr:
		return n == nil
	case *RangeExpr:
		return n == nil
	case *MatrixExpr:
		return n == nil
	case *CellExpr:
		return n == nil
	case *AnonFunc:
		return n == nil
	case *FuncHandle:
		return n == nil
	case *MagicColon:
		return n == nil
	case *EndExpr:
		return n == nil
	case *Placeholder:
		return n == nil
	case *AssignExpr:
		return n == nil
	case *BadExpr:
		return n == nil
	}
	return false
}
