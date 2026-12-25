package value

// Op identifies an Octave operator.
type Op int

// Binary operators, then unary operators.
const (
	OpAdd       Op = iota // +
	OpSub                 // -
	OpMul                 // *
	OpDiv                 // /
	OpLeftDiv             // \
	OpPow                 // ^
	OpElMul               // .*
	OpElDiv               // ./
	OpElLeftDiv           // .\
	OpElPow               // .^
	OpLt                  // <
	OpLe                  // <=
	OpEq                  // ==
	OpGe                  // >=
	OpGt                  // >
	OpNe                  // !=
	OpElAnd               // &
	OpElOr                // |
	OpAndAnd              // && (both operands evaluated; short-circuiting is the interpreter's job)
	OpOrOr                // ||
	OpNot                 // ! (unary)
	OpUMinus              // unary -
	OpUPlus               // unary +
	OpTranspose           // .'
	OpHermitian           // '
	OpIncr                // ++
	OpDecr                // --
)

var opNames = [...]string{
	OpAdd: "+", OpSub: "-", OpMul: "*", OpDiv: "/", OpLeftDiv: "\\", OpPow: "^",
	OpElMul: ".*", OpElDiv: "./", OpElLeftDiv: ".\\", OpElPow: ".^",
	OpLt: "<", OpLe: "<=", OpEq: "==", OpGe: ">=", OpGt: ">", OpNe: "!=",
	OpElAnd: "&", OpElOr: "|", OpAndAnd: "&&", OpOrOr: "||",
	OpNot: "!", OpUMinus: "-", OpUPlus: "+", OpTranspose: ".'", OpHermitian: "'",
	OpIncr: "++", OpDecr: "--",
}

// String returns the operator's source spelling.
func (op Op) String() string {
	if op < 0 || int(op) >= len(opNames) {
		return "?"
	}
	return opNames[op]
}

// IsUnary reports whether op is a unary operator.
func (op Op) IsUnary() bool { return op >= OpNot }

// Hooks holds the linear-algebra kernels this package cannot provide itself.
// The embedding program sets them once at start-up (before any evaluation).
// When a hook is nil the corresponding operation fails with a "not wired"
// error; the scalar cases never need the hooks.
var Hooks struct {
	// LeftDivide computes a \ b for a non-scalar a.
	LeftDivide func(a, b Value) (Value, error)
	// RightDivide computes a / b for a non-scalar b.
	RightDivide func(a, b Value) (Value, error)
	// MatrixPower computes a ^ b when at least one operand is a matrix and
	// the case is not "square matrix ^ non-negative integer scalar" (which
	// is computed here by repeated squaring).
	MatrixPower func(a, b Value) (Value, error)
}

func binopErr(op Op, a, b Value) *Error {
	return errf("binary operator '%s' not implemented for '%s' by '%s' operations", op, opTypeName(a), opTypeName(b))
}

// opTypeName names an operand in an operator error. Octave converts char
// and logical operands to double before it gives up, so they are named
// "scalar" or "matrix".
func opTypeName(v Value) string {
	if x, ok := v.(*Array); ok && (x.class == Char || x.class == Logical) {
		if IsScalar(x) {
			return "scalar"
		}
		return "matrix"
	}
	return TypeName(v)
}

func unopErr(op Op, a Value) *Error {
	return errf("unary operator '%s' not implemented for '%s' operands", op, TypeName(a))
}

// Binary evaluates the binary operator op on a and b with Octave semantics:
// class promotion, integer saturation, N-d broadcasting for element-wise
// operators, and complex narrowing.
func Binary(op Op, a, b Value) (_ Value, err error) {
	if x, ok := a.(*Array); ok {
		if y, ok := b.(*Array); ok {
			if r := scalarBinary(op, x, y); r != nil {
				return r, nil
			}
		}
	}
	defer RecoverAlloc(&err)
	r, err := binary(op, a, b)
	if err != nil {
		return nil, err
	}
	markDiagResult(op, a, b, r)
	return r, nil
}

