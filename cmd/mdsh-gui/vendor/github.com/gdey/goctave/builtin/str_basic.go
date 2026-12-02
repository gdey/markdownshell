package builtin

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// strRegisterBasic registers case conversion, trimming, concatenation and
// the character-class predicates.
func strRegisterBasic(in *interp.Interp) {
	reg(in, strCaseFn(true), "upper", "toupper")
	reg(in, strCaseFn(false), "lower", "tolower")
	reg(in, strBiBlanks, "blanks")
	reg(in, strBiStrtrim, "strtrim")
	reg(in, strBiDeblank, "deblank")
	reg(in, strBiStrcat, "strcat")
	reg(in, strBiStrvcat, "strvcat")
	reg(in, strBiCstrcat, "cstrcat")
	reg(in, strBiSubstr, "substr")
	reg(in, strBiStrjust, "strjust")
	reg(in, strBiMerge, "merge", "ifelse")
	reg(in, strBiValidatestring, "validatestring")
	if !in.IsBuiltin("iskeyword") {
		reg(in, strBiIskeyword, "iskeyword")
	}
	pred(in, "isstring", func(value.Value) bool { return false })

	// Bytes above 127 are classified as the Latin-1 character with that
	// code. UNVERIFIED beyond the three cases Octave's output confirms
	// (isalpha (char (200)), isdigit (char (178)), !isspace (char (160))).
	hi := func(c byte, f func(r rune) bool) bool { return c >= 128 && f(rune(c)) }
	isAlpha := func(c byte) bool {
		return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || hi(c, unicode.IsLetter)
	}
	isDigit := func(c byte) bool { return (c >= '0' && c <= '9') || c == 0xB2 || c == 0xB3 || c == 0xB9 }
	isGraph := func(c byte) bool { return (c > 32 && c < 127) || c > 160 }
	reg(in, strClassFn(func(c byte) bool { return strings.IndexByte(strSpace, c) >= 0 }), "isspace")
	reg(in, strClassFn(isAlpha), "isalpha", "isletter")
	reg(in, strClassFn(isDigit), "isdigit")
	reg(in, strClassFn(func(c byte) bool { return (c >= 'A' && c <= 'Z') || hi(c, unicode.IsUpper) }), "isupper")
	reg(in, strClassFn(func(c byte) bool { return (c >= 'a' && c <= 'z') || hi(c, unicode.IsLower) }), "islower")
	reg(in, strClassFn(func(c byte) bool { return isAlpha(c) || isDigit(c) }), "isalnum")
	reg(in, strClassFn(func(c byte) bool { return isGraph(c) && !isAlpha(c) && !isDigit(c) }), "ispunct")
	reg(in, strClassFn(func(c byte) bool { return c < 32 || (c >= 127 && c < 160) }), "iscntrl")
	reg(in, strClassFn(func(c byte) bool { return strHexVal(c) >= 0 }), "isxdigit")
	reg(in, strClassFn(isGraph), "isgraph")
	reg(in, strClassFn(func(c byte) bool { return c == ' ' || isGraph(c) }), "isprint")
	reg(in, strClassFn(func(c byte) bool { return c < 128 }), "isascii")

	in.MarkNonRetaining("isstring", "isspace", "isalpha", "isletter", "isdigit", "isupper", "islower",
		"isalnum", "ispunct", "iscntrl", "isxdigit", "isgraph", "isprint", "isascii")
}

// strCaseFn builds upper/lower: char arrays are converted, cell arrays
// element by element, numbers are returned unchanged. Text that is valid
// UTF-8 is converted with Unicode rules where that keeps the byte length;
// otherwise only ASCII letters change and Octave's multi-byte warning is
// printed.
func strCaseFn(up bool) interp.Builtin {
	name := "tolower"
	conv, uni := strLowerByte, bytes.ToLower
	if up {
		name = "toupper"
		conv, uni = strUpperByte, bytes.ToUpper
	}
	var apply func(g *nestGuard, c *interp.Call, v value.Value) (value.Value, error)
	apply = func(g *nestGuard, c *interp.Call, v value.Value) (value.Value, error) {
		switch t := v.(type) {
		case *value.Array:
			if t.Class() != value.Char {
				return v, nil
			}
			src := strBytes(t)
			out := make([]byte, len(src))
			ascii := true
			for i, ch := range src {
				out[i] = conv(ch)
				ascii = ascii && ch < 0x80
			}
			if !ascii {
				if u := uni(src); utf8.Valid(src) && len(u) == len(src) {
					out = u
				} else if !utf8.Valid(src) {
					c.Interp.Warn("", "UMAP: Possible multi-byte error.")
				}
			}
			return value.NewChar(strDims(t.Dims()), out), nil
		case *value.Cell:
			return g.mapCell(t, func(e value.Value) (value.Value, error) { return apply(g, c, e) })
		}
		return nil, interp.Errorf("", "%s: not defined for %s", name, value.TypeName(v))
	}
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		v, err := apply(newNestGuard(c), c, c.Args[0])
		return one(v), err
	}
}

