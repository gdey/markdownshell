package png

// This file mirrors the label markup parser of plot/svg (text.go), which is
// not exported. Keep the two in sync until the shared code moves to a
// renderer-neutral package.

import (
	"math"
	"strings"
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
	p := &texParser{src: []rune(s)}
	p.parse(texState{}, false)
	return p.runs
}

type texParser struct {
	src  []rune
	pos  int
	runs []run
}

func (p *texParser) emit(st texState, s string) {
	if s == "" {
		return
	}
	if n := len(p.runs); n > 0 {
		l := &p.runs[n-1]
		if l.shift == st.shift && l.off == st.off && l.bold == st.bold && l.italic == st.italic {
			l.s += s
			return
		}
	}
	p.runs = append(p.runs, run{s: s, shift: st.shift, off: st.off, bold: st.bold, italic: st.italic})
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
	for p.pos < len(p.src) {
		r := p.src[p.pos]
		p.pos++
		switch r {
		case '\\':
			p.backslash(&st)
		case '{':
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
	return []run{{s: s}}
}

const scriptScale = 0.7

// markup converts a label to runs according to the interpreter.
func markup(s, interpreter string) []run {
	if strings.EqualFold(interpreter, "none") {
		return plainRuns(s)
	}
	return parseTeX(s)
}
