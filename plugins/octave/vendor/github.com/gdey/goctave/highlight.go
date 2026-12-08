package goctave

import (
	"strings"
	"unicode/utf8"

	"github.com/gdey/goctave/highlight"
)

// HighlightCSS is a style sheet for the output of HighlightHTML with the
// default class prefix "oct-". It contains a light theme and, under
// "@media (prefers-color-scheme: dark)", a dark theme.
const HighlightCSS = highlight.DefaultCSS

// HighlightOption configures highlighting.
type HighlightOption func(*highlight.Options)

// HighlightFunctions names functions to mark as such wherever they appear
// as plain identifiers (names in call position are always marked).
func HighlightFunctions(names ...string) HighlightOption {
	return func(o *highlight.Options) { o.KnownFunctions = append(o.KnownFunctions, names...) }
}

// HighlightVars names variables; they are never treated as commands or
// functions.
func HighlightVars(names ...string) HighlightOption {
	return func(o *highlight.Options) { o.KnownVars = append(o.KnownVars, names...) }
}

// HighlightClassPrefix sets the prefix of the CSS class names (default
// "oct-").
func HighlightClassPrefix(prefix string) HighlightOption {
	return func(o *highlight.Options) { o.ClassPrefix = prefix }
}

// HighlightFragment makes HighlightHTML return only the <span> elements,
// without the enclosing <pre class="oct-code"><code>.
func HighlightFragment() HighlightOption {
	return func(o *highlight.Options) { o.Fragment = true }
}

func highlightOptions(opts []HighlightOption) highlight.Options {
	var o highlight.Options
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

// HighlightHTML renders Octave source as HTML: one
// <span class="oct-CLASS"> per token inside <pre class="oct-code"><code>.
// The source text is escaped. Highlighting is lexical, so it also works on
// source with syntax errors. Style the result with HighlightCSS.
//
// Bytes that are not valid UTF-8 and control characters other than tab and
// line breaks are replaced by U+FFFD, so the result is always a valid HTML
// text fragment.
func HighlightHTML(src string, opts ...HighlightOption) string {
	return highlight.HTML([]byte(printable(src)), highlightOptions(opts))
}

// HighlightANSI renders Octave source with ANSI colour escapes for a
// terminal. Invalid UTF-8 and control characters of the source (an ESC
// byte, say) are replaced by U+FFFD, so the source cannot send escape
// sequences of its own to the terminal.
func HighlightANSI(src string, opts ...HighlightOption) string {
	return highlight.ANSI([]byte(printable(src)), highlightOptions(opts))
}

// printable replaces invalid UTF-8 and control characters (except tab,
// line feed and carriage return) by U+FFFD.
func printable(src string) string {
	clean := true
	for i := 0; i < len(src) && clean; i++ {
		c := src[i]
		clean = c < utf8.RuneSelf && (c >= 0x20 || c == '\t' || c == '\n' || c == '\r') && c != 0x7f
	}
	if clean {
		return src
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return r
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			return utf8.RuneError
		}
		return r
	}, strings.ToValidUTF8(src, "\uFFFD"))
}

// TokenSpan is a classified piece of source text: the bytes [Start, End)
// of the source. Class is one of "whitespace", "keyword", "identifier",
// "function", "number", "string", "comment", "operator", "punctuation",
// "command" and "error".
type TokenSpan struct {
	Start, End int
	Class      string
	Text       string
}

// Tokens classifies src for hosts that render highlighting themselves.
// The spans are in order and cover src exactly.
func Tokens(src string, opts ...HighlightOption) []TokenSpan {
	spans := highlight.Classify([]byte(src), highlightOptions(opts))
	out := make([]TokenSpan, len(spans))
	for i, s := range spans {
		out[i] = TokenSpan{Start: s.Start, End: s.End, Class: s.Class.String(), Text: src[s.Start:s.End]}
	}
	return out
}

// HighlightHTML is like the package-level HighlightHTML but also marks the
// functions this interpreter knows (built-ins, host functions, load-path
// functions) and treats the workspace variables as variables.
func (ip *Interpreter) HighlightHTML(src string, opts ...HighlightOption) string {
	all := append([]HighlightOption{HighlightFunctions(ip.Functions()...), HighlightVars(ip.Vars()...)}, opts...)
	return HighlightHTML(src, all...)
}
