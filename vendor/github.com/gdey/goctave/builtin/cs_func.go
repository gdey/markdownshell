package builtin

import (
	"encoding/binary"
	"math"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// registerCsFunc registers the function-handle utilities and the other
// functional helpers of the family.
func registerCsFunc(in *interp.Interp) {
	reg(in, csFunctions, "functions")
	reg(in, csNthargout, "nthargout")
	reg(in, csBsxfun, "bsxfun")
	reg(in, csIsequaln, "isequaln")
	reg(in, csTypecast, "typecast")
	reg(in, csEvalin, "evalin")
	reg(in, csAssignin, "assignin")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(2, 2); err != nil {
			return nil, err
		}
		return one(boolVal(false)), nil
	}, "ismethod")
	// goctave has no classdef objects and no Java bridge.
	pred(in, "isobject", func(value.Value) bool { return false })
	pred(in, "isjava", func(value.Value) bool { return false })
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		return nil, interp.Errorf("Octave:not-implemented", "inputParser: classdef objects are not implemented")
	}, "inputParser")
	in.MarkNonRetaining("isequaln", "ismethod", "isobject", "isjava")
}

func csFunctions(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	fh, ok := c.Args[0].(*value.FuncHandle)
	if !ok {
		return nil, c.Errorf("FCN_HANDLE argument must be a valid function handle")
	}
	s := value.NewStruct()
	if fh.Name == "" {
		s.Set("function", str(fh.Text))
		s.Set("type", str("anonymous"))
	} else {
		s.Set("function", str(fh.Name))
		s.Set("type", str("simple"))
	}
	s.Set("file", str(""))
	return one(s), nil
}

func csNthargout(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	ns, err := value.AsInts(c.Args[0])
	if err != nil || len(ns) == 0 || value.IsString(c.Args[0]) {
		return nil, c.Errorf("N and NTOT must be positive integers")
	}
	ntot := 0
	for _, n := range ns {
		if n < 1 {
			return nil, c.Errorf("N and NTOT must be positive integers")
		}
		ntot = max(ntot, n)
	}
	rest := c.Args[1:]
	if len(rest) >= 2 && value.IsNumeric(rest[0]) && csIsFunc(rest[1]) {
		t, err := value.ScalarInt(rest[0])
		if err != nil || t < ntot {
			return nil, c.Errorf("NTOT must be a positive integer not less than N")
		}
		ntot = t
		rest = rest[1:]
	}
	if !csIsFunc(rest[0]) {
		return nil, c.Errorf("FCN must be a valid function handle or name")
	}
	out, err := c.Interp.CallFunction(c.Interp.Context(), rest[0], rest[1:], ntot)
	if err != nil {
		return nil, err
	}
	pick := func(n int) (value.Value, error) {
		if n > len(out) || out[n-1] == nil {
			return nil, c.Errorf("too many output arguments: %d", ntot)
		}
		return out[n-1], nil
	}
	if len(ns) == 1 {
		return oneErr(pick(ns[0]))
	}
	elems := make([]value.Value, len(ns))
	for i, n := range ns {
		if elems[i], err = pick(n); err != nil {
			return nil, err
		}
		value.Share(elems[i])
	}
	return one(value.CellFrom(csCopyDims(c.Args[0].Dims()), elems)), nil
}

// csBroadcasting names the built-in binary functions that broadcast their
// operands themselves, so that bsxfun can call them once.
var csBroadcasting = map[string]bool{
	"plus": true, "minus": true, "times": true, "rdivide": true, "ldivide": true,
	"power": true, "max": true, "min": true, "rem": true, "mod": true, "atan2": true,
	"hypot": true, "eq": true, "ne": true, "lt": true, "le": true, "gt": true,
	"ge": true, "and": true, "or": true, "xor": true,
}

// csExpand replicates the singleton dimensions of v to reach dims.
func csExpand(v value.Value, dims []int) (value.Value, error) {
	vd := v.Dims()
	idx := make([]value.Idx, len(dims))
	same := true
	for k, d := range dims {
		have := 1
		if k < len(vd) {
			have = vd[k]
		}
		if have == d {
			idx[k] = value.Colon()
			continue
		}
		same = false
		ones := make([]int, d)
		for i := range ones {
			ones[i] = 1
		}
		idx[k] = value.IdxInts(ones...)
	}
	if same {
		return v, nil
	}
	return value.Index(v, idx)
}

