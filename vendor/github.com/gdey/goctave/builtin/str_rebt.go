package builtin

import (
	"fmt"
	"strings"
)

// This file is a small backtracking regular-expression matcher. It is used
// only for patterns the RE2 translation cannot express: lookahead,
// lookbehind, backreferences, atomic groups and possessive quantifiers. It
// follows PCRE's leftmost, first-alternative semantics and works on bytes.
// A step budget bounds pathological patterns.

// strBtMaxSteps bounds the work of one findAll call.
const strBtMaxSteps = 20_000_000

// strBtMaxDepth bounds the recursion depth (the matcher recurses once per
// consumed item, so this also bounds the Go stack).
const strBtMaxDepth = 100_000

// strBtLookBack is the longest lookbehind (in bytes) that is tried.
const strBtLookBack = 255

type strBtKind uint8

const (
	strBtSet       strBtKind = iota // one byte out of a set
	strBtBol                        // ^
	strBtEol                        // $
	strBtBot                        // \A
	strBtEot                        // \z
	strBtEotNL                      // \Z
	strBtWordB                      // \b
	strBtNotWordB                   // \B
	strBtWordStart                  // \<
	strBtWordEnd                    // \>
	strBtGroup                      // ( ... | ... ), capturing when cap > 0
	strBtRepeat                     // x{min,max}
	strBtBackref                    // \N
	strBtLook                       // (?= (?! (?<= (?<!
	strBtAtomic                     // (?> ... )
)

// strBtNode is one node of the parsed pattern.
type strBtNode struct {
	kind       strBtKind
	set        *[256]bool
	multi      bool // ^ and $ match at line breaks
	alts       [][]*strBtNode
	cap        int
	sub        *strBtNode
	min, max   int // max < 0: unbounded
	lazy       bool
	possessive bool
	ref        int
	fold       bool
	behind     bool
	neg        bool
}

// strBtProg is a compiled pattern.
type strBtProg struct {
	top     *strBtNode
	names   []string
	ngroups int
}

// strBtParser holds the parsing state.
type strBtParser struct {
	pat                       string
	pos                       int
	fold, dotAll, multi, free bool
	names                     []string
	nest                      int // current group nesting depth
}

// strBtMaxNest bounds the nesting of groups in a pattern (PCRE's own
// limit is 250); the parser and the matcher recurse once per level.
const strBtMaxNest = 250

func strBtErrorf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}

// strBtCompile parses a PCRE pattern.
func strBtCompile(pat string, o strReOpts) (*strBtProg, error) {
	p := &strBtParser{pat: pat, fold: o.ignoreCase, dotAll: o.dotAll, multi: o.lineAnchors,
		free: o.freeSpacing, names: []string{""}}
	alts, err := p.parseAlts()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.pat) {
		return nil, strBtErrorf("unmatched closing parenthesis at position %d of expression", p.pos+1)
	}
	return &strBtProg{top: &strBtNode{kind: strBtGroup, alts: alts}, names: p.names, ngroups: len(p.names) - 1}, nil
}

func (p *strBtParser) more() bool { return p.pos < len(p.pat) }

// parseAlts parses alternatives up to ')' or the end of the pattern.
func (p *strBtParser) parseAlts() ([][]*strBtNode, error) {
	if p.nest > strBtMaxNest {
		return nil, strBtErrorf("parentheses are too deeply nested at position %d of expression", p.pos+1)
	}
	p.nest++
	fold, dotAll, multi, free := p.fold, p.dotAll, p.multi, p.free
	defer func() { p.fold, p.dotAll, p.multi, p.free = fold, dotAll, multi, free; p.nest-- }()
	alts := [][]*strBtNode{nil}
	for p.more() {
		ch := p.pat[p.pos]
		if ch == ')' {
			break
		}
		if ch == '|' {
			p.pos++
			alts = append(alts, nil)
			continue
		}
		if p.free {
			if strings.IndexByte(strSpace, ch) >= 0 {
				p.pos++
				continue
			}
			if ch == '#' {
				for p.more() && p.pat[p.pos] != '\n' {
					p.pos++
				}
				continue
			}
		}
		atoms, err := p.parseAtom()
		if err != nil {
			return nil, err
		}
		if len(atoms) == 1 {
			q, err := p.parseQuant(atoms[0])
			if err != nil {
				return nil, err
			}
			atoms[0] = q
		}
		alts[len(alts)-1] = append(alts[len(alts)-1], atoms...)
	}
	return alts, nil
}

