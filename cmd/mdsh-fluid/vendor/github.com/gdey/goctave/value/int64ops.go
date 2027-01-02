package value

import (
	"math"
	"math/big"
	"math/bits"
)

// This file implements arithmetic whose result class is int64 or uint64.
// Same-class operations are exact saturating integer operations. Mixed
// operations with a double operand are exact too: an integer-valued double
// in range is converted and the integer kernel is used; otherwise the result
// is computed in extended precision (math/big), rounded half away from zero
// and saturated.

func satAddI64(a, b int64) int64 {
	c := a + b
	if b > 0 && c < a {
		return math.MaxInt64
	}
	if b < 0 && c > a {
		return math.MinInt64
	}
	return c
}

func satSubI64(a, b int64) int64 {
	c := a - b
	if b < 0 && c < a {
		return math.MaxInt64
	}
	if b > 0 && c > a {
		return math.MinInt64
	}
	return c
}

func absU64(a int64) uint64 {
	if a < 0 {
		return -uint64(a)
	}
	return uint64(a)
}

// signedFromMag builds a saturated int64 from a magnitude and a sign.
func signedFromMag(mag uint64, neg, overflow bool) int64 {
	if neg {
		if overflow || mag > 1<<63 {
			return math.MinInt64
		}
		return -int64(mag)
	}
	if overflow || mag > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(mag)
}

func satMulI64(a, b int64) int64 {
	hi, lo := bits.Mul64(absU64(a), absU64(b))
	return signedFromMag(lo, (a < 0) != (b < 0), hi != 0)
}

// divI64 is a/b rounded half away from zero; x/0 saturates by sign (0/0 is
// 0).
func divI64(a, b int64) int64 {
	if b == 0 {
		switch {
		case a > 0:
			return math.MaxInt64
		case a < 0:
			return math.MinInt64
		}
		return 0
	}
	ua, ub := absU64(a), absU64(b)
	q, r := ua/ub, ua%ub
	if r >= ub-r {
		q++
	}
	return signedFromMag(q, (a < 0) != (b < 0), false)
}

func satMulU64(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	if hi != 0 {
		return math.MaxUint64
	}
	return lo
}

func satAddU64(a, b uint64) uint64 {
	c := a + b
	if c < a {
		return math.MaxUint64
	}
	return c
}

func satSubU64(a, b uint64) uint64 {
	if b > a {
		return 0
	}
	return a - b
}

func divU64(a, b uint64) uint64 {
	if b == 0 {
		if a > 0 {
			return math.MaxUint64
		}
		return 0
	}
	q, r := a/b, a%b
	if r >= b-r {
		q++
	}
	return q
}

// powMagU64 returns a^n saturated, with an overflow flag.
func powMagU64(a uint64, n uint64) (uint64, bool) {
	r := uint64(1)
	over := false
	for n > 0 {
		if n&1 == 1 {
			hi, lo := bits.Mul64(r, a)
			if hi != 0 || over {
				return math.MaxUint64, true
			}
			r = lo
		}
		n >>= 1
		if n > 0 {
			hi, lo := bits.Mul64(a, a)
			if hi != 0 {
				over = true
			}
			a = lo
		}
	}
	return r, false
}

// powI64 is a^n for an integer exponent with the truncating rule for n < 0.
func powI64(a, n int64) int64 {
	if n < 0 {
		switch a {
		case 1:
			return 1
		case -1:
			if n%2 == 0 {
				return 1
			}
			return -1
		case 0:
			return math.MaxInt64
		}
		return 0
	}
	mag, over := powMagU64(absU64(a), uint64(n))
	return signedFromMag(mag, a < 0 && n%2 != 0, over)
}

func powU64(a, n uint64) uint64 {
	mag, _ := powMagU64(a, n)
	return mag
}

func f64ToI64(x float64) int64  { return f64ToInt[int64](x, intLimOf(Int64)) }
func f64ToU64(x float64) uint64 { return f64ToInt[uint64](x, intLimOf(UInt64)) }

// roundBig rounds x half away from zero to an integer.
func roundBig(x *big.Float) *big.Int {
	half := big.NewFloat(0.5)
	y := new(big.Float).SetPrec(x.Prec())
	if x.Sign() < 0 {
		y.Sub(x, half)
	} else {
		y.Add(x, half)
	}
	i, _ := y.Int(nil)
	return i
}

const bigPrec = 320

// bigOp computes x op d (or d op x when swapped) exactly enough and returns
// the rounded integer. op is one of OpAdd, OpSub, OpElMul, OpElDiv; the
// divisor is known to be nonzero and d is finite.
func bigOp(x *big.Float, d float64, op Op, swapped bool) *big.Int {
	p := x
	q := new(big.Float).SetPrec(bigPrec).SetFloat64(d)
	if swapped {
		p, q = q, p
	}
	r := new(big.Float).SetPrec(bigPrec)
	switch op {
	case OpAdd:
		r.Add(p, q)
	case OpSub:
		r.Sub(p, q)
	case OpElMul:
		r.Mul(p, q)
	default:
		r.Quo(p, q)
	}
	return roundBig(r)
}

func bigToI64(i *big.Int) int64 {
	if i.IsInt64() {
		return i.Int64()
	}
	if i.Sign() < 0 {
		return math.MinInt64
	}
	return math.MaxInt64
}

