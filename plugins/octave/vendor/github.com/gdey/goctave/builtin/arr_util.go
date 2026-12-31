package builtin

import (
	"cmp"
	"math"
	"math/cmplx"
	"slices"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// This file holds the helpers shared by the array family (arr_*.go):
// class-preserving gathering of elements, dimension arithmetic, ordering
// keys for sorting and set operations, and option parsing.

func init() { addFamily(registerArr) }

func registerArr(in *interp.Interp) {
	registerArrConstruct(in)
	registerArrShape(in)
	registerArrSearch(in)
	registerArrSortSet(in)
	registerArrInterp(in)
	in.MarkNonRetaining("size_equal", "nnz", "issparse", "issorted")
}

// arrGather returns a value of v's kind and class with dimensions dims
// whose k-th element (column-major) is element pos[k] (0-based linear) of
// v. It works for arrays of every class, cells and struct arrays.
func arrGather(v value.Value, pos []int, dims []int) (value.Value, error) {
	p1 := make([]int, len(pos))
	for i, p := range pos {
		p1[i] = p + 1
	}
	flat := value.Flatten(v)
	r, err := value.Index(flat, []value.Idx{value.IdxInts(p1...)})
	if err != nil {
		return nil, err
	}
	return value.Reshape(r, dims...)
}

// arrZeroOf returns the scalar used to pad a value of v's kind: zero of
// the array's class, or a 1x1 cell holding [].
func arrZeroOf(v value.Value) (value.Value, error) {
	switch x := v.(type) {
	case *value.Array:
		return value.Zeros(x.Class(), 1, 1), nil
	case *value.Cell:
		return value.NewCell(1, 1), nil
	}
	return nil, &value.Error{Msg: "wrong type argument '" + value.TypeName(v) + "'"}
}

// arrGatherFill is arrGather where a negative position selects fill (a
// scalar of v's kind; nil means the zero of v's class).
func arrGatherFill(v value.Value, pos []int, dims []int, fill value.Value) (value.Value, error) {
	hasFill := false
	for _, p := range pos {
		if p < 0 {
			hasFill = true
			break
		}
	}
	if !hasFill {
		return arrGather(v, pos, dims)
	}
	if fill == nil {
		z, err := arrZeroOf(v)
		if err != nil {
			return nil, err
		}
		fill = z
	}
	n := v.Numel()
	ext, err := value.VertCat(value.Flatten(v), fill)
	if err != nil {
		return nil, err
	}
	if a, ok := v.(*value.Array); ok && ext.Class() != a.Class() {
		// Concatenation promoted (e.g. logical with a double pad value).
		if ext, err = value.Convert(ext, arrPadClass(a, fill)); err != nil {
			return nil, err
		}
	}
	p := make([]int, len(pos))
	for i, q := range pos {
		if q < 0 {
			q = n
		}
		p[i] = q
	}
	return arrGather(ext, p, dims)
}

// arrPadClass is the class of an array padded with fill: the array's own
// class unless it is logical or char padded with a value that is not 0/1
// representable, in which case concatenation rules decide.
func arrPadClass(a *value.Array, fill value.Value) value.Class {
	f, ok := fill.(*value.Array)
	if !ok {
		return a.Class()
	}
	if a.Class() == value.Logical && f.Class() != value.Logical {
		if x := f.Float(0); x != 0 && x != 1 {
			return f.Class()
		}
	}
	return a.Class()
}

// arrPadDims returns dims extended with ones to at least n entries (a
// copy).
func arrPadDims(dims []int, n int) []int {
	out := append([]int(nil), dims...)
	for len(out) < n {
		out = append(out, 1)
	}
	return out
}

// arrNumel is the product of dims; overflowed (negative) when it does not
// fit in an int, which allocN rejects.
func arrNumel(dims []int) int { return prodInts(dims...) }

// arrFibers describes the vectors of an array with dimensions dims along
// the 0-based dimension k: element i of fiber (outer o, inner s) is at
// linear position o*stride*n + s + i*stride.
type arrFibers struct{ stride, n, outer int }

func arrFibersOf(dims []int, k int) arrFibers {
	d := arrPadDims(dims, k+1)
	f := arrFibers{stride: 1, n: d[k], outer: 1}
	f.stride = prodInts(d[:k]...)
	f.outer = prodInts(d[k+1:]...)
	return f
}

// count is the number of fibers (overflowed when it does not fit).
func (f arrFibers) count() int { return mulInt(f.stride, f.outer) }

// each calls fn with the base position of every fiber, polling for
// cancellation between fibers. Callers must have checked that count() is
// not overflowed (allocating the result with allocN does that).
func (f arrFibers) each(poll func() error, fn func(base int)) error {
	for o := 0; o < f.outer; o++ {
		for s := 0; s < f.stride; s++ {
			if err := poll(); err != nil {
				return err
			}
			fn(o*f.stride*f.n + s)
		}
	}
	return nil
}

// arrDimArg reads argument i as a 1-based dimension and returns it
// 0-based.
func arrDimArg(c *interp.Call, i int) (int, error) {
	a, ok := c.Arg(i).(*value.Array)
	if !ok || a.Numel() != 1 || a.IsComplex() {
		return 0, c.Errorf("DIM must be a valid dimension")
	}
	x := a.Float(0)
	if x != math.Trunc(x) || x < 1 || x > 1<<20 {
		return 0, c.Errorf("DIM must be a valid dimension")
	}
	return int(x) - 1, nil
}

// arrDefaultDim is the 0-based first non-singleton dimension.
func arrDefaultDim(dims []int) int { return value.DefaultDim(dims) - 1 }

// arrArray returns argument i as an array, or a "wrong type argument"
// style error.
func arrArray(c *interp.Call, i int) (*value.Array, error) {
	a, ok := c.Arg(i).(*value.Array)
	if !ok {
		if c.Arg(i) == nil {
			return nil, c.InvalidCall()
		}
		return nil, c.Errorf("wrong type argument '%s'", value.TypeName(c.Arg(i)))
	}
	return a, nil
}

// arrRealFloats returns argument i as real float64 data.
func arrRealFloats(c *interp.Call, i int, what string) (*value.Array, []float64, error) {
	a, ok := c.Arg(i).(*value.Array)
	if !ok || a.IsComplex() {
		return nil, nil, c.Errorf("%s must be a real numeric array", what)
	}
	return a, a.Float64s(), nil
}

// arrIsCellStr reports whether v is a cell array of char rows.
func arrIsCellStr(v value.Value) bool {
	cl, ok := v.(*value.Cell)
	if !ok {
		return false
	}
	for i := 0; i < cl.Numel(); i++ {
		e := cl.Peek(i)
		if e == nil || e.Class() != value.Char {
			return false
		}
		if d := e.Dims(); e.Numel() != 0 && (len(d) != 2 || d[0] != 1) {
			return false
		}
	}
	return true
}

// arrOrder is a total preorder over the elements (or rows) of a value,
// used for sorting and set operations. cmp orders items ascending with
// NaN last; nan reports items that never compare equal to anything.
type arrOrder struct {
	n   int
	cmp func(i, j int) int
	nan func(i int) bool
	// poll is the cancellation check used while sorting.
	poll func() error
}

func arrCmpFloat(x, y float64) int {
	xn, yn := x != x, y != y
	switch {
	case xn && yn:
		return 0
	case xn:
		return 1
	case yn:
		return -1
	}
	return cmp.Compare(x, y)
}

func arrCmpComplex(x, y complex128) int {
	xn, yn := cmplx.IsNaN(x), cmplx.IsNaN(y)
	switch {
	case xn && yn:
		return 0
	case xn:
		return 1
	case yn:
		return -1
	}
	if c := cmp.Compare(cmplx.Abs(x), cmplx.Abs(y)); c != 0 {
		return c
	}
	return cmp.Compare(cmplx.Phase(x), cmplx.Phase(y))
}

// arrOrderOf builds the element ordering of v: numeric, logical and char
// arrays (complex by modulus then argument) and cell arrays of strings.
func arrOrderOf(c *interp.Call, v value.Value) (arrOrder, error) {
	o, err := arrOrderOf1(c, v)
	o.poll = c.Poll
	return o, err
}

func arrOrderOf1(c *interp.Call, v value.Value) (arrOrder, error) {
	switch x := v.(type) {
	case *value.Array:
		n := x.Numel()
		if x.IsComplex() {
			zs := x.Complex128s()
			return arrOrder{n: n, cmp: func(i, j int) int { return arrCmpComplex(zs[i], zs[j]) },
				nan: func(i int) bool { return cmplx.IsNaN(zs[i]) }}, nil
		}
		never := func(int) bool { return false }
		if d, ok := value.Data[int64](x); ok {
			return arrOrder{n: n, cmp: func(i, j int) int { return cmp.Compare(d[i], d[j]) }, nan: never}, nil
		}
		if d, ok := value.Data[uint64](x); ok {
			return arrOrder{n: n, cmp: func(i, j int) int { return cmp.Compare(d[i], d[j]) }, nan: never}, nil
		}
		xs := x.Float64s()
		return arrOrder{n: n, cmp: func(i, j int) int { return arrCmpFloat(xs[i], xs[j]) },
			nan: func(i int) bool { return xs[i] != xs[i] }}, nil
	case *value.Cell:
		if !arrIsCellStr(v) {
			return arrOrder{}, c.Errorf("only cell arrays of character strings may be sorted")
		}
		ss, err := value.CellStrings(v)
		if err != nil {
			return arrOrder{}, c.Errorf("only cell arrays of character strings may be sorted")
		}
		return arrOrder{n: len(ss), cmp: func(i, j int) int { return strings.Compare(ss[i], ss[j]) },
			nan: func(int) bool { return false }}, nil
	}
	return arrOrder{}, c.Errorf("invalid argument of type '%s'", value.TypeName(v))
}

// rows turns an element ordering of an m-row, n-column matrix into the
// lexicographic ordering of its rows.
func (o arrOrder) rows(m, n int) arrOrder {
	return arrOrder{
		n:    m,
		poll: o.poll,
		cmp: func(i, j int) int {
			for k := 0; k < n; k++ {
				if c := o.cmp(i+k*m, j+k*m); c != 0 {
					return c
				}
			}
			return 0
		},
		nan: func(i int) bool {
			for k := 0; k < n; k++ {
				if o.nan(i + k*m) {
					return true
				}
			}
			return false
		},
	}
}

// sorted returns the stable ascending permutation of 0..n-1.
func (o arrOrder) sorted() ([]int, error) {
	p := make([]int, o.n)
	for i := range p {
		p[i] = i
	}
	if err := sortPermPoll(p, o.cmp, o.poll); err != nil {
		return nil, err
	}
	return p, nil
}

// groups returns the items partitioned into classes of equal items, in
// ascending order; within a class the items are in increasing index
// order. NaN items form singleton classes.
func (o arrOrder) groups() ([][]int, error) {
	// One small slice per class: charge the bookkeeping, which is several
	// times the size of the data.
	if err := allocN(o.n, 64); err != nil {
		return nil, err
	}
	p, err := o.sorted()
	if err != nil {
		return nil, err
	}
	var out [][]int
	for k, i := range p {
		if k&4095 == 4095 {
			if err := o.poll(); err != nil {
				return nil, err
			}
		}
		if k > 0 && !o.nan(i) && o.cmp(p[k-1], i) == 0 {
			out[len(out)-1] = append(out[len(out)-1], i)
			continue
		}
		out = append(out, []int{i})
	}
	return out, nil
}

// arrIndexVec returns 0-based positions as a double vector of 1-based
// indices, a row when row is true and a column otherwise.
func arrIndexVec(pos []int, row bool) value.Value {
	xs := make([]float64, len(pos))
	for i, p := range pos {
		xs[i] = float64(p + 1)
	}
	if row {
		return value.Matrix(1, len(xs), xs)
	}
	return value.Matrix(len(xs), 1, xs)
}

// arrOptions splits trailing string options off args. Names are matched
// case-insensitively.
func arrOptions(args []value.Value) (rest []value.Value, opts []string) {
	rest = args
	for len(rest) > 0 && value.IsString(rest[len(rest)-1]) {
		s, err := value.StringValue(rest[len(rest)-1])
		if err != nil {
			break
		}
		opts = append(opts, strings.ToLower(s))
		rest = rest[:len(rest)-1]
	}
	slices.Reverse(opts)
	return rest, opts
}

// arrIsRowVec reports whether v is a 1xN value.
func arrIsRowVec(v value.Value) bool {
	d := v.Dims()
	return len(d) == 2 && d[0] == 1
}

// arrIsVector reports whether v is 1xN or Nx1.
func arrIsVector(v value.Value) bool {
	d := v.Dims()
	return len(d) == 2 && (d[0] == 1 || d[1] == 1)
}

// arrSameDims reports whether two dimension vectors are equal.
func arrSameDims(a, b []int) bool { return slices.Equal(a, b) }

// arrFromFloats builds an array of class cls (double or single result
// class of an arithmetic built-in) from float64 data.
func arrFromFloats(dims []int, xs []float64, cls value.Class) (value.Value, error) {
	out := value.New(append([]int(nil), dims...), xs)
	if cls == value.Single {
		return value.Convert(out, value.Single)
	}
	return out, nil
}