// parseQuant wraps n in the quantifier that follows it, if any.
func (p *strBtParser) parseQuant(n *strBtNode) (*strBtNode, error) {
	for p.more() {
		lo, hi := 0, 0
		switch ch := p.pat[p.pos]; ch {
		case '*':
			lo, hi = 0, -1
			p.pos++
		case '+':
			lo, hi = 1, -1
			p.pos++
		case '?':
			lo, hi = 0, 1
			p.pos++
		case '{':
			k := strReQuantAt(p.pat[p.pos:])
			if k == 0 {
				return n, nil
			}
			body := p.pat[p.pos+1 : p.pos+k-1]
			p.pos += k
			a, b, comma := strings.Cut(body, ",")
			fmt.Sscanf(a, "%d", &lo)
			switch {
			case !comma:
				hi = lo
			case b == "":
				hi = -1
			default:
				fmt.Sscanf(b, "%d", &hi)
				if hi < lo {
					return nil, strBtErrorf("numbers out of order in {} quantifier at position %d of expression", p.pos)
				}
			}
			if lo > 65535 || hi > 65535 {
				return nil, strBtErrorf("number too big in {} quantifier at position %d of expression", p.pos)
			}
		default:
			return n, nil
		}
		r := &strBtNode{kind: strBtRepeat, sub: n, min: lo, max: hi}
		if p.more() && p.pat[p.pos] == '?' {
			r.lazy = true
			p.pos++
		} else if p.more() && p.pat[p.pos] == '+' {
			r.possessive = true
			p.pos++
		}
		n = r
	}
	return n, nil
}

// strBtSetOf builds a set node.
func strBtSetOf(f func(c byte) bool) *strBtNode {
	var set [256]bool
	for i := range set {
		set[i] = f(byte(i))
	}
	return &strBtNode{kind: strBtSet, set: &set}
}

// lit builds the node of a literal byte, honouring case folding.
func (p *strBtParser) lit(c byte) *strBtNode {
	if p.fold {
		return strBtSetOf(func(x byte) bool { return strLowerByte(x) == strLowerByte(c) })
	}
	return strBtSetOf(func(x byte) bool { return x == c })
}

func strBtIsWord(c byte) bool { return strIsAlnum(c) || c == '_' }

// strBtEscapeClass returns the set of a class escape such as \d.
func strBtEscapeClass(e byte) (func(c byte) bool, bool) {
	var f func(c byte) bool
	switch e {
	case 'd', 'D':
		f = func(c byte) bool { return c >= '0' && c <= '9' }
	case 'w', 'W':
		f = strBtIsWord
	case 's', 'S':
		f = func(c byte) bool { return strings.IndexByte(strSpace, c) >= 0 }
	case 'h', 'H':
		f = func(c byte) bool { return c == ' ' || c == '\t' }
	default:
		return nil, false
	}
	if e >= 'A' && e <= 'Z' {
		g := f
		return func(c byte) bool { return !g(c) }, true
	}
	return f, true
}

