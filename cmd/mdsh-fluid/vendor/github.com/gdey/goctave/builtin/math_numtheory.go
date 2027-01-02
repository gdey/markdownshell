package builtin

import (
	"math"
	"math/bits"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

func init() { addFamily(registerMathNumTheory) }

func registerMathNumTheory(in *interp.Interp) {
	regM(in, mathNary(mathGcd), "gcd")
	regM(in, mathNary(mathLcm), "lcm")
	regM(in, biMathPrimes, "primes")
	regM(in, biMathIsprime, "isprime")
	regM(in, biMathFactor, "factor")
	regM(in, mathBitOp(func(a, b uint64) uint64 { return a & b }), "bitand")
	regM(in, mathBitOp(func(a, b uint64) uint64 { return a | b }), "bitor")
	regM(in, mathBitOp(func(a, b uint64) uint64 { return a ^ b }), "bitxor")
	regM(in, biMathBitshift, "bitshift")
	regM(in, biMathBitcmp, "bitcmp")
	regM(in, biMathBitget, "bitget")
	regM(in, biMathBitset, "bitset")
}

func mathGcd(a, b float64) float64 {
	a, b = math.Abs(a), math.Abs(b)
	for b != 0 {
		a, b = b, math.Mod(a, b)
	}
	return a
}

func mathLcm(a, b float64) float64 {
	if a == 0 || b == 0 {
		return 0
	}
	// The sign follows the product of the operands: lcm(-4, 6) is -12.
	return a / mathGcd(a, b) * b
}

// mathGcdExt is the extended Euclidean algorithm: g = gcd(a, b) and
// coefficients with g == s*a + t*b.
func mathGcdExt(a, b float64) (g, s, t float64) {
	oldR, r := math.Abs(a), math.Abs(b)
	oldS, sc := 1.0, 0.0
	oldT, tc := 0.0, 1.0
	for r != 0 {
		q := math.Floor(oldR / r)
		oldR, r = r, oldR-q*r
		oldS, sc = sc, oldS-q*sc
		oldT, tc = tc, oldT-q*tc
	}
	if a < 0 {
		oldS = -oldS
	}
	if b < 0 {
		oldT = -oldT
	}
	return oldR, oldS, oldT
}

// mathGcdMulti implements [g, v1, ...] = gcd(a1, a2, ...).
func mathGcdMulti(c *interp.Call) ([]value.Value, error) {
	n := len(c.Args)
	var dims []int
	for _, a := range c.Args {
		if a.Numel() != 1 {
			if dims != nil && !mathSameDims(dims, a.Dims()) {
				return nil, c.Errorf("all values must be the same size")
			}
			dims = a.Dims()
		}
	}
	if dims == nil {
		dims = []int{1, 1}
	}
	total := mathNumel(dims)
	if err := allocN(total, szFloat); err != nil {
		return nil, err
	}
	g := make([]float64, total)
	coef := make([][]float64, n)
	for i := range coef {
		coef[i] = make([]float64, total)
	}
	at := func(i, k int) float64 {
		a := c.Args[i].(*value.Array)
		if a.Numel() == 1 {
			return a.Float(0)
		}
		return a.Float(k)
	}
	for k := 0; k < total; k++ {
		acc := at(0, k)
		coef[0][k] = 1
		if acc < 0 {
			acc, coef[0][k] = -acc, -1
		}
		for i := 1; i < n; i++ {
			gg, s, t := mathGcdExt(acc, at(i, k))
			for j := 0; j < i; j++ {
				coef[j][k] *= s
			}
			coef[i][k] = t
			acc = gg
		}
		g[k] = acc
	}
	cls := mathKeepClass(c.Args[0].Class())
	out := []value.Value{mathFromFloats(cls, dims, g)}
	for i := 0; i < n && i < c.Nargout-1; i++ {
		out = append(out, mathFromFloats(cls, dims, coef[i]))
	}
	return out, nil
}

// mathNary builds gcd and lcm: element-wise with broadcasting over two or
// more integer-valued arguments.
func mathNary(f func(a, b float64) float64) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(2, -1); err != nil {
			return nil, err
		}
		for i := range c.Args {
			a, err := mathArr(c, i)
			if err != nil {
				return nil, err
			}
			if a.Class() == value.Char || a.Class() == value.Logical {
				o := c.Args[1-min(i, 1)]
				x, y := c.Args[0].Class().String(), o.Class().String()
				if i > 0 {
					x, y = c.Args[0].Class().String(), a.Class().String()
				}
				return nil, c.Errorf("invalid class combination for %s: %s and %s", c.Name, x, y)
			}
			if a.IsComplex() {
				return nil, c.Errorf("all values must be integers")
			}
			for _, x := range a.Float64s() {
				if !mathIsInt(x) {
					return nil, c.Errorf("all values must be integers")
				}
			}
		}
		if c.Name == "gcd" && c.Nargout > 1 {
			return mathGcdMulti(c)
		}
		acc := c.Args[0]
		for _, a := range c.Args[1:] {
			var err error
			if acc, err = value.BroadcastFloat(c.Name, acc, a, f); err != nil {
				return nil, mathWrap(c, err)
			}
		}
		return one(acc), nil
	}
}

