package value

import (
	"cmp"
	"math"
	"math/cmplx"
	"unsafe"
)

func ordKernel[T cmp.Ordered](op Op) func(x, y T) bool {
	switch op {
	case OpLt:
		return func(x, y T) bool { return x < y }
	case OpLe:
		return func(x, y T) bool { return x <= y }
	case OpEq:
		return func(x, y T) bool { return x == y }
	case OpGe:
		return func(x, y T) bool { return x >= y }
	case OpGt:
		return func(x, y T) bool { return x > y }
	}
	return func(x, y T) bool { return x != y }
}

// xnum is an exactly represented real number for comparisons that involve a
// 64-bit integer class: kind 0 is i (int64), 1 is u (a uint64 above
// MaxInt64), 2 is f (float64).
type xnum struct {
	kind uint8
	i    int64
	u    uint64
	f    float64
}

func xnums(a *Array) []xnum {
	switch d := a.data.(type) {
	case vec[uint64]:
		out := mk[xnum](len(d))
		for i, x := range d {
			if x > math.MaxInt64 {
				out[i] = xnum{kind: 1, u: x}
			} else {
				out[i] = xnum{i: int64(x)}
			}
		}
		return out
	case vec[float64], vec[float32]:
		xs := storeF64(a.data)
		out := mk[xnum](len(xs))
		for i, x := range xs {
			out[i] = xnum{kind: 2, f: x}
		}
		return out
	}
	if xs, ok := storeI64(a.data); ok {
		out := mk[xnum](len(xs))
		for i, x := range xs {
			out[i] = xnum{i: x}
		}
		return out
	}
	xs := storeF64(a.data)
	out := mk[xnum](len(xs))
	for i, x := range xs {
		out[i] = xnum{kind: 2, f: x}
	}
	return out
}