// escapeByte decodes a single-byte escape (the byte after the backslash is
// at p.pos); ok is false when the escape is not a plain character.
func (p *strBtParser) escapeByte() (c byte, ok bool) {
	e := p.pat[p.pos]
	switch e {
	case 'n':
		c = '\n'
	case 't':
		c = '\t'
	case 'r':
		c = '\r'
	case 'f':
		c = '\f'
	case 'v':
		c = '\v'
	case 'a':
		c = 7
	case 'e':
		c = 27
	case '0':
		v, k := 0, 1
		for k < 3 && p.pos+k < len(p.pat) && p.pat[p.pos+k] >= '0' && p.pat[p.pos+k] <= '7' {
			v = v*8 + int(p.pat[p.pos+k]-'0')
			k++
		}
		p.pos += k
		return byte(v), true
	case 'x':
		rest := p.pat[p.pos+1:]
		v, k := 0, 0
		if strings.HasPrefix(rest, "{") {
			end := strings.IndexByte(rest, '}')
			if end < 0 {
				return 0, false
			}
			for _, h := range []byte(rest[1:end]) {
				if strHexVal(h) < 0 {
					return 0, false
				}
				v = v*16 + strHexVal(h)
			}
			p.pos += end + 2
			return byte(v), true
		}
		for k < 2 && k < len(rest) && strHexVal(rest[k]) >= 0 {
			v = v*16 + strHexVal(rest[k])
			k++
		}
		p.pos += k + 1
		return byte(v), true
	default:
		if strIsAlnum(e) {
			return 0, false
		}
		c = e
	}
	p.pos++
	return c, true
}

// parseAtom parses one atom. It returns several nodes only for a \Q...\E
// literal run.
func (p *strBtParser) parseAtom() ([]*strBtNode, error) {
	ch := p.pat[p.pos]
	switch ch {
	case '(':
		n, err := p.parseGroup()
		if err != nil || n == nil {
			return nil, err
		}
		return []*strBtNode{n}, nil
	case '[':
		n, err := p.parseClass()
		return []*strBtNode{n}, err
	case '.':
		p.pos++
		dotAll := p.dotAll
		return []*strBtNode{strBtSetOf(func(c byte) bool { return dotAll || c != '\n' })}, nil
	case '^':
		p.pos++
		return []*strBtNode{{kind: strBtBol, multi: p.multi}}, nil
	case '$':
		p.pos++
		return []*strBtNode{{kind: strBtEol, multi: p.multi}}, nil
	case '*', '+', '?':
		return nil, strBtErrorf("quantifier does not follow a repeatable item at position %d of expression", p.pos+1)
	case '\\':
		p.pos++
		if !p.more() {
			return nil, strBtErrorf("\\ at end of pattern at position %d of expression", p.pos)
		}
		e := p.pat[p.pos]
		if f, ok := strBtEscapeClass(e); ok {
			p.pos++
			return []*strBtNode{strBtSetOf(f)}, nil
		}
		if e == 'b' { // a backspace in Octave 11, not a word boundary
			p.pos++
			return []*strBtNode{p.lit('\b')}, nil
		}
		simple := map[byte]strBtKind{'B': strBtNotWordB, 'A': strBtBot, 'z': strBtEot,
			'Z': strBtEotNL, '<': strBtWordStart, '>': strBtWordEnd}
		if k, ok := simple[e]; ok {
			p.pos++
			return []*strBtNode{{kind: k}}, nil
		}
		switch {
		case e >= '1' && e <= '9':
			p.pos++
			return []*strBtNode{{kind: strBtBackref, ref: int(e - '0'), fold: p.fold}}, nil
		case e == 'k':
			rest := p.pat[p.pos+1:]
			if len(rest) > 0 {
				closer := map[byte]byte{'<': '>', '{': '}', '\'': '\''}[rest[0]]
				if end := strings.IndexByte(rest[1:], closer); closer != 0 && end >= 0 {
					name := rest[1 : 1+end]
					for i, nm := range p.names {
						if nm == name && i > 0 {
							p.pos += end + 3
							return []*strBtNode{{kind: strBtBackref, ref: i, fold: p.fold}}, nil
						}
					}
				}
			}
			return nil, strBtErrorf("reference to non-existent subpattern at position %d of expression", p.pos)
		case e == 'Q':
			p.pos++
			end := strings.Index(p.pat[p.pos:], `\E`)
			text := p.pat[p.pos:]
			if end >= 0 {
				text = p.pat[p.pos : p.pos+end]
				p.pos += end + 2
			} else {
				p.pos = len(p.pat)
			}
			var out []*strBtNode
			for i := 0; i < len(text); i++ {
				out = append(out, p.lit(text[i]))
			}
			if len(out) == 0 {
				out = []*strBtNode{{kind: strBtGroup, alts: [][]*strBtNode{nil}}}
			}
			return out, nil
		}
		c, ok := p.escapeByte()
		if !ok {
			return nil, strBtErrorf("unrecognized character follows \\ at position %d of expression", p.pos+1)
		}
		return []*strBtNode{p.lit(c)}, nil
	}
	p.pos++
	return []*strBtNode{p.lit(ch)}, nil
}

