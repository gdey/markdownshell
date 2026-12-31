// Package ast declares the syntax tree for GNU Octave source.
//
// Every node records the source span it covers. Statement nodes that can
// print a result record whether the output was suppressed with ";".
// Whether "a(1)" is a call or an index is not known until run time, so
// both are an IndexExpr.
package ast

import (
	"github.com/gdey/goctave/internal/watomic"

	"github.com/gdey/goctave/token"
)

// Node is implemented by every syntax tree node.
type Node interface {
	// Span returns the source range the node covers.
	Span() token.Span
}

// Expr is implemented by expression nodes.
type Expr interface {
	Node
	exprNode()
}

// Stmt is implemented by statement nodes.
type Stmt interface {
	Node
	stmtNode()
}

// File is a parsed source file or source string.
type File struct {
	Sp   token.Span
	Name string
	// Body holds the top-level items in source order: statements,
	// *FunctionDef and *Classdef nodes.
	Body []Stmt
	// Functions lists the top-level function definitions (the same nodes
	// that appear in Body), in source order.
	Functions []*FunctionDef
	// Comments lists every comment in source order.
	Comments []*Comment
}

// Comment is a line or block comment.
type Comment struct {
	Sp    token.Span
	Text  string // source text including the comment characters
	Block bool   // %{ ... %} block comment
}

// ----- statements -----

// ExprStmt is an expression evaluated as a statement.
type ExprStmt struct {
	Sp         token.Span
	X          Expr
	Suppressed bool // terminated by ";"
}

// AssignStmt is an assignment: "x = e", "[a, b, ~] = e" or a compound
// assignment such as "x += e".
type AssignStmt struct {
	evalCache
	Sp token.Span
	// LHS holds the targets: Ident, IndexExpr, FieldExpr or Placeholder.
	LHS []Expr
	// Bracketed reports whether the targets were written in brackets.
	Bracketed bool
	// Op is token.Assign or a compound operator (token.AddAssign, ...).
	Op         token.Kind
	RHS        Expr
	Suppressed bool
}

// IncDecStmt is "x++", "x--", "++x" or "--x" used as a statement.
type IncDecStmt struct {
	Sp         token.Span
	X          Expr
	Op         token.Kind // token.Inc or token.Dec
	Prefix     bool
	Suppressed bool
}

// IfStmt is an if / elseif / else statement.
type IfStmt struct {
	evalCache
	Sp      token.Span
	Clauses []*IfClause // the "if" clause followed by any "elseif" clauses
	Else    []Stmt
	HasElse bool
}

// IfClause is the condition and body of an "if" or "elseif".
type IfClause struct {
	Sp   token.Span
	Cond Expr
	Body []Stmt
}

// WhileStmt is a while loop.
type WhileStmt struct {
	evalCache
	Sp   token.Span
	Cond Expr
	Body []Stmt
}

// DoUntilStmt is a do ... until loop.
type DoUntilStmt struct {
	Sp   token.Span
	Body []Stmt
	Cond Expr
}

// ForStmt is a for or parfor loop.
type ForStmt struct {
	evalCache
	Sp token.Span
	// Vars holds the loop variable; "for [val, key] = s" has two entries.
	Vars []Expr
	Iter Expr
	// MaxWorkers is the optional second argument of "parfor (i = r, n)".
	MaxWorkers Expr
	Body       []Stmt
	Parallel   bool // parfor
}

// SwitchStmt is a switch statement.
type SwitchStmt struct {
	Sp         token.Span
	Subject    Expr
	Cases      []*CaseClause
	Default    []Stmt
	HasDefault bool
}

// CaseClause is one "case" of a switch. A case matching several values has
// a CellExpr as Value.
type CaseClause struct {
	Sp    token.Span
	Value Expr
	Body  []Stmt
}

// BreakStmt is a "break" statement.
type BreakStmt struct{ Sp token.Span }

// ContinueStmt is a "continue" statement.
type ContinueStmt struct{ Sp token.Span }

// ReturnStmt is a "return" statement.
type ReturnStmt struct{ Sp token.Span }

// DeclStmt is a "global" or "persistent" declaration.
type DeclStmt struct {
	Sp         token.Span
	Kind       token.Kind // token.KwGlobal or token.KwPersistent
	Decls      []*Decl
	Suppressed bool
}