// scalarBinary is the fast path of Binary for two real double scalars
// without display marks, the common case of scalar loops. It returns nil
// when the operation is not covered; the general path would compute
// exactly the same IEEE operation for the covered ones.
func scalarBinary(op Op, x, y *Array) *Array {
	if x.class != Double || y.class != Double || x.rng != nil || y.rng != nil ||
		x.diag || y.diag || x.perm || y.perm || len(x.dims) != 2 || len(y.dims) != 2 {
		return nil
	}
	xv, ok1 := x.data.(vec[float64])
	yv, ok2 := y.data.(vec[float64])
	if !ok1 || !ok2 || len(xv) != 1 || len(yv) != 1 {
		return nil
	}
	p, q := xv[0], yv[0]
	switch op {
	case OpAdd:
		return Scalar(p + q)
	case OpSub:
		return Scalar(p - q)
	case OpMul, OpElMul:
		return Scalar(p * q)
	case OpDiv, OpElDiv:
		return Scalar(p / q)
	case OpLt:
		return sharedBool(p < q)
	case OpLe:
		return sharedBool(p <= q)
	case OpGt:
		return sharedBool(p > q)
	case OpGe:
		return sharedBool(p >= q)
	case OpEq:
		return sharedBool(p == q)
	case OpNe:
		return sharedBool(p != q)
	}
	return nil
}

// boolTrue and boolFalse are the results of scalar comparisons, shared so
// that a condition such as "n < 2" allocates nothing. Being marked shared
// they are never modified in place (Own and the in-place operations copy a
// shared value), and nothing sets marks on 1x1 values.
var boolTrue, boolFalse = Share(Bool(true)).(*Array), Share(Bool(false)).(*Array)

func sharedBool(b bool) *Array {
	if b {
		return boolTrue
	}
	return boolFalse
}

// markDiagResult keeps the diagonal-matrix display mark on the results
// that are diagonal matrices in Octave: the sum, difference and matrix
// product of two diagonal matrices, a diagonal matrix times or divided by
// a scalar, and a diagonal matrix raised to a scalar power.
func markDiagResult(op Op, a, b, r Value) {
	x, ok1 := a.(*Array)
	y, ok2 := b.(*Array)
	out, ok3 := r.(*Array)
	if !ok1 || !ok2 || !ok3 || len(out.dims) != 2 || out.Numel() <= 1 || out.class.IsInteger() ||
		out.class == Logical || out.class == Char {
		return
	}
	keep := false
	switch op {
	case OpAdd, OpSub:
		keep = x.diag && y.diag && dimsEqual(x.dims, y.dims)
	case OpMul:
		keep = (x.diag && y.diag) || (x.diag && y.Numel() == 1) || (y.diag && x.Numel() == 1)
	case OpDiv:
		keep = x.diag && y.Numel() == 1
	case OpPow:
		keep = x.diag && y.Numel() == 1
	}
	if keep && out != x && out != y {
		out.diag = true
	}
}

