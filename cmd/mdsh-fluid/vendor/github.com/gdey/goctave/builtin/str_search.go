package builtin

import (
	"sort"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// strRegisterSearch registers searching, replacing, splitting and joining.
func strRegisterSearch(in *interp.Interp) {
	reg(in, strIndexFn(false), "index")
	reg(in, strIndexFn(true), "rindex")
	reg(in, strBiStrchr, "strchr")
	reg(in, strBiStrfind, "strfind")
	reg(in, strBiStrrep, "strrep")
	reg(in, strBiStrsplit, "strsplit")
	reg(in, strBiOstrsplit, "ostrsplit")
	reg(in, strBiStrjoin, "strjoin")
	reg(in, strBiStrtok, "strtok")
	reg(in, strBiRegexptranslate, "regexptranslate")
	reg(in, strBiDoEscapes, "do_string_escapes")
	reg(in, strBiUndoEscapes, "undo_string_escapes")
	in.MarkNonRetaining("index", "rindex", "strfind")
}

// strIndexFn builds index (first occurrence) and rindex (last).
func strIndexFn(last bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(2, 3); err != nil {
			return nil, err
		}
		strs, ok := strList(c.Args[0])
		if a, isChar := strChar(c.Args[0]); isChar && len(a.Dims()) == 2 && a.Dims()[0] > 1 {
			strs = strRows(a)
		}
		if !ok {
			return nil, c.Errorf("S must be a string, string array, or cellstr")
		}
		pats, ok := strList(c.Args[1])
		if !ok {
			return nil, interp.Errorf("", "strfind: PATTERN must be a string or cell array of strings")
		}
		fromEnd := last
		if len(c.Args) == 3 {
			switch d, _ := strOptName(c.Args[2]); d {
			case "first":
				fromEnd = false
			case "last":
				fromEnd = true
			default:
				return nil, c.Errorf("DIRECTION must be either \"first\" or \"last\"")
			}
		}
		n := max(len(strs), len(pats))
		if (len(strs) != n && len(strs) != 1) || (len(pats) != n && len(pats) != 1) {
			return nil, c.Errorf("S and T must have the same number of elements")
		}
		out := make([]float64, n)
		for i := range out {
			s, t := strs[min(i, len(strs)-1)], pats[min(i, len(pats)-1)]
			if t == "" {
				continue
			}
			if fromEnd {
				out[i] = float64(strings.LastIndex(s, t) + 1)
			} else {
				out[i] = float64(strings.Index(s, t) + 1)
			}
		}
		dims := []int{n, 1}
		for _, a := range c.Args[:2] {
			if cl, ok := a.(*value.Cell); ok && cl.Numel() == n {
				dims = cl.Dims()
				break
			}
		}
		return one(value.New(strDims(dims), out)), nil
	}
}

// strBiStrchr implements strchr (STR, CHARS, ...): the positions of the
// characters of STR that occur in CHARS, with find's extra arguments and
// outputs.
func strBiStrchr(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 4); err != nil {
		return nil, err
	}
	a, ok := strChar(c.Args[0])
	if !ok {
		return nil, c.Errorf("STR argument must be a string or string array")
	}
	set, ok := strText(c.Args[1])
	if !ok {
		return nil, c.Errorf("CHARS argument must be a string")
	}
	if set == "" {
		return nil, c.Errorf("CHARS argument must be a string")
	}
	src := strBytes(a)
	mask := make([]bool, len(src))
	for i, b := range src {
		mask[i] = strings.IndexByte(set, b) >= 0
	}
	args := append([]value.Value{value.New(csCopyDims(a.Dims()), mask)}, c.Args[2:]...)
	return c.Interp.CallByName(c.Interp.Context(), "find", args, c.Nargout)
}

// strFindAll returns the 0-based start offsets of pat in s.
func strFindAll(s, pat string, overlaps bool) []int {
	var out []int
	if pat == "" || len(pat) > len(s) {
		return nil
	}
	for i := 0; i+len(pat) <= len(s); {
		k := strings.Index(s[i:], pat)
		if k < 0 {
			break
		}
		out = append(out, i+k)
		if overlaps {
			i += k + 1
		} else {
			i += k + len(pat)
		}
	}
	return out
}

