package builtin

import (
	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// registerCsCell registers cellfun, arrayfun, structfun and the cell
// conversion functions.
func registerCsCell(in *interp.Interp) {
	reg(in, csCellfun, "cellfun")
	reg(in, csArrayfun, "arrayfun")
	reg(in, csStructfun, "structfun")
	reg(in, csCell2mat, "cell2mat")
	reg(in, csNum2cell, "num2cell")
	reg(in, csMat2cell, "mat2cell")
	reg(in, csCell2struct, "cell2struct")
	reg(in, csStruct2cell, "struct2cell")
}

// csLegacyCellfun implements the name-string fast paths of cellfun
// ("isempty", "length", "size", "isclass", ...). handled is false when
// name is not one of them.
func csLegacyCellfun(c *interp.Call, name string, args []value.Value) (out []value.Value, handled bool, err error) {
	var logical func(v value.Value) bool
	var number func(v value.Value) float64
	switch name {
	case "isempty":
		logical = func(v value.Value) bool { return v.IsEmpty() }
	case "islogical", "isbool":
		logical = func(v value.Value) bool { return v.Class() == value.Logical }
	case "isnumeric":
		logical = value.IsNumeric
	case "isreal":
		logical = value.IsReal
	case "length":
		number = func(v value.Value) float64 {
			if v.IsEmpty() {
				return 0
			}
			m := 0
			for _, d := range v.Dims() {
				m = max(m, d)
			}
			return float64(m)
		}
	case "ndims":
		number = func(v value.Value) float64 { return float64(len(v.Dims())) }
	case "numel", "prodofsize":
		number = func(v value.Value) float64 { return float64(v.Numel()) }
	case "size":
		if len(args) != 2 {
			return nil, true, c.Errorf("accelerated function 'size' must be called with exactly two arguments")
		}
		k, kerr := value.ScalarInt(args[1])
		if kerr != nil || k < 1 {
			return nil, true, c.Errorf("K must be a positive integer")
		}
		number = func(v value.Value) float64 {
			if d := v.Dims(); k <= len(d) {
				return float64(d[k-1])
			}
			return 1
		}
		args = args[:1]
	case "isclass":
		if len(args) != 2 {
			return nil, true, c.Errorf("accelerated function 'isclass' must be called with exactly two arguments")
		}
		cls, serr := value.StringValue(args[1])
		if serr != nil {
			return nil, true, c.Errorf("CLASS must be a string")
		}
		logical = func(v value.Value) bool { return v.Class().String() == cls }
		args = args[:1]
	default:
		return nil, false, nil
	}
	if len(args) != 1 {
		// More than one cell: not a legacy form, use the general path.
		return nil, false, nil
	}
	cell, ok := args[0].(*value.Cell)
	if !ok {
		return nil, true, c.Errorf("C must be a cell array")
	}
	n := cell.Numel()
	if logical != nil {
		data := make([]bool, n)
		for i := range data {
			data[i] = logical(cell.Peek(i))
		}
		return one(value.New(csCopyDims(cell.Dims()), data)), true, nil
	}
	data := make([]float64, n)
	for i := range data {
		data[i] = number(cell.Peek(i))
	}
	return one(value.New(csCopyDims(cell.Dims()), data)), true, nil
}

func csCellfun(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	fn := c.Args[0]
	if !csIsFunc(fn) {
		return nil, c.Errorf("argument NAME must be a string or function handle")
	}
	if value.IsString(fn) {
		name, _ := value.StringValue(fn)
		out, handled, err := csLegacyCellfun(c, name, c.Args[1:])
		if handled || err != nil {
			return out, err
		}
		if !c.Interp.Exists(name) {
			return nil, c.Errorf("invalid function NAME: %s", name)
		}
	}
	args, opts, err := csMapOptions(c, c.Args[1:])
	if err != nil {
		return nil, err
	}
	cells := make([]*value.Cell, len(args))
	shapes := make([][]int, len(args))
	for i, a := range args {
		cell, ok := a.(*value.Cell)
		if !ok {
			if i > 0 {
				return nil, c.Errorf("arguments must be cells")
			}
			return nil, c.Errorf("C must be a cell array")
		}
		cells[i] = cell
		shapes[i] = cell.Dims()
	}
	dims, err := csCommonDims(c, shapes)
	if err != nil {
		return nil, err
	}
	cols, err := csMap(c, fn, csNumel(dims), opts, func(i int) ([]value.Value, error) {
		call := make([]value.Value, len(cells))
		for k, cell := range cells {
			if cell.Numel() == 1 {
				call[k] = cell.At(0)
			} else {
				call[k] = cell.At(i)
			}
		}
		return call, nil
	})
	if err != nil {
		return nil, err
	}
	return csMapResults(c, cols, dims, opts)
}

// csCommonDims returns the shape cellfun / arrayfun iterate over: every
// argument must have that shape or be a single element, which is then
// reused for each call.
func csCommonDims(c *interp.Call, shapes [][]int) ([]int, error) {
	if len(shapes) == 0 {
		return nil, c.InvalidCall()
	}
	dims := shapes[0]
	for _, d := range shapes {
		if csNumel(d) != 1 {
			dims = d
			break
		}
	}
	for _, d := range shapes {
		if csNumel(d) != 1 && !csSameDims(d, dims) {
			return nil, c.Errorf("dimensions mismatch")
		}
	}
	return dims, nil
}

func csArrayfun(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	fn := c.Args[0]
	if !csIsFunc(fn) {
		return nil, c.Errorf("argument NAME must be a string or function handle")
	}
	args, opts, err := csMapOptions(c, c.Args[1:])
	if err != nil {
		return nil, err
	}
	getters := make([]func(int) (value.Value, error), len(args))
	shapes := make([][]int, len(args))
	for i, a := range args {
		getters[i] = csElemGetter(a)
		shapes[i] = a.Dims()
	}
	dims, err := csCommonDims(c, shapes)
	if err != nil {
		return nil, err
	}
	cols, err := csMap(c, fn, csNumel(dims), opts, func(i int) ([]value.Value, error) {
		call := make([]value.Value, len(getters))
		for k, g := range getters {
			if args[k].Numel() == 1 {
				i = 0
			}
			v, err := g(i)
			if err != nil {
				return nil, err
			}
			call[k] = v
		}
		return call, nil
	})
	if err != nil {
		return nil, err
	}
	return csMapResults(c, cols, dims, opts)
}

// csStructfun is cellfun over struct2cell (S): one call per field (and
// per element of a struct array); non-uniform results come back as a
// struct with the same fields.
func csStructfun(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	fn := c.Args[0]
	if !csIsFunc(fn) {
		return nil, c.Errorf("FUNC must be a string or function handle")
	}
	args, opts, err := csMapOptions(c, c.Args[1:])
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, c.InvalidCall()
	}
	s, ok := args[0].(*value.Struct)
	if !ok {
		return nil, interp.Errorf("", "struct2cell: argument S must be a structure")
	}
	fields := s.Fields()
	nf := len(fields)
	ns := s.Numel()
	dims := csStruct2cellDims(s)
	cols, err := csMap(c, fn, nf*ns, opts, func(i int) ([]value.Value, error) {
		v, _ := s.GetAt(i/max(nf, 1), fields[i%max(nf, 1)])
		return []value.Value{v}, nil
	})
	if err != nil {
		return nil, err
	}
	if cols == nil {
		return none(), nil
	}
	out := make([]value.Value, len(cols))
	for k, col := range cols {
		if opts.uniform {
			v, err := csUniform(c, col, dims)
			if err != nil {
				return nil, err
			}
			out[k] = v
			continue
		}
		if ns == 1 {
			r := value.NewStruct()
			for i, f := range fields {
				r.Set(f, col[i])
			}
			out[k] = r
			continue
		}
		r := value.NewStructArray(csCopyDims(s.Dims()), fields...)
		for i, v := range col {
			r.SetAt(i/nf, fields[i%nf], v)
		}
		out[k] = r
	}
	return out, nil
}