// Decl is one name in a declaration with its optional initialiser.
type Decl struct {
	Sp   token.Span
	Name *Ident
	Init Expr // nil when absent
}

// TryStmt is a try / catch statement.
type TryStmt struct {
	Sp       token.Span
	Body     []Stmt
	Ident    *Ident // error variable of "catch err", or nil
	Catch    []Stmt
	HasCatch bool
}

// UnwindProtectStmt is an unwind_protect / unwind_protect_cleanup block.
type UnwindProtectStmt struct {
	Sp      token.Span
	Body    []Stmt
	Cleanup []Stmt
}

// CommandStmt is a command-syntax statement: "hold on" means hold("on").
type CommandStmt struct {
	Sp         token.Span
	Name       *Ident
	Args       []*CommandArg
	Suppressed bool
}

// CommandArg is one word of a command-syntax statement.
type CommandArg struct {
	Sp    token.Span
	Value string // the word with quotes removed
	Raw   string // the word as written
}

// FunctionDef is a function definition. Nested functions appear as
// statements in Body.
type FunctionDef struct {
	Sp       token.Span
	Name     string // may be dotted: "set.prop", "get.prop"
	NameSpan token.Span
	Outputs  []*Ident
	Params   []*Param
	Body     []Stmt
	// Terminated reports whether the definition was closed by an explicit
	// "end" or "endfunction" rather than by the next function or the end
	// of the file.
	Terminated bool
	// Signature marks a declaration without a body (a method signature in
	// a classdef methods block).
	Signature bool
}

// Param is a function or anonymous-function parameter.
type Param struct {
	Sp      token.Span
	Name    string // "~" when Ignored
	Ignored bool
	// Default is the initialiser of "name = expr"; plain Octave has none,
	// so it is normally nil.
	Default Expr
}

// Classdef is a classdef block.
type Classdef struct {
	Sp         token.Span
	Name       string
	Attrs      []*Attr
	Supers     []string
	Properties []*PropertiesBlock
	Methods    []*MethodsBlock
	Events     []*EventsBlock
	Enums      []*EnumBlock
}

// Attr is an attribute in a classdef attribute list: "Name", "~Name" or
// "Name = value".
type Attr struct {
	Sp      token.Span
	Name    string
	Value   Expr // nil when absent
	Negated bool
}

// PropertiesBlock is a properties ... end block.
type PropertiesBlock struct {
	Sp    token.Span
	Attrs []*Attr
	Props []*Property
}

// Property is one property declaration.
type Property struct {
	Sp      token.Span
	Name    string
	Default Expr // nil when absent
}

// MethodsBlock is a methods ... end block.
type MethodsBlock struct {
	Sp    token.Span
	Attrs []*Attr
	Funcs []*FunctionDef
}

// EventsBlock is an events ... end block.
type EventsBlock struct {
	Sp    token.Span
	Attrs []*Attr
	Names []*Ident
}

// EnumBlock is an enumeration ... end block.
type EnumBlock struct {
	Sp    token.Span
	Attrs []*Attr
	Items []*EnumItem
}

// EnumItem is one enumeration member with its constructor arguments.
type EnumItem struct {
	Sp   token.Span
	Name string
	Args []Expr
}

// ----- expressions -----

// Ident is an identifier.
type Ident struct {
	Sp     token.Span
	Name   string
	cache  watomic.Pointer[any] // see EvalCache
	vcache watomic.Pointer[any] // see VarCache
}

// Number is a numeric literal.
type Number struct {
	Sp     token.Span
	Value  float64 // magnitude; the imaginary part when IsImag
	IsImag bool    // has an i, j, I or J suffix
	IsInt  bool    // written without fraction or exponent
	Base   int     // 10, 16 or 2
	Text   string  // literal as written
	// Suffix is the integer-class suffix of a hexadecimal or binary
	// literal ("u8", "s16", ...), or "".
	Suffix string
	// Uint is the exact value of an integer literal that fits in 64 bits
	// (Exact reports that it does); Value is only its nearest double.
	Uint  uint64
	Exact bool
	cache watomic.Pointer[any] // see EvalCache
}