func strBiStrfind(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) != 2 && len(c.Args) != 4 {
		return nil, c.InvalidCall()
	}
	overlaps := true
	if len(c.Args) == 4 {
		name, ok := strOptName(c.Args[2])
		if !ok || name != "overlaps" {
			return nil, c.Errorf("unknown option: %s", name)
		}
		if overlaps, ok = strTruth(c.Args[3]); !ok {
			return nil, c.Errorf("OVERLAPS value must be a logical scalar")
		}
	}
	// find returns the match positions as a row, or 0x0 when there are none.
	find := func(v value.Value, pat string) (value.Value, bool) {
		s, ok := strText(v)
		if !ok {
			return nil, false
		}
		idx := strFindAll(s, pat, overlaps)
		if len(idx) == 0 {
			return value.Empty(), true
		}
		xs := make([]float64, len(idx))
		for i, k := range idx {
			xs[i] = float64(k + 1)
		}
		return strFloatRow(xs), true
	}
	if pc, isCell := c.Args[1].(*value.Cell); isCell {
		// A cell of patterns searches one string for each of them.
		if _, ok := strIsCellstr(pc); !ok {
			return nil, c.Errorf("each element of CELLSTR must be a string")
		}
		if _, ok := strChar(c.Args[0]); !ok {
			return nil, c.Errorf("STR must be a string or cell array of strings")
		}
		return oneErr(strMapCell(pc, func(e value.Value) (value.Value, error) {
			pat, _ := strText(e)
			v, _ := find(c.Args[0], pat)
			return v, nil
		}))
	}
	pat, ok := strText(c.Args[1])
	if !ok {
		return nil, c.Errorf("PATTERN must be a string or cell array of strings")
	}
	switch t := c.Args[0].(type) {
	case *value.Cell:
		return oneErr(strMapCell(t, func(e value.Value) (value.Value, error) {
			v, ok := find(e, pat)
			if !ok {
				return nil, c.Errorf("each element of CELLSTR must be a string")
			}
			return v, nil
		}))
	default:
		if v, ok := find(t, pat); ok {
			return one(v), nil
		}
	}
	return nil, c.Errorf("first argument must be a string or cell array of strings")
}

// strReplaceAll replaces the occurrences of pat in s the way strrep does.
// With overlaps set every occurrence counts, also one that starts inside
// the previous one: the text before it (if any is left) is copied and the
// replacement is emitted again, so strrep ("aaa", "aa", "b") is "bb".
func strReplaceAll(s, pat, rep string, overlaps bool) string {
	idx := strFindAll(s, pat, overlaps)
	if len(idx) == 0 {
		return s
	}
	var b strings.Builder
	k := 0
	for _, at := range idx {
		if at > k {
			b.WriteString(s[k:at])
		}
		b.WriteString(rep)
		k = at + len(pat)
	}
	if k < len(s) {
		b.WriteString(s[k:])
	}
	return b.String()
}

