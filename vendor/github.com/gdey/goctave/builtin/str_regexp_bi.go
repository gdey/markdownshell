package builtin

import (
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// strRegisterRegexp registers regexp, regexpi and regexprep.
func strRegisterRegexp(in *interp.Interp) {
	reg(in, strRegexpFn(false), "regexp")
	reg(in, strRegexpFn(true), "regexpi")
	reg(in, strBiRegexprep, "regexprep")
}

// Output slots of regexp in Octave's default order.
const (
	strReStart = iota
	strReEnd
	strReExtents
	strReMatch
	strReTokens
	strReNames
	strReSplit
	strReNumOut
)

// strRegexpCfg is the parsed option list of a regexp call.
type strRegexpCfg struct {
	opts       strReOpts
	once       bool
	emptyMatch bool
	order      []int // output slots selected by option flags, in order
}

// strRegexpOption applies one option word; known is false for an unknown
// word.
func (cfg *strRegexpCfg) option(word string) (known bool) {
	sel := -1
	switch strings.ToLower(word) {
	case "once":
		cfg.once = true
	case "match":
		sel = strReMatch
	case "tokens":
		sel = strReTokens
	case "names":
		sel = strReNames
	case "start":
		sel = strReStart
	case "end":
		sel = strReEnd
	case "split":
		sel = strReSplit
	case "tokenextents":
		sel = strReExtents
	case "ignorecase":
		cfg.opts.ignoreCase = true
	case "matchcase":
		cfg.opts.ignoreCase = false
	case "lineanchors":
		cfg.opts.lineAnchors = true
	case "stringanchors":
		cfg.opts.lineAnchors = false
	case "dotall":
		cfg.opts.dotAll = true
	case "dotexceptnewline":
		cfg.opts.dotAll = false
	case "freespacing":
		cfg.opts.freeSpacing = true
	case "literalspacing":
		cfg.opts.freeSpacing = false
	case "emptymatch":
		cfg.emptyMatch = true
	case "noemptymatch":
		cfg.emptyMatch = false
	default:
		return false
	}
	if sel >= 0 {
		cfg.order = append(cfg.order, sel)
	}
	return true
}

// strRegexpFn builds regexp (fold false) and regexpi (fold true).
func strRegexpFn(fold bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(2, -1); err != nil {
			return nil, err
		}
		c, err := strReNumArgs(c, 2)
		if err != nil {
			return nil, err
		}
		cfg := strRegexpCfg{opts: strReOpts{ignoreCase: fold, dotAll: true}}
		for _, a := range c.Args[2:] {
			word, ok := strText(a)
			if !ok {
				return nil, c.Errorf("all input arguments must be strings or cell arrays of strings")
			}
			if !cfg.option(word) {
				return nil, c.Errorf("unrecognized option")
			}
		}
		// Selected outputs first, the others after them in default order.
		order := append([]int(nil), cfg.order...)
		for slot := 0; slot < strReNumOut; slot++ {
			used := false
			for _, o := range cfg.order {
				used = used || o == slot
			}
			if !used {
				order = append(order, slot)
			}
		}
		nout := max(1, c.Nargout)
		if nout > strReNumOut {
			return nil, c.Errorf("function called with too many outputs")
		}
		compiled := map[string]*strRe{}
		run := func(sv, pv value.Value) ([strReNumOut]value.Value, error) {
			var res [strReNumOut]value.Value
			s, ok1 := strText(sv)
			pat, ok2 := strText(pv)
			if !ok1 || !ok2 {
				return res, c.Errorf("all input arguments must be strings or cell arrays of strings")
			}
			re := compiled[pat]
			if re == nil {
				var err error
				if re, err = strReCompile(pat, cfg.opts); err != nil {
					return res, c.Errorf("%s", err.Error())
				}
				compiled[pat] = re
			}
			ms, err := strReFindAll(c, re, []byte(s), cfg.once, cfg.emptyMatch)
			if err != nil {
				return res, err
			}
			return strRegexpOutputs(s, re, ms, cfg.once), nil
		}
		sCell, sIsCell := c.Args[0].(*value.Cell)
		pCell, pIsCell := c.Args[1].(*value.Cell)
		if !sIsCell && !pIsCell {
			res, err := run(c.Args[0], c.Args[1])
			if err != nil {
				return nil, err
			}
			out := make([]value.Value, nout)
			for i := range out {
				out[i] = res[order[i]]
			}
			return out, nil
		}
		// Cell input: every output is a cell of per-element results.
		dims, n := []int{1, 1}, 1
		switch {
		case sIsCell && pIsCell && sCell.Numel() != 1 && pCell.Numel() != 1:
			if !strSameDims(sCell.Dims(), pCell.Dims()) {
				return nil, c.Errorf("all cell array arguments must be the same size")
			}
			dims, n = sCell.Dims(), sCell.Numel()
		case sIsCell && (sCell.Numel() != 1 || !pIsCell):
			dims, n = sCell.Dims(), sCell.Numel()
		case pIsCell:
			dims, n = pCell.Dims(), pCell.Numel()
		}
		pick := func(v value.Value, cl *value.Cell, isCell bool, i int) value.Value {
			if !isCell {
				return v
			}
			if cl.Numel() == 1 {
				return cl.Peek(0)
			}
			return cl.Peek(i)
		}
		cols := make([][]value.Value, nout)
		for i := range cols {
			cols[i] = make([]value.Value, n)
		}
		for i := 0; i < n; i++ {
			res, err := run(pick(c.Args[0], sCell, sIsCell, i), pick(c.Args[1], pCell, pIsCell, i))
			if err != nil {
				return nil, err
			}
			for j := range cols {
				cols[j][i] = res[order[j]]
			}
		}
		out := make([]value.Value, nout)
		for j := range out {
			out[j] = value.CellFrom(strDims(dims), cols[j])
		}
		return out, nil
	}
}