func binary(op Op, a, b Value) (Value, error) {
	if a == nil || b == nil {
		return nil, errf("invalid use of undefined value")
	}
	if op == OpAndAnd || op == OpOrOr {
		x, err := condValue(op, a)
		if err != nil {
			return nil, err
		}
		y, err := condValue(op, b)
		if err != nil {
			return nil, err
		}
		if op == OpAndAnd {
			return Bool(x && y), nil
		}
		return Bool(x || y), nil
	}
	x, ok1 := a.(*Array)
	y, ok2 := b.(*Array)
	if !ok1 || !ok2 || op.IsUnary() || op < 0 {
		if op == OpEq || op == OpNe {
			// Function handles compare by identity.
			if _, isFH := a.(*FuncHandle); isFH {
				if _, isFH := b.(*FuncHandle); isFH {
					return Bool(Equal(a, b) == (op == OpEq)), nil
				}
			}
		}
		return nil, binopErr(op, a, b)
	}
	switch op {
	case OpAdd, OpSub, OpElMul, OpElDiv, OpElLeftDiv, OpElPow:
		return arith(op, x, y)
	case OpMul:
		if x.Numel() == 1 || y.Numel() == 1 {
			return arithNamed(OpElMul, op, x, y)
		}
		return matMul(x, y)
	case OpDiv:
		if y.Numel() == 1 {
			return arithNamed(OpElDiv, op, x, y)
		}
		if x.class.IsInteger() || y.class.IsInteger() {
			return nil, binopErr(op, a, b)
		}
		if Hooks.RightDivide == nil {
			return nil, errf("operator /: matrix division is not wired (value.Hooks.RightDivide is nil)")
		}
		return Hooks.RightDivide(a, b)
	case OpLeftDiv:
		if x.Numel() == 1 {
			return arithNamed(OpElLeftDiv, op, x, y)
		}
		if x.class.IsInteger() || y.class.IsInteger() {
			return nil, binopErr(op, a, b)
		}
		if Hooks.LeftDivide == nil {
			return nil, errf("operator \\: matrix division is not wired (value.Hooks.LeftDivide is nil)")
		}
		return Hooks.LeftDivide(a, b)
	case OpPow:
		if x.Numel() == 1 && y.Numel() == 1 {
			return arithNamed(OpElPow, op, x, y)
		}
		return matPow(x, y)
	case OpLt, OpLe, OpEq, OpGe, OpGt, OpNe:
		return compare(op, x, y)
	case OpElAnd, OpElOr:
		return logicalOp(op, x, y)
	}
	return nil, binopErr(op, a, b)
}

// condValue converts an operand of || or && to a boolean.
func condValue(op Op, v Value) (bool, error) {
	switch v.(type) {
	case *Array:
		// An empty operand is false; an array is true when all of its
		// elements are nonzero.
		return IsTrue(v)
	case *Cell:
		return false, errf("invalid conversion from cell array to logical value")
	}
	return false, nil // structs and function handles are false
}

// Unary evaluates the unary operator op on a.
func Unary(op Op, a Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	if a == nil {
		return nil, errf("invalid use of undefined value")
	}
	switch op {
	case OpTranspose:
		return Transpose(a)
	case OpHermitian:
		return CTranspose(a)
	}
	x, ok := a.(*Array)
	if !ok || !op.IsUnary() {
		return nil, unopErr(op, a)
	}
	switch op {
	case OpNot:
		bs, err := notBools(x)
		if err != nil {
			return nil, err
		}
		return newArray(Logical, append([]int(nil), x.dims...), vec[bool](bs)), nil
	case OpUPlus:
		if x.class == Logical || x.class == Char {
			return Convert(x, Double)
		}
		return x, nil
	case OpUMinus:
		out := negate(x)
		if x.diag && out.Numel() > 1 && len(out.dims) == 2 {
			out.diag = true // -D is a diagonal matrix
		}
		return out, nil
	case OpIncr:
		return arith(OpAdd, x, Scalar(1))
	case OpDecr:
		return arith(OpSub, x, Scalar(1))
	}
	return nil, unopErr(op, a)
}

// notBools computes !x; a NaN element is an error.
func notBools(a *Array) ([]bool, error) {
	if b, ok := a.data.(vec[bool]); ok {
		out := mk[bool](len(b))
		for i, x := range b {
			out[i] = !x
		}
		return out, nil
	}
	zs := storeC128(a.data)
	out := mk[bool](len(zs))
	for i, z := range zs {
		if z != z {
			return nil, errf("invalid conversion from NaN to logical")
		}
		out[i] = z == 0
	}
	return out, nil
}

func negInts[T integer](xs vec[T]) vec[T] {
	out := mkVec[T](len(xs))
	var zero T
	signed := zero-1 < zero
	if !signed {
		return out // saturates at 0
	}
	for i, x := range xs {
		n := -x
		if n == x && x != 0 { // most negative value
			n = -(x + 1)
		}
		out[i] = n
	}
	return out
}