// String is a string literal.
type String struct {
	Sp           token.Span
	Value        string // decoded content
	DoubleQuoted bool
	cache        watomic.Pointer[any] // see EvalCache
}

// BinaryExpr is a binary operation. Op is the operator token kind; both
// spellings of "not equal" are token.Ne.
type BinaryExpr struct {
	Sp   token.Span
	Op   token.Kind
	X, Y Expr
}

// UnaryExpr is a prefix operation: + - ! (token.Not) ++ --.
type UnaryExpr struct {
	Sp token.Span
	Op token.Kind
	X  Expr
}

// PostfixExpr is a postfix operation: ' (token.Transpose), .'
// (token.DotTranspose), ++ or --.
type PostfixExpr struct {
	Sp token.Span
	Op token.Kind
	X  Expr
}

// ParenExpr is a parenthesised expression.
type ParenExpr struct {
	Sp token.Span
	X  Expr
}

// IndexKind distinguishes "a(...)" from "a{...}".
type IndexKind int

// The index kinds.
const (
	IndexParen IndexKind = iota // a(...): index or call
	IndexBrace                  // a{...}: cell content index
)

// IndexExpr is an index or call expression. Args may contain MagicColon
// and, nested anywhere inside, EndExpr nodes.
type IndexExpr struct {
	Sp   token.Span
	X    Expr
	Kind IndexKind
	Args []Expr
}

// FieldExpr is a field access: "x.name" or the dynamic "x.(expr)".
type FieldExpr struct {
	Sp       token.Span
	X        Expr
	Name     string // static field name; empty for a dynamic field
	NameSpan token.Span
	Dyn      Expr // dynamic field expression, or nil
}

// RangeExpr is "start:stop" or "start:step:stop".
type RangeExpr struct {
	Sp    token.Span
	Start Expr
	Step  Expr // nil when absent
	Stop  Expr
}

// MatrixExpr is a matrix literal "[...]".
type MatrixExpr struct {
	Sp   token.Span
	Rows [][]Expr
}

// CellExpr is a cell array literal "{...}".
type CellExpr struct {
	Sp   token.Span
	Rows [][]Expr
}

// AnonFunc is an anonymous function "@(params) body".
type AnonFunc struct {
	Sp     token.Span
	Params []*Param
	Body   Expr
}

// FuncHandle is a function handle "@name" or "@pkg.name".
type FuncHandle struct {
	Sp   token.Span
	Name string
}

// MagicColon is a bare ":" used as an index argument.
type MagicColon struct{ Sp token.Span }

// EndExpr is "end" used inside an index expression.
type EndExpr struct{ Sp token.Span }

// Placeholder is "~" used as an ignored assignment target.
type Placeholder struct{ Sp token.Span }

// BadExpr stands in for an expression that could not be parsed; the parser
// has reported an error for it.
type BadExpr struct{ Sp token.Span }

// AssignExpr is an assignment used as an expression, as in
// "while ((line = fgetl (f)) != -1)" or the right side of "a = b = 1".
type AssignExpr struct {
	Sp        token.Span
	LHS       []Expr
	Bracketed bool
	Op        token.Kind
	RHS       Expr
}

// Span returns the source range of the node.
func (n *File) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *Comment) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *ExprStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *AssignStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *IncDecStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *IfStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *IfClause) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *WhileStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *DoUntilStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *ForStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *SwitchStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *CaseClause) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *BreakStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *ContinueStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *ReturnStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *DeclStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *Decl) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *TryStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *UnwindProtectStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *CommandStmt) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *CommandArg) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *FunctionDef) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *Param) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *Classdef) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *Attr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *PropertiesBlock) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *Property) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *MethodsBlock) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *EventsBlock) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *EnumBlock) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *EnumItem) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *Ident) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *Number) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *String) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *BinaryExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *UnaryExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *PostfixExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *ParenExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *IndexExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *FieldExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *RangeExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *MatrixExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *CellExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *AnonFunc) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *FuncHandle) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *MagicColon) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *EndExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *Placeholder) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *AssignExpr) Span() token.Span { return n.Sp }

// Span returns the source range of the node.
func (n *BadExpr) Span() token.Span { return n.Sp }