// strReNumArgs returns c with the numeric arrays among its first n
// arguments converted to text, each with Octave's implicit-conversion
// warning (regexp and regexprep accept numbers for their string arguments).
func strReNumArgs(c *interp.Call, n int) (*interp.Call, error) {
	var args []value.Value
	for i := 0; i < n && i < len(c.Args); i++ {
		a, ok := c.Args[i].(*value.Array)
		if !ok || a.Class() == value.Char || a.IsComplex() {
			continue
		}
		kind := "matrix"
		if a.Numel() == 1 {
			kind = "scalar"
		}
		c.Interp.Warn("Octave:num-to-str", "implicit conversion from %s to sq_string", kind)
		ch, err := value.Convert(a, value.Char)
		if err != nil {
			return nil, err
		}
		if args == nil {
			args = append([]value.Value(nil), c.Args...)
		}
		args[i] = ch
	}
	if args == nil {
		return c, nil
	}
	cc := *c
	cc.Args = args
	return &cc, nil
}

// strReTokenSpans returns the tokens of one match in Octave's numbering:
// groups that took no part in the match are left out, and so is a group
// that matched the empty string at the very start of the text, so later
// tokens move up (a pattern without groups has no tokens at all). The
// "tokens" output and the $N references of regexprep both use this list.
func strReTokenSpans(m []int, ngroups int) []strSpan {
	var spans []strSpan
	for g := 1; g <= ngroups && 2*g+1 < len(m); g++ {
		if m[2*g] >= 0 && m[2*g+1] > 0 {
			spans = append(spans, strSpan{m[2*g], m[2*g+1]})
		}
	}
	return spans
}

