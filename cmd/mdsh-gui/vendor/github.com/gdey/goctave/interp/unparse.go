package interp

import (
	"strings"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/token"
)

// unparseAnon renders an anonymous function the way Octave prints it:
// "@(x, y) x .^ 2 + f (y)".
func unparseAnon(a *ast.AnonFunc) string {
	var sb strings.Builder
	unparseParams(&sb, a)
	sb.WriteByte(' ')
	unparse(&sb, a.Body)
	return sb.String()
}

func unparseParams(sb *strings.Builder, a *ast.AnonFunc) {
	sb.WriteString("@(")
	for i, p := range a.Params {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(p.Name)
	}
	sb.WriteByte(')')
}

// isLiteral reports whether e is a number or string literal.
func isLiteral(e ast.Expr) bool {
	switch e.(type) {
	case *ast.Number, *ast.String:
		return true
	}
	return false
}

// allLiteral reports whether every element of a matrix or cell literal is
// a number or string literal; Octave folds such a literal into a constant
// and prints it in parentheses.
func allLiteral(rows [][]ast.Expr) bool {
	n := 0
	for _, r := range rows {
		for _, x := range r {
			if !isLiteral(x) {
				return false
			}
			n++
		}
	}
	return n > 0
}

// Unparse renders an expression in Octave's normalised style (binary
// operators surrounded by blanks, a blank before an argument list).
func Unparse(e ast.Expr) string {
	if a, ok := e.(*ast.AnonFunc); ok {
		return unparseAnon(a)
	}
	var sb strings.Builder
	unparse(&sb, e)
	return sb.String()
}

func unparseList(sb *strings.Builder, list []ast.Expr) {
	for i, x := range list {
		if i > 0 {
			sb.WriteString(", ")
		}
		unparse(sb, x)
	}
}

func unparseRows(sb *strings.Builder, rows [][]ast.Expr) {
	for i, r := range rows {
		if i > 0 {
			sb.WriteString("; ")
		}
		unparseList(sb, r)
	}
}

func opText(k token.Kind) string {
	switch k {
	case token.Ne:
		return "!="
	case token.Not:
		return "!"
	case token.Pow:
		return "^"
	case token.DotPow:
		return ".^"
	}
	return k.String()
}

func unparse(sb *strings.Builder, e ast.Expr) {
	switch e := e.(type) {
	case *ast.Ident:
		sb.WriteString(e.Name)
	case *ast.Number:
		text := e.Text
		if e.Base == 16 || e.Base == 2 {
			// Octave prints only the digits of a hexadecimal or binary
			// literal.
			if len(text) > 2 {
				text = text[2:]
			}
		}
		sb.WriteString(text)
	case *ast.String:
		if e.DoubleQuoted {
			sb.WriteByte('"')
			sb.WriteString(escapeDQ(e.Value))
			sb.WriteByte('"')
		} else {
			// The text between the quotes is printed as is.
			sb.WriteByte('\'')
			sb.WriteString(e.Value)
			sb.WriteByte('\'')
		}
	case *ast.BinaryExpr:
		unparse(sb, e.X)
		sb.WriteByte(' ')
		sb.WriteString(opText(e.Op))
		sb.WriteByte(' ')
		unparse(sb, e.Y)
	case *ast.UnaryExpr:
		sb.WriteString(opText(e.Op))
		unparse(sb, e.X)
	case *ast.PostfixExpr:
		unparse(sb, e.X)
		sb.WriteString(opText(e.Op))
	case *ast.ParenExpr:
		sb.WriteByte('(')
		unparse(sb, e.X)
		sb.WriteByte(')')
	case *ast.IndexExpr:
		unparse(sb, e.X)
		if e.Kind == ast.IndexBrace {
			sb.WriteString(" {")
			unparseList(sb, e.Args)
			sb.WriteByte('}')
		} else {
			sb.WriteString(" (")
			unparseList(sb, e.Args)
			sb.WriteByte(')')
		}
	case *ast.FieldExpr:
		unparse(sb, e.X)
		sb.WriteByte('.')
		if e.Dyn != nil {
			// The expression of a dynamic field keeps the parentheses
			// it was written in, inside the ones of the ".( )" syntax.
			sb.WriteString("((")
			unparse(sb, e.Dyn)
			sb.WriteString("))")
		} else {
			sb.WriteString(e.Name)
		}
	case *ast.RangeExpr:
		unparse(sb, e.Start)
		sb.WriteByte(':')
		if e.Step != nil {
			unparse(sb, e.Step)
			sb.WriteByte(':')
		}
		unparse(sb, e.Stop)
	case *ast.MatrixExpr:
		switch {
		case len(e.Rows) == 0:
			// Octave prints an empty matrix literal as an empty cell.
			sb.WriteString("{}")
		case allLiteral(e.Rows):
			sb.WriteString("([")
			unparseRows(sb, e.Rows)
			sb.WriteString("])")
		default:
			sb.WriteByte('[')
			unparseRows(sb, e.Rows)
			sb.WriteByte(']')
		}
	case *ast.CellExpr:
		if allLiteral(e.Rows) {
			sb.WriteString("({")
			unparseRows(sb, e.Rows)
			sb.WriteString("})")
		} else {
			sb.WriteByte('{')
			unparseRows(sb, e.Rows)
			sb.WriteByte('}')
		}
	case *ast.AnonFunc:
		// A nested anonymous function has no blank after its parameters.
		unparseParams(sb, e)
		unparse(sb, e.Body)
	case *ast.FuncHandle:
		sb.WriteByte('@')
		sb.WriteString(e.Name)
	case *ast.MagicColon:
		sb.WriteByte(':')
	case *ast.EndExpr:
		sb.WriteString("end")
	case *ast.Placeholder:
		sb.WriteByte('~')
	case *ast.AssignExpr:
		if e.Bracketed {
			sb.WriteByte('[')
			unparseList(sb, e.LHS)
			sb.WriteByte(']')
		} else {
			unparseList(sb, e.LHS)
		}
		sb.WriteByte(' ')
		sb.WriteString(opText(e.Op))
		sb.WriteByte(' ')
		unparse(sb, e.RHS)
	default:
		sb.WriteString("<?>")
	}
}

func escapeDQ(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\n':
			sb.WriteString(`\n`)
		case '\t':
			sb.WriteString(`\t`)
		case '\r':
			sb.WriteString(`\r`)
		case '\\':
			sb.WriteString(`\\`)
		case '"':
			sb.WriteString(`\"`)
		case 0:
			sb.WriteString(`\0`)
		case 7:
			sb.WriteString(`\a`)
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}
