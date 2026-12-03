package display

import (
	"math"
	"strings"

	"github.com/gdey/goctave/value"
)

// Num2Str implements num2str(v), num2str(v, precision) and
// num2str(v, format). arg is nil, a numeric precision or a char format.
// Multi-row results are returned with the rows joined by "\n".
func Num2Str(v value.Value, arg value.Value) (string, error) {
	a, ok := v.(*value.Array)
	if !ok {
		return "", &value.Error{Msg: "num2str: X must be a numeric, logical, or character array"}
	}
	dims := a.Dims()
	if a.Class() == value.Char {
		return strings.Join(charRows(a), "\n"), nil
	}
	if a.IsEmpty() {
		return "", nil
	}
	nr := dims[0]
	nc := a.Numel() / nr
	var userFmt string
	prec := -1
	haveFmt := false
	if arg != nil {
		g, ok := arg.(*value.Array)
		switch {
		case ok && g.Class() == value.Char:
			userFmt, haveFmt = string(charBytes(g)), true
		case ok && g.Numel() == 1 && !g.IsComplex():
			x := g.Float(0)
			if x < 0 || x != math.Trunc(x) || x > 1000 {
				return "", &value.Error{Msg: "num2str: PRECISION must be a scalar integer >= 0"}
			}
			prec = int(x)
		default:
			return "", &value.Error{Msg: "num2str: PRECISION must be a scalar integer >= 0"}
		}
	}
	rows := make([]string, nr)
	if haveFmt {
		tmpl := strings.TrimRight(strings.Repeat(userFmt, nc), " \t\n\v\f\r\x00")
		for i := 0; i < nr; i++ {
			if a.IsComplex() {
				// Each part is formatted on its own; the imaginary part
				// carries its sign and the "i" (num2str(1+2i, '%d') is
				// "1+2i").
				var sb strings.Builder
				for j := 0; j < nc; j++ {
					z := a.ComplexAt(i + j*nr)
					re, _, err := Format("sprintf", userFmt, []value.Value{value.Scalar(real(z))})
					if err != nil {
						return "", err
					}
					im, _, err := Format("sprintf", userFmt, []value.Value{value.Scalar(imag(z))})
					if err != nil {
						return "", err
					}
					if t := strings.TrimLeft(im, " "); t == "" || t[0] != '-' && t[0] != '+' {
						im = "+" + im
					}
					sb.WriteString(re + im + "i")
				}
				rows[i] = sb.String()
				continue
			}
			var vals []float64
			for j := 0; j < nc; j++ {
				vals = append(vals, a.Float(i+j*nr))
			}
			s, _, err := Format("sprintf", tmpl, []value.Value{value.Row(vals...)})
			if err != nil {
				return "", err
			}
			rows[i] = s
		}
		return strings.Join(trimColumns(rows), "\n"), nil
	}
	if a.IsComplex() {
		num2strComplex(rows, a.Complex128s(), nr, nc, prec)
	} else {
		num2strReal(rows, a.Float64s(), nr, nc, prec)
	}
	return strings.Join(trimColumns(rows), "\n"), nil
}

func charRows(a *value.Array) []string {
	dims := a.Dims()
	nr := dims[0]
	d := charBytes(a)
	if nr == 0 {
		return nil
	}
	nc := len(d) / nr
	rows := make([]string, nr)
	for i := range rows {
		b := make([]byte, nc)
		for j := range b {
			b[j] = d[i+j*nr]
		}
		rows[i] = string(b)
	}
	return rows
}

// numStats returns the largest finite magnitude and whether every value is
// an integer (Inf and NaN count as integers) and whether any is negative or
// non-finite.
func numStats(vals []float64) (maxAbs float64, allInt, anyNeg, nonFinite bool) {
	allInt = true
	for _, x := range vals {
		if x < 0 {
			anyNeg = true
		}
		if math.IsNaN(x) || math.IsInf(x, 0) {
			nonFinite = true
			continue
		}
		if ax := math.Abs(x); ax > maxAbs {
			maxAbs = ax
		}
		if x != math.Trunc(x) {
			allInt = false
		}
	}
	return
}

// sigDigits is num2str's default precision for non-integers:
// floor(log10(max(abs(x)))) + 5, at least 5 and at most 16.
func sigDigits(maxAbs float64) int {
	n := 0
	if maxAbs > 0 {
		n = int(math.Floor(math.Log10(maxAbs)))
	}
	n += 5
	if n < 5 {
		n = 5
	}
	if n > 16 {
		n = 16
	}
	return n
}

func intDigits(maxAbs float64) int {
	n := 1
	if maxAbs > 0 {
		n = numDigits(maxAbs)
	}
	return n
}

// fmtNum formats a real number with a numeric conversion.
func fmtNum(e fmtElem, x float64) string {
	s, _ := formatOne(e, elem{x: x})
	return s
}