// strRegexpOutputs builds the seven outputs of regexp for one string.
func strRegexpOutputs(s string, re *strRe, ms [][]int, once bool) [strReNumOut]value.Value {
	var res [strReNumOut]value.Value
	ng := re.ngroups
	// Per-match pieces.
	tokensOf := func(m []int, column bool) value.Value {
		spans := strReTokenSpans(m, ng)
		toks := make([]value.Value, len(spans))
		for i, sp := range spans {
			toks[i] = value.Str(s[sp.lo:sp.hi])
		}
		if column && len(toks) > 0 {
			return value.CellFrom([]int{len(toks), 1}, toks)
		}
		return strCellRow(toks)
	}
	extentsOf := func(m []int) value.Value {
		spans := strReTokenSpans(m, ng)
		data := make([]float64, 2*len(spans))
		for i, sp := range spans {
			data[i], data[len(spans)+i] = float64(sp.lo+1), float64(sp.hi)
		}
		return value.Matrix(len(spans), 2, data)
	}
	// Split pieces.
	var pieces []value.Value
	pos := 0
	for _, m := range ms {
		pieces = append(pieces, value.Str(s[pos:m[0]]))
		pos = m[1]
	}
	pieces = append(pieces, value.Str(s[pos:]))
	res[strReSplit] = strCellRow(pieces)

	// Named tokens: one struct per match (a 0x0 struct array when
	// nothing matched).
	var fields []string
	var groups []int
	for g := 1; g <= ng && g < len(re.names); g++ {
		if re.names[g] != "" {
			fields, groups = append(fields, re.names[g]), append(groups, g)
		}
	}
	nm := len(ms)
	if once && nm > 1 {
		nm = 1
	}
	ndims := []int{1, nm}
	if nm == 0 {
		ndims = []int{0, 0}
	}
	names := value.NewStructArray(ndims, fields...)
	for i := 0; i < nm; i++ {
		m := ms[i]
		for k, g := range groups {
			text := ""
			if m[2*g] >= 0 {
				text = s[m[2*g]:m[2*g+1]]
			}
			names.SetAt(i, fields[k], value.Str(text))
		}
	}
	res[strReNames] = names

	if once {
		if len(ms) == 0 {
			res[strReStart], res[strReEnd], res[strReExtents] = value.Empty(), value.Empty(), value.Empty()
			res[strReMatch] = value.Str("")
			res[strReTokens] = value.NewCell(0, 0)
			return res
		}
		m := ms[0]
		res[strReStart], res[strReEnd] = value.Scalar(float64(m[0]+1)), value.Scalar(float64(m[1]))
		res[strReExtents] = extentsOf(m)
		res[strReMatch] = value.Str(s[m[0]:m[1]])
		res[strReTokens] = tokensOf(m, true)
		return res
	}
	n := len(ms)
	starts, ends := make([]float64, n), make([]float64, n)
	ext, mat, tok := make([]value.Value, n), make([]value.Value, n), make([]value.Value, n)
	for i, m := range ms {
		starts[i], ends[i] = float64(m[0]+1), float64(m[1])
		ext[i], mat[i], tok[i] = extentsOf(m), value.Str(s[m[0]:m[1]]), tokensOf(m, false)
	}
	res[strReStart], res[strReEnd] = strFloatRow(starts), strFloatRow(ends)
	res[strReExtents], res[strReMatch], res[strReTokens] = strCellRow(ext), strCellRow(mat), strCellRow(tok)
	return res
}

// strRepPart is a piece of a parsed regexprep replacement: literal text
// or (when group >= 0) a token reference.
type strRepPart struct {
	text  string
	group int
}