// csStruct2cellDims is the shape of struct2cell (s): the fields along
// the first dimension, then the struct's own dimensions.
func csStruct2cellDims(s *value.Struct) []int {
	nf := len(s.Fields())
	if s.Numel() == 1 {
		return []int{nf, 1}
	}
	return append([]int{nf}, s.Dims()...)
}

// csStrictCat concatenates vals along dimension dim (0 or 1) the way
// cat does: 0x0 values are skipped and all others must agree in the
// other dimensions (char rows are not padded).
func csStrictCat(dim int, vals []value.Value) (value.Value, error) {
	var ref []int
	kept := make([]value.Value, 0, len(vals))
	for _, v := range vals {
		d := v.Dims()
		if len(d) == 2 && d[0] == 0 && d[1] == 0 {
			continue
		}
		if ref == nil {
			ref = d
		} else {
			if len(d) != len(ref) {
				return nil, interp.Errorf("", "cat: dimension mismatch")
			}
			for k := range d {
				if k != dim && d[k] != ref[k] {
					return nil, interp.Errorf("", "cat: dimension mismatch")
				}
			}
		}
		kept = append(kept, v)
	}
	if len(kept) == 0 {
		return vals[0], nil
	}
	if dim == 0 {
		return value.VertCat(kept...)
	}
	return value.HorzCat(kept...)
}

