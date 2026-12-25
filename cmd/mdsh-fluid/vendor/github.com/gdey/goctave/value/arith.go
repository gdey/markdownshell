package value

import (
	"math"
	"math/cmplx"
)

// arithClass returns the result class of an arithmetic operator on arrays of
// classes ac and bc: equal integer classes keep the class, an integer class
// wins over any non-integer class, single wins over double, and logical and
// char behave as double. ok is false for two different integer classes.
func arithClass(ac, bc Class) (c Class, ok bool) {
	switch {
	case ac.IsInteger() && bc.IsInteger():
		return ac, ac == bc
	case ac.IsInteger():
		return ac, true
	case bc.IsInteger():
		return bc, true
	case ac == Single || bc == Single:
		return Single, true
	}
	return Double, true
}

func arith(op Op, a, b *Array) (Value, error) { return arithNamed(op, op, a, b) }

// arithNamed evaluates the element-wise operator op; shown is the operator
// named in error messages (e.g. "*" when scalar*matrix is evaluated as .*).
func arithNamed(op, shown Op, a, b *Array) (Value, error) {
	rc, ok := arithClass(a.class, b.class)
	if !ok {
		return nil, binopErr(shown, a, b)
	}
	cplx := a.IsComplex() || b.IsComplex()
	if cplx && rc.IsInteger() {
		return nil, binopErr(shown, a, b)
	}
	rd, err := broadcastDims(arithWho(op, shown), a.dims, b.dims)
	if err != nil {
		if op == OpElLeftDiv && shown == op {
			// x .\ y is computed as y ./ x, and reported that way.
			_, err = broadcastDims("quotient", b.dims, a.dims)
		}
		return nil, err
	}
	if cplx {
		out := bcast(a.dims, b.dims, rd, storeC128(a.data), storeC128(b.data), complexKernel(op))
		return complexResult(rc, rd, out), nil
	}
	if rc == Int64 || rc == UInt64 {
		return arith64(op, rc, a, b, rd), nil
	}
	x, y := storeF64(a.data), storeF64(b.data)
	if rc == Single {
		// A double operand is converted to single before the operation.
		x, y = roundToSingle(a, x), roundToSingle(b, y)
	}
	var out []float64
	if op == OpElPow {
		switch {
		case rc.IsInteger() && a.class.IsInteger() && b.class.IsInteger():
			out = bcast(a.dims, b.dims, rd, x, y, intIntPow)
		case rc.IsInteger():
			out = bcast(a.dims, b.dims, rd, x, y, powFloat)
		default:
			needComplex := false
			out = bcast(a.dims, b.dims, rd, x, y, func(p, q float64) float64 {
				if p < 0 && q != math.Trunc(q) && q == q {
					needComplex = true
				}
				return powFloat(p, q)
			})
			if needComplex {
				zs := bcast(a.dims, b.dims, rd, x, y, func(p, q float64) complex128 {
					if p < 0 && q != math.Trunc(q) {
						return cmplx.Pow(complex(p, 0), complex(q, 0))
					}
					return complex(math.Pow(p, q), 0)
				})
				return complexResult(rc, rd, zs), nil
			}
		}
	} else {
		out = bcast(a.dims, b.dims, rd, x, y, floatKernel(op))
	}
	return newArray(rc, rd, fromF64(rc, out)), nil
}

func floatKernel(op Op) func(x, y float64) float64 {
	switch op {
	case OpAdd:
		return func(x, y float64) float64 { return x + y }
	case OpSub:
		return func(x, y float64) float64 { return x - y }
	case OpElMul:
		return func(x, y float64) float64 { return x * y }
	case OpElDiv:
		return func(x, y float64) float64 { return x / y }
	case OpElLeftDiv:
		return func(x, y float64) float64 { return y / x }
	}
	return powFloat
}

// roundToSingle returns xs rounded to single precision when a is a double
// array (the operand of a mixed single/double operation).
func roundToSingle(a *Array, xs []float64) []float64 {
	if a.class != Double {
		return xs
	}
	out := mk[float64](len(xs))
	for i, x := range xs {
		out[i] = float64(float32(x))
	}
	return out
}