// biMathPrimes implements primes(n): the primes up to n as a row vector.
func biMathPrimes(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, err := mathRealArr(c, 0)
	if err != nil {
		return nil, err
	}
	if a.Numel() != 1 {
		return nil, c.Errorf("N must be a scalar")
	}
	x := a.Float(0)
	if math.IsNaN(x) || x > 1<<31 {
		return nil, c.Errorf("N must be a finite scalar not larger than 2^31")
	}
	var out []float64
	if x >= 2 {
		n := int(math.Floor(x))
		// The sieve, plus the primes found (pi(n) is below 1.26 n/ln n).
		est := n/8 + 16
		if n > 64 {
			est = int(1.26*float64(n)/math.Log(float64(n))) + 16
		}
		if err := allocN(n+1+est*szFloat, szByte); err != nil {
			return nil, err
		}
		composite := make([]bool, n+1)
		out = make([]float64, 0, est)
		tk := ticker{c: c}
		for i := 2; i <= n; i++ {
			if err := tk.tick(); err != nil {
				return nil, err
			}
			if composite[i] {
				continue
			}
			out = append(out, float64(i))
			if i > n/i {
				continue
			}
			if err := tk.add(n / i); err != nil {
				return nil, err
			}
			for j := i * i; j <= n; j += i {
				composite[j] = true
			}
		}
	}
	return one(mathFromFloats(mathKeepClass(a.Class()), []int{1, len(out)}, out)), nil
}

func mathMulMod(a, b, m uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	_, r := bits.Div64(hi%m, lo, m)
	return r
}

func mathPowMod(b, e, m uint64) uint64 {
	r := uint64(1)
	b %= m
	for e > 0 {
		if e&1 == 1 {
			r = mathMulMod(r, b, m)
		}
		b = mathMulMod(b, b, m)
		e >>= 1
	}
	return r
}

// mathIsPrime is a deterministic Miller-Rabin test for 64-bit integers.
func mathIsPrime(n uint64) bool {
	if n < 2 {
		return false
	}
	small := []uint64{2, 3, 5, 7, 11, 13, 17, 19, 23, 29, 31, 37}
	for _, p := range small {
		if n%p == 0 {
			return n == p
		}
	}
	d, s := n-1, 0
	for d%2 == 0 {
		d /= 2
		s++
	}
	for _, a := range small {
		x := mathPowMod(a, d, n)
		if x == 1 || x == n-1 {
			continue
		}
		comp := true
		for r := 1; r < s; r++ {
			x = mathMulMod(x, x, n)
			if x == n-1 {
				comp = false
				break
			}
		}
		if comp {
			return false
		}
	}
	return true
}