func num2strReal(rows []string, vals []float64, nr, nc, prec int) {
	maxAbs, allInt, anyNeg, nonFinite := numStats(vals)
	var e fmtElem
	switch {
	case prec >= 0:
		w := prec + 7
		if anyNeg {
			w++
		}
		e = fmtElem{conv: 'g', width: w, prec: prec}
	case allInt && len(vals) == 1:
		// An integer scalar is printed with %g and up to 16 significant
		// digits: num2str(1e16) is "1e+16" and num2str(-0) is "-0".
		n := intDigits(maxAbs)
		if n > 16 {
			n = 16
		}
		e = fmtElem{conv: 'g', width: -1, prec: n}
	case allInt:
		// Integers: every column is two characters wider than the
		// longest run of digits. A minus sign does not widen the
		// columns (Octave 11.3: num2str([-1 2]) is "-1  2" and
		// num2str([1 -2]) is "1 -2").
		n := intDigits(maxAbs)
		if nonFinite && n < 3 {
			n = 3
		}
		e = fmtElem{conv: 'd', width: n + 2, prec: -1}
	default:
		// A minus sign does not widen the columns: num2str([1.5 -2.5])
		// is "1.5        -2.5".
		n := sigDigits(maxAbs)
		e = fmtElem{conv: 'g', width: n + 7, prec: n}
	}
	for i := 0; i < nr; i++ {
		var sb strings.Builder
		for j := 0; j < nc; j++ {
			sb.WriteString(fmtNum(e, vals[i+j*nr]))
		}
		rows[i] = sb.String()
	}
}

func num2strComplex(rows []string, vals []complex128, nr, nc, prec int) {
	parts := make([]float64, 0, 2*len(vals))
	for _, z := range vals {
		parts = append(parts, real(z), imag(z))
	}
	maxAbs, allInt, _, nonFinite := numStats(parts)
	var e fmtElem
	switch {
	case prec >= 0:
		e = fmtElem{conv: 'g', width: prec + 7, prec: prec}
	case allInt:
		n := intDigits(maxAbs)
		if nonFinite && n < 3 {
			n = 3
		}
		e = fmtElem{conv: 'd', width: n + 2, prec: -1}
	default:
		n := sigDigits(maxAbs)
		e = fmtElem{conv: 'g', width: n + 7, prec: n}
	}
	im := e
	im.flags = "-+"
	for i := 0; i < nr; i++ {
		var sb strings.Builder
		for j := 0; j < nc; j++ {
			z := vals[i+j*nr]
			sb.WriteString(fmtNum(e, real(z)))
			s := fmtNum(im, imag(z))
			t := strings.TrimRight(s, " ")
			if t != "" && t[0] != '+' && t[0] != '-' {
				t = "+" + t // NaN carries no sign
			}
			// The "i" follows the digits; the padding moves behind it.
			sb.WriteString(t + "i" + pad(len(s)-len(t)))
		}
		rows[i] = sb.String()
	}
}

// trimColumns removes the leading and trailing blank columns common to all
// rows, like strtrim on a char matrix.
func trimColumns(rows []string) []string {
	if len(rows) == 0 {
		return rows
	}
	width := 0
	for _, r := range rows {
		if len(r) > width {
			width = len(r)
		}
	}
	lead, trail := width, width
	for i, r := range rows {
		if len(r) < width {
			r += pad(width - len(r))
			rows[i] = r
		}
		l := len(r) - len(strings.TrimLeft(r, " \t\n\v\f\r\x00"))
		t := len(r) - len(strings.TrimRight(r, " \t\n\v\f\r\x00"))
		if l < lead {
			lead = l
		}
		if t < trail {
			trail = t
		}
	}
	if lead+trail >= width {
		for i := range rows {
			rows[i] = ""
		}
		return rows
	}
	for i, r := range rows {
		rows[i] = r[lead : width-trail]
	}
	return rows
}

// Mat2Str implements mat2str(v, precision): a string that evaluates back to
// v up to its class (integer and single values are written as plain
// numbers, every empty array as "[]"). precision <= 0 selects the default
// of 15 significant digits. A complex element with a non-finite part is
// written as complex(re,im). Only numeric and logical arrays are accepted.
func Mat2Str(v value.Value, precision int) (string, error) {
	a, ok := v.(*value.Array)
	if !ok {
		return "", &value.Error{Msg: "mat2str: X must be two dimensional"}
	}
	dims := a.Dims()
	if len(dims) != 2 {
		return "", &value.Error{Msg: "mat2str: X must be two dimensional"}
	}
	precision = ClampPrecision(precision)
	nr, nc := dims[0], dims[1]
	c := a.Class()
	if c == value.Char {
		// Octave 11.3 rejects char input with its usage message.
		return "", &value.Error{Msg: "Invalid call to mat2str"}
	}
	if a.IsEmpty() {
		return "[]", nil
	}
	if precision <= 0 {
		precision = 15
	}
	var el []string
	switch {
	case c == value.Logical:
		el = intStrings(a)
		for i, s := range el {
			if s == "1" {
				el[i] = "true"
			} else {
				el[i] = "false"
			}
		}
	case c.IsInteger():
		el = intStrings(a)
	case a.IsComplex():
		zs := a.Complex128s()
		el = make([]string, len(zs))
		for i, z := range zs {
			if !isFinite(real(z)) || !isFinite(imag(z)) {
				el[i] = "complex(" + FormatG(real(z), precision) + "," + FormatG(imag(z), precision) + ")"
				continue
			}
			im := FormatG(imag(z), precision)
			if im[0] != '-' {
				im = "+" + im
			}
			el[i] = FormatG(real(z), precision) + im + "i"
		}
	default:
		fs := a.Float64s()
		el = make([]string, len(fs))
		for i, x := range fs {
			el[i] = FormatG(x, precision)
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
	return sb.String(), nil
}

func isFinite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
