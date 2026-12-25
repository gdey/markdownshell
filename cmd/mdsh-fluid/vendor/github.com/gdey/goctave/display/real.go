package display

import (
	"math"
	"strconv"
	"strings"
)

// This file chooses the number layout of real and complex double/single
// values. The rules below were inferred from the output of GNU Octave 11.3
// (the two truth runs under testdata/ and the conformance goldens); they
// are stated in terms of
//
//	prec  the output precision: 5 (format short), 16 (format long) or 8
//	      (format long, single)
//	x     the "digit count" of a magnitude m: floor(log10(m))+1, and 0 for
//	      m == 0 (so 123.4 -> 3, 0.5 -> 0, 0.05 -> -1)
//	W     the widest fixed-point field, max(9, prec+2)
//
// Rule 1 (integer layout). A real scalar that is an integer prints all its
// digits when digits+2 <= W (1234567 in format short, 2^53 in format
// long). A real matrix uses the integer layout when every element is an
// integer or NaN (not Inf) and digits+3 <= W (999999 yes, 1000000 no). The
// field is digits+1 wide and every element is printed in C's %g style with
// as many significant digits as the field is wide.
//
// Rule 2 (fixed layout). Otherwise the digits before (ld) and after (rd)
// the point are derived from the digit counts of the largest and of the
// smallest magnitude:
//
//	x > 0:  ld = x, rd = prec-x  (rd = prec when x >= prec)
//	x < 0:  ld = 1, rd = prec-x
//	x == 0: ld = 1, rd = prec-1
//
// and the layout uses the larger ld and the larger rd of the two. The field
// is fw = 1 + ld + 1 + rd wide (sign, digits, point, decimals). Note that a
// zero minimum counts as x == 0, so [0 0.001 1] prints 0.0010 while
// [0.001 1] needs e-notation.
//
// Rule 3 (e-notation). When fw of rule 2 exceeds W the array is printed as
// d.dddde+XX with prec-1 decimals: 0.001 (fw 10) and 12345.678 (fw 12) in
// format short, and anything that needs more than 16 digits in format long
// (0.05, [10.5 2.25]).
//
// Rule 4. An exact zero prints as a bare "0" in every layout of a matrix,
// and negative zero prints as "0" everywhere.
//
// Rule 5 (complex). Both parts share one layout. For a matrix the digit
// counts are x_max = max(real x_max, imag x_max) and x_min = max(real x_min,
// imag x_min) -- the larger of the two minima, which is why [0.001+1i 2+2i]
// stays in fixed notation -- while a scalar uses the larger and the smaller
// of its two parts (0.001+1i is in e-notation). The real part is printed in
// the full field, sign column included, also for a scalar ("z =  3 + 4i");
// the imaginary part is one column narrower because its sign is the
// " + " / " - " separator.
//
// Rule 6 (ranges). The layout of a range is chosen from its base and its
// limit as written (1:4:10 is laid out for 10 although it ends at 9), and a
// range that is not printed in the integer layout reserves one more column
// than the equivalent matrix (0:0.25:1 has 10-wide columns instead of 9).
//
// Rule 7 (NaN and Inf in a matrix). A non-finite element makes Octave lose
// the digit counts: both count as 0. An all-integer matrix with a NaN
// therefore has a field of 4 and four significant digits ([NaN 12345]
// prints 1.234e+04, [1000 NaN] prints "  1000   NaN"), and any other
// matrix with a NaN or Inf is printed with ld = 1 and rd = prec-1, wider
// numbers overflowing their column ([Inf 100000] prints 100000.0000).
//
// Rule 8 (format short e / long e). Everything is printed in e-notation
// with prec-1 decimals; an exact zero is a bare "0", right-aligned in the
// field even for a scalar.
//
// Rule 9 (format short g / long g). Integer layouts are kept; everything
// else is printed in C's %g style with prec significant digits, in a field
// of prec+6 for a matrix and of prec for a scalar.

// Format kinds chosen for a real or complex array.
const (
	kindInt   = iota // integers: %g with as many digits as the field is wide
	kindFixed        // fixed-point with rd decimals
	kindExp          // e-notation with rd decimals
	kindGen          // %g with rd significant digits (format g)
)

// naBits is the low word of Octave's NA: a NaN with the payload 1954.
const naBits = 1954

// isNA reports whether x is Octave's missing value NA.
func isNA(x float64) bool {
	return x != x && uint32(math.Float64bits(x)) == naBits
}

