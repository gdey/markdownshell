package svg

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// texSymbols maps TeX command names to Unicode.
var texSymbols = map[string]string{
	"alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ε", "varepsilon": "ε",
	"zeta": "ζ", "eta": "η", "theta": "θ", "vartheta": "ϑ", "iota": "ι", "kappa": "κ",
	"lambda": "λ", "mu": "μ", "nu": "ν", "xi": "ξ", "pi": "π", "rho": "ρ", "sigma": "σ",
	"varsigma": "ς", "tau": "τ", "upsilon": "υ", "phi": "φ", "varphi": "ϕ", "chi": "χ",
	"psi": "ψ", "omega": "ω",
	"Gamma": "Γ", "Delta": "Δ", "Theta": "Θ", "Lambda": "Λ", "Xi": "Ξ", "Pi": "Π",
	"Sigma": "Σ", "Upsilon": "Υ", "Phi": "Φ", "Psi": "Ψ", "Omega": "Ω",
	"infty": "∞", "pm": "±", "mp": "∓", "times": "×", "div": "÷", "cdot": "·", "cdots": "⋯",
	"ldots": "…", "leq": "≤", "le": "≤", "geq": "≥", "ge": "≥", "neq": "≠", "ne": "≠",
	"approx": "≈", "equiv": "≡", "sim": "∼", "propto": "∝", "partial": "∂", "nabla": "∇",
	"sum": "∑", "prod": "∏", "int": "∫", "surd": "√", "angle": "∠", "circ": "∘", "deg": "°",
	"degree": "°", "bullet": "•", "prime": "′", "leftarrow": "←", "rightarrow": "→",
	"uparrow": "↑", "downarrow": "↓", "leftrightarrow": "↔", "Leftarrow": "⇐",
	"Rightarrow": "⇒", "in": "∈", "notin": "∉", "subset": "⊂", "supset": "⊃", "cup": "∪",
	"cap": "∩", "forall": "∀", "exists": "∃", "perp": "⊥", "mid": "|", "copyright": "©",
	"langle": "⟨", "rangle": "⟩", "oplus": "⊕", "otimes": "⊗", "aleph": "ℵ", "hbar": "ℏ",
	"ell": "ℓ", "Re": "ℜ", "Im": "ℑ", "neg": "¬", "wedge": "∧", "vee": "∨", "ast": "∗",
}

// run is a stretch of text with uniform style.
type run struct {
	s string
	// shift is the nesting depth of super- and subscripts (0 for normal
	// text) and off the baseline offset in units of the base font size
	// (negative is up).
	shift  int
	off    float64
	bold   bool
	italic bool
}

// scale is the font size factor of the run.
func (r run) scale() float64 { return math.Pow(scriptScale, float64(r.shift)) }

type texState struct {
	shift        int
	off          float64
	bold, italic bool
}

// script returns the state for a super- (up) or subscript of st.
func (st texState) script(up bool) texState {
	k := math.Pow(scriptScale, float64(st.shift))
	if up {
		st.off -= 0.4 * k
	} else {
		st.off += 0.22 * k
	}
	st.shift++
	return st
}

// parseTeX converts Octave's default TeX-like markup to styled runs:
// \alpha style symbols, ^ and _ for super- and subscripts (one character or
// a {group}), \bf \it \rm font switches, {} grouping and backslash escapes.
// Unknown commands are kept literally.
func parseTeX(s string) []run {
	p := &texParser{src: []rune(clipText(s))}
	p.parse(texState{}, false)
	p.flush()
	return p.runs
}

// texMaxDepth bounds the nesting of {groups} and scripts the parser
// follows; deeper braces are taken literally. It bounds the recursion.
const texMaxDepth = 32

type texParser struct {
	src   []rune
	pos   int
	runs  []run
	depth int
	// cur collects the text of the run being built (style curSt), so that
	// appending a character is amortised O(1).
	cur   strings.Builder
	curSt texState
}

// flush ends the run being built.
func (p *texParser) flush() {
	if p.cur.Len() == 0 {
		return
	}
	st := p.curSt
	p.runs = append(p.runs, run{s: p.cur.String(), shift: st.shift, off: st.off, bold: st.bold, italic: st.italic})
	p.cur.Reset()
}

func (p *texParser) emit(st texState, s string) {
	if s == "" {
		return
	}
	if p.cur.Len() > 0 && p.curSt != st {
		p.flush()
	}
	p.curSt = st
	p.cur.WriteString(s)
}

// clipText cuts s to MaxTextLen bytes (at a rune boundary), marking the
// cut with an ellipsis.
func clipText(s string) string {
	if len(s) <= MaxTextLen {
		return s
	}
	k := MaxTextLen
	for k > 0 && !utf8.RuneStart(s[k]) {
		k--
	}
	return s[:k] + "…"
}

func isLetter(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }

// command reads the command name after a backslash at p.pos-1.
func (p *texParser) command() string {
	start := p.pos
	for p.pos < len(p.src) && isLetter(p.src[p.pos]) {
		p.pos++
	}
	return string(p.src[start:p.pos])
}