func negate(a *Array) *Array {
	dims := append([]int(nil), a.dims...)
	switch d := a.data.(type) {
	case vec[int8]:
		return newArray(a.class, dims, negInts(d))
	case vec[int16]:
		return newArray(a.class, dims, negInts(d))
	case vec[int32]:
		return newArray(a.class, dims, negInts(d))
	case vec[int64]:
		return newArray(a.class, dims, negInts(d))
	case vec[uint16]:
		return newArray(a.class, dims, negInts(d))
	case vec[uint32]:
		return newArray(a.class, dims, negInts(d))
	case vec[uint64]:
		return newArray(a.class, dims, negInts(d))
	case vec[uint8]:
		if a.class == UInt8 {
			return newArray(a.class, dims, negInts(d))
		}
	case vec[complex128], vec[complex64]:
		zs := storeC128(a.data)
		out := mk[complex128](len(zs))
		for i, z := range zs {
			out[i] = -z
		}
		return newArray(a.class, dims, fromC128(a.class, out))
	}
	xs := storeF64(a.data)
	out := mk[float64](len(xs))
	for i, x := range xs {
		out[i] = -x
	}
	c := a.class
	if c != Single {
		c = Double
	}
	return newArray(c, dims, fromF64(c, out))
}

// broadcastDims returns the broadcast result dimensions of ad and bd, or a
// nonconformant-arguments error prefixed with who ("operator +").
func broadcastDims(who string, ad, bd []int) ([]int, error) {
	k := max(len(ad), len(bd))
	rd := make([]int, k)
	for i := 0; i < k; i++ {
		x, y := 1, 1
		if i < len(ad) {
			x = ad[i]
		}
		if i < len(bd) {
			y = bd[i]
		}
		switch {
		case x == y:
			rd[i] = x
		case x == 1:
			rd[i] = y
		case y == 1:
			rd[i] = x
		default:
			if who != "" {
				who += ": "
			}
			return nil, errID(IDNonconformant, "%snonconformant arguments (op1 is %s, op2 is %s)", who, DimsString(ad), DimsString(bd))
		}
	}
	return rd, nil
}

// bcast applies f to every broadcast pair of a (dims ad) and b (dims bd); rd
// is the result of broadcastDims.
func bcast[A, B, R any](ad, bd, rd []int, a []A, b []B, f func(A, B) R) []R {
	n := numelOf(rd)
	out := mk[R](n)
	if n == 0 {
		return out
	}
	switch {
	case len(a) == n && len(b) == n:
		for i := range out {
			out[i] = f(a[i], b[i])
		}
		return out
	case len(b) == 1 && len(a) == n:
		y := b[0]
		for i := range out {
			out[i] = f(a[i], y)
		}
		return out
	case len(a) == 1 && len(b) == n:
		x := a[0]
		for i := range out {
			out[i] = f(x, b[i])
		}
		return out
	}
	k := len(rd)
	ad, bd = padDims(ad, k), padDims(bd, k)
	as, bs := make([]int, k), make([]int, k)
	sa, sb := 1, 1
	for i := 0; i < k; i++ {
		if ad[i] != 1 {
			as[i] = sa
		}
		if bd[i] != 1 {
			bs[i] = sb
		}
		sa *= ad[i]
		sb *= bd[i]
	}
	c := make([]int, k)
	ia, ib := 0, 0
	for j := range out {
		out[j] = f(a[ia], b[ib])
		for i := 0; i < k; i++ {
			c[i]++
			ia += as[i]
			ib += bs[i]
			if c[i] < rd[i] {
				break
			}
			ia -= as[i] * c[i]
			ib -= bs[i] * c[i]
			c[i] = 0
		}
	}
	return out
}

// Broadcast computes the broadcast of two dimension vectors and calls visit
// for every element of the result with its linear index and the linear
// indices of the corresponding elements of the operands. ok is false (and
// visit is not called) when the dimensions are not broadcast-compatible.
func Broadcast(ad, bd []int, visit func(out, ia, ib int)) (rd []int, ok bool) {
	r, err := broadcastDims("", ad, bd)
	if err != nil {
		return nil, false
	}
	if visit != nil {
		ia, ib := seq(numelOf(ad)), seq(numelOf(bd))
		j := 0
		bcast(ad, bd, r, ia, ib, func(x, y int) struct{} {
			visit(j, x, y)
			j++
			return struct{}{}
		})
	}
	return normDims(r), true
}