func cmpInt[T cmp.Ordered](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// cmpIF compares an int64 with a (non-NaN) float64 exactly.
func cmpIF(i int64, f float64) int {
	if f >= 0x1p63 {
		return -1
	}
	if f < -0x1p63 {
		return 1
	}
	t := math.Trunc(f)
	if c := cmpInt(i, int64(t)); c != 0 {
		return c
	}
	return -cmpInt(f-t, 0)
}

// cmpUF compares a uint64 above MaxInt64 with a (non-NaN) float64 exactly.
func cmpUF(u uint64, f float64) int {
	if f >= 0x1p64 {
		return -1
	}
	if f < 0x1p63 {
		return 1
	}
	t := math.Trunc(f)
	if c := cmpInt(u, uint64(t)); c != 0 {
		return c
	}
	return -cmpInt(f-t, 0)
}

// xcmp returns the ordering of a and b; unordered is true when either is
// NaN.
func xcmp(a, b xnum) (c int, unordered bool) {
	if (a.kind == 2 && a.f != a.f) || (b.kind == 2 && b.f != b.f) {
		return 0, true
	}
	switch {
	case a.kind == 2 && b.kind == 2:
		return cmpInt(a.f, b.f), false
	case a.kind == 0 && b.kind == 0:
		return cmpInt(a.i, b.i), false
	case a.kind == 1 && b.kind == 1:
		return cmpInt(a.u, b.u), false
	case a.kind == 0 && b.kind == 1:
		return -1, false
	case a.kind == 1 && b.kind == 0:
		return 1, false
	case a.kind == 0:
		return cmpIF(a.i, b.f), false
	case a.kind == 1:
		return cmpUF(a.u, b.f), false
	case b.kind == 0:
		return -cmpIF(b.i, a.f), false
	}
	return -cmpUF(b.u, a.f), false
}

func xKernel(op Op) func(a, b xnum) bool {
	return func(a, b xnum) bool {
		c, un := xcmp(a, b)
		if un {
			return op == OpNe
		}
		switch op {
		case OpLt:
			return c < 0
		case OpLe:
			return c <= 0
		case OpEq:
			return c == 0
		case OpGe:
			return c >= 0
		case OpGt:
			return c > 0
		}
		return c != 0
	}
}

// compare evaluates a comparison operator; the result is logical.
//
// For complex operands == and != compare both parts and the ordering
// operators compare by magnitude, then by argument. A double operand of a
// mixed single/double comparison is rounded to single first.
func compare(op Op, a, b *Array) (Value, error) {
	// Octave names the internal kernel in the size-mismatch error:
	// "mx_el_eq: nonconformant arguments ...".
	who := cmpKernelNames[op]
	rd, err := broadcastDims(who, a.dims, b.dims)
	if err != nil {
		return nil, err
	}
	var out []bool
	switch {
	case (a.IsComplex() || b.IsComplex()) && (op == OpEq || op == OpNe):
		eq := op == OpEq
		out = bcast(a.dims, b.dims, rd, storeC128(a.data), storeC128(b.data), func(x, y complex128) bool { return (x == y) == eq })
	case a.IsComplex() || b.IsComplex():
		// Complex numbers are ordered by magnitude, then by argument.
		ord := ordKernel[float64](op)
		out = bcast(a.dims, b.dims, rd, storeC128(a.data), storeC128(b.data), func(x, y complex128) bool {
			ax, ay := cmplx.Abs(x), cmplx.Abs(y)
			if ax != ay {
				return ord(ax, ay)
			}
			return ord(cmplx.Phase(x), cmplx.Phase(y))
		})
	case a.class == Int64 || a.class == UInt64 || b.class == Int64 || b.class == UInt64:
		out = bcast(a.dims, b.dims, rd, xnums(a), xnums(b), xKernel(op))
	default:
		x, y := storeF64(a.data), storeF64(b.data)
		if (a.class == Single) != (b.class == Single) && (a.class == Double || b.class == Double) {
			// single against double compares in single precision.
			x, y = roundToSingle(a, x), roundToSingle(b, y)
		}
		out = bcast(a.dims, b.dims, rd, x, y, ordKernel[float64](op))
	}
	return newArray(Logical, rd, vec[bool](out)), nil
}

// logicalOp evaluates & and |. A NaN operand is an error, as are operands
// of two different integer classes.
func logicalOp(op Op, a, b *Array) (Value, error) {
	if a.class.IsInteger() && b.class.IsInteger() && a.class != b.class {
		return nil, binopErr(op, a, b)
	}
	who := "mx_el_and"
	if op == OpElOr {
		who = "mx_el_or"
	}
	rd, err := broadcastDims(who, a.dims, b.dims)
	if err != nil {
		return nil, err
	}
	x, err := toBools(a)
	if err != nil {
		return nil, err
	}
	y, err := toBools(b)
	if err != nil {
		return nil, err
	}
	f := func(p, q bool) bool { return p && q }
	if op == OpElOr {
		f = func(p, q bool) bool { return p || q }
	}
	return newArray(Logical, rd, vec[bool](bcast(a.dims, b.dims, rd, x, y, f))), nil
}

// Equal implements isequal: a and b have the same dimensions and equal
// contents. Numeric, logical and char arrays compare by value regardless of
// class (NaN is not equal to NaN); cells compare element-wise; structs
// compare field sets (in any order) and field values; function handles
// compare by identity of name, text and payload; containers.Map objects are
// equal when they are the same map or hold equal keys and values.
//
// The comparison is iterative and remembers the pairs of shared containers
// it has already visited, so deeply nested values do not grow the Go stack
// and values that share substructure (x = {x, x} repeated) or maps that
// contain themselves are compared in time proportional to their distinct
// parts.
func Equal(a, b Value) bool {
	type pair struct{ a, b Value }
	type key struct{ a, b unsafe.Pointer }
	var seen map[key]struct{}
	// visited reports whether the container pair was already pushed.
	visited := func(pa, pb unsafe.Pointer) bool {
		if seen == nil {
			seen = make(map[key]struct{})
		}
		k := key{pa, pb}
		if _, dup := seen[k]; dup {
			return true
		}
		seen[k] = struct{}{}
		return false
	}
	var stackBuf [16]pair
	stack := append(stackBuf[:0], pair{a, b})
	nodes := 0
	for len(stack) > 0 {
		n := len(stack) - 1
		a, b := stack[n].a, stack[n].b
		stack = stack[:n]
		nodes++
		if nodes&0xfff == 0 {
			checkPoll()
		}
		if a == nil || b == nil {
			if a == nil && b == nil {
				continue
			}
			return false
		}
		if !dimsEqual(a.Dims(), b.Dims()) {
			return false
		}
		switch x := a.(type) {
		case *Array:
			y, ok := b.(*Array)
			if !ok {
				return false
			}
			if x.data.length() == 0 {
				continue
			}
			r, err := compare(OpEq, x, y)
			if err != nil {
				return false
			}
			for _, e := range r.(*Array).data.(vec[bool]) {
				if !e {
					return false
				}
			}
		case *Cell:
			y, ok := b.(*Cell)
			if !ok {
				return false
			}
			if (x.isShared() || y.isShared()) && visited(unsafe.Pointer(x), unsafe.Pointer(y)) {
				continue
			}
			for i := range x.data {
				stack = append(stack, pair{x.data[i], y.data[i]})
			}
		case *Struct:
			y, ok := b.(*Struct)
			if !ok || !x.sameFields(y) {
				return false
			}
			if (x.isShared() || y.isShared()) && visited(unsafe.Pointer(x), unsafe.Pointer(y)) {
				continue
			}
			for f, k := range x.keys {
				g := y.fieldIndex(k)
				for i := range x.vals[f] {
					stack = append(stack, pair{x.vals[f][i], y.vals[g][i]})
				}
			}
		case *Map:
			y, ok := b.(*Map)
			if !ok {
				return false
			}
			if x == y || visited(unsafe.Pointer(x), unsafe.Pointer(y)) {
				continue
			}
			if x.numeric != y.numeric || len(x.vals) != len(y.vals) {
				return false
			}
			for i := range x.vals {
				if x.numeric {
					if x.nkeys[i] != y.nkeys[i] {
						return false
					}
				} else if x.skeys[i] != y.skeys[i] {
					return false
				}
				stack = append(stack, pair{x.vals[i], y.vals[i]})
			}
		case *FuncHandle:
			y, ok := b.(*FuncHandle)
			if !ok {
				return false
			}
			if x == y {
				continue
			}
			if x.Name != y.Name || x.Text != y.Text || !implEqual(x.Impl, y.Impl) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// implEqual compares two opaque payloads without panicking on uncomparable
// dynamic types.
func implEqual(a, b any) (eq bool) {
	defer func() {
		if recover() != nil {
			eq = false
		}
	}()
	return a == b
}

// cmpKernelNames are the names Octave reports for the comparison kernels.
var cmpKernelNames = map[Op]string{
	OpEq: "mx_el_eq", OpNe: "mx_el_ne", OpLt: "mx_el_lt",
	OpLe: "mx_el_le", OpGt: "mx_el_gt", OpGe: "mx_el_ge",
}