// strParseReplacement splits a replacement string into literals and $N
// references. Letter escapes are processed when escapes is set (the
// string was single-quoted; the lexer already handled double-quoted ones).
func strParseReplacement(rep string, escapes bool) []strRepPart {
	var parts []strRepPart
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			parts = append(parts, strRepPart{text: lit.String(), group: -1})
			lit.Reset()
		}
	}
	for i := 0; i < len(rep); i++ {
		ch := rep[i]
		switch {
		case ch == '\\' && i+1 < len(rep):
			e := rep[i+1]
			switch {
			case e == '$' || e == '\\':
				lit.WriteByte(e)
				i++
			case escapes && strings.IndexByte("abfnrtv01234567x", e) >= 0:
				// Decode exactly one escape sequence.
				j := i + 2
				switch {
				case e == 'x':
					for j < len(rep) && j < i+4 && strHexVal(rep[j]) >= 0 {
						j++
					}
				case e >= '0' && e <= '7':
					for j < len(rep) && j < i+4 && rep[j] >= '0' && rep[j] <= '7' {
						j++
					}
				}
				lit.WriteString(strEscapes(rep[i:j], nil))
				i = j - 1
			default:
				lit.WriteByte(ch)
			}
		case ch == '$' && i+1 < len(rep) && rep[i+1] >= '0' && rep[i+1] <= '9':
			flush()
			parts = append(parts, strRepPart{group: int(rep[i+1] - '0')})
			i++
		default:
			lit.WriteByte(ch)
		}
	}
	flush()
	return parts
}

func strBiRegexprep(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, -1); err != nil {
		return nil, err
	}
	c, err := strReNumArgs(c, 3)
	if err != nil {
		return nil, err
	}
	cfg := strRegexpCfg{opts: strReOpts{dotAll: true}}
	for _, a := range c.Args[3:] {
		word, ok := strText(a)
		if !ok {
			return nil, c.Errorf("all arguments must be strings or cell arrays of strings")
		}
		if strings.EqualFold(word, "warnings") {
			continue
		}
		if !cfg.option(word) {
			return nil, c.Errorf("unknown option \"%s\"", word)
		}
	}
	bad := func() ([]value.Value, error) {
		return nil, c.Errorf("all arguments must be strings or cell arrays of strings")
	}
	pats, ok := strList(c.Args[1])
	if !ok {
		return bad()
	}
	var repVals []value.Value
	switch r := c.Args[2].(type) {
	case *value.Cell:
		if _, ok := strIsCellstr(r); !ok {
			return bad()
		}
		for i := 0; i < r.Numel(); i++ {
			repVals = append(repVals, r.Peek(i))
		}
	default:
		if _, ok := strChar(r); !ok {
			return bad()
		}
		repVals = []value.Value{r}
	}
	if len(repVals) != 1 && len(repVals) != len(pats) {
		return nil, c.Errorf("number of patterns and replacements must match")
	}
	type step struct {
		re    *strRe
		parts []strRepPart
	}
	steps := make([]step, len(pats))
	for i, p := range pats {
		re, err := strReCompile(p, cfg.opts)
		if err != nil {
			return nil, c.Errorf("%s", err.Error())
		}
		rv := repVals[min(i, len(repVals)-1)].(*value.Array)
		rep, _ := strText(rv)
		steps[i] = step{re, strParseReplacement(rep, !rv.IsDQ())}
	}
	do := func(v value.Value) (value.Value, error) {
		s, ok := strText(v)
		if !ok {
			return nil, c.Errorf("all arguments must be strings or cell arrays of strings")
		}
		changed := false
		for _, st := range steps {
			ms, err := strReFindAll(c, st.re, []byte(s), cfg.once, cfg.emptyMatch)
			if err != nil {
				return nil, err
			}
			if len(ms) == 0 {
				continue
			}
			changed = true
			var b strings.Builder
			pos := 0
			for _, m := range ms {
				b.WriteString(s[pos:m[0]])
				toks := strReTokenSpans(m, st.re.ngroups)
				for _, part := range st.parts {
					switch g := part.group; {
					case g < 0:
						b.WriteString(part.text)
					case g == 0:
						b.WriteString(s[m[0]:m[1]])
					case g <= len(toks):
						b.WriteString(s[toks[g-1].lo:toks[g-1].hi])
					}
				}
				pos = m[1]
			}
			b.WriteString(s[pos:])
			s = b.String()
		}
		if !changed {
			return v, nil
		}
		return value.Str(s), nil
	}
	switch t := c.Args[0].(type) {
	case *value.Cell:
		return oneErr(strMapCell(t, do))
	case *value.Array:
		if t.Class() == value.Char {
			return oneErr(do(t))
		}
	}
	return bad()
}
