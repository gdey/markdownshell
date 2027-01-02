package builtin

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// This file holds the helpers shared by the math family (math_*.go).

const mathEps = 2.220446049250313e-16

// mathTypeName is the type name used in "wrong type argument" errors.
func mathTypeName(v value.Value) string {
	if a, ok := v.(*value.Array); ok && a.Class() == value.Char && !a.IsDQ() {
		return "sq_string"
	}
	return value.TypeName(v)
}

// mathTypeErr is Octave's "NAME: wrong type argument 'TYPE'".
func mathTypeErr(c *interp.Call, v value.Value) error {
	return c.Errorf("wrong type argument '%s'", mathTypeName(v))
}

// mathArr returns argument i as an array (numeric, logical or char).
func mathArr(c *interp.Call, i int) (*value.Array, error) {
	v := c.Arg(i)
	if v == nil {
		return nil, c.InvalidCall()
	}
	a, ok := v.(*value.Array)
	if !ok {
		return nil, mathTypeErr(c, v)
	}
	return a, nil
}

// mathRealArr is mathArr that rejects complex input.
func mathRealArr(c *interp.Call, i int) (*value.Array, error) {
	a, err := mathArr(c, i)
	if err != nil {
		return nil, err
	}
	if a.IsComplex() {
		return nil, mathTypeErr(c, a)
	}
	return a, nil
}

// mathWrap prefixes an error of package value with the function name when
// it does not carry one yet.
func mathWrap(c *interp.Call, err error) error {
	if err == nil {
		return nil
	}
	var ve *value.Error
	if errors.As(err, &ve) && !strings.HasPrefix(ve.Msg, c.Name+":") && !strings.Contains(ve.Msg, "nonconformant") {
		return c.ErrorID(ve.ID, "%s", ve.Msg)
	}
	return err
}

// mathOne returns a single result, wrapping err.
func mathOne(c *interp.Call, v value.Value, err error) ([]value.Value, error) {
	if err != nil {
		return nil, mathWrap(c, err)
	}
	return []value.Value{v}, nil
}

// mathFloatClass is the class of a floating-point result computed from an
// array of class k: single stays single, everything else is double.
func mathFloatClass(k value.Class) value.Class {
	if k == value.Single {
		return value.Single
	}
	return value.Double
}

// mathKeepClass is the result class of an operation that preserves
// numeric classes: integer and single stay, logical and char give double.
func mathKeepClass(k value.Class) value.Class {
	if k == value.Single || k.IsInteger() {
		return k
	}
	return value.Double
}

// mathFromFloats builds an array of class cls (double, single or an
// integer class; anything else gives double) from column-major data,
// taking ownership of data. Integer targets round and saturate.
func mathFromFloats(cls value.Class, dims []int, data []float64) value.Value {
	v := value.New(append([]int(nil), dims...), data)
	if cls == value.Single || cls.IsInteger() {
		if r, err := value.Convert(v, cls); err == nil {
			return r
		}
	}
	return v
}

// mathFromComplex builds a double (or single) array from complex data,
// narrowed to real when every imaginary part is zero. Integer classes are
// honoured for real results.
func mathFromComplex(cls value.Class, dims []int, data []complex128) value.Value {
	isReal := true
	for _, z := range data {
		if imag(z) != 0 {
			isReal = false
			break
		}
	}
	if isReal {
		out := make([]float64, len(data))
		for i, z := range data {
			out[i] = real(z)
		}
		return mathFromFloats(cls, dims, out)
	}
	var v value.Value = value.ComplexMatrix(append([]int(nil), dims...), data)
	if cls == value.Single {
		if r, err := value.Convert(v, value.Single); err == nil {
			v = r
		}
	}
	return v
}

// mathDimValue converts a DIM argument to a 1-based dimension.
func mathDimValue(c *interp.Call, v value.Value) (int, error) {
	a, ok := v.(*value.Array)
	if !ok || a.Numel() != 1 || a.IsComplex() || value.IsString(v) {
		return 0, c.Errorf("DIM must be a valid dimension")
	}
	x := a.Float(0)
	if x < 1 || x != math.Trunc(x) || x > 1<<20 {
		if c.Name == "max" || c.Name == "min" || c.Name == "cummax" || c.Name == "cummin" {
			return 0, c.Errorf("DIM must be a valid dimension")
		}
		return 0, c.Errorf("invalid dimension DIM = %s", mathNumText(x))
	}
	return int(x), nil
}

// mathOptDim reads the optional DIM argument at position i (0 when absent
// or empty).
func mathOptDim(c *interp.Call, i int) (int, error) {
	v := c.Arg(i)
	if v == nil {
		return 0, nil
	}
	if a, ok := v.(*value.Array); ok && a.Numel() == 0 && !value.IsString(v) {
		return 0, nil
	}
	return mathDimValue(c, v)
}

// mathIs00 reports whether dims is 0x0.
func mathIs00(dims []int) bool {
	return len(dims) == 2 && dims[0] == 0 && dims[1] == 0
}

// mathScalarEmpty implements the rule that reductions such as sum, prod,
// any, all and mean treat [] (0x0) as an empty vector when no DIM is
// given, so that the result is 1x1: the array is returned reshaped to 0x1.
func mathScalarEmpty(a *value.Array, dim int) *value.Array {
	if dim == 0 && mathIs00(a.Dims()) {
		if r, err := value.Reshape(a, 0, 1); err == nil {
			if ra, ok := r.(*value.Array); ok {
				return ra
			}
		}
	}
	return a
}