func csBsxfun(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 3); err != nil {
		return nil, err
	}
	fn, a, b := c.Args[0], c.Args[1], c.Args[2]
	if !csIsFunc(fn) {
		return nil, c.Errorf("F must be a string or function handle")
	}
	in := c.Interp
	name := ""
	switch f := fn.(type) {
	case *value.FuncHandle:
		if f.Impl == nil {
			name = f.Name
		}
	default:
		name, _ = value.StringValue(fn)
	}
	ad, bd := a.Dims(), b.Dims()
	nd := max(len(ad), len(bd))
	dims := make([]int, nd)
	for k := range dims {
		x, y := 1, 1
		if k < len(ad) {
			x = ad[k]
		}
		if k < len(bd) {
			y = bd[k]
		}
		switch {
		case x == y || y == 1:
			dims[k] = x
		case x == 1:
			dims[k] = y
		default:
			return nil, c.Errorf("dimensions of A and B must match")
		}
	}
	if !(csBroadcasting[name] && in.IsBuiltin(name) && !in.IsUserFunction(name)) {
		var err error
		if a, err = csExpand(a, dims); err != nil {
			return nil, err
		}
		if b, err = csExpand(b, dims); err != nil {
			return nil, err
		}
	}
	out, err := in.CallFunction(in.Context(), fn, []value.Value{a, b}, 1)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, c.Errorf("function returned no value")
	}
	return out[:1], nil
}

// csEqualN is isequal with NaN == NaN.
func csEqualN(c *interp.Call, a, b value.Value) (bool, error) {
	// An explicit work list instead of recursion: nesting depth is
	// controlled by the script and must not grow the Go stack.
	type pair struct{ a, b value.Value }
	stack := []pair{{a, b}}
	tk := ticker{c: c}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if err := tk.tick(); err != nil {
			return false, err
		}
		if p.a == p.b {
			// The same object: equal, NaNs included. This also keeps
			// values that share sub-trees from being walked once per path.
			continue
		}
		if !csSameDims(p.a.Dims(), p.b.Dims()) {
			return false, nil
		}
		switch x := p.a.(type) {
		case *value.Array:
			y, ok := p.b.(*value.Array)
			if !ok {
				return false, nil
			}
			if err := tk.add(x.Numel()); err != nil {
				return false, err
			}
			switch {
			case x.IsComplex() || y.IsComplex():
				xs, ys := x.Complex128s(), y.Complex128s()
				for i := range xs {
					if !csSameFloat(real(xs[i]), real(ys[i])) || !csSameFloat(imag(xs[i]), imag(ys[i])) {
						return false, nil
					}
				}
			case x.Class().IsFloat() && y.Class().IsFloat():
				xs, ys := x.Float64s(), y.Float64s()
				for i := range xs {
					if !csSameFloat(xs[i], ys[i]) {
						return false, nil
					}
				}
			default:
				if !value.Equal(p.a, p.b) {
					return false, nil
				}
			}
		case *value.Cell:
			y, ok := p.b.(*value.Cell)
			if !ok {
				return false, nil
			}
			for i := 0; i < x.Numel(); i++ {
				stack = append(stack, pair{x.Peek(i), y.Peek(i)})
			}
		case *value.Struct:
			y, ok := p.b.(*value.Struct)
			if !ok || x.NumFields() != y.NumFields() {
				return false, nil
			}
			for _, f := range x.Fields() {
				if !y.Has(f) {
					return false, nil
				}
				for i := 0; i < x.Numel(); i++ {
					stack = append(stack, pair{x.Peek(i, f), y.Peek(i, f)})
				}
			}
		default:
			if !value.Equal(p.a, p.b) {
				return false, nil
			}
		}
	}
	return true, nil
}

func csSameFloat(x, y float64) bool {
	return x == y || (math.IsNaN(x) && math.IsNaN(y))
}

func csIsequaln(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	for _, a := range c.Args[1:] {
		eq, err := csEqualN(c, c.Args[0], a)
		if err != nil {
			return nil, err
		}
		if !eq {
			return one(boolVal(false)), nil
		}
	}
	return one(boolVal(true)), nil
}