func strBiStrrep(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) != 3 && len(c.Args) != 5 {
		return nil, c.InvalidCall()
	}
	overlaps := true
	if len(c.Args) == 5 {
		name, ok := strOptName(c.Args[3])
		if !ok || name != "overlaps" {
			return nil, c.Errorf("unknown option: %s", name)
		}
		if overlaps, ok = strTruth(c.Args[4]); !ok {
			return nil, c.Errorf("OVERLAPS value must be a logical scalar")
		}
	}
	pats, ok1 := strList(c.Args[1])
	reps, ok2 := strList(c.Args[2])
	if !ok1 || !ok2 {
		return nil, c.Errorf("PTN and REP arguments must be strings or cell arrays of strings")
	}
	switch t := c.Args[0].(type) {
	case *value.Cell:
	case *value.Array:
		if t.Class() != value.Char {
			return nil, c.Errorf("S must be a string or cell array of strings")
		}
	default:
		return nil, c.Errorf("S must be a string or cell array of strings")
	}
	// do replaces one pattern in a string or, row by row, in a char matrix.
	do := func(v value.Value, pat, rep string) (value.Value, error) {
		a, ok := strChar(v)
		if !ok {
			return nil, c.Errorf("each element of S must be a string")
		}
		if pat == "" {
			return v, nil
		}
		if d := a.Dims(); len(d) == 2 && d[0] > 1 {
			rows := strRows(a)
			for i, r := range rows {
				rows[i] = strReplaceAll(r, pat, rep, overlaps)
				if len(rows[i]) != len(rows[0]) {
					return nil, interp.Errorf("", "vertical dimensions mismatch (%dx%d vs 1x%d)", i, len(rows[0]), len(rows[i]))
				}
			}
			return value.CharMatrix(rows), nil
		}
		s, _ := strText(v)
		if !strings.Contains(s, pat) {
			return v, nil
		}
		return strRow(strReplaceAll(s, pat, rep, overlaps)), nil
	}
	pc, patIsCell := c.Args[1].(*value.Cell)
	rc, repIsCell := c.Args[2].(*value.Cell)
	sc, strIsCell := c.Args[0].(*value.Cell)
	if !patIsCell && !repIsCell {
		if strIsCell {
			return oneErr(strMapCell(sc, func(e value.Value) (value.Value, error) { return do(e, pats[0], reps[0]) }))
		}
		return oneErr(do(c.Args[0], pats[0], reps[0]))
	}
	// Cell patterns / replacements: the result is a cell with one entry
	// per pattern (or per string when S is a cell of the same size).
	n, dims := len(pats), []int{1, 1}
	if patIsCell {
		dims = pc.Dims()
	} else {
		n, dims = len(reps), rc.Dims()
	}
	if (len(pats) != n && len(pats) != 1) || (len(reps) != n && len(reps) != 1) ||
		(strIsCell && sc.Numel() != n && sc.Numel() != 1) {
		return nil, c.Errorf("S, PTN, and REP arguments must be the same size or scalars")
	}
	out := make([]value.Value, n)
	for i := range out {
		v := c.Args[0]
		if strIsCell {
			v = sc.Peek(min(i, sc.Numel()-1))
		}
		r, err := do(v, pats[min(i, len(pats)-1)], reps[min(i, len(reps)-1)])
		if err != nil {
			return nil, err
		}
		out[i] = r
	}
	return one(value.CellFrom(strDims(dims), out)), nil
}

// strSpan is a half-open byte range [lo, hi).
type strSpan struct{ lo, hi int }

// strSplitSpans cuts s at the given delimiter spans (sorted, disjoint),
// merging adjacent spans when collapse is set. It returns the pieces and
// the delimiter texts between them.
func strSplitSpans(s string, spans []strSpan, collapse bool) (pieces, seps []string) {
	if collapse {
		var merged []strSpan
		for _, sp := range spans {
			if n := len(merged); n > 0 && merged[n-1].hi == sp.lo {
				merged[n-1].hi = sp.hi
			} else {
				merged = append(merged, sp)
			}
		}
		spans = merged
	}
	pos := 0
	for _, sp := range spans {
		pieces = append(pieces, s[pos:sp.lo])
		seps = append(seps, s[sp.lo:sp.hi])
		pos = sp.hi
	}
	pieces = append(pieces, s[pos:])
	return pieces, seps
}

// strRowCell returns a 1xN cell of char rows.
func strRowCell(ss []string) *value.Cell {
	vals := make([]value.Value, len(ss))
	for i, s := range ss {
		vals[i] = strRow(s)
	}
	return strCellRow(vals)
}