// numCtx is the part of Options that matters for one numeric class.
type numCtx struct {
	prec  int
	style Style
}

// numDigits returns floor(log10(x))+1 for finite x > 0 and 0 otherwise. It
// uses the decimal exponent of the shortest representation, which is exact
// (math.Log10 is not: Log10(1000) < 3).
func numDigits(x float64) int {
	if x <= 0 || math.IsInf(x, 0) || math.IsNaN(x) {
		return 0
	}
	s := strconv.FormatFloat(x, 'e', -1, 64)
	i := strings.IndexByte(s, 'e')
	e, err := strconv.Atoi(s[i+1:])
	if err != nil {
		return 0
	}
	return e + 1
}

// leadTrail returns the digits before and after the decimal point needed to
// show a number with digit count x to prec significant digits (rule 2).
func leadTrail(x, prec int) (ld, rd int) {
	switch {
	case x > 0:
		ld = x
		if prec > x {
			rd = prec - x
		} else {
			rd = prec
		}
	case x < 0:
		ld = 1
		rd = prec - x
	default:
		ld = 1
		if prec > 1 {
			rd = prec - 1
		} else {
			rd = prec
		}
	}
	return ld, rd
}

// maxFixedWidth is the widest fixed-point field (sign column included)
// before e-notation takes over (rule 3).
func maxFixedWidth(prec int) int {
	if prec+2 > 9 {
		return prec + 2
	}
	return 9
}

// tinyAsZero is the magnitude below which a matrix element no longer
// prevents the integer layout: Octave 11.3 prints [1e-200 1] as
// "  1e-200   1".
// UNVERIFIED: the exact threshold (1e-10 is above it, 1e-200 below).
const tinyAsZero = 0x1p-150

// stats summarises one set of real values (an array, or the real or
// imaginary parts of a complex array) for format selection.
type stats struct {
	maxAbs, minAbs float64 // over the finite elements; 0 when there are none
	nan, inf       bool
	allInt         bool // every element is an integer, NaN or Inf
	n              int
}

func gather(vals []float64) stats {
	st := stats{allInt: true, n: len(vals)}
	first := true
	for _, x := range vals {
		if math.IsNaN(x) {
			st.nan = true
			continue
		}
		if math.IsInf(x, 0) {
			st.inf = true
			continue
		}
		ax := math.Abs(x)
		if first {
			st.maxAbs, st.minAbs = ax, ax
			first = false
		} else {
			if ax > st.maxAbs {
				st.maxAbs = ax
			}
			if ax < st.minAbs {
				st.minAbs = ax
			}
		}
		if x != math.Trunc(x) && ax >= tinyAsZero {
			st.allInt = false
		}
	}
	return st
}

// numFmt is the layout chosen for the parts of a real or complex array.
type numFmt struct {
	kind int
	fw   int // field width including the sign column
	rd   int // decimals (fixed, e) or significant digits (int, g)
}

// intFmt is the integer layout for the given digit count.
func intFmt(digits int, nonFinite bool) numFmt {
	fw := 2
	if digits > 0 {
		fw = digits + 1
	}
	if nonFinite && fw < 4 {
		fw = 4
	}
	return numFmt{kind: kindInt, fw: fw, rd: fw}
}

// expFmt is the e-notation layout: sign, digit, point, rd decimals, "e+XX".
func expFmt(prec int) numFmt {
	rd := prec - 1
	if rd < 1 {
		rd = 1
	}
	return numFmt{kind: kindExp, fw: rd + 7, rd: rd}
}

// floatFmt applies rules 2 and 3 to the digit counts of the largest and
// smallest magnitude.
func floatFmt(xMax, xMin, prec int, nonFinite bool) numFmt {
	ldMax, rdMax := leadTrail(xMax, prec)
	ldMin, rdMin := leadTrail(xMin, prec)
	ld, rd := ldMax, rdMax
	if ldMin > ld {
		ld = ldMin
	}
	if rdMin > rd {
		rd = rdMin
	}
	fw := 1 + ld + 1 + rd
	if nonFinite && fw < 4 {
		fw = 4
	}
	if fw > maxFixedWidth(prec) {
		return expFmt(prec)
	}
	return numFmt{kind: kindFixed, fw: fw, rd: rd}
}