// parseGroup parses a parenthesised construct. It returns nil for a
// construct that produces no node (comment, inline flags).
func (p *strBtParser) parseGroup() (*strBtNode, error) {
	open := p.pos
	p.pos++ // (
	n := &strBtNode{kind: strBtGroup}
	rest := p.pat[p.pos:]
	named := func(closer byte, skip int) error {
		end := strings.IndexByte(rest[skip:], closer)
		if end <= 0 {
			return strBtErrorf("syntax error in subpattern name at position %d of expression", p.pos+1)
		}
		p.names = append(p.names, rest[skip:skip+end])
		n.cap = len(p.names) - 1
		p.pos += skip + end + 1
		return nil
	}
	restoreFlags := false
	fold, dotAll, multi, free := p.fold, p.dotAll, p.multi, p.free
	switch {
	case strings.HasPrefix(rest, "?#"):
		end := strings.IndexByte(rest, ')')
		if end < 0 {
			return nil, strBtErrorf("missing ) after comment at position %d of expression", len(p.pat))
		}
		p.pos += end + 1
		return nil, nil
	case strings.HasPrefix(rest, "?:"):
		p.pos += 2
	case strings.HasPrefix(rest, "?="):
		n.kind = strBtLook
		p.pos += 2
	case strings.HasPrefix(rest, "?!"):
		n.kind, n.neg = strBtLook, true
		p.pos += 2
	case strings.HasPrefix(rest, "?<="):
		n.kind, n.behind = strBtLook, true
		p.pos += 3
	case strings.HasPrefix(rest, "?<!"):
		n.kind, n.behind, n.neg = strBtLook, true, true
		p.pos += 3
	case strings.HasPrefix(rest, "?>"):
		n.kind = strBtAtomic
		p.pos += 2
	case strings.HasPrefix(rest, "?P<"):
		if err := named('>', 3); err != nil {
			return nil, err
		}
	case strings.HasPrefix(rest, "?<"):
		if err := named('>', 2); err != nil {
			return nil, err
		}
	case strings.HasPrefix(rest, "?'"):
		if err := named('\'', 2); err != nil {
			return nil, err
		}
	case strings.HasPrefix(rest, "?"):
		// Inline flags: (?i) (?s-m) (?i:...)
		j, on := 1, true
		for ; j < len(rest) && rest[j] != ')' && rest[j] != ':'; j++ {
			switch rest[j] {
			case '-':
				on = false
			case 'i':
				p.fold = on
			case 's':
				p.dotAll = on
			case 'm':
				p.multi = on
			case 'x':
				p.free = on
			default:
				return nil, strBtErrorf("unrecognized character after (? at position %d of expression", p.pos+j+1)
			}
		}
		if j >= len(rest) {
			return nil, strBtErrorf("missing closing parenthesis at position %d of expression", len(p.pat))
		}
		p.pos += j + 1
		if rest[j] == ')' {
			return nil, nil // flags stay in force until the enclosing group ends
		}
		restoreFlags = true
	default:
		p.names = append(p.names, "")
		n.cap = len(p.names) - 1
	}
	alts, err := p.parseAlts()
	if err != nil {
		return nil, err
	}
	if restoreFlags {
		p.fold, p.dotAll, p.multi, p.free = fold, dotAll, multi, free
	}
	if !p.more() || p.pat[p.pos] != ')' {
		return nil, strBtErrorf("missing closing parenthesis at position %d of expression", open+1)
	}
	p.pos++
	n.alts = alts
	return n, nil
}