func (p *texParser) skipGroup() {
	if p.pos < len(p.src) && p.src[p.pos] == '[' {
		for p.pos < len(p.src) && p.src[p.pos] != ']' {
			p.pos++
		}
		p.pos++
	}
	if p.pos < len(p.src) && p.src[p.pos] == '{' {
		depth := 0
		for p.pos < len(p.src) {
			switch p.src[p.pos] {
			case '{':
				depth++
			case '}':
				depth--
			}
			p.pos++
			if depth == 0 {
				return
			}
		}
	}
}

// backslash handles the text after a backslash; st may be changed by font
// switches.
func (p *texParser) backslash(st *texState) {
	if p.pos >= len(p.src) {
		p.emit(*st, `\`)
		return
	}
	if !isLetter(p.src[p.pos]) {
		p.emit(*st, string(p.src[p.pos]))
		p.pos++
		return
	}
	name := p.command()
	switch name {
	case "bf":
		st.bold = true
	case "it", "sl":
		st.italic = true
	case "rm":
		st.bold, st.italic = false, false
	case "fontsize", "fontname", "color":
		p.skipGroup()
		return
	default:
		if sym, ok := texSymbols[name]; ok {
			p.emit(*st, sym)
			return
		}
		p.emit(*st, `\`+name)
		return
	}
	// a font switch swallows one following space
	if p.pos < len(p.src) && p.src[p.pos] == ' ' {
		p.pos++
	}
}

func (p *texParser) parse(st texState, inGroup bool) {
	p.depth++
	defer func() { p.depth-- }()
	for p.pos < len(p.src) {
		r := p.src[p.pos]
		p.pos++
		switch r {
		case '\\':
			p.backslash(&st)
		case '{':
			if p.depth >= texMaxDepth {
				p.emit(st, "{")
				continue
			}
			p.parse(st, true)
		case '}':
			if inGroup {
				return
			}
			p.emit(st, "}")
		case '^', '_':
			if p.pos >= len(p.src) {
				p.emit(st, string(r))
				continue
			}
			sub := st.script(r == '^')
			switch next := p.src[p.pos]; next {
			case '{':
				p.pos++
				if p.depth >= texMaxDepth {
					p.emit(sub, "{")
					continue
				}
				p.parse(sub, true)
			case '\\':
				p.pos++
				p.backslash(&sub)
			default:
				p.pos++
				p.emit(sub, string(next))
			}
		default:
			p.emit(st, string(r))
		}
	}
}

func plainRuns(s string) []run {
	if s == "" {
		return nil
	}
	return []run{{s: clipText(s)}}
}

// charWidth estimates the advance of a rune in em units for a typical
// sans-serif face (Helvetica / Arial metrics, rounded).
func charWidth(r rune) float64 {
	switch {
	case r == ' ':
		return 0.28
	case strings.ContainsRune("ijl.,:;'|!", r):
		return 0.25
	case r == 'I':
		return 0.28
	case strings.ContainsRune("ftr", r):
		return 0.33
	case strings.ContainsRune("()[]{}-/\\\"`*", r):
		return 0.34
	case r == 'm':
		return 0.83
	case r == 'w':
		return 0.72
	case r == 'M' || r == 'W':
		return 0.9
	case r >= '0' && r <= '9':
		return 0.556
	case strings.ContainsRune("+=<>~^_#$?", r):
		return 0.58
	case strings.ContainsRune("%@&", r):
		return 0.85
	case r >= 'A' && r <= 'Z':
		return 0.68
	case r >= 'a' && r <= 'z':
		return 0.55
	case r >= 0x2E80:
		return 1.0
	case unicode.IsMark(r):
		return 0
	}
	return 0.6
}

// TextWidth estimates the rendered width in pixels of plain text at the
// given font size, using average character widths of a sans-serif font.
// No font metrics are available to a pure SVG writer, so layout (margins,
// legend boxes) relies on this estimate.
func TextWidth(s string, fontSize float64) float64 {
	w := 0.0
	for _, r := range s {
		w += charWidth(r)
	}
	return w * fontSize
}

const scriptScale = 0.7

func runsWidth(runs []run, fontSize float64) float64 {
	w := 0.0
	for _, r := range runs {
		rw := TextWidth(r.s, fontSize)
		rw *= r.scale()
		if r.bold {
			rw *= 1.05
		}
		w += rw
	}
	return w
}

// markup converts a label to runs according to the interpreter.
func markup(s, interpreter string) []run {
	if strings.EqualFold(interpreter, "none") {
		return plainRuns(s)
	}
	return parseTeX(s)
}

// labelWidth estimates the width of the widest line of a TeX label.
func labelWidth(s, interpreter string, fontSize float64) float64 {
	w := 0.0
	for _, line := range strings.Split(clipText(s), "\n") {
		if lw := runsWidth(markup(line, interpreter), fontSize); lw > w {
			w = lw
		}
	}
	return w
}

// escape writes s with the XML special characters replaced. Characters that
// are not allowed in XML 1.0 are dropped.
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&#39;")
		case '\t', '\n', '\r':
			b.WriteByte(' ')
		default:
			if r < 0x20 || r == 0xFFFE || r == 0xFFFF {
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}