// chooseMatrix selects the layout of a real matrix (rules 1-3 and 7-9).
func chooseMatrix(st stats, c numCtx) numFmt {
	nonFinite := st.nan || st.inf
	xMax, xMin := numDigits(st.maxAbs), numDigits(st.minAbs)
	if nonFinite {
		xMax, xMin = 0, 0
	}
	if c.style == StyleE {
		return expFmt(c.prec)
	}
	if st.allInt && !st.inf && xMax+3 <= maxFixedWidth(c.prec) {
		return intFmt(xMax, nonFinite)
	}
	if c.style == StyleG {
		return numFmt{kind: kindGen, fw: c.prec + 6, rd: c.prec}
	}
	return floatFmt(xMax, xMin, c.prec, nonFinite)
}

// text formats one real number without padding. An exact zero (of either
// sign) prints as "0" in every layout (rule 4).
func (f numFmt) text(x float64) string {
	switch {
	case math.IsNaN(x):
		if isNA(x) {
			return "NA"
		}
		return "NaN"
	case math.IsInf(x, 1):
		return "Inf"
	case math.IsInf(x, -1):
		return "-Inf"
	case x == 0:
		return "0" // also for negative zero
	}
	switch f.kind {
	case kindInt, kindGen:
		return strconv.FormatFloat(x, 'g', f.rd, 64)
	case kindFixed:
		return strconv.FormatFloat(x, 'f', f.rd, 64)
	}
	return strconv.FormatFloat(x, 'e', f.rd, 64)
}

// expExtra returns how many columns s, a number in e-notation, needs
// beyond the field fw that was sized for a two-digit exponent (the sign
// column is part of fw).
func expExtra(s string, fw int) int {
	if !strings.ContainsRune(s, 'e') {
		return 0
	}
	w := len(s)
	if !strings.HasPrefix(s, "-") {
		w++
	}
	if w > fw {
		return w - fw
	}
	return 0
}

// realCells formats the elements of a real matrix and returns the strings
// and the column width (field plus the two-space separator). rng, when not
// nil, holds the base, limit and increment of a range (rule 6).
func realCells(vals []float64, c numCtx, rng []float64) ([]string, int) {
	src, w := realCellSrc(vals, c, rng, (*outBuf)(nil))
	out := make([]string, len(vals))
	for i := range out {
		out[i] = src(i)
	}
	return out, w
}

// twoDigitExp reports whether x is certain to be printed with a two-digit
// exponent in e-notation (so that it cannot widen its column): zero, or
// a finite value well inside 1e-98 .. 1e98. The values it rejects are
// formatted to find out.
func twoDigitExp(x float64) bool {
	ax := math.Abs(x)
	return ax == 0 || (ax > 1e-98 && ax < 1e98)
}

// realCellSrc is realCells without materialising the strings: it returns
// a function that formats element i on demand, and the column width.
func realCellSrc(vals []float64, c numCtx, rng []float64, t ticker) (cellSrc, int) {
	st := gather(vals)
	if len(rng) == 3 {
		st = gather(rng[:2])
		st.allInt = st.allInt && rng[2] == math.Trunc(rng[2])
	}
	f := chooseMatrix(st, c)
	fw := f.fw
	if f.kind == kindExp {
		for i, x := range vals {
			if i&0xfff == 0xfff && t.tick() {
				break
			}
			if twoDigitExp(x) {
				continue
			}
			if e := expExtra(f.text(x), f.fw); f.fw+e > fw {
				fw = f.fw + e
			}
		}
	}
	if rng != nil && f.kind != kindInt {
		fw++
	}
	return func(i int) string { return f.text(vals[i]) }, fw + 2
}

// realScalar formats a real scalar the way it is shown after "x = ".
func realScalar(x float64, c numCtx) string {
	switch {
	case math.IsNaN(x):
		if isNA(x) {
			return " NA"
		}
		return "NaN"
	case math.IsInf(x, 1):
		return "Inf"
	case math.IsInf(x, -1):
		return "-Inf"
	}
	e := expFmt(c.prec)
	if c.style == StyleE {
		s := e.text(x)
		return pad(e.fw-1-len(s)) + s
	}
	ax := math.Abs(x)
	d := numDigits(ax)
	if x == math.Trunc(x) && d+2 <= maxFixedWidth(c.prec) {
		if x == 0 {
			return "0"
		}
		return strconv.FormatFloat(x, 'f', 0, 64)
	}
	if c.style == StyleG {
		s := strconv.FormatFloat(x, 'g', c.prec, 64)
		return pad(c.prec-len(s)) + s
	}
	return floatFmt(d, d, c.prec, false).text(x)
}

