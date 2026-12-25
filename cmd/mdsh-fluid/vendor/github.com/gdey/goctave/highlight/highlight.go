// Package highlight classifies Octave source text for syntax highlighting
// and renders it as HTML or ANSI-coloured text.
//
// Classification is based on the lexer alone, so it works on source with
// syntax errors, and the resulting spans always cover the input exactly.
package highlight

import (
	"github.com/gdey/goctave/lexer"
	"github.com/gdey/goctave/token"
)

// Class is the highlighting category of a span of source text.
type Class int

// The highlighting classes.
const (
	Whitespace  Class = iota // blanks and line breaks
	Keyword                  // reserved words, and "end" inside an index
	Identifier               // variable and field names
	Function                 // name in call position, after @, or a known function
	Number                   // numeric literals
	String                   // string literals
	Comment                  // line and block comments, text after "..."
	Operator                 // operators
	Punctuation              // brackets, commas, semicolons, field dots
	Command                  // argument words of a command-syntax statement
	Error                    // invalid characters and unterminated strings
)

var classNames = [...]string{
	Whitespace:  "whitespace",
	Keyword:     "keyword",
	Identifier:  "identifier",
	Function:    "function",
	Number:      "number",
	String:      "string",
	Comment:     "comment",
	Operator:    "operator",
	Punctuation: "punctuation",
	Command:     "command",
	Error:       "error",
}

// String returns the lower-case class name used in CSS class names.
func (c Class) String() string {
	if c >= 0 && int(c) < len(classNames) {
		return classNames[c]
	}
	return "unknown"
}

// Span is a classified range of the source: bytes [Start, End).
type Span struct {
	Start, End int
	Class      Class
}

// Options configures classification and rendering.
type Options struct {
	// KnownFunctions lists names to classify as Function wherever they
	// appear as plain identifiers (unless the source assigns to them).
	KnownFunctions []string
	// KnownVars lists names that are variables: they are never treated as
	// commands or functions.
	KnownVars []string
	// ClassPrefix is prepended to class names in HTML output; the default
	// is "oct-".
	ClassPrefix string
	// Fragment makes HTML return only the spans, without the enclosing
	// <pre class="oct-code"><code> element.
	Fragment bool
}

// Classify splits src into classified spans. The spans are in order, do
// not overlap and cover every byte of src; adjacent spans have different
// classes.
func Classify(src []byte, opts Options) []Span {
	lx := lexer.New(src)
	for _, v := range opts.KnownVars {
		lx.AddVariable(v)
	}
	var toks []token.Token
	for {
		t := lx.Next()
		if t.Kind == token.EOF {
			break
		}
		toks = append(toks, t)
	}
	known := make(map[string]bool, len(opts.KnownFunctions))
	for _, f := range opts.KnownFunctions {
		known[f] = true
	}
	bad := make(map[int]bool)
	for _, e := range lx.Errors() {
		bad[e.Span.Start.Offset] = true
	}

	// Indices of significant tokens, to look at neighbours.
	sig := make([]int, 0, len(toks))
	for i, t := range toks {
		if !t.Kind.IsTrivia() && t.Kind != token.ImplicitComma {
			sig = append(sig, i)
		}
	}
	funcName := functionNames(toks, sig)

	out := make([]Span, 0, len(toks))
	add := func(start, end int, c Class) {
		if start >= end {
			return
		}
		if n := len(out); n > 0 && out[n-1].Class == c && out[n-1].End == start {
			out[n-1].End = end
			return
		}
		out = append(out, Span{Start: start, End: end, Class: c})
	}
	si := 0 // position in sig of the current significant token
	for i, t := range toks {
		start, end := t.Span.Start.Offset, t.Span.End.Offset
		isSig := si < len(sig) && sig[si] == i
		var prev, next token.Kind = token.Newline, token.EOF
		if isSig {
			if si > 0 {
				prev = toks[sig[si-1]].Kind
			}
			if si+1 < len(sig) {
				next = toks[sig[si+1]].Kind
			}
			si++
		}
		switch k := t.Kind; {
		case k == token.Whitespace, k == token.LineBreak, k == token.Newline:
			add(start, end, Whitespace)
		case k == token.Comment, k == token.BlockComment:
			add(start, end, Comment)
		case k == token.Continuation:
			addContinuation(t.Text, start, add)
		case k == token.Ident:
			c := Identifier
			switch {
			case prev == token.Dot:
			case prev == token.At, next == token.CmdWord, funcName[i]:
				c = Function
			case lx.KnownVariable(t.Text):
			case next == token.LParen, known[t.Text]:
				c = Function
			}
			add(start, end, c)
		case k == token.Number:
			add(start, end, Number)
		case k == token.String:
			if bad[start] {
				add(start, end, Error)
			} else {
				add(start, end, String)
			}
		case k == token.CmdWord:
			add(start, end, Command)
		case k == token.Illegal:
			add(start, end, Error)
		case k.IsKeyword(), k == token.EndIndex:
			add(start, end, Keyword)
		case k == token.Comma, k == token.Semicolon, k == token.Dot,
			k == token.LParen, k == token.RParen, k == token.LBracket,
			k == token.RBracket, k == token.LBrace, k == token.RBrace:
			add(start, end, Punctuation)
		default:
			add(start, end, Operator)
		}
	}
	return out
}

// addContinuation splits a continuation token into its marker, the comment
// text after it and the line break.
func addContinuation(text string, start int, add func(int, int, Class)) {
	marker := 1 // legacy backslash
	if len(text) >= 3 && text[0] == '.' {
		marker = 3
	}
	if marker > len(text) {
		marker = len(text)
	}
	end := len(text)
	for end > marker && (text[end-1] == '\n' || text[end-1] == '\r') {
		end--
	}
	blank := true
	for i := marker; i < end; i++ {
		if text[i] != ' ' && text[i] != '\t' {
			blank = false
			break
		}
	}
	add(start, start+marker, Operator)
	if blank {
		add(start+marker, start+len(text), Whitespace)
		return
	}
	add(start+marker, start+end, Comment)
	add(start+end, start+len(text), Whitespace)
}

// functionNames finds the name being defined in each function header and
// returns the set of token indices holding them.
func functionNames(toks []token.Token, sig []int) map[int]bool {
	names := make(map[int]bool)
	for si := 0; si < len(sig); si++ {
		if toks[sig[si]].Kind != token.KwFunction {
			continue
		}
		last := -1
		depth := 0
	header:
		for sj := si + 1; sj < len(sig); sj++ {
			switch toks[sig[sj]].Kind {
			case token.Newline, token.Semicolon:
				break header
			case token.LBracket:
				depth++
			case token.RBracket:
				depth--
			case token.LParen:
				break header
			case token.Ident:
				if depth == 0 {
					last = sig[sj]
				}
			}
		}
		if last >= 0 {
			names[last] = true
		}
	}
	return names
}