// strBtPosix maps POSIX class names to predicates.
var strBtPosix = map[string]func(c byte) bool{
	"alpha":  func(c byte) bool { return (c|32) >= 'a' && (c|32) <= 'z' },
	"digit":  func(c byte) bool { return c >= '0' && c <= '9' },
	"alnum":  strIsAlnum,
	"upper":  func(c byte) bool { return c >= 'A' && c <= 'Z' },
	"lower":  func(c byte) bool { return c >= 'a' && c <= 'z' },
	"space":  func(c byte) bool { return strings.IndexByte(strSpace, c) >= 0 },
	"blank":  func(c byte) bool { return c == ' ' || c == '\t' },
	"punct":  func(c byte) bool { return c > 32 && c < 127 && !strIsAlnum(c) },
	"cntrl":  func(c byte) bool { return c < 32 || c == 127 },
	"xdigit": func(c byte) bool { return strHexVal(c) >= 0 },
	"print":  func(c byte) bool { return c >= 32 && c < 127 },
	"graph":  func(c byte) bool { return c > 32 && c < 127 },
	"word":   strBtIsWord,
}

// parseClass parses a bracket expression.
func (p *strBtParser) parseClass() (*strBtNode, error) {
	open := p.pos
	p.pos++
	var set [256]bool
	neg := false
	if p.more() && p.pat[p.pos] == '^' {
		neg = true
		p.pos++
	}
	first := true
	for {
		if !p.more() {
			return nil, strBtErrorf("missing terminating ] for character class at position %d of expression", open+1)
		}
		ch := p.pat[p.pos]
		if ch == ']' && !first {
			p.pos++
			break
		}
		first = false
		lo, single := byte(0), false
		switch {
		case ch == '[' && strings.HasPrefix(p.pat[p.pos:], "[:"):
			end := strings.Index(p.pat[p.pos:], ":]")
			if end < 0 {
				return nil, strBtErrorf("missing terminating ] for character class at position %d of expression", open+1)
			}
			name := p.pat[p.pos+2 : p.pos+end]
			inv := strings.HasPrefix(name, "^")
			f, ok := strBtPosix[strings.TrimPrefix(name, "^")]
			if !ok {
				return nil, strBtErrorf("unknown POSIX class name at position %d of expression", p.pos+1)
			}
			for i := range set {
				if f(byte(i)) != inv {
					set[i] = true
				}
			}
			p.pos += end + 2
		case ch == '\\' && p.pos+1 < len(p.pat):
			p.pos++
			e := p.pat[p.pos]
			if f, ok := strBtEscapeClass(e); ok {
				for i := range set {
					if f(byte(i)) {
						set[i] = true
					}
				}
				p.pos++
			} else if e == 'b' {
				lo, single = 8, true
				p.pos++
			} else {
				c, ok := p.escapeByte()
				if !ok {
					return nil, strBtErrorf("unrecognized character follows \\ at position %d of expression", p.pos+1)
				}
				lo, single = c, true
			}
		default:
			lo, single = ch, true
			p.pos++
		}
		if !single {
			continue
		}
		hi := lo
		if p.pos+1 < len(p.pat) && p.pat[p.pos] == '-' && p.pat[p.pos+1] != ']' {
			p.pos++
			hi = p.pat[p.pos]
			if hi == '\\' && p.pos+1 < len(p.pat) {
				p.pos++
				c, ok := p.escapeByte()
				if !ok {
					return nil, strBtErrorf("invalid range in character class at position %d of expression", p.pos+1)
				}
				hi = c
			} else {
				p.pos++
			}
			if hi < lo {
				return nil, strBtErrorf("range out of order in character class at position %d of expression", p.pos)
			}
		}
		for c := int(lo); c <= int(hi); c++ {
			set[c] = true
		}
	}
	if p.fold {
		for c := 'a'; c <= 'z'; c++ {
			if set[c] || set[c-32] {
				set[c], set[c-32] = true, true
			}
		}
	}
	if neg {
		for i := range set {
			set[i] = !set[i]
		}
	}
	return &strBtNode{kind: strBtSet, set: &set}, nil
}