// csDecode reinterprets little-endian bytes as a slice of T.
func csDecode[T value.Elem](buf []byte, size int) ([]T, bool) {
	if len(buf)%size != 0 {
		return nil, false
	}
	out := make([]T, len(buf)/size)
	if _, err := binary.Decode(buf, binary.LittleEndian, out); err != nil {
		return nil, false
	}
	return out, true
}

func csTypecast(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.IsComplex() {
		return nil, c.Errorf("invalid input CLASS: %s", c.Args[0].Class())
	}
	if !value.IsVector(a) && a.Numel() != 0 {
		return nil, c.Errorf("X must be a vector")
	}
	name, err := c.String(1)
	if err != nil {
		return nil, c.Errorf("TYPE must be a string")
	}
	buf, err := binary.Append(nil, binary.LittleEndian, a.Raw())
	if err != nil {
		return nil, c.Errorf("invalid input CLASS: %s", a.Class())
	}
	shape := func(n int) []int {
		d := a.Dims()
		if len(d) == 2 && d[0] == 0 && d[1] == 0 {
			return []int{0, 0}
		}
		if d[0] == 1 && len(d) == 2 {
			return []int{1, n}
		}
		return []int{n, 1}
	}
	var out value.Value
	bad := false
	build := func(n int, mk func(dims []int) value.Value, ok bool) {
		if !ok {
			bad = true
			return
		}
		out = mk(shape(n))
	}
	switch name {
	case "double", "double complex":
		d, ok := csDecode[float64](buf, 8)
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, ok && name == "double")
	case "single":
		d, ok := csDecode[float32](buf, 4)
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, ok)
	case "int8":
		d, ok := csDecode[int8](buf, 1)
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, ok)
	case "uint8":
		d, ok := csDecode[uint8](buf, 1)
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, ok)
	case "int16":
		d, ok := csDecode[int16](buf, 2)
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, ok)
	case "uint16":
		d, ok := csDecode[uint16](buf, 2)
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, ok)
	case "int32":
		d, ok := csDecode[int32](buf, 4)
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, ok)
	case "uint32":
		d, ok := csDecode[uint32](buf, 4)
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, ok)
	case "int64":
		d, ok := csDecode[int64](buf, 8)
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, ok)
	case "uint64":
		d, ok := csDecode[uint64](buf, 8)
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, ok)
	case "char":
		build(len(buf), func(dims []int) value.Value { return value.NewChar(dims, append([]byte(nil), buf...)) }, true)
	case "logical":
		d := make([]bool, len(buf))
		for i, x := range buf {
			if x > 1 {
				return nil, c.Errorf("invalid logical value in X")
			}
			d[i] = x != 0
		}
		build(len(d), func(dims []int) value.Value { return value.New(dims, d) }, true)
	default:
		return nil, c.Errorf("cannot convert to %s class", name)
	}
	if bad {
		return nil, c.Errorf("incorrect number of input values to make output value")
	}
	return one(out), nil
}

// csContext validates the CONTEXT argument of evalin / assignin and
// returns the function that runs code in that workspace.
func csContext(c *interp.Call) (func(func() error) error, error) {
	ctx, err := c.String(0)
	switch {
	case err == nil && ctx == "base":
		return c.Interp.InBase, nil
	case err == nil && ctx == "caller":
		return c.Interp.InCaller, nil
	}
	return nil, c.Errorf("CONTEXT must be \"caller\" or \"base\"")
}

func csEvalin(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	run, err := csContext(c)
	if err != nil {
		return nil, err
	}
	var out []value.Value
	err = run(func() error {
		var e error
		out, e = c.Interp.CallByName(c.Interp.Context(), "eval", c.Args[1:], c.Nargout)
		return e
	})
	return out, err
}

func csAssignin(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 3); err != nil {
		return nil, err
	}
	run, err := csContext(c)
	if err != nil {
		return nil, err
	}
	name, err := c.String(1)
	if err != nil || !isIdent(name) {
		return nil, c.Errorf("invalid variable name in argument VARNAME")
	}
	return none(), run(func() error {
		c.Interp.SetVar(name, c.Args[2])
		return nil
	})
}