func biMathIsprime(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, err := mathArr(c, 0)
	if err != nil {
		return nil, err
	}
	if a.IsComplex() {
		return nil, c.Errorf("complex (Gaussian) integers are not supported")
	}
	xs := a.Float64s()
	out := make([]bool, len(xs))
	tk := ticker{c: c}
	for i, x := range xs {
		if err := tk.add(64); err != nil {
			return nil, err
		}
		if !mathIsInt(x) {
			return nil, c.Errorf("X contains non-integer entries")
		}
		// A negative integer is prime when its magnitude is.
		out[i] = mathIsPrime(uint64(math.Abs(x)))
	}
	return one(value.New(append([]int(nil), a.Dims()...), out)), nil
}

// biMathFactor implements p = factor(q) and [p, n] = factor(q).
func biMathFactor(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, err := mathRealArr(c, 0)
	if err != nil {
		return nil, err
	}
	if a.Numel() != 1 || a.Float(0) < 0 || !mathIsInt(a.Float(0)) {
		return nil, c.Errorf("Q must be a real non-negative integer")
	}
	q := a.Float(0)
	if q > 1<<53 && a.Class().IsFloat() {
		return nil, c.Errorf("Q too large to factor")
	}
	n := uint64(q)
	var ps []float64
	if n < 4 {
		ps = []float64{q}
	} else {
		for _, p := range []uint64{2, 3} {
			for n%p == 0 {
				ps = append(ps, float64(p))
				n /= p
			}
		}
		tk := ticker{c: c}
		for p, step := uint64(5), uint64(2); p*p <= n && p < 1<<32; p, step = p+step, 6-step {
			if err := tk.tick(); err != nil {
				return nil, err
			}
			for n%p == 0 {
				ps = append(ps, float64(p))
				n /= p
			}
		}
		if n > 1 {
			ps = append(ps, float64(n))
		}
	}
	cls := mathKeepClass(a.Class())
	if c.Nargout < 2 {
		return one(mathFromFloats(cls, []int{1, len(ps)}, ps)), nil
	}
	var up, cnt []float64
	for _, p := range ps {
		if len(up) > 0 && up[len(up)-1] == p {
			cnt[len(cnt)-1]++
			continue
		}
		up, cnt = append(up, p), append(cnt, 1)
	}
	return []value.Value{
		mathFromFloats(cls, []int{1, len(up)}, up),
		mathFromFloats(value.Double, []int{1, len(cnt)}, cnt),
	}, nil
}

// mathBitArgs validates the operands of bitand, bitor and bitxor: real
// numeric or logical arrays of equal size (or a scalar), and when both are
// of an integer class it must be the same one. It returns the operands
// with a double operand converted to the other operand's integer class
// (rounding and saturating, as Octave does).
func mathBitArgs(c *interp.Call) (x, y *value.Array, err error) {
	var as [2]*value.Array
	for i := 0; i < 2; i++ {
		a, ok := c.Args[i].(*value.Array)
		if !ok || a.IsComplex() || a.Class() == value.Char {
			return nil, nil, c.Errorf("invalid operand type")
		}
		as[i] = a
	}
	ka, kb := as[0].Class(), as[1].Class()
	switch {
	case ka.IsInteger() && kb.IsInteger() && ka != kb:
		return nil, nil, c.Errorf("must have matching operand types")
	case ka.IsInteger() && !kb.IsInteger():
		if r, e := value.Convert(as[1], ka); e == nil {
			as[1] = r.(*value.Array)
		}
	case kb.IsInteger() && !ka.IsInteger():
		if r, e := value.Convert(as[0], kb); e == nil {
			as[0] = r.(*value.Array)
		}
	}
	if as[0].Numel() != 1 && as[1].Numel() != 1 && !mathSameDims(as[0].Dims(), as[1].Dims()) {
		return nil, nil, c.Errorf("size of X and Y must match, or one operand must be a scalar")
	}
	return as[0], as[1], nil
}

// mathToU64 truncates x to an unsigned 64-bit integer (negative values
// and NaN give 0).
func mathToU64(x float64) uint64 {
	if !(x > 0) {
		return 0
	}
	if x >= 1<<64 {
		return math.MaxUint64
	}
	return uint64(x)
}