func bigToU64(i *big.Int) uint64 {
	if i.Sign() <= 0 {
		return 0
	}
	if i.IsUint64() {
		return i.Uint64()
	}
	return math.MaxUint64
}

func floatOp(x, y float64, op Op) float64 {
	switch op {
	case OpAdd:
		return x + y
	case OpSub:
		return x - y
	case OpElMul:
		return x * y
	case OpElDiv:
		return x / y
	}
	return math.Pow(x, y)
}

func intOpI64(a, b int64, op Op) int64 {
	switch op {
	case OpAdd:
		return satAddI64(a, b)
	case OpSub:
		return satSubI64(a, b)
	case OpElMul:
		return satMulI64(a, b)
	case OpElDiv:
		return divI64(a, b)
	}
	return powI64(a, b)
}

func intOpU64(a, b uint64, op Op) uint64 {
	switch op {
	case OpAdd:
		return satAddU64(a, b)
	case OpSub:
		return satSubU64(a, b)
	case OpElMul:
		return satMulU64(a, b)
	case OpElDiv:
		return divU64(a, b)
	}
	return powU64(a, b)
}

// mixedI64 computes x op d (d op x when swapped) for an int64 x and a double
// d, with an int64 result.
func mixedI64(x int64, d float64, op Op, swapped bool) int64 {
	fx := float64(x)
	if d != d {
		if op == OpElPow {
			if swapped {
				return f64ToI64(math.Pow(d, fx))
			}
			return f64ToI64(math.Pow(fx, d))
		}
		return 0
	}
	integral := d == math.Trunc(d) && d >= -0x1p63 && d < 0x1p63
	if op == OpElPow {
		if !swapped && integral && d >= 0 {
			return powI64(x, int64(d))
		}
		if swapped {
			return f64ToI64(math.Pow(d, fx))
		}
		return f64ToI64(math.Pow(fx, d))
	}
	if integral {
		if swapped {
			return intOpI64(int64(d), x, op)
		}
		return intOpI64(x, int64(d), op)
	}
	if math.IsInf(d, 0) || (op == OpElDiv && swapped && x == 0) {
		if swapped {
			return f64ToI64(floatOp(d, fx, op))
		}
		return f64ToI64(floatOp(fx, d, op))
	}
	bx := new(big.Float).SetPrec(bigPrec).SetInt64(x)
	return bigToI64(bigOp(bx, d, op, swapped))
}

// mixedU64 is mixedI64 for uint64.
func mixedU64(x uint64, d float64, op Op, swapped bool) uint64 {
	fx := float64(x)
	if d != d {
		if op == OpElPow {
			if swapped {
				return f64ToU64(math.Pow(d, fx))
			}
			return f64ToU64(math.Pow(fx, d))
		}
		return 0
	}
	integral := d == math.Trunc(d) && d >= 0 && d < 0x1p64
	if op == OpElPow {
		if !swapped && integral {
			return powU64(x, uint64(d))
		}
		if swapped {
			return f64ToU64(math.Pow(d, fx))
		}
		return f64ToU64(math.Pow(fx, d))
	}
	if integral {
		if swapped {
			return intOpU64(uint64(d), x, op)
		}
		return intOpU64(x, uint64(d), op)
	}
	if math.IsInf(d, 0) || (op == OpElDiv && swapped && x == 0) {
		if swapped {
			return f64ToU64(floatOp(d, fx, op))
		}
		return f64ToU64(floatOp(fx, d, op))
	}
	bx := new(big.Float).SetPrec(bigPrec).SetUint64(x)
	return bigToU64(bigOp(bx, d, op, swapped))
}

// arith64 evaluates an arithmetic operator whose result class rc is Int64 or
// UInt64. Operand classes have been validated: each is rc or a non-integer
// class.
func arith64(op Op, rc Class, a, b *Array, rd []int) *Array {
	if op == OpElLeftDiv {
		// x .\ y is y ./ x; rd is symmetric.
		a, b = b, a
		op = OpElDiv
	}
	if rc == Int64 {
		x, xInt := a.data.(vec[int64])
		y, yInt := b.data.(vec[int64])
		var out []int64
		switch {
		case xInt && yInt:
			out = bcast(a.dims, b.dims, rd, x, y, func(p, q int64) int64 { return intOpI64(p, q, op) })
		case xInt:
			out = bcast(a.dims, b.dims, rd, x, storeF64(b.data), func(p int64, q float64) int64 { return mixedI64(p, q, op, false) })
		default:
			out = bcast(a.dims, b.dims, rd, storeF64(a.data), y, func(p float64, q int64) int64 { return mixedI64(q, p, op, true) })
		}
		return newArray(rc, rd, vec[int64](out))
	}
	x, xInt := a.data.(vec[uint64])
	y, yInt := b.data.(vec[uint64])
	var out []uint64
	switch {
	case xInt && yInt:
		out = bcast(a.dims, b.dims, rd, x, y, func(p, q uint64) uint64 { return intOpU64(p, q, op) })
	case xInt:
		out = bcast(a.dims, b.dims, rd, x, storeF64(b.data), func(p uint64, q float64) uint64 { return mixedU64(p, q, op, false) })
	default:
		out = bcast(a.dims, b.dims, rd, storeF64(a.data), y, func(p float64, q uint64) uint64 { return mixedU64(q, p, op, true) })
	}
	return newArray(rc, rd, vec[uint64](out))
}