// ScalarString formats a real scalar the way Octave displays it after
// "x = " in format short (long false) or format long.
func ScalarString(x float64, long bool) string {
	prec := 5
	if long {
		prec = 16
	}
	return realScalar(x, numCtx{prec: prec})
}

// ComplexScalarString formats a complex scalar the way Octave displays it
// after "z = ", e.g. " 3 + 4i" or " 0.5000 - 1.2500i". The text starts with
// the sign column of the real part, so it begins with a space unless the
// real part is negative.
func ComplexScalarString(z complex128, long bool) string {
	prec := 5
	if long {
		prec = 16
	}
	cells, _ := complexCells([]complex128{z}, numCtx{prec: prec}, false)
	return cells[0]
}

// complexCells formats complex values as "re + imi" with a shared layout
// for both parts (rule 5). Every string is padded to the full column
// (without the two-space separator); the second result is the column width
// including the separator.
func complexCells(vals []complex128, c numCtx, matrix bool) ([]string, int) {
	src, w := complexCellSrc(vals, c, matrix, (*outBuf)(nil))
	out := make([]string, len(vals))
	for i := range out {
		out[i] = src(i)
	}
	return out, w
}

// partStats is gather over the real (im false) or imaginary parts of vals.
func partStats(vals []complex128, im bool) stats {
	st := stats{allInt: true, n: len(vals)}
	first := true
	for _, z := range vals {
		x := real(z)
		if im {
			x = imag(z)
		}
		if math.IsNaN(x) {
			st.nan = true
			continue
		}
		if math.IsInf(x, 0) {
			st.inf = true
			continue
		}
		ax := math.Abs(x)
		if first {
			st.maxAbs, st.minAbs = ax, ax
			first = false
		} else {
			if ax > st.maxAbs {
				st.maxAbs = ax
			}
			if ax < st.minAbs {
				st.minAbs = ax
			}
		}
		if x != math.Trunc(x) && ax >= tinyAsZero {
			st.allInt = false
		}
	}
	return st
}

// complexCellSrc is complexCells without materialising the strings.
func complexCellSrc(vals []complex128, c numCtx, matrix bool, t ticker) (cellSrc, int) {
	prec := c.prec
	rs, is := partStats(vals, false), partStats(vals, true)
	nonFinite := rs.nan || rs.inf || is.nan || is.inf
	rxMax, rxMin := numDigits(rs.maxAbs), numDigits(rs.minAbs)
	ixMax, ixMin := numDigits(is.maxAbs), numDigits(is.minAbs)
	xMax := rxMax
	if ixMax > xMax {
		xMax = ixMax
	}
	var f numFmt
	switch {
	case c.style == StyleE:
		f = expFmt(prec)
	case rs.allInt && is.allInt && !(matrix && (rs.inf || is.inf)) && xMax+3 <= maxFixedWidth(prec):
		f = intFmt(xMax, nonFinite)
	default:
		// A matrix takes the larger of the two minima; a scalar has one
		// number per part, so its minimum is the smaller part.
		xMin := rxMin
		if matrix {
			if ixMin > xMin {
				xMin = ixMin
			}
		} else if ixMax < rxMax {
			xMin = ixMax
		}
		f = floatFmt(xMax, xMin, prec, nonFinite)
	}
	rfw, ifw := f.fw, f.fw-1
	if nonFinite && ifw < 3 {
		ifw = 3
	}
	extra := 0
	if f.kind == kindExp {
		for i, z := range vals {
			if i&0xfff == 0xfff && t.tick() {
				break
			}
			// A three-digit exponent in either part widens both.
			if twoDigitExp(real(z)) && twoDigitExp(imag(z)) {
				continue
			}
			if e := expExtra(f.text(real(z)), f.fw); e > extra {
				extra = e
			}
			if e := expExtra(f.text(math.Abs(imag(z))), f.fw); e > extra {
				extra = e
			}
		}
	}
	rfw += extra
	ifw += extra
	return func(i int) string {
		re, im := real(vals[i]), imag(vals[i])
		sign := " + "
		if math.Signbit(im) && !math.IsNaN(im) {
			sign = " - "
		}
		res, ims := f.text(re), f.text(math.Abs(im))
		return pad(rfw-len(res)) + res + sign + pad(ifw-len(ims)) + ims + "i"
	}, 2 + rfw + 3 + ifw + 1
}