// cell array.
func strClassFn(test func(byte) bool) interp.Builtin {
	var apply func(g *nestGuard, v value.Value) (value.Value, error)
	apply = func(g *nestGuard, v value.Value) (value.Value, error) {
		switch t := v.(type) {
		case *value.Array:
			out := make([]bool, t.Numel())
			if t.Class() == value.Char {
				for i, ch := range strBytes(t) {
					out[i] = test(ch)
				}
			} else if !t.IsComplex() {
				// Numbers are taken as character codes.
				for i := range out {
					if x := t.Float(i); x >= 0 && x <= 255 && x == math.Trunc(x) {
						out[i] = test(byte(x))
					}
				}
			}
			return strBools(t.Dims(), out), nil
		case *value.Cell:
			return g.mapCell(t, func(e value.Value) (value.Value, error) { return apply(g, e) })
		}
		return nil, &interp.Error{Message: "wrong type argument '" + typeDesc(v) + "'"}
	}
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		v, err := apply(newNestGuard(c), c.Args[0])
		if err != nil {
			return nil, c.Errorf("%s", interp.AsError(err).Message)
		}
		return one(v), nil
	}
}

func strBiBlanks(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.Numel() != 1 || a.IsComplex() || a.Float(0) < 0 || a.Float(0) != float64(int(a.Float(0))) {
		return nil, c.Errorf("N must be a non-negative integer")
	}
	if a.Float(0) > 1<<40 {
		return nil, errOutOfMemory()
	}
	if err := allocN(int(a.Float(0)), szByte); err != nil {
		return nil, err
	}
	return one(value.Str(strings.Repeat(" ", int(a.Float(0))))), nil
}

// strTrimMatrix removes the leading (when lead is set) and trailing
// columns of a char array that hold only whitespace or NUL in every row.
func strTrimMatrix(a *value.Array, lead bool) value.Value {
	d := a.Dims()
	b := strBytes(a)
	m := d[0]
	if m == 0 || len(b) == 0 {
		return a
	}
	n := len(b) / m
	set := strTrimSet
	if lead {
		set = strSpace // strtrim keeps NUL characters, deblank removes them
	}
	blank := func(j int) bool {
		for i := 0; i < m; i++ {
			if strings.IndexByte(set, b[i+j*m]) < 0 {
				return false
			}
		}
		return true
	}
	lo, hi := 0, n
	for hi > 0 && blank(hi-1) {
		hi--
	}
	if lead {
		for lo < hi && blank(lo) {
			lo++
		}
	}
	if lo == 0 && hi == n {
		return a
	}
	if hi <= lo {
		return value.Str("")
	}
	return value.NewChar([]int{m, hi - lo}, append([]byte(nil), b[lo*m:hi*m]...))
}

// strTrimValue implements strtrim/deblank on one value.
func strTrimValue(c *interp.Call, v value.Value, lead bool) (value.Value, error) {
	return strTrimValueG(newNestGuard(c), c, v, lead)
}

func strTrimValueG(g *nestGuard, c *interp.Call, v value.Value, lead bool) (value.Value, error) {
	switch t := v.(type) {
	case *value.Array:
		if t.Class() == value.Char {
			return strTrimMatrix(t, lead), nil
		}
		if !lead && t.Numel() == 0 {
			return v, nil
		}
	case *value.Cell:
		return g.mapCell(t, func(e value.Value) (value.Value, error) { return strTrimValueG(g, c, e, lead) })
	}
	return nil, c.Errorf("S argument must be a string or cellstring")
}

func strBiStrtrim(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	v, err := strTrimValue(c, c.Args[0], true)
	return one(v), err
}