func (*ExprStmt) stmtNode()          {}
func (*AssignStmt) stmtNode()        {}
func (*IncDecStmt) stmtNode()        {}
func (*IfStmt) stmtNode()            {}
func (*WhileStmt) stmtNode()         {}
func (*DoUntilStmt) stmtNode()       {}
func (*ForStmt) stmtNode()           {}
func (*SwitchStmt) stmtNode()        {}
func (*BreakStmt) stmtNode()         {}
func (*ContinueStmt) stmtNode()      {}
func (*ReturnStmt) stmtNode()        {}
func (*DeclStmt) stmtNode()          {}
func (*TryStmt) stmtNode()           {}
func (*UnwindProtectStmt) stmtNode() {}
func (*CommandStmt) stmtNode()       {}
func (*FunctionDef) stmtNode()       {}
func (*Classdef) stmtNode()          {}

func (*Ident) exprNode()       {}
func (*Number) exprNode()      {}
func (*String) exprNode()      {}
func (*BinaryExpr) exprNode()  {}
func (*UnaryExpr) exprNode()   {}
func (*PostfixExpr) exprNode() {}
func (*ParenExpr) exprNode()   {}
func (*IndexExpr) exprNode()   {}
func (*FieldExpr) exprNode()   {}
func (*RangeExpr) exprNode()   {}
func (*MatrixExpr) exprNode()  {}
func (*CellExpr) exprNode()    {}
func (*AnonFunc) exprNode()    {}
func (*FuncHandle) exprNode()  {}
func (*MagicColon) exprNode()  {}
func (*EndExpr) exprNode()     {}
func (*Placeholder) exprNode() {}
func (*AssignExpr) exprNode()  {}
func (*BadExpr) exprNode()     {}

// EvalCache returns the value an evaluator stored for this literal with
// SetEvalCache, or nil. A literal always evaluates to the same value, so an
// interpreter may compute it once; the value must be immutable (shared),
// because one parsed file can be evaluated by several interpreters at once.
func (n *Number) EvalCache() any {
	if p := n.cache.Load(); p != nil {
		return *p
	}
	return nil
}

// SetEvalCache stores v as the evaluated value of the literal (see EvalCache).
func (n *Number) SetEvalCache(v any) { n.cache.Store(&v) }

// EvalCache is Number.EvalCache for string literals.
func (n *String) EvalCache() any {
	if p := n.cache.Load(); p != nil {
		return *p
	}
	return nil
}

// SetEvalCache stores v as the evaluated value of the literal (see EvalCache).
func (n *String) SetEvalCache(v any) { n.cache.Store(&v) }

// EvalCache returns what an evaluator stored for this identifier with
// SetEvalCache, or nil. An interpreter uses it to remember which function
// a call site resolved to; the stored value must record whatever it depends
// on, because one parsed file can be evaluated by several interpreters.
func (n *Ident) EvalCache() any {
	if p := n.cache.Load(); p != nil {
		return *p
	}
	return nil
}

// SetEvalCache stores v for the identifier (see EvalCache).
func (n *Ident) SetEvalCache(v any) { n.cache.Store(&v) }

// VarCache returns what an evaluator stored with SetVarCache, or nil: the
// interpreter keeps the slot of the variable the identifier names (it is
// separate from EvalCache, because one identifier can name a variable at
// one time and a function at another).
func (n *Ident) VarCache() any {
	if p := n.vcache.Load(); p != nil {
		return *p
	}
	return nil
}

// SetVarCache stores v for the identifier (see VarCache).
func (n *Ident) SetVarCache(v any) { n.vcache.Store(&v) }

// evalCache is embedded in the nodes an evaluator may attach a compiled
// form to (see EvalCache).
type evalCache struct{ p watomic.Pointer[any] }

// EvalCache returns what an evaluator stored with SetEvalCache, or nil.
// The interpreter keeps the compiled form of the statement there; it must
// not depend on the interpreter that built it, since a parsed file can be
// shared between interpreters.
func (c *evalCache) EvalCache() any {
	if p := c.p.Load(); p != nil {
		return *p
	}
	return nil
}

// SetEvalCache stores v for the node (see EvalCache).
func (c *evalCache) SetEvalCache(v any) { c.p.Store(&v) }