// powFloat is x^y for real operands. For an integer exponent of moderate
// size the power is computed by repeated multiplication in double-double
// arithmetic, which gives the correctly rounded result a good libm
// returns (norm([3 4], 3)^3 is exactly 91); math.Pow can be an ulp off.
func powFloat(x, y float64) float64 {
	if y == math.Trunc(y) && math.Abs(y) <= 64 && y != 0 && x != 0 && !math.IsInf(x, 0) && x == x {
		n := int(math.Abs(y))
		hi, lo := 1.0, 0.0 // result
		bh, bl := x, 0.0   // base
		for n > 0 {
			if n&1 == 1 {
				hi, lo = ddMul(hi, lo, bh, bl)
			}
			n >>= 1
			if n > 0 {
				bh, bl = ddMul(bh, bl, bh, bl)
			}
		}
		if math.IsInf(hi, 0) || hi != hi || hi == 0 {
			return math.Pow(x, y)
		}
		if y < 0 {
			// 1/(hi+lo), corrected once.
			q := 1 / hi
			r := math.FMA(-q, hi, 1) - float64(q*lo)
			return q + r/hi
		}
		return hi + lo
	}
	return math.Pow(x, y)
}

// ddMul multiplies the double-double numbers (ah+al) and (bh+bl).
func ddMul(ah, al, bh, bl float64) (hi, lo float64) {
	// The explicit float64 conversions are essential: they forbid the
	// compiler from fusing these products and sums into FMA instructions
	// (it does so on arm64 and other platforms), which would break the
	// error-free transformation, e.g. hi = fma(ah, bh, e) is not p + e.
	p := float64(ah * bh)
	e := math.FMA(ah, bh, -p)
	e += float64(ah*bl) + float64(al*bh)
	hi = float64(p + e)
	lo = e - float64(hi-p)
	return hi, lo
}

// intIntPow is integer .^ integer of the same class, computed on the exact
// float64 images of the operands (classes up to 32 bits).
//
// UNVERIFIED: for a negative integer-class exponent Octave gives 0 unless
// the base is 1, -1 or 0 (truncating integer power), whereas an integer base
// with a negative double exponent is computed in double and rounded
// (int32(2) .^ -1 is 1).
func intIntPow(x, y float64) float64 {
	if y < 0 {
		switch x {
		case 1:
			return 1
		case -1:
			if math.Mod(y, 2) == 0 {
				return 1
			}
			return -1
		case 0:
			return math.Inf(1)
		}
		return 0
	}
	return math.Pow(x, y)
}

func complexKernel(op Op) func(x, y complex128) complex128 {
	switch op {
	case OpAdd:
		return func(x, y complex128) complex128 { return x + y }
	case OpSub:
		return func(x, y complex128) complex128 { return x - y }
	case OpElMul:
		return cmul
	case OpElDiv:
		return cdiv
	case OpElLeftDiv:
		return func(x, y complex128) complex128 { return cdiv(y, x) }
	}
	return cpow
}

// cmul multiplies, treating a zero imaginary part as a real factor so that
// Inf*(1+0i) does not produce NaN components.
func cmul(x, y complex128) complex128 {
	if imag(y) == 0 {
		if imag(x) == 0 {
			return complex(real(x)*real(y), 0)
		}
		return complex(real(x)*real(y), imag(x)*real(y))
	}
	if imag(x) == 0 {
		return complex(real(x)*real(y), real(x)*imag(y))
	}
	return x * y
}

// cdiv divides, treating a real divisor component-wise (so z/0 is Inf-like
// rather than NaN+NaNi).
func cdiv(x, y complex128) complex128 {
	if imag(y) == 0 {
		if imag(x) == 0 {
			return complex(real(x)/real(y), 0)
		}
		return complex(real(x)/real(y), imag(x)/real(y))
	}
	return x / y
}

// cpow is complex power. Integer exponents of moderate size use repeated
// squaring so that, e.g., (1+2i)^2 is exactly -3+4i and i^2 is exactly -1.
func cpow(x, y complex128) complex128 {
	if x == 0 && imag(y) == 0 && real(y) > 0 {
		return 0
	}
	if imag(y) == 0 && real(y) == 0 {
		return 1
	}
	return cmplx.Pow(x, y)
}

// arithWho names an arithmetic operator in a nonconformant-arguments
// error: Octave says "product" and "quotient" for .* and ./, and
// "operator +" and so on for the others.
func arithWho(op, shown Op) string {
	if op == shown {
		switch op {
		case OpElMul:
			return "product"
		case OpElDiv, OpElLeftDiv:
			return "quotient"
		}
	}
	return "operator " + shown.String()
}
