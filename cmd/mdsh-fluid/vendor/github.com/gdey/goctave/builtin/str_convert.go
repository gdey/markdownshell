package builtin

import (
	"math"
	"strconv"
	"strings"

	"github.com/gdey/goctave/display"
	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// strRegisterConvert registers number <-> text conversions.
func strRegisterConvert(in *interp.Interp) {
	reg(in, strBiNum2str, "num2str")
	reg(in, strBiMat2str, "mat2str")
	reg(in, strBiInt2str, "int2str")
	reg(in, strBiStr2num, "str2num")
	reg(in, strBiStr2double, "str2double")
	in.MarkNonRetaining("mat2str", "int2str", "str2double")
}

// strLines turns text whose rows are joined by "\n" into a char row or a
// char matrix.
func strLines(s string) value.Value {
	if strings.Contains(s, "\n") {
		return value.CharMatrix(strings.Split(s, "\n"))
	}
	return value.Str(s)
}

func strBiNum2str(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if a, ok := strChar(c.Args[0]); ok {
		return one(a), nil
	}
	s, err := display.Num2Str(c.Args[0], c.Arg(1))
	if err != nil {
		return nil, err
	}
	return one(strLines(s)), nil
}

func strBiMat2str(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.Class() == value.Char {
		return nil, c.InvalidCall() // Octave rejects char and non-array input
	}
	precRe, precIm, withClass := 15, 15, false
	for _, opt := range c.Args[1:] {
		o, ok := opt.(*value.Array)
		switch {
		case ok && o.Class() == value.Char:
			if name, _ := strOptName(o); name != "class" {
				return nil, c.InvalidCall()
			}
			withClass = true
		case ok && o.Numel() >= 1 && o.Numel() <= 2 && !o.IsComplex():
			for k := 0; k < o.Numel(); k++ {
				if x := o.Float(k); x < 1 || x != math.Trunc(x) {
					return nil, c.Errorf("N must be a positive integer")
				}
			}
			precRe = int(o.Float(0))
			precIm = int(o.Float(o.Numel() - 1))
		default:
			return nil, c.Errorf("N must have only 1 or 2 elements")
		}
	}
	dims := a.Dims()
	if len(dims) != 2 {
		return nil, c.Errorf("X must be 2-D array")
	}
	nr, nc := dims[0], dims[1]
	cls := a.Class()
	el := make([]string, a.Numel())
	switch {
	case cls == value.Logical:
		for i := range el {
			el[i] = strconv.FormatBool(a.Float(i) != 0)
		}
	case a.IsComplex():
		for i := range el {
			z := a.ComplexAt(i)
			im := display.FormatG(imag(z), precIm)
			if im[0] != '-' {
				im = "+" + im
			}
			el[i] = display.FormatG(real(z), precRe) + im + "i"
		}
	default:
		for i := range el {
			el[i] = display.FormatG(a.Float(i), precRe)
		}
	}
	var sb strings.Builder
	scalar := nr == 1 && nc == 1
	if !scalar {
		sb.WriteByte('[')
	}
	for i := 0; i < nr; i++ {
		if i > 0 {
			sb.WriteByte(';')
		}
		for j := 0; j < nc; j++ {
			if j > 0 {
				sb.WriteByte(' ')
			}
			sb.WriteString(el[i+j*nr])
		}
	}
	if !scalar {
		sb.WriteByte(']')
	}
	s := sb.String()
	if a.Numel() == 0 {
		s = "[]"
	}
	if withClass {
		s = cls.String() + "(" + s + ")"
	}
	return one(value.Str(s)), nil
}

func strBiInt2str(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	if a, ok := strChar(c.Args[0]); ok {
		return one(a), nil // rounding a string leaves it as it is
	}
	s, err := display.Int2StrArray(c.Args[0])
	if err != nil {
		return nil, err
	}
	return one(strLines(s)), nil
}

func strBiStr2num(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, ok := strChar(c.Args[0])
	if !ok {
		return nil, c.Errorf("S must be a string or string array")
	}
	src := "[" + strings.Join(strRows(a), ";") + "]"
	in := c.Interp
	var vals []value.Value
	_, err := in.CaptureOutput(func() error {
		var err error
		vals, err = in.EvalValues(in.Context(), src, 1)
		return err
	})
	if err != nil {
		if e := interp.AsError(err); e != nil && !e.Catchable() {
			return nil, err
		}
		return []value.Value{value.Empty(), boolVal(false)}[:max(1, min(2, c.Nargout))], nil
	}
	var v value.Value = value.Empty()
	if len(vals) > 0 {
		v = vals[0]
	}
	if v.Class() == value.Char {
		// Text that evaluates to a string is not a number.
		return []value.Value{value.Empty(), boolVal(false)}[:max(1, min(2, c.Nargout))], nil
	}
	return []value.Value{v, boolVal(true)}[:max(1, min(2, c.Nargout))], nil
}

// strParseReal parses an unsigned real number, Inf, NaN or NA at the
// start of s and returns its value and length (0 when there is none).
// Commas between the digits of the integer part are skipped.
func strParseReal(s string) (x float64, n int) {
	low := strLower(s[:min(len(s), 3)])
	switch {
	case strings.HasPrefix(low, "inf"):
		if len(s) >= 8 && strLower(s[:8]) == "infinity" {
			return math.Inf(1), 8
		}
		return math.Inf(1), 3
	case strings.HasPrefix(low, "nan"):
		return math.NaN(), 3
	case strings.HasPrefix(s, "NA"):
		return math.NaN(), 2
	}
	var clean []byte
	i, digits := 0, 0
	for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || (s[i] == ',' && digits > 0)) {
		if s[i] != ',' {
			clean = append(clean, s[i])
			digits++
		}
		i++
	}
	// A trailing comma is not part of the number.
	for i > 0 && s[i-1] == ',' {
		i--
	}
	if i < len(s) && s[i] == '.' {
		j := i + 1
		frac := 0
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
			frac++
		}
		if digits+frac > 0 {
			clean = append(clean, s[i:j]...)
			digits += frac
			i = j
		}
	}
	if digits == 0 {
		return 0, 0
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			clean = append(clean, 'e')
			clean = append(clean, s[i+1:k]...)
			i = k
		}
	}
	x, err := strconv.ParseFloat(string(clean), 64)
	if err != nil && !math.IsInf(x, 0) {
		return 0, 0
	}
	return x, i
}