func strBiStrsplit(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) == 0 {
		return nil, c.InvalidCall()
	}
	if !strIsRowText(c.Args[0]) {
		return nil, c.Errorf("S and DEL must be string values")
	}
	s, _ := strText(c.Args[0])
	rest := c.Args[1:]
	dels := []string{" ", "\f", "\n", "\r", "\t", "\v"}
	if len(rest)%2 == 1 {
		d, ok := strList(rest[0])
		if !ok {
			return nil, c.Errorf("S and DEL must be string values")
		}
		dels, rest = d, rest[1:]
	}
	collapse, regex := true, false
	for i := 0; i < len(rest); i += 2 {
		name, ok := strOptName(rest[i])
		if !ok {
			return nil, c.Errorf("S and DEL must be string values")
		}
		switch name {
		case "collapsedelimiters":
			if collapse, ok = strTruth(rest[i+1]); !ok {
				return nil, c.Errorf("COLLAPSEDELIMITERS must be a scalar value")
			}
		case "delimitertype":
			switch t, _ := strOptName(rest[i+1]); t {
			case "simple":
				regex = false
			case "regularexpression":
				regex = true
			default:
				return nil, c.Errorf("Invalid DELIMITERTYPE")
			}
		default:
			raw, _ := strText(rest[i])
			return nil, c.Errorf("invalid parameter name, '%s'", raw)
		}
	}
	var spans []strSpan
	if regex {
		re, err := strReCompile(strings.Join(dels, "|"), strReOpts{dotAll: true})
		if err != nil {
			return nil, c.Errorf("%s", err.Error())
		}
		ms, err := strReFindAll(c, re, []byte(s), false, false)
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			spans = append(spans, strSpan{m[0], m[1]})
		}
	} else {
		for i, d := range dels {
			dels[i] = strEscapes(d, nil)
		}
		// Longest delimiter first, so that it wins at any position.
		sort.SliceStable(dels, func(i, j int) bool { return len(dels[i]) > len(dels[j]) })
		for i := 0; i < len(s); {
			hit := 0
			for _, d := range dels {
				if d != "" && strings.HasPrefix(s[i:], d) {
					hit = len(d)
					break
				}
			}
			if hit == 0 {
				i++
				continue
			}
			spans = append(spans, strSpan{i, i + hit})
			i += hit
		}
	}
	pieces, seps := strSplitSpans(s, spans, collapse)
	out := []value.Value{strRowCell(pieces)}
	if c.Nargout > 1 {
		out = append(out, strRowCell(seps))
	}
	return out, nil
}

func strBiOstrsplit(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	a, ok1 := strChar(c.Args[0])
	seps, ok2 := strText(c.Args[1])
	if !ok1 || !ok2 {
		return nil, c.Errorf("S and SEP must be string values")
	}
	strip := false
	if len(c.Args) == 3 {
		var ok bool
		if strip, ok = strTruth(c.Args[2]); !ok {
			return nil, c.Errorf("STRIP_EMPTY must be a scalar value")
		}
	}
	if a.Numel() == 0 {
		return one(value.NewCell(0, 0)), nil
	}
	var pieces []string
	for _, row := range strRows(a) {
		start := 0
		for i := 0; i <= len(row); i++ {
			if i == len(row) || strings.IndexByte(seps, row[i]) >= 0 {
				if p := row[start:i]; p != "" || !strip {
					pieces = append(pieces, p)
				}
				start = i + 1
			}
		}
	}
	return one(strRowCell(pieces)), nil
}

func strBiStrjoin(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	cl, ok := strIsCellstr(c.Args[0])
	if !ok {
		return nil, c.InvalidCall()
	}
	strs := strCellTexts(cl)
	delims := []string{" "}
	if len(c.Args) == 2 {
		switch d := c.Args[1].(type) {
		case *value.Cell:
			dc, ok := strIsCellstr(d)
			if !ok {
				return nil, c.InvalidCall()
			}
			delims = strCellTexts(dc)
			if len(delims) != max(len(strs)-1, 0) {
				return nil, c.Errorf("the number of delimiters does not match the number of strings")
			}
		default:
			s, ok := strText(d)
			if !ok {
				return nil, c.InvalidCall()
			}
			delims = []string{strEscapes(s, nil)}
		}
	}
	var b strings.Builder
	for i, s := range strs {
		if i > 0 {
			b.WriteString(delims[min(i-1, len(delims)-1)])
		}
		b.WriteString(s)
	}
	return one(value.Str(b.String())), nil
}

