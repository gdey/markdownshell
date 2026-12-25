package builtin

import (
	"regexp"
	"strings"

	"github.com/gdey/goctave/interp"
)

// This file is the regular-expression engine front end shared by regexp,
// regexpi, regexprep and strsplit. Octave patterns are PCRE; the standard
// library implements RE2. A pattern is first translated to RE2 syntax
// (strReTranslate); a pattern that needs features RE2 lacks (lookaround,
// backreferences, atomic groups, possessive quantifiers) is instead run by
// the small backtracking matcher in str_rebt.go.

// strReOpts are the pattern options of regexp.
type strReOpts struct {
	ignoreCase  bool // "ignorecase"
	lineAnchors bool // "lineanchors": ^ and $ match at line breaks
	dotAll      bool // "dotall" (Octave's default): . matches newline
	freeSpacing bool // "freespacing": whitespace and #comments are ignored
}

// strRe is a compiled pattern.
type strRe struct {
	re      *regexp.Regexp // RE2 path, nil when bt is used
	bt      *strBtProg     // backtracking path
	names   []string       // names[i] is the name of group i ("" if unnamed); names[0] is ""
	ngroups int
}

// strReCompile compiles an Octave (PCRE) pattern.
func strReCompile(pat string, o strReOpts) (*strRe, error) {
	if err := strReCheckSize(pat); err != nil {
		return nil, err
	}
	goPat, ok := strReTranslate(pat, o.freeSpacing)
	if ok {
		flags := ""
		if o.ignoreCase {
			flags += "i"
		}
		if o.lineAnchors {
			flags += "m"
		}
		if o.dotAll {
			flags += "s"
		}
		if flags != "" {
			goPat = "(?" + flags + ")" + goPat
		}
		re, err := regexp.Compile(goPat)
		if err == nil {
			return &strRe{re: re, names: re.SubexpNames(), ngroups: re.NumSubexp()}, nil
		}
		// Fall through: the backtracking parser may accept what RE2
		// rejects (and gives the final error message otherwise).
	}
	bt, err := strBtCompile(pat, o)
	if err != nil {
		return nil, err
	}
	return &strRe{bt: bt, names: bt.names, ngroups: bt.ngroups}, nil
}

// findAll returns the matches of the pattern in text, left to right and
// non-overlapping. Each match is a slice of 2*(ngroups+1) byte offsets
// (-1 for a group that did not participate). Empty matches are dropped
// unless emptyMatch is set; once stops after the first reported match.
func (r *strRe) findAll(text []byte, once, emptyMatch bool) ([][]int, error) {
	if r.bt != nil {
		return r.bt.findAll(text, once, emptyMatch)
	}
	var out [][]int
	if once && emptyMatch {
		if m := r.re.FindSubmatchIndex(text); m != nil {
			out = append(out, m)
		}
		return out, nil
	}
	for _, m := range r.re.FindAllSubmatchIndex(text, -1) {
		if m[0] == m[1] && !emptyMatch {
			continue
		}
		out = append(out, m)
		if once {
			break
		}
	}
	return out, nil
}

// strReMaxLen bounds the length of a pattern in bytes.
const strReMaxLen = 1 << 20

// strReCheckSize rejects patterns that are too long or whose groups nest
// too deeply before any engine sees them: both the RE2 compiler and the
// backtracking parser spend time and memory (and stack) on such input.
// The depth is a cheap over-estimate that ignores character classes.
func strReCheckSize(pat string) error {
	if len(pat) > strReMaxLen {
		return strBtErrorf("regular expression is too large (limit %d bytes)", strReMaxLen)
	}
	depth := 0
	for i := 0; i < len(pat); i++ {
		switch pat[i] {
		case '\\':
			i++
		case '(':
			if depth++; depth > strBtMaxNest {
				return strBtErrorf("parentheses are too deeply nested at position %d of expression", i+1)
			}
		case ')':
			if depth > 0 {
				depth--
			}
		}
	}
	return nil
}

// strReFindAll is r.findAll for a built-in call: it polls for cancellation,
// runs large RE2 searches (which cannot be interrupted) under the cost
// guard of la_heavy.go, and returns errors ready to be returned by the
// built-in (limit errors unchanged, matcher errors prefixed with the
// function name).
func strReFindAll(c *interp.Call, r *strRe, text []byte, once, emptyMatch bool) ([][]int, error) {
	if err := c.Poll(); err != nil {
		return nil, err
	}
	var ms [][]int
	var err error
	cost := 0.0
	if r.re != nil {
		// The automaton does work proportional to text length times
		// program size per byte in the worst case.
		cost = 20 * float64(len(text)) * float64(len(r.re.String())+8)
	}
	h := laH(c)
	if h.isHeavy(cost) {
		private := append([]byte(nil), text...)
		if herr := h.run(cost, func() { ms, err = r.findAll(private, once, emptyMatch) }); herr != nil {
			return nil, herr
		}
	} else {
		ms, err = r.findAll(text, once, emptyMatch)
	}
	if err != nil {
		if isLimitErr(err) {
			return nil, err
		}
		return nil, c.Errorf("%s", err.Error())
	}
	// One offset table per match.
	if err := allocN(mulInt(len(ms), 2*(r.ngroups+1)), szInt); err != nil {
		return nil, err
	}
	return ms, nil
}