// mathBitPattern is the two's-complement bit pattern of an element of a
// bit function operand: integer classes keep their sign bits, floating
// point values are rounded and saturate to [0, 2^64).
func mathBitPattern(x float64, isInt bool) uint64 {
	if isInt && x < 0 {
		return uint64(int64(x))
	}
	return mathToU64(math.Round(x))
}

// mathBitValue converts a bit pattern back to a value of class k.
func mathBitValue(u uint64, k value.Class) float64 {
	switch k {
	case value.Int8:
		return float64(int8(u))
	case value.Int16:
		return float64(int16(u))
	case value.Int32:
		return float64(int32(u))
	case value.Int64:
		return float64(int64(u))
	case value.UInt8:
		return float64(uint8(u))
	case value.UInt16:
		return float64(uint16(u))
	case value.UInt32:
		return float64(uint32(u))
	}
	return float64(u)
}

// mathBitOp builds bitand, bitor and bitxor.
func mathBitOp(f func(a, b uint64) uint64) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(2, 2); err != nil {
			return nil, err
		}
		x, y, err := mathBitArgs(c)
		if err != nil {
			return nil, err
		}
		k := x.Class()
		isInt := k.IsInteger()
		v, err := value.BroadcastFloat(c.Name, x, y, func(a, b float64) float64 {
			return mathBitValue(f(mathBitPattern(a, isInt), mathBitPattern(b, isInt)), k)
		})
		return mathOne(c, v, err)
	}
}

// mathBitWidth is the number of bits bitcmp, bitget and bitset work on
// for class k.
func mathBitWidth(k value.Class) int {
	switch k {
	case value.Int8, value.UInt8:
		return 8
	case value.Int16, value.UInt16:
		return 16
	case value.Int32, value.UInt32:
		return 32
	case value.Int64, value.UInt64:
		return 64
	case value.Single:
		return 24
	}
	return 53
}

// mathBitOperand returns argument 0 of bitcmp/bitget/bitset.
func mathBitOperand(c *interp.Call) (*value.Array, error) {
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.IsComplex() || a.Class() == value.Char || a.Class() == value.Logical {
		return nil, c.Errorf("invalid class %s", c.Args[0].Class().String())
	}
	return a, nil
}

// biMathBitcmp implements bitcmp(a): the complement within the class's
// width (53 bits for double).
func biMathBitcmp(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	a, err := mathBitOperand(c)
	if err != nil {
		return nil, err
	}
	k := a.Class()
	w := mathBitWidth(k)
	mask := uint64(math.MaxUint64)
	if w < 64 {
		mask = 1<<uint(w) - 1
	}
	v, err := value.MapFloat(a, func(x float64) float64 {
		return mathBitValue(^mathBitPattern(x, k.IsInteger())&mask, k)
	})
	return mathOne(c, v, err)
}

// mathBitPositions reads the bit positions N of bitget/bitset.
func mathBitPositions(c *interp.Call, width int) (*value.Array, error) {
	n, ok := c.Args[1].(*value.Array)
	if !ok || n.IsComplex() {
		return nil, c.Errorf("N must be in the range [1,%d]", width)
	}
	for _, x := range n.Float64s() {
		if !(x >= 1 && x <= float64(width)) || x != math.Trunc(x) {
			return nil, c.Errorf("N must be in the range [1,%d]", width)
		}
	}
	return mathToDouble(n), nil
}

// biMathBitget implements bitget(a, n): bit n (1 is the least significant)
// of a, as a logical array.
func biMathBitget(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	a, err := mathBitOperand(c)
	if err != nil {
		return nil, err
	}
	n, err := mathBitPositions(c, mathBitWidth(a.Class()))
	if err != nil {
		return nil, err
	}
	isInt := a.Class().IsInteger()
	v, err := value.BroadcastFloat(c.Name, mathToDouble(a), n, func(x, n float64) float64 {
		return float64(mathBitPattern(x, isInt) >> uint(n-1) & 1)
	})
	if err != nil {
		return nil, mathWrap(c, err)
	}
	r, err := value.Convert(v, value.Logical)
	return mathOne(c, r, err)
}