// strBtMatcher is the state of one search.
type strBtMatcher struct {
	text  []byte
	caps  []int
	steps int
	depth int
	over  bool // step or depth budget exhausted
}

func (m *strBtMatcher) wordAt(i int) bool {
	return i >= 0 && i < len(m.text) && strBtIsWord(m.text[i])
}

// simple tests a zero-width or single-byte node without a continuation.
// It returns the new position and whether the node matched; handled is
// false for nodes that need the general path.
func (m *strBtMatcher) simple(n *strBtNode, pos int) (next int, ok, handled bool) {
	t := m.text
	switch n.kind {
	case strBtSet:
		return pos + 1, pos < len(t) && n.set[t[pos]], true
	case strBtBol:
		return pos, pos == 0 || (n.multi && t[pos-1] == '\n'), true
	case strBtEol:
		return pos, pos == len(t) || (pos == len(t)-1 && t[pos] == '\n') || (n.multi && t[pos] == '\n'), true
	case strBtBot:
		return pos, pos == 0, true
	case strBtEot:
		return pos, pos == len(t), true
	case strBtEotNL:
		return pos, pos == len(t) || (pos == len(t)-1 && t[pos] == '\n'), true
	case strBtWordB:
		return pos, m.wordAt(pos-1) != m.wordAt(pos), true
	case strBtNotWordB:
		return pos, m.wordAt(pos-1) == m.wordAt(pos), true
	case strBtWordStart:
		return pos, !m.wordAt(pos-1) && m.wordAt(pos), true
	case strBtWordEnd:
		return pos, m.wordAt(pos-1) && !m.wordAt(pos), true
	}
	return pos, false, false
}

// seq matches nodes[i:] at pos and then the continuation k.
func (m *strBtMatcher) seq(nodes []*strBtNode, i, pos int, k func(int) bool) bool {
	for i < len(nodes) {
		next, ok, handled := m.simple(nodes[i], pos)
		if !handled {
			break
		}
		if !ok {
			return false
		}
		pos = next
		i++
	}
	if i == len(nodes) {
		return k(pos)
	}
	return m.node(nodes[i], pos, func(p int) bool { return m.seq(nodes, i+1, p, k) })
}

// alts tries the alternatives of a group in order.
func (m *strBtMatcher) alts(n *strBtNode, pos int, k func(int) bool) bool {
	for _, alt := range n.alts {
		if m.seq(alt, 0, pos, k) {
			return true
		}
		if m.over {
			return false
		}
	}
	return false
}

// node matches n at pos and then the continuation k.
func (m *strBtMatcher) node(n *strBtNode, pos int, k func(int) bool) bool {
	if m.steps++; m.steps > strBtMaxSteps || m.depth >= strBtMaxDepth {
		m.over = true
	}
	if m.over {
		return false
	}
	m.depth++
	ok := m.nodeBody(n, pos, k)
	m.depth--
	return ok
}

