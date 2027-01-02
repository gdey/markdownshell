// Package token defines the lexical tokens of the GNU Octave language and
// the source positions attached to them.
package token

import "fmt"

// Kind identifies the type of a token.
type Kind int

// The token kinds.
const (
	Illegal Kind = iota // a byte sequence that cannot start any token
	EOF                 // end of input (zero width)

	// Trivia: tokens that carry no syntactic meaning.
	Whitespace   // run of spaces and tabs
	LineBreak    // newline with no syntactic meaning (inside parentheses)
	Comment      // % or # comment up to, not including, the newline
	BlockComment // %{ ... %} or #{ ... #} block comment
	Continuation // "..." (or legacy "\") through the end of its line

	// Separators with meaning.
	Newline       // newline that ends a statement or a matrix row
	ImplicitComma // zero-width element separator made by whitespace in [] or {}

	// Literals and names.
	Ident   // identifier
	Number  // numeric literal
	String  // single- or double-quoted string; Value holds the decoded text
	CmdWord // one word of a command-syntax statement; Value holds the text

	// Operators.
	Plus         // +
	Minus        // -
	Star         // *
	Slash        // /
	Backslash    // \
	Caret        // ^
	Pow          // **
	DotStar      // .*
	DotSlash     // ./
	DotBackslash // .\
	DotCaret     // .^
	DotPow       // .**
	Transpose    // '
	DotTranspose // .'
	Eq           // ==
	Ne           // != or ~=
	Lt           // <
	Le           // <=
	Gt           // >
	Ge           // >=
	AndAnd       // &&
	OrOr         // ||
	And          // &
	Or           // |
	Not          // ! or ~
	Inc          // ++
	Dec          // --
	Assign       // =
	AddAssign    // +=
	SubAssign    // -=
	MulAssign    // *=
	DivAssign    // /=
	PowAssign    // ^=
	OrAssign     // |=
	AndAssign    // &=
	ElMulAssign  // .*=
	ElDivAssign  // ./=
	ElLDivAssign // .\=
	ElPowAssign  // .^=
	At           // @
	Colon        // :
	Comma        // ,
	Semicolon    // ;
	Dot          // . (field access)
	LParen       // (
	RParen       // )
	LBracket     // [
	RBracket     // ]
	LBrace       // {
	RBrace       // }
	EndIndex     // "end" used inside an index expression

	// Keywords.
	KwIf
	KwElseif
	KwElse
	KwEnd
	KwEndif
	KwWhile
	KwEndwhile
	KwFor
	KwEndfor
	KwParfor
	KwEndparfor
	KwDo
	KwUntil
	KwSwitch
	KwCase
	KwOtherwise
	KwEndswitch
	KwFunction
	KwEndfunction
	KwReturn
	KwBreak
	KwContinue
	KwGlobal
	KwPersistent
	KwTry
	KwCatch
	KwEndTryCatch
	KwUnwindProtect
	KwUnwindProtectCleanup
	KwEndUnwindProtect
	KwClassdef
	KwEndclassdef
	KwProperties
	KwEndproperties
	KwMethods
	KwEndmethods
	KwEvents
	KwEndevents
	KwEnumeration
	KwEndenumeration

	kindCount
)

var kindNames = [kindCount]string{
	Illegal:       "ILLEGAL",
	EOF:           "EOF",
	Whitespace:    "WHITESPACE",
	LineBreak:     "LINEBREAK",
	Comment:       "COMMENT",
	BlockComment:  "BLOCKCOMMENT",
	Continuation:  "CONTINUATION",
	Newline:       "NEWLINE",
	ImplicitComma: "IMPLICIT_COMMA",
	Ident:         "IDENT",
	Number:        "NUMBER",
	String:        "STRING",
	CmdWord:       "CMDWORD",
	Plus:          "+",
	Minus:         "-",
	Star:          "*",
	Slash:         "/",
	Backslash:     "\\",
	Caret:         "^",
	Pow:           "**",
	DotStar:       ".*",
	DotSlash:      "./",
	DotBackslash:  ".\\",
	DotCaret:      ".^",
	DotPow:        ".**",
	Transpose:     "'",
	DotTranspose:  ".'",
	Eq:            "==",
	Ne:            "!=",
	Lt:            "<",
	Le:            "<=",
	Gt:            ">",
	Ge:            ">=",
	AndAnd:        "&&",
	OrOr:          "||",
	And:           "&",
	Or:            "|",
	Not:           "!",
	Inc:           "++",
	Dec:           "--",
	Assign:        "=",
	AddAssign:     "+=",
	SubAssign:     "-=",
	MulAssign:     "*=",
	DivAssign:     "/=",
	PowAssign:     "^=",
	OrAssign:      "|=",
	AndAssign:     "&=",
	ElMulAssign:   ".*=",
	ElDivAssign:   "./=",
	ElLDivAssign:  ".\\=",
	ElPowAssign:   ".^=",
	At:            "@",
	Colon:         ":",
	Comma:         ",",
	Semicolon:     ";",
	Dot:           ".",
	LParen:        "(",
	RParen:        ")",
	LBracket:      "[",
	RBracket:      "]",
	LBrace:        "{",
	RBrace:        "}",
	EndIndex:      "END_INDEX",

	KwIf:                   "if",
	KwElseif:               "elseif",
	KwElse:                 "else",
	KwEnd:                  "end",
	KwEndif:                "endif",
	KwWhile:                "while",
	KwEndwhile:             "endwhile",
	KwFor:                  "for",
	KwEndfor:               "endfor",
	KwParfor:               "parfor",
	KwEndparfor:            "endparfor",
	KwDo:                   "do",
	KwUntil:                "until",
	KwSwitch:               "switch",
	KwCase:                 "case",
	KwOtherwise:            "otherwise",
	KwEndswitch:            "endswitch",
	KwFunction:             "function",
	KwEndfunction:          "endfunction",
	KwReturn:               "return",
	KwBreak:                "break",
	KwContinue:             "continue",
	KwGlobal:               "global",
	KwPersistent:           "persistent",
	KwTry:                  "try",
	KwCatch:                "catch",
	KwEndTryCatch:          "end_try_catch",
	KwUnwindProtect:        "unwind_protect",
	KwUnwindProtectCleanup: "unwind_protect_cleanup",
	KwEndUnwindProtect:     "end_unwind_protect",
	KwClassdef:             "classdef",
	KwEndclassdef:          "endclassdef",
	KwProperties:           "properties",
	KwEndproperties:        "endproperties",
	KwMethods:              "methods",
	KwEndmethods:           "endmethods",
	KwEvents:               "events",
	KwEndevents:            "endevents",
	KwEnumeration:          "enumeration",
	KwEndenumeration:       "endenumeration",
}