// mathDim0 resolves a 1-based DIM (0: first non-singleton) to 0-based.
func mathDim0(dims []int, dim int) int {
	if dim == 0 {
		return value.DefaultDim(dims) - 1
	}
	return dim - 1
}

// mathVectors calls fn once for every vector of an array with dimensions
// dims along the 0-based dimension d. idx holds the 0-based linear indices
// of the vector's elements (the slice is reused); k numbers the vectors in
// column-major order of the reduced array. It polls for cancellation
// between vectors and returns the poll error. For an output
// with the same length along d the output indices equal idx; for an
// output of length 1 along d the output index is k.
func mathVectors(c *interp.Call, dims []int, d int, fn func(k int, idx []int)) error {
	dd := append([]int(nil), dims...)
	for len(dd) <= d {
		dd = append(dd, 1)
	}
	n := dd[d]
	stride, outer := prodInts(dd[:d]...), prodInts(dd[d+1:]...)
	if n == 0 && mulInt(stride, outer) > 1<<20 {
		// Empty vectors: callers either produce nothing per vector or
		// have allocated one output per vector, which bounds the count.
		if err := allocN(mulInt(stride, outer), szByte); err != nil {
			return err
		}
	}
	idx := make([]int, n)
	tk := ticker{c: c}
	for o := 0; o < outer; o++ {
		for s := 0; s < stride; s++ {
			if err := tk.add(n + 1); err != nil {
				return err
			}
			base := o*stride*n + s
			for i := range idx {
				idx[i] = base + i*stride
			}
			fn(o*stride+s, idx)
		}
	}
	return nil
}

// mathWithDim returns a copy of dims (padded to hold dimension d) with
// dimension d set to m.
func mathWithDim(dims []int, d, m int) []int {
	dd := append([]int(nil), dims...)
	for len(dd) <= d {
		dd = append(dd, 1)
	}
	dd[d] = m
	return dd
}

// mathNumel is the product of dims.
func mathNumel(dims []int) int { return prodInts(dims...) }

// mathIsInt reports whether x is a finite integer value.
func mathIsInt(x float64) bool {
	return x == math.Trunc(x) && !math.IsInf(x, 0)
}

// mathToDouble converts logical, char and integer arrays to double (single
// and double are returned unchanged).
func mathToDouble(a *value.Array) *value.Array {
	if a.Class().IsFloat() {
		return a
	}
	if r, err := value.ToDouble(a); err == nil {
		if ra, ok := r.(*value.Array); ok {
			return ra
		}
	}
	return a
}

// mathSameDims reports whether two dimension vectors are equal.
func mathSameDims(a, b []int) bool {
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

// mathIsVec reports whether dims describes a 2-d array with one dimension
// equal to 1 (a vector or scalar, possibly empty).
func mathIsVec(dims []int) bool {
	return len(dims) == 2 && (dims[0] == 1 || dims[1] == 1)
}

// mathNumText formats x the way Octave prints a number inside an error
// message ("%d" for integers, shortest round-trip form otherwise).
func mathNumText(x float64) string {
	if x == math.Trunc(x) && math.Abs(x) < 1e15 {
		return strconv.FormatInt(int64(x), 10)
	}
	return strconv.FormatFloat(x, 'g', -1, 64)
}

// mathVecDim implements a VECDIM argument: the listed (1-based)
// dimensions of a are moved to the front and merged into one, so that a
// reduction along dimension 1 covers all of them. outDims is the size the
// reduced result must be reshaped to (the reduced dimensions become 1).
func mathVecDim(c *interp.Call, a *value.Array, vec []float64) (r *value.Array, outDims []int, err error) {
	nd := len(a.Dims())
	seen := map[int]bool{}
	for _, x := range vec {
		if x < 1 || x != math.Trunc(x) || x > 1<<20 {
			return nil, nil, c.Errorf("VECDIM must contain valid dimensions")
		}
		if seen[int(x)] {
			return nil, nil, c.Errorf("VECDIM must contain unique dimensions")
		}
		seen[int(x)] = true
		nd = max(nd, int(x))
	}
	dims := append([]int(nil), a.Dims()...)
	for len(dims) < nd {
		dims = append(dims, 1)
	}
	// Permute: reduced dimensions first (in increasing order), the rest after.
	var front, back []int
	for d := 1; d <= nd; d++ {
		if seen[d] {
			front = append(front, d)
		} else {
			back = append(back, d)
		}
	}
	perm := append(append([]int(nil), front...), back...)
	pv, err := value.Permute(a, perm)
	if err != nil {
		return nil, nil, mathWrap(c, err)
	}
	// New shape: merged length first, then every original dimension with
	// the reduced ones set to 1, so the result has the documented size.
	merged := 1
	for _, d := range front {
		merged *= dims[d-1]
	}
	shape := []int{merged}
	for d := 1; d <= nd; d++ {
		if seen[d] {
			shape = append(shape, 1)
		} else {
			shape = append(shape, dims[d-1])
		}
	}
	rv, err := value.Reshape(pv, shape...)
	if err != nil {
		return nil, nil, mathWrap(c, err)
	}
	outDims = shape[1:]
	for len(outDims) < 2 {
		outDims = append(outDims, 1)
	}
	return rv.(*value.Array), outDims, nil
}
