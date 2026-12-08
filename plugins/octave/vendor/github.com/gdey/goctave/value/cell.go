package value

import "github.com/gdey/goctave/internal/watomic"

// Cell is an N-d cell array. Elements are never nil; unset elements hold the
// empty matrix [].
type Cell struct {
	dims   []int
	data   []Value
	shared watomic.Bool
}

// nullMatrix is the shared [] used to pad cells. It is permanently marked
// shared, so it is never mutated in place.
var nullMatrix = func() *Array {
	a := Empty()
	a.markShared()
	return a
}()

// NewCell returns a cell array of the given dimensions (interpreted like
// Zeros: none -> 1x1, one n -> n x n) with every element set to [].
func NewCell(dims ...int) *Cell {
	d := ctorDims(dims)
	data := mk[Value](numelOf(d))
	for i := range data {
		data[i] = nullMatrix
	}
	return &Cell{dims: d, data: data}
}

// CellFrom builds a cell array from column-major elements, taking ownership
// of the slice. nil elements become []; the slice is truncated or padded to
// prod(dims) elements. Elements that the caller also keeps elsewhere must be
// marked with Share.
func CellFrom(dims []int, elems []Value) *Cell {
	d := normDims(dims)
	n := numelOf(d)
	if len(elems) != n {
		e := mk[Value](n)
		copy(e, elems)
		elems = e
	}
	for i, e := range elems {
		if e == nil {
			elems[i] = nullMatrix
		}
	}
	return &Cell{dims: d, data: elems}
}

// CellRow returns a 1xN cell holding vals (the slice is copied).
func CellRow(vals ...Value) *Cell {
	return CellFrom([]int{1, len(vals)}, cpSlice(vals))
}

// CellOfStrings returns a 1xN cell of char rows.
func CellOfStrings(strs []string) *Cell {
	e := mk[Value](len(strs))
	for i, s := range strs {
		e[i] = Str(s)
	}
	return CellFrom([]int{1, len(strs)}, e)
}

// Class returns CellClass.
func (c *Cell) Class() Class { return CellClass }

// Dims returns the dimension vector; it must not be modified.
func (c *Cell) Dims() []int { return c.dims }

// Numel returns the number of elements.
func (c *Cell) Numel() int { return len(c.data) }

// IsEmpty reports whether the cell has no elements.
func (c *Cell) IsEmpty() bool { return len(c.data) == 0 }

func (c *Cell) markShared()    { c.shared.Store(true) }
func (c *Cell) isShared() bool { return c.shared.Load() }

// At returns element i (0-based, column-major), marking it shared. It
// returns nil when i is out of range.
func (c *Cell) At(i int) Value {
	if i < 0 || i >= len(c.data) {
		return nil
	}
	return Share(c.data[i])
}

// Peek returns element i without marking it shared. It is meant only for the
// nested in-place update recipe in the package documentation: the result
// must be handed straight back to CellAssignInPlace (or dropped).
func (c *Cell) Peek(i int) Value {
	if i < 0 || i >= len(c.data) {
		return nil
	}
	return c.data[i]
}

// Elems returns a copy of the element slice in column-major order; the
// elements are marked shared.
func (c *Cell) Elems() []Value {
	shareAll(c.data)
	return cpSlice(c.data)
}

// Set stores v at element i (0-based). It MUTATES the cell and is meant for
// building a fresh cell; out-of-range i is ignored. v must be Shared by the
// caller if it is kept elsewhere too.
func (c *Cell) Set(i int, v Value) {
	if i < 0 || i >= len(c.data) {
		return
	}
	if v == nil {
		v = nullMatrix
	}
	c.data[i] = v
}

func (c *Cell) cloneCell() *Cell {
	shareAll(c.data)
	return &Cell{dims: append([]int(nil), c.dims...), data: cpSlice(c.data)}
}

func indexedWith(v Value, br string) *Error {
	name := TypeName(v)
	if a, ok := v.(*Array); ok && IsScalar(a) && a.class == Double && !a.IsComplex() {
		name = "scalar"
	}
	return errf("'%s' undefined for arguments of type '%s'", br, name)
}

// CellIndex implements c{idx}: it returns the selected elements in
// column-major order (a comma-separated list for the interpreter). The
// elements are marked shared. Indexing a non-cell with {} is the error
// "'{' undefined for arguments of type '...'"; use matrix "matrix cannot be
// indexed with {" wording at the interpreter level if preferred.
func CellIndex(v Value, idx []Idx) (_ []Value, err error) {
	defer RecoverAlloc(&err)
	c, ok := v.(*Cell)
	if !ok {
		// UNVERIFIED: wording; Octave says e.g. "'{' undefined for arguments
		// of type 'double'" or "matrix cannot be indexed with {".
		return nil, indexedWith(v, "{")
	}
	if len(idx) == 0 {
		return c.Elems(), nil
	}
	pos, _, err := resolveIndex(c.dims, idx)
	if err != nil {
		return nil, err
	}
	out := gatherSlice(c.data, pos)
	shareAll(out)
	return out, nil
}

// CellAssign implements c{idx} = rhs, growing the cell as needed (new
// elements are []). v may be nil or an empty [] (the variable is undefined or
// empty), in which case a new cell is created. rhs is marked shared only if
// the caller does so; see the package documentation.
func CellAssign(v Value, idx []Idx, rhs Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	return cellAssign(v, idx, rhs, false)
}

// CellAssignInPlace is CellAssign that mutates v when v is an unshared cell.
// v must not be used afterwards.
func CellAssignInPlace(v Value, idx []Idx, rhs Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	return cellAssign(v, idx, rhs, true)
}

func cellAssign(v Value, idx []Idx, rhs Value, inPlace bool) (Value, error) {
	if rhs == nil {
		rhs = nullMatrix
	}
	var c *Cell
	switch x := v.(type) {
	case nil:
		c = &Cell{dims: []int{0, 0}}
	case *Cell:
		c = x
		if !inPlace || c.isShared() {
			c = c.cloneCell()
		}
	case *Array:
		if x.Numel() != 0 {
			// UNVERIFIED: wording.
			return nil, errf("matrix cannot be indexed with {")
		}
		c = &Cell{dims: append([]int(nil), x.dims...)}
	default:
		return nil, errf("%s cannot be indexed with {", TypeName(v))
	}
	if err := c.assignElems(idx, []int{1, 1}, []Value{rhs}); err != nil {
		return nil, err
	}
	return c, nil
}

// assignElems mutates c: c(idx) = elems, where elems has dimensions rdims.
func (c *Cell) assignElems(idx []Idx, rdims []int, elems []Value) error {
	nd, pos, all, err := planAssign(c.dims, idx, rdims)
	if err != nil {
		return err
	}
	if !dimsEqual(nd, c.dims) {
		c.data = resizeSlice(c.data, c.dims, nd, Value(nullMatrix))
		c.dims = nd
	}
	if all {
		if len(elems) == 1 {
			for i := range c.data {
				c.data[i] = elems[0]
			}
			if len(c.data) > 1 {
				Share(elems[0])
			}
		} else {
			copy(c.data, elems)
		}
		return nil
	}
	if len(elems) == 1 && len(pos) > 1 {
		Share(elems[0])
	}
	scatterSlice(c.data, pos, elems)
	return nil
}