// strParseDouble implements the syntax str2double accepts for one string:
// a real number, an imaginary number, or the sum of both in either order
// ("1e3", "-.5", "Inf", "2i", "1 + 2i", "i*3 - 1", "1,222.5").
func strParseDouble(s string) (z complex128, isComplex, ok bool) {
	s = strings.Trim(s, strTrimSet)
	if s == "" {
		return 0, false, false
	}
	skip := func(i int) int {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		return i
	}
	isUnit := func(i int) bool {
		return i < len(s) && strings.IndexByte("ijIJ", s[i]) >= 0 &&
			!strings.HasPrefix(strLower(s[i:min(len(s), i+3)]), "inf")
	}
	var re, im float64
	haveRe, haveIm := false, false
	pos := 0
	for term := 0; pos < len(s); term++ {
		if term == 2 {
			return 0, false, false
		}
		sign := 1.0
		switch {
		case s[pos] == '+' || s[pos] == '-':
			// Repeated signs multiply ("--5" is 5).
			for pos < len(s) && (s[pos] == '+' || s[pos] == '-') {
				if s[pos] == '-' {
					sign = -sign
				}
				pos = skip(pos + 1)
			}
		case term > 0:
			return 0, false, false
		}
		val, imag := 1.0, false
		if isUnit(pos) {
			imag = true
			pos++
			if q := skip(pos); q < len(s) && s[q] == '*' {
				q = skip(q + 1)
				x, n := strParseReal(s[q:])
				if n == 0 {
					return 0, false, false
				}
				val, pos = x, q+n
			}
		} else {
			if pos >= len(s) {
				return 0, false, false
			}
			x, n := strParseReal(s[pos:])
			if n == 0 {
				return 0, false, false
			}
			val, pos = x, pos+n
			if isUnit(pos) {
				imag = true
				pos++
			} else if q := skip(pos); q < len(s) && s[q] == '*' {
				q = skip(q + 1)
				if !isUnit(q) {
					return 0, false, false
				}
				imag = true
				pos = q + 1
			}
		}
		if imag {
			if haveIm {
				return 0, false, false
			}
			im, haveIm = sign*val, true
		} else {
			if haveRe {
				return 0, false, false
			}
			re, haveRe = sign*val, true
		}
		pos = skip(pos)
	}
	return complex(re, im), haveIm, true
}

func strBiStr2double(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	nan := math.NaN()
	build := func(dims []int, zs []complex128, cplx bool) value.Value {
		if cplx {
			return value.Narrow(value.ComplexMatrix(strDims(dims), zs))
		}
		xs := make([]float64, len(zs))
		for i, z := range zs {
			xs[i] = real(z)
		}
		return value.New(strDims(dims), xs)
	}
	conv := func(s string) (complex128, bool) {
		z, cplx, ok := strParseDouble(s)
		if !ok {
			return complex(nan, 0), false
		}
		return z, cplx
	}
	switch t := c.Args[0].(type) {
	case *value.Cell:
		zs := make([]complex128, t.Numel())
		any := false
		for i := range zs {
			zs[i] = complex(nan, 0)
			if e := t.Peek(i); strIsRowText(e) {
				s, _ := strText(e)
				var cplx bool
				zs[i], cplx = conv(s)
				any = any || cplx
			}
		}
		return one(build(t.Dims(), zs, any)), nil
	case *value.Array:
		if t.Class() == value.Char {
			rows := strRows(t)
			if len(rows) <= 1 {
				s, _ := strText(t)
				z, cplx := conv(s)
				return one(build([]int{1, 1}, []complex128{z}, cplx)), nil
			}
			zs := make([]complex128, len(rows))
			any := false
			for i, r := range rows {
				var cplx bool
				zs[i], cplx = conv(r)
				any = any || cplx
			}
			return one(build([]int{len(rows), 1}, zs, any)), nil
		}
	}
	return one(num(nan)), nil
}