// biMathBitset implements bitset(a, n) and bitset(a, n, val).
func biMathBitset(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	a, err := mathBitOperand(c)
	if err != nil {
		return nil, err
	}
	k := a.Class()
	n, err := mathBitPositions(c, mathBitWidth(k))
	if err != nil {
		return nil, err
	}
	set := true
	if len(c.Args) == 3 {
		va, ok := c.Args[2].(*value.Array)
		if !ok || va.Numel() != 1 {
			return nil, c.Errorf("VAL must be a scalar")
		}
		set = va.Float(0) != 0
	}
	v, err := value.BroadcastFloat(c.Name, a, n, func(x, n float64) float64 {
		u := mathBitPattern(x, k.IsInteger())
		if set {
			u |= 1 << uint(n-1)
		} else {
			u &^= 1 << uint(n-1)
		}
		return mathBitValue(u, k)
	})
	return mathOne(c, v, err)
}

// mathClassBits is the number of value bits of a class for bitshift.
func mathClassBits(k value.Class) int {
	switch k {
	case value.Int8:
		return 7
	case value.UInt8:
		return 8
	case value.Int16:
		return 15
	case value.UInt16:
		return 16
	case value.Int32:
		return 31
	case value.UInt32:
		return 32
	case value.Int64:
		return 63
	case value.UInt64:
		return 64
	case value.Single:
		return 24
	}
	return 53
}

// biMathBitshift implements bitshift(a, n): a shifted left by n bits (right
// for negative n); bits shifted out of the class's width are dropped.
func biMathBitshift(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.Class() == value.Char || a.Class() == value.Logical || a.IsComplex() {
		return nil, c.Errorf("not defined for %s objects", c.Args[0].Class().String())
	}
	ka, ok := c.Args[1].(*value.Array)
	if !ok || ka.IsComplex() {
		return nil, c.Errorf("K must be a scalar or array of integers")
	}
	cls := a.Class()
	digits := mathClassBits(cls) // value bits: 7 for int8, 8 for uint8, 53 for double
	width := digits
	hasN := len(c.Args) == 3
	if hasN {
		w, err := c.Int(2)
		if err != nil || w < 0 {
			return nil, c.Errorf("N must be a scalar integer")
		}
		width = min(width, w)
	}
	mask := uint64(math.MaxUint64)
	if width < 64 {
		mask = 1<<uint(width) - 1
	}
	for _, n := range ka.Float64s() {
		if !mathIsInt(n) {
			return nil, c.Errorf("K must be a scalar or array of integers")
		}
	}
	nv, _ := value.ToDouble(c.Args[1])
	shift := func(x, n float64) float64 {
		neg := x < 0
		u := mathToU64(math.Abs(x))
		switch {
		case n >= 64 || n <= -64:
			u = 0
		case n >= 0:
			u = (u << uint(n)) & mask
		default:
			u = (u >> uint(-n)) & mask
		}
		if neg {
			return -float64(u)
		}
		return float64(u)
	}
	if cls.IsInteger() {
		// Observed in Octave 11 (bitshift(int8(1), 7) is 0, bitshift(int8(64),
		// 1) is -128, bitshift(int8(-8), -1) is -4): a left shift by at
		// least the number of value bits gives 0, any other shift works on
		// the two's-complement pattern and wraps within the type.
		shift = func(x, n float64) float64 {
			var u uint64
			switch {
			case n >= float64(digits):
				return 0
			case n >= 0:
				u = uint64(int64(x)) << uint(n)
			case n <= -64:
				u = uint64(int64(x) >> 63)
			default:
				u = uint64(int64(x) >> uint(-n))
			}
			if hasN {
				u &= mask
			}
			return mathBitValue(u, cls)
		}
	}
	v, err := value.BroadcastFloat("bitshift", a, nv, shift)
	return mathOne(c, v, err)
}