func strBiDeblank(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	v, err := strTrimValue(c, c.Args[0], false)
	return one(v), err
}

func strBiStrcat(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) == 0 {
		return one(value.Str("")), nil
	}
	anyCell, allChar := false, true
	for _, a := range c.Args {
		switch t := a.(type) {
		case *value.Cell:
			anyCell = true
			allChar = false
		case *value.Array:
			if t.Class() != value.Char {
				allChar = false
			}
		default:
			return nil, c.Errorf("inputs must be strings or cells of strings")
		}
	}
	if anyCell {
		return strcatCells(c)
	}
	if !allChar {
		// Numbers are taken as character codes.
		args := make([]value.Value, len(c.Args))
		for i, a := range c.Args {
			ch, err := value.Convert(a, value.Char)
			if err != nil {
				return nil, err
			}
			args[i] = ch
		}
		cc := *c
		cc.Args = args
		c = &cc
	}
	return strcatChars(c)
}

// strcatChars concatenates char arrays row by row after removing the
// trailing whitespace of every row.
func strcatChars(c *interp.Call) ([]value.Value, error) {
	var parts [][]string
	m := 1
	for _, a := range c.Args {
		arr := a.(*value.Array)
		if arr.Numel() == 0 {
			continue
		}
		rows := strRows(arr)
		for i, r := range rows {
			rows[i] = strings.TrimRight(r, " ") // only blanks: tabs and newlines stay
		}
		if len(rows) > 1 {
			if m > 1 && len(rows) != m {
				return nil, c.Errorf("nonconformant arguments (%d rows vs %d rows)", m, len(rows))
			}
			m = len(rows)
		}
		parts = append(parts, rows)
	}
	out := make([]string, m)
	for i := range out {
		var b strings.Builder
		for _, rows := range parts {
			if len(rows) == 1 {
				b.WriteString(rows[0])
			} else {
				b.WriteString(rows[i])
			}
		}
		out[i] = b.String()
	}
	if m == 1 {
		if out[0] == "" {
			return one(value.Zeros(value.Char, 1, 0)), nil
		}
		return one(value.Str(out[0])), nil
	}
	return one(value.CharMatrix(out)), nil
}

// strcatCells is strcat with at least one cell argument: the result is a
// cell array and no whitespace is removed.
func strcatCells(c *interp.Call) ([]value.Value, error) {
	dims := []int{1, 1}
	n := 1
	for _, a := range c.Args {
		cl, ok := a.(*value.Cell)
		if !ok || cl.Numel() == 1 {
			continue
		}
		if n != 1 && !strSameDims(dims, cl.Dims()) {
			return nil, c.Errorf("arguments must be the same size, or be scalars")
		}
		if n == 1 {
			dims, n = strDims(cl.Dims()), cl.Numel()
		}
	}
	// A non-scalar cell fixes the size even when it is empty.
	for _, a := range c.Args {
		if cl, ok := a.(*value.Cell); ok && cl.Numel() == 0 {
			dims, n = strDims(cl.Dims()), 0
		}
	}
	out := make([]value.Value, n)
	for i := range out {
		var b strings.Builder
		for _, a := range c.Args {
			var e value.Value = a
			if cl, ok := a.(*value.Cell); ok {
				if cl.Numel() == 1 {
					e = cl.Peek(0)
				} else {
					e = cl.Peek(i)
				}
			}
			s, ok := strText(e)
			if !ok {
				// A number is taken as a character code; inside a cell
				// Octave warns about the conversion.
				arr, isArr := e.(*value.Array)
				if !isArr || arr.IsComplex() {
					return nil, c.Errorf("inputs must be strings or cells of strings")
				}
				if _, inCell := a.(*value.Cell); inCell {
					c.Interp.Warn("Octave:num-to-str", "implicit conversion from numeric to char")
				}
				ch, err := value.Convert(arr, value.Char)
				if err != nil {
					return nil, err
				}
				s, _ = strText(ch)
			}
			b.WriteString(s)
		}
		out[i] = value.Str(b.String())
	}
	return one(value.CellFrom(dims, out)), nil
}