// strIsAlnum reports whether c is an ASCII letter or digit.
func strIsAlnum(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// strReQuantAt returns the length of a {n}, {n,} or {n,m} quantifier at
// the start of s, or 0.
func strReQuantAt(s string) int {
	if len(s) < 3 || s[0] != '{' {
		return 0
	}
	i := 1
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 1 {
		return 0
	}
	if i < len(s) && s[i] == ',' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	if i < len(s) && s[i] == '}' {
		return i + 1
	}
	return 0
}

// strReTranslate rewrites a PCRE pattern in RE2 syntax. ok is false when
// the pattern uses a construct RE2 cannot express.
func strReTranslate(pat string, free bool) (out string, ok bool) {
	var b strings.Builder
	quant := false // the previous item was a quantifier
	for i := 0; i < len(pat); {
		ch := pat[i]
		wasQuant := quant
		quant = false
		switch {
		case ch == '\\':
			if i+1 >= len(pat) {
				return "", false
			}
			e := pat[i+1]
			i += 2
			switch {
			case e == '<' || e == '>':
				b.WriteString(`\b`)
			case e == 'b':
				// Octave 11 takes \b in a pattern as a backspace, not as
				// a word boundary (regexp ('one two', '\bt') finds nothing).
				b.WriteString(`\x08`)
			case e >= '1' && e <= '9', e == 'k', e == 'g', e == 'G', e == 'K', e == 'R', e == 'X', e == 'o', e == 'c':
				return "", false
			case e == 'h':
				b.WriteString(`[ \t]`)
			case e == 'H':
				b.WriteString(`[^ \t]`)
			case e == 'e':
				b.WriteString(`\x1b`)
			case e == 'Z':
				return "", false
			case e == 'Q':
				end := strings.Index(pat[i:], `\E`)
				if end < 0 {
					b.WriteString(regexp.QuoteMeta(pat[i:]))
					i = len(pat)
				} else {
					b.WriteString(regexp.QuoteMeta(pat[i : i+end]))
					i += end + 2
				}
			case strIsAlnum(e):
				b.WriteByte('\\')
				b.WriteByte(e)
			default:
				b.WriteString(regexp.QuoteMeta(string(e)))
			}
		case ch == '[':
			n, ok := strReClass(&b, pat[i:])
			if !ok {
				return "", false
			}
			i += n
		case ch == '(':
			rest := pat[i+1:]
			switch {
			case strings.HasPrefix(rest, "?#"):
				end := strings.IndexByte(rest, ')')
				if end < 0 {
					return "", false
				}
				i += end + 2
				quant = wasQuant
				continue
			case strings.HasPrefix(rest, "?<=") || strings.HasPrefix(rest, "?<!") ||
				strings.HasPrefix(rest, "?=") || strings.HasPrefix(rest, "?!") ||
				strings.HasPrefix(rest, "?>") || strings.HasPrefix(rest, "?|") ||
				strings.HasPrefix(rest, "?P=") || strings.HasPrefix(rest, "?P>") ||
				strings.HasPrefix(rest, "?(") || strings.HasPrefix(rest, "?R") ||
				strings.HasPrefix(rest, "?'") || strings.HasPrefix(rest, "*"):
				return "", false
			case strings.HasPrefix(rest, "?<"):
				b.WriteString("(?P<")
				i += 3
				continue
			case strings.HasPrefix(rest, "?"):
				// Inline flags: RE2 knows i, m, s and U only.
				j := 1
				for j < len(rest) && rest[j] != ':' && rest[j] != ')' && rest[j] != '<' {
					if strings.IndexByte("ims-", rest[j]) < 0 && !(rest[j] == 'P' && j == 1) {
						return "", false
					}
					j++
				}
			}
			b.WriteByte('(')
			i++
		case ch == '*' || ch == '+' || ch == '?':
			if wasQuant && ch == '+' {
				return "", false // possessive quantifier
			}
			b.WriteByte(ch)
			i++
			quant = !wasQuant || ch != '?'
			if wasQuant && ch == '?' {
				quant = false // lazy marker
			}
		case ch == '{':
			if n := strReQuantAt(pat[i:]); n > 0 {
				b.WriteString(pat[i : i+n])
				i += n
				quant = true
			} else {
				b.WriteString(`\{`)
				i++
			}
		case free && strings.IndexByte(strSpace, ch) >= 0:
			i++
			quant = wasQuant
		case free && ch == '#':
			for i < len(pat) && pat[i] != '\n' {
				i++
			}
			quant = wasQuant
		default:
			b.WriteByte(ch)
			i++
		}
	}
	return b.String(), true
}

// strReClass translates the bracket expression at the start of s and
// returns the number of bytes consumed.
func strReClass(b *strings.Builder, s string) (n int, ok bool) {
	i := 1
	b.WriteByte('[')
	if i < len(s) && s[i] == '^' {
		b.WriteByte('^')
		i++
	}
	if i < len(s) && s[i] == ']' {
		b.WriteString(`\]`)
		i++
	}
	for i < len(s) {
		ch := s[i]
		switch {
		case ch == ']':
			b.WriteByte(']')
			return i + 1, true
		case ch == '[':
			if i+1 < len(s) && s[i+1] == ':' {
				end := strings.Index(s[i:], ":]")
				if end < 0 {
					return 0, false
				}
				b.WriteString(s[i : i+end+2])
				i += end + 2
				continue
			}
			b.WriteString(`\[`)
			i++
		case ch == '\\':
			if i+1 >= len(s) {
				return 0, false
			}
			e := s[i+1]
			i += 2
			switch {
			case e == 'b':
				b.WriteString(`\x08`)
			case e == 'h':
				b.WriteString(` \t`)
			case e == 'e':
				b.WriteString(`\x1b`)
			case e == 'H', e == 'Q', e == 'E', e == 'c', e == 'o', e == 'R', e == 'X':
				return 0, false
			case strIsAlnum(e):
				b.WriteByte('\\')
				b.WriteByte(e)
			case e < 0x80 && e > ' ':
				b.WriteByte('\\')
				b.WriteByte(e)
			default:
				b.WriteByte(e)
			}
		default:
			b.WriteByte(ch)
			i++
		}
	}
	return 0, false
}