func strBiStrtok(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	delims := "\x00\t\n\v\f\r "
	if len(c.Args) == 2 {
		if _, isCell := c.Args[1].(*value.Cell); isCell {
			// Octave compares the characters with DELIM using ==.
			return nil, interp.Errorf("Octave:undefined-function",
				"binary operator '==' not implemented for 'matrix' by 'cell' operations")
		}
		d, ok := strText(c.Args[1])
		if !ok {
			return nil, c.Errorf("DELIM must be a string or cell array of strings")
		}
		delims = d
	}
	split := func(v value.Value) (tok, rem value.Value, ok bool) {
		s, ok := strText(v)
		if !ok {
			return nil, nil, false
		}
		i := 0
		for i < len(s) && strings.IndexByte(delims, s[i]) >= 0 {
			i++
		}
		j := i
		for j < len(s) && strings.IndexByte(delims, s[j]) < 0 {
			j++
		}
		return strLike(s[i:j], v), strLike(s[j:], v), true
	}
	switch t := c.Args[0].(type) {
	case *value.Cell:
		n := t.Numel()
		if n == 0 {
			return []value.Value{value.Str(""), value.Str("")}[:max(1, min(2, c.Nargout))], nil
		}
		toks, rems := make([]value.Value, n), make([]value.Value, n)
		for i := 0; i < n; i++ {
			var ok bool
			if toks[i], rems[i], ok = split(t.Peek(i)); !ok {
				return nil, c.Errorf("STR must be a string or cell array of strings")
			}
		}
		return []value.Value{value.CellFrom(strDims(t.Dims()), toks), value.CellFrom(strDims(t.Dims()), rems)}[:max(1, min(2, c.Nargout))], nil
	default:
		tok, rem, ok := split(t)
		if !ok {
			return nil, c.Errorf("STR must be a string or cell array of strings")
		}
		if !strIsRowText(t) {
			return nil, c.Errorf("STR cannot be a 2-D character array")
		}
		if c.Nargout > 1 {
			return []value.Value{tok, rem}, nil
		}
		return one(tok), nil
	}
}

func strBiRegexptranslate(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	op, ok := strOptName(c.Args[0])
	if !ok {
		return nil, c.Errorf("operation OP must be a string")
	}
	s, ok := strText(c.Args[1])
	if !ok {
		return nil, c.Errorf("S must be a string")
	}
	var b strings.Builder
	switch op {
	case "wildcard":
		for i := 0; i < len(s); i++ {
			switch s[i] {
			case '.':
				b.WriteString(`\.`)
			case '*':
				b.WriteString(".*")
			case '?':
				b.WriteByte('.')
			default:
				b.WriteByte(s[i])
			}
		}
	case "escape":
		for i := 0; i < len(s); i++ {
			if strings.IndexByte(`$.?*+[](){}|^\`, s[i]) >= 0 {
				b.WriteByte('\\')
			}
			b.WriteByte(s[i])
		}
	default:
		return nil, c.Errorf("invalid operation OP")
	}
	return one(strLike(b.String(), c.Args[1])), nil
}

func strBiDoEscapes(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	s, ok := strText(c.Args[0])
	if !ok {
		return nil, c.Errorf("STRING argument must be of type string")
	}
	out := strEscapes(s, func(esc byte) {
		c.Interp.Warn("", "unrecognized escape sequence '\\%c' -- converting to '%c'", esc, esc)
	})
	return one(strLike(out, c.Args[0])), nil
}

func strBiUndoEscapes(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	s, ok := strText(c.Args[0])
	if !ok {
		return nil, c.Errorf("S argument must be a string")
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; ch {
		case 0:
			b.WriteString(`\0`)
		case 7:
			b.WriteString(`\a`)
		case 8:
			b.WriteString(`\b`)
		case 12:
			b.WriteString(`\f`)
		case 10:
			b.WriteString(`\n`)
		case 13:
			b.WriteString(`\r`)
		case 9:
			b.WriteString(`\t`)
		case 11:
			b.WriteString(`\v`)
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`) // UNVERIFIED: single quotes are escaped too
		case '"':
			b.WriteString(`\"`)
		default:
			b.WriteByte(ch)
		}
	}
	return one(strLike(b.String(), c.Args[0])), nil
}