func (m *strBtMatcher) nodeBody(n *strBtNode, pos int, k func(int) bool) bool {
	if next, ok, handled := m.simple(n, pos); handled {
		return ok && k(next)
	}
	switch n.kind {
	case strBtGroup:
		if n.cap == 0 {
			return m.alts(n, pos, k)
		}
		return m.alts(n, pos, func(p int) bool {
			s, e := m.caps[2*n.cap], m.caps[2*n.cap+1]
			m.caps[2*n.cap], m.caps[2*n.cap+1] = pos, p
			if k(p) {
				return true
			}
			m.caps[2*n.cap], m.caps[2*n.cap+1] = s, e
			return false
		})
	case strBtRepeat:
		if n.possessive {
			end := -1
			plain := *n
			plain.possessive = false
			if !m.rep(&plain, 0, pos, func(p int) bool { end = p; return true }) {
				return false
			}
			return k(end)
		}
		return m.rep(n, 0, pos, k)
	case strBtBackref:
		if 2*n.ref+1 >= len(m.caps) || m.caps[2*n.ref] < 0 {
			return false
		}
		ref := m.text[m.caps[2*n.ref]:m.caps[2*n.ref+1]]
		if pos+len(ref) > len(m.text) {
			return false
		}
		for i, c := range ref {
			d := m.text[pos+i]
			if c != d && !(n.fold && strLowerByte(c) == strLowerByte(d)) {
				return false
			}
		}
		return k(pos + len(ref))
	case strBtLook:
		saved := append([]int(nil), m.caps...)
		ok := false
		if n.behind {
			for start := pos; start >= max(0, pos-strBtLookBack) && !ok && !m.over; start-- {
				ok = m.alts(n, start, func(p int) bool { return p == pos })
			}
		} else {
			ok = m.alts(n, pos, func(int) bool { return true })
		}
		if m.over {
			return false
		}
		if n.neg {
			copy(m.caps, saved)
			return !ok && k(pos)
		}
		if ok && k(pos) {
			return true
		}
		copy(m.caps, saved)
		return false
	case strBtAtomic:
		saved := append([]int(nil), m.caps...)
		end := -1
		if !m.alts(n, pos, func(p int) bool { end = p; return true }) {
			return false
		}
		if k(end) {
			return true
		}
		copy(m.caps, saved)
		return false
	}
	return false
}

// rep matches the remaining iterations of a repeat node.
func (m *strBtMatcher) rep(n *strBtNode, count, pos int, k func(int) bool) bool {
	if n.sub.kind == strBtSet && count == 0 {
		set, t := n.sub.set, m.text
		if n.lazy {
			for c := 0; ; c++ {
				if c >= n.min && k(pos+c) {
					return true
				}
				if m.over || (n.max >= 0 && c >= n.max) || pos+c >= len(t) || !set[t[pos+c]] {
					return false
				}
			}
		}
		c := 0
		for (n.max < 0 || c < n.max) && pos+c < len(t) && set[t[pos+c]] {
			c++
		}
		for ; c >= n.min; c-- {
			if k(pos + c) {
				return true
			}
			if m.over {
				return false
			}
		}
		return false
	}
	if count < n.min {
		return m.node(n.sub, pos, func(p int) bool { return m.rep(n, count+1, p, k) })
	}
	more := func() bool {
		if n.max >= 0 && count >= n.max {
			return false
		}
		return m.node(n.sub, pos, func(p int) bool {
			if p == pos {
				return false // an empty iteration cannot make progress
			}
			return m.rep(n, count+1, p, k)
		})
	}
	if n.lazy {
		return k(pos) || (!m.over && more())
	}
	return more() || (!m.over && k(pos))
}

// findAll is strRe.findAll for the backtracking engine.
func (pr *strBtProg) findAll(text []byte, once, emptyMatch bool) ([][]int, error) {
	m := &strBtMatcher{text: text, caps: make([]int, 2*(pr.ngroups+1))}
	var out [][]int
	for start := 0; start <= len(text); {
		found, end, s := false, 0, start
		for ; s <= len(text); s++ {
			for i := range m.caps {
				m.caps[i] = -1
			}
			if m.alts(pr.top, s, func(p int) bool { end = p; return true }) {
				found = true
				break
			}
			if m.over {
				return nil, strBtErrorf("the pattern is too complex for the backtracking matcher (step limit exceeded)")
			}
		}
		if !found {
			break
		}
		m.caps[0], m.caps[1] = s, end
		if end > s || emptyMatch {
			out = append(out, append([]int(nil), m.caps...))
			if once {
				break
			}
		}
		if end == s {
			start = end + 1
		} else {
			start = end
		}
	}
	return out, nil
}