// csCatGrid concatenates a rows x cols grid of blocks (column-major
// elems): each row horizontally and then the rows vertically, or, when the
// blocks do not line up that way, each column vertically first.
func csCatGrid(rows, cols int, elems []value.Value) (value.Value, error) {
	rowVals := make([]value.Value, rows)
	var err error
	for i := 0; i < rows && err == nil; i++ {
		line := make([]value.Value, cols)
		for j := range line {
			line[j] = elems[i+j*rows]
		}
		rowVals[i], err = csStrictCat(1, line)
	}
	if err == nil {
		var v value.Value
		if v, err = csStrictCat(0, rowVals); err == nil {
			return v, nil
		}
	}
	colVals := make([]value.Value, cols)
	for j := 0; j < cols; j++ {
		v, cerr := csStrictCat(0, elems[j*rows:(j+1)*rows])
		if cerr != nil {
			return nil, err
		}
		colVals[j] = v
	}
	v, cerr := csStrictCat(1, colVals)
	if cerr != nil {
		return nil, err
	}
	return v, nil
}

func csCell2mat(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	cell, ok := c.Args[0].(*value.Cell)
	if !ok {
		return nil, c.Errorf("C must be a cell array")
	}
	n := cell.Numel()
	if n == 0 {
		return one(value.Zeros(value.Double, cell.Dims()...)), nil
	}
	// The elements must be all cells, all structs, all char, or all
	// numeric / logical.
	kind := func(v value.Value) int {
		switch t := v.(type) {
		case *value.Cell:
			return 1
		case *value.Struct:
			return 2
		case *value.Array:
			if t.Class() == value.Char {
				return 4
			}
			return 3
		}
		return 0
	}
	first := kind(cell.Peek(0))
	for i := 0; i < n; i++ {
		if k := kind(cell.Peek(i)); k == 0 || k != first {
			return nil, c.Errorf("wrong type elements or mixed cells, structs, and matrices")
		}
	}
	if n == 1 {
		return one(cell.At(0)), nil
	}
	dims := cell.Dims()
	if len(dims) > 2 {
		return nil, c.Errorf("N-dimensional cell arrays are not implemented")
	}
	v, err := csCatGrid(dims[0], dims[1], cell.Elems())
	if err != nil {
		return nil, err
	}
	return one(v), nil
}

func csNum2cell(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	a := c.Args[0]
	dims := a.Dims()
	if len(c.Args) == 1 {
		n := a.Numel()
		get := csElemGetter(a)
		// One boxed scalar per element: far more than the data itself.
		if err := allocN(n, 96); err != nil {
			return nil, err
		}
		elems := make([]value.Value, n)
		tk := ticker{c: c}
		for i := range elems {
			if err := tk.tick(); err != nil {
				return nil, err
			}
			v, err := get(i)
			if err != nil {
				return nil, err
			}
			elems[i] = v
		}
		return one(value.CellFrom(csCopyDims(dims), elems)), nil
	}
	ds, err := value.AsInts(c.Args[1])
	if err != nil {
		return nil, c.Errorf("DIMS must be a vector of positive integers")
	}
	collapse := make([]bool, len(dims))
	for _, d := range ds {
		if d < 1 {
			return nil, c.Errorf("DIMS must be a vector of positive integers")
		}
		if d <= len(dims) {
			collapse[d-1] = true
		}
	}
	outDims := csCopyDims(dims)
	for k := range outDims {
		if collapse[k] {
			outDims[k] = 1
		}
	}
	n := csNumel(outDims)
	if err := allocN(n, szValue); err != nil {
		return nil, err
	}
	elems := make([]value.Value, n)
	sub := make([]int, len(dims))
	idx := make([]value.Idx, len(dims))
	for i := 0; i < n; i++ {
		for k := range idx {
			if collapse[k] {
				idx[k] = value.Colon()
			} else {
				idx[k] = value.IdxInt(sub[k] + 1)
			}
		}
		v, err := value.Index(a, idx)
		if err != nil {
			return nil, err
		}
		elems[i] = v
		for k := range sub {
			if sub[k]++; sub[k] < outDims[k] {
				break
			}
			sub[k] = 0
		}
	}
	return one(value.CellFrom(outDims, elems)), nil
}