// strSameDims reports whether two dimension vectors are equal.
func strSameDims(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func strBiStrvcat(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) == 0 {
		return one(value.Str("")), nil
	}
	var rows []string
	var add func(v value.Value) error
	add = func(v value.Value) error {
		switch t := v.(type) {
		case *value.Cell:
			for i := 0; i < t.Numel(); i++ {
				if err := add(t.Peek(i)); err != nil {
					return err
				}
			}
			return nil
		case *value.Array:
			a := t
			if a.Class() != value.Char {
				cv, err := value.ToChar(a)
				if err != nil {
					return err
				}
				a = cv.(*value.Array)
			}
			if a.Numel() == 0 {
				return nil // unlike char, empty strings are dropped
			}
			rows = append(rows, strRows(a)...)
			return nil
		}
		return c.Errorf("wrong type argument '%s'", typeDesc(v))
	}
	for _, a := range c.Args {
		if err := add(a); err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		return one(value.Str("")), nil
	}
	return one(value.CharMatrix(rows)), nil
}

func strBiCstrcat(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) == 0 {
		return one(value.Str("")), nil
	}
	for _, a := range c.Args {
		if _, ok := strChar(a); !ok {
			return nil, c.Errorf("arguments must be character strings")
		}
	}
	return oneErr(value.HorzCat(c.Args...))
}

// strBiSubstr implements substr(s, offset, len): the LEN characters of S
// starting at OFFSET (to the end when LEN is omitted).
func strBiSubstr(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	s, ok := strText(c.Args[0])
	if !ok {
		return nil, c.Errorf("S must be a string or string array")
	}
	off, err := c.Int(1)
	if err != nil {
		return nil, err
	}
	n := len(s) - off + 1
	if len(c.Args) == 3 {
		if n, err = c.Int(2); err != nil {
			return nil, err
		}
	}
	if off < 1 || off > len(s) {
		return nil, c.Errorf("OFFSET = %d out of range", off)
	}
	if n < 0 || off-1+n > len(s) {
		return nil, c.Errorf("LEN = %d out of range", n)
	}
	return one(strRow(s[off-1 : off-1+n])), nil
}

func strBiStrjust(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	a, ok := strChar(c.Args[0])
	if !ok || len(a.Dims()) != 2 {
		return nil, c.Errorf("S must be a string")
	}
	mode := "right"
	if len(c.Args) == 2 {
		m, ok := strOptName(c.Args[1])
		if !ok {
			return nil, c.Errorf("MODE must be a string")
		}
		mode = m
	}
	if a.Numel() == 0 {
		return one(a), nil
	}
	rows := strRows(a)
	for i, r := range rows {
		w := len(r)
		t := strings.Trim(r, " \x00")
		pad := w - len(t)
		switch mode {
		case "left":
			rows[i] = t + strings.Repeat(" ", pad)
		case "center":
			l := pad / 2
			rows[i] = strings.Repeat(" ", l) + t + strings.Repeat(" ", pad-l)
		case "right":
			rows[i] = strings.Repeat(" ", pad) + t
		default:
			return nil, c.Errorf("MODE must be \"left\", \"center\" or \"right\"")
		}
	}
	return one(value.CharMatrix(rows)), nil
}

// strBiMerge implements merge/ifelse(mask, tval, fval).
func strBiMerge(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 3); err != nil {
		return nil, err
	}
	mask, ok := c.Args[0].(*value.Array)
	if !ok || mask.Class() != value.Logical {
		return nil, c.Errorf("first argument must be logical")
	}
	bits, _ := value.Data[bool](mask)
	tv, fv := c.Args[1], c.Args[2]
	if len(bits) == 1 {
		if bits[0] {
			return one(tv), nil
		}
		return one(fv), nil
	}
	tNum, tOK := tv.(*value.Array)
	fNum, fOK := fv.(*value.Array)
	if !tOK || !fOK {
		return nil, c.Errorf("TVAL and FVAL must be arrays when MASK is not a scalar")
	}
	md := mask.Dims()
	for _, a := range []*value.Array{tNum, fNum} {
		if a.Numel() != 1 && !strSameDims(a.Dims(), md) {
			return nil, c.Errorf("MASK, TVAL, and FVAL dims must match")
		}
	}
	expand := func(a *value.Array) (value.Value, error) {
		if a.Numel() != 1 {
			return a, nil
		}
		ones := make([]int, len(bits))
		for i := range ones {
			ones[i] = 1
		}
		v, err := value.Index(a, []value.Idx{value.IdxInts(ones...)})
		if err != nil {
			return nil, err
		}
		return value.Reshape(v, md...)
	}
	res, err := expand(fNum)
	if err != nil {
		return nil, err
	}
	var rhs value.Value = tNum
	if tNum.Numel() != 1 {
		if rhs, err = value.Index(tNum, []value.Idx{value.IdxMask(bits)}); err != nil {
			return nil, err
		}
	}
	any := false
	for _, b := range bits {
		any = any || b
	}
	if !any {
		// The class of the result still follows both branches.
		empty, err := value.Index(tNum, []value.Idx{value.IdxInts()})
		if err == nil {
			if cat, err := value.VertCat(value.Flatten(res), value.Flatten(empty)); err == nil {
				return oneErr(value.Reshape(cat, md...))
			}
		}
		return one(res), nil
	}
	return oneErr(value.IndexAssign(res, []value.Idx{value.IdxMask(bits)}, rhs))
}