// String returns the operator or keyword spelling for kinds that have a
// fixed spelling, and an upper-case name for the others.
func (k Kind) String() string {
	if k >= 0 && k < kindCount && kindNames[k] != "" {
		return kindNames[k]
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// IsTrivia reports whether k is whitespace, an insignificant line break, a
// comment or a continuation marker.
func (k Kind) IsTrivia() bool { return k >= Whitespace && k <= Continuation }

// IsKeyword reports whether k is a reserved word (EndIndex is not one).
func (k Kind) IsKeyword() bool { return k >= KwIf && k < kindCount }

// IsOperator reports whether k is an operator symbol (arithmetic,
// comparison, logical, assignment, transpose, @ or :).
func (k Kind) IsOperator() bool { return k >= Plus && k <= Colon }

// IsAssignOp reports whether k is = or a compound assignment operator.
func (k Kind) IsAssignOp() bool { return k >= Assign && k <= ElPowAssign }

// IsClassdefSection reports whether k is one of the words that are reserved
// only inside a classdef block (properties, methods, events, enumeration and
// their end forms).
func (k Kind) IsClassdefSection() bool { return k >= KwProperties && k <= KwEndenumeration }

// IsBlockEnd reports whether k is a keyword that closes a block: "end" or
// one of its specific spellings (endif, endwhile, end_try_catch, ...).
func (k Kind) IsBlockEnd() bool {
	switch k {
	case KwEnd, KwEndif, KwEndwhile, KwEndfor, KwEndparfor, KwEndswitch,
		KwEndfunction, KwEndTryCatch, KwEndUnwindProtect, KwEndclassdef,
		KwEndproperties, KwEndmethods, KwEndevents, KwEndenumeration:
		return true
	}
	return false
}

var keywords = func() map[string]Kind {
	m := make(map[string]Kind)
	for k := KwIf; k < kindCount; k++ {
		m[kindNames[k]] = k
	}
	return m
}()

// Lookup returns the keyword kind for name, or Ident when name is not a
// reserved word. The classdef section words are returned as keywords; the
// lexer decides from context whether they are reserved.
func Lookup(name string) Kind {
	if k, ok := keywords[name]; ok {
		return k
	}
	return Ident
}

// Keywords returns the spellings of all reserved words in a fixed order.
func Keywords() []string {
	out := make([]string, 0, int(kindCount-KwIf))
	for k := KwIf; k < kindCount; k++ {
		out = append(out, kindNames[k])
	}
	return out
}

// Pos is a position in the source text.
type Pos struct {
	Offset int // byte offset, starting at 0
	Line   int // line number, starting at 1
	Col    int // byte column within the line, starting at 1
}

// String formats the position as "line:col".
func (p Pos) String() string { return fmt.Sprintf("%d:%d", p.Line, p.Col) }

// IsValid reports whether the position has been set.
func (p Pos) IsValid() bool { return p.Line > 0 }

// Span is the half-open source range [Start, End).
type Span struct {
	Start, End Pos
}

// String formats the span as "line:col-line:col".
func (s Span) String() string { return s.Start.String() + "-" + s.End.String() }

// Len returns the length of the span in bytes.
func (s Span) Len() int { return s.End.Offset - s.Start.Offset }

// Join returns the smallest span covering both s and o.
func (s Span) Join(o Span) Span {
	r := s
	if o.Start.Offset < r.Start.Offset {
		r.Start = o.Start
	}
	if o.End.Offset > r.End.Offset {
		r.End = o.End
	}
	return r
}

// Token is one lexical element of the source.
type Token struct {
	Kind Kind
	Span Span
	// Text is the exact source text of the token.
	Text string
	// Value is the decoded content for String and CmdWord tokens (escape
	// sequences and quote doubling resolved); it is empty for other kinds.
	Value string
}

// String formats the token for diagnostics.
func (t Token) String() string {
	switch t.Kind {
	case Ident, Number, String, CmdWord, Illegal, Comment:
		return fmt.Sprintf("%s(%q)", t.Kind, t.Text)
	}
	return t.Kind.String()
}