func csMat2cell(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	a := c.Args[0]
	dims := a.Dims()
	nd := max(len(dims), len(c.Args)-1)
	parts := make([][]int, nd)
	for k := 0; k < nd; k++ {
		size := 1
		if k < len(dims) {
			size = dims[k]
		}
		if k+1 >= len(c.Args) {
			parts[k] = []int{size}
			continue
		}
		p, err := value.AsInts(c.Args[k+1])
		if err != nil {
			return nil, c.Errorf("dimension vectors must be vectors of non-negative integers")
		}
		sum := 0
		for _, x := range p {
			if x < 0 {
				return nil, c.Errorf("dimension vectors must be vectors of non-negative integers")
			}
			sum += x
		}
		if sum != size {
			return nil, c.Errorf("dimension vectors for dimension %d don't add up (%d != %d)", k+1, sum, size)
		}
		parts[k] = p
	}
	outDims := make([]int, nd)
	for k, p := range parts {
		outDims[k] = len(p)
	}
	n := csNumel(outDims)
	if err := allocN(n, szValue); err != nil {
		return nil, err
	}
	elems := make([]value.Value, n)
	sub := make([]int, nd)
	start := make([]int, nd)
	idx := make([]value.Idx, nd)
	for i := 0; i < n; i++ {
		for k := range idx {
			idx[k] = value.IdxRange(start[k]+1, start[k]+parts[k][sub[k]])
		}
		v, err := value.Index(a, idx)
		if err != nil {
			return nil, err
		}
		elems[i] = v
		for k := range sub {
			start[k] += parts[k][sub[k]]
			if sub[k]++; sub[k] < outDims[k] {
				break
			}
			sub[k], start[k] = 0, 0
		}
	}
	return one(value.CellFrom(outDims, elems)), nil
}

func csCell2struct(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	cell, ok := c.Args[0].(*value.Cell)
	if !ok {
		return nil, c.Errorf("argument CELL must be of type cell array")
	}
	fields, ok := csNames(c.Args[1])
	if fa, isArr := c.Args[1].(*value.Array); isArr && len(fa.Dims()) == 2 && fa.Dims()[0] > 1 {
		ok = false
	}
	if !ok {
		return nil, c.Errorf("FIELDS must be a cell array of strings or a scalar string")
	}
	dim := 1
	if len(c.Args) == 3 {
		d, err := value.ScalarInt(c.Args[2])
		if err != nil || d < 1 {
			return nil, c.Errorf("DIM must be a valid dimension")
		}
		dim = d
	}
	dims := csCopyDims(cell.Dims())
	for len(dims) < dim {
		dims = append(dims, 1)
	}
	if dims[dim-1] != len(fields) {
		return nil, c.Errorf("number of FIELDS does not match dimension")
	}
	// Result shape: the cell's shape without dimension dim.
	rest := make([]int, 0, len(dims))
	for k, d := range dims {
		if k != dim-1 {
			rest = append(rest, d)
		}
	}
	if len(rest) == 1 {
		rest = append(rest, 1)
	}
	out := value.NewStructArray(rest, fields...)
	stride := 1
	for k := 0; k < dim-1; k++ {
		stride *= dims[k]
	}
	nf := len(fields)
	n := cell.Numel()
	for i := 0; i < n; i++ {
		f := (i / stride) % nf
		low := i % stride
		high := i / (stride * nf)
		out.SetAt(low+high*stride, fields[f], cell.At(i))
	}
	return one(out), nil
}

func csStruct2cell(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	s, ok := c.Args[0].(*value.Struct)
	if !ok {
		return nil, c.Errorf("argument S must be a structure")
	}
	fields := s.Fields()
	nf := len(fields)
	n := s.Numel()
	dims := csStruct2cellDims(s)
	if err := allocN(mulInt(nf, n), szValue); err != nil {
		return nil, err
	}
	elems := make([]value.Value, nf*n)
	for i := 0; i < n; i++ {
		for f, name := range fields {
			elems[f+i*nf], _ = s.GetAt(i, name)
		}
	}
	return one(value.CellFrom(dims, elems)), nil
}