func strBiValidatestring(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 5); err != nil {
		return nil, err
	}
	if !strIsRowText(c.Args[0]) || c.Args[0].Numel() == 0 {
		return nil, c.Errorf("STR must be a single character string")
	}
	s, _ := strText(c.Args[0])
	cl, ok := strIsCellstr(c.Args[1])
	if !ok {
		return nil, c.Errorf("STRARRAY must be a cellstr")
	}
	opts := strCellTexts(cl)
	// Optional FUNCNAME, VARNAME and POSITION only decorate the message.
	prefix := "validatestring: "
	var names, where []string
	for _, a := range c.Args[2:] {
		if t, ok := strText(a); ok {
			names = append(names, t)
		} else if n, ok := a.(*value.Array); ok && n.Numel() == 1 {
			where = append(where, fmt.Sprintf("argument #%d", int(n.Float(0))))
		}
	}
	if len(names) > 0 && names[0] != "" {
		prefix = names[0] + ": "
	}
	if len(names) > 1 && names[1] != "" {
		where = append([]string{"variable " + names[1]}, where...)
	}
	subject := "'" + s + "'"
	if len(where) > 0 {
		subject += " (" + strings.Join(where, ", ") + ")"
	}
	var matches []string
	ls := strLower(s)
	for _, o := range opts {
		if len(o) >= len(s) && strLower(o[:len(s)]) == ls {
			if len(o) == len(s) {
				return one(value.Str(o)), nil // exact match wins
			}
			matches = append(matches, o)
		}
	}
	list := func(xs []string) string {
		if len(xs) == 0 {
			return ""
		}
		return "\n'" + strings.Join(xs, "', '") + "'"
	}
	switch len(matches) {
	case 0:
		return nil, &interp.Error{Message: prefix + subject + " does not match any of" + list(opts)}
	case 1:
		return one(value.Str(matches[0])), nil
	}
	// Several candidates: fine when the shortest is a prefix of all others.
	short := matches[0]
	for _, m := range matches {
		if len(m) < len(short) {
			short = m
		}
	}
	for _, m := range matches {
		if strLower(m[:len(short)]) != strLower(short) {
			return nil, &interp.Error{Message: prefix + subject + " matches multiple possible values:" + list(matches)}
		}
	}
	return one(value.Str(short)), nil
}

// strKeywords are Octave's reserved words, as iskeyword () lists them.
var strKeywords = []string{
	"__FILE__", "__LINE__", "break", "case", "catch", "classdef", "continue", "do", "else", "elseif", "end",
	"end_try_catch", "end_unwind_protect", "endclassdef", "endenumeration", "endevents", "endfor", "endfunction",
	"endif", "endmethods", "endparfor", "endproperties", "endswitch", "endwhile", "enumeration", "events", "for",
	"function", "global", "if", "methods", "otherwise", "parfor", "persistent", "properties", "return", "switch",
	"try", "until", "unwind_protect", "unwind_protect_cleanup", "while",
}

// strBiIskeyword implements iskeyword (NAME) and iskeyword (), which
// returns the list of keywords.
func strBiIskeyword(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 1); err != nil {
		return nil, err
	}
	if len(c.Args) == 0 {
		return one(csCellCol(strKeywords)), nil
	}
	name, ok := strText(c.Args[0])
	if !ok || !strIsRowText(c.Args[0]) {
		return one(boolVal(false)), nil
	}
	for _, k := range strKeywords {
		if k == name {
			return one(boolVal(true)), nil
		}
	}
	return one(boolVal(false)), nil
}
