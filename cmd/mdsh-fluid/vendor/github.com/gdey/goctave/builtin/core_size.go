package builtin

import (
	"math"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// registerCoreSize registers the size queries and array constructors.
func registerCoreSize(in *interp.Interp) {
	reg(in, biSize, "size")
	reg(in, biNumel, "numel")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		return one(num(float64(value.NDims(c.Args[0])))), nil
	}, "ndims")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		return one(num(float64(c.Args[0].Dims()[0]))), nil
	}, "rows")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		return one(num(float64(c.Args[0].Dims()[1]))), nil
	}, "columns")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		n := 0
		if c.Args[0].Numel() > 0 {
			for _, d := range c.Args[0].Dims() {
				n = max(n, d)
			}
		}
		return one(num(float64(n))), nil
	}, "length")
	pred(in, "isempty", func(v value.Value) bool { return v.IsEmpty() })
	pred(in, "isnull", func(v value.Value) bool { return v.IsEmpty() })

	reg(in, filler(0), "zeros")
	reg(in, filler(1), "ones")
	reg(in, biEye, "eye")
	reg(in, biCell, "cell")
	reg(in, logicalFiller(true), "true")
	reg(in, logicalFiller(false), "false")

	reg(in, constant(math.Pi), "pi")
	reg(in, constant(math.E), "e")
	reg(in, constant(math.Inf(1)), "Inf", "inf")
	reg(in, constant(math.NaN()), "NaN", "nan")
	reg(in, constant(naValue), "NA")
	reg(in, biEps, "eps")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if len(c.Args) == 0 {
			return one(value.Complex(0, 1)), nil
		}
		dims, err := c.Dims(0)
		if err != nil {
			return nil, err
		}
		n := arrNumel(dims)
		if err := allocN(arrNumel(dims), szComplex); err != nil {
			return nil, err
		}
		data := make([]complex128, n)
		for k := range data {
			data[k] = complex(0, 1)
		}
		return one(value.ComplexMatrix(dims, data)), nil
	}, "i", "j", "I", "J")
	reg(in, floatLimit(math.MaxFloat64, math.MaxFloat32), "realmax")
	reg(in, floatLimit(2.2250738585072014e-308, 1.1754943508222875e-38), "realmin")
	reg(in, floatLimit(9007199254740992, 16777216), "flintmax")
	reg(in, intLimit(true), "intmax")
	reg(in, intLimit(false), "intmin")

	in.MarkNonRetaining("size", "numel", "ndims", "rows", "columns", "length", "isempty", "isnull",
		"size_equal")
}

func biSize(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	dims := c.Args[0].Dims()
	dimAt := func(k int) float64 { // 1-based
		if k <= len(dims) {
			return float64(dims[k-1])
		}
		return 1
	}
	if len(c.Args) >= 2 {
		var ks []float64
		for i := 1; i < len(c.Args); i++ {
			xs, err := c.Floats(i)
			if err != nil {
				return nil, err
			}
			ks = append(ks, xs...)
		}
		out := make([]float64, len(ks))
		for i, k := range ks {
			if k != math.Trunc(k) {
				return nil, interp.Errorf("", "conversion of %v to octave_idx_type value failed", k)
			}
			if k < 1 {
				return nil, c.Errorf("requested dimension DIM (= %v) out of range", k)
			}
			out[i] = dimAt(int(k))
		}
		if c.Nargout > 1 {
			if c.Nargout > len(out) {
				return nil, c.Errorf("nargout > number of requested dimensions")
			}
			res := make([]value.Value, len(out))
			for i, x := range out {
				res[i] = num(x)
			}
			return res, nil
		}
		return one(value.Row(out...)), nil
	}
	if c.Nargout <= 1 {
		out := make([]float64, len(dims))
		for i, d := range dims {
			out[i] = float64(d)
		}
		return one(value.Row(out...)), nil
	}
	res := make([]value.Value, c.Nargout)
	for i := 0; i < c.Nargout; i++ {
		if i == c.Nargout-1 {
			p := 1.0
			for k := i + 1; k <= max(len(dims), i+1); k++ {
				p *= dimAt(k)
			}
			res[i] = num(p)
		} else {
			res[i] = num(dimAt(i + 1))
		}
	}
	return res, nil
}

func biNumel(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	if len(c.Args) == 1 {
		return one(num(float64(c.Args[0].Numel()))), nil
	}
	// numel(x, idx...) is the number of elements x(idx...) would have.
	dims := c.Args[0].Dims()
	n := 1
	nidx := len(c.Args) - 1
	for k, a := range c.Args[1:] {
		ext := 1
		switch {
		case nidx == 1:
			ext = c.Args[0].Numel()
		case k < nidx-1:
			if k < len(dims) {
				ext = dims[k]
			}
		default:
			for j := k; j < len(dims); j++ {
				ext *= dims[j]
			}
		}
		if value.IsString(a) {
			if s, _ := value.StringValue(a); s == ":" {
				n *= ext
				continue
			}
		}
		// Only the number of subscripts counts; their values are not
		// checked (numel (x, 0) is 1).
		cnt := a.Numel()
		if arr, ok := a.(*value.Array); ok && arr.Class() == value.Logical {
			cnt = 0
			if bs, ok := value.Data[bool](arr); ok {
				for _, b := range bs {
					if b {
						cnt++
					}
				}
			}
		}
		n *= cnt
	}
	return one(num(float64(n))), nil
}

// filler implements zeros and ones.
func filler(x float64) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		args, cls, err := trailingLike(c, value.Double)
		if err != nil {
			return nil, err
		}
		dims, err := c.DimsOf(args)
		if err != nil {
			return nil, err
		}
		return one(value.Filled(cls, x, dims...)), nil
	}
}

// trailingLike strips a trailing class name or a "like", VAR pair.
func trailingLike(c *interp.Call, def value.Class) ([]value.Value, value.Class, error) {
	if n := len(c.Args); n >= 2 && value.IsString(c.Args[n-2]) {
		if s, _ := value.StringValue(c.Args[n-2]); s == "like" {
			if arr, ok := c.Args[n-1].(*value.Array); ok {
				return c.Args[:n-2], arr.Class(), nil
			}
			return nil, def, c.Errorf("invalid \"like\" argument")
		}
	}
	return c.TrailingClass(def)
}

func logicalFiller(b bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		args := c.Args
		if n := len(args); n >= 2 && value.IsString(args[n-2]) {
			if s, _ := value.StringValue(args[n-2]); s == "like" {
				if args[n-1].Class() != value.Logical {
					return nil, c.Errorf("input followed by \"like\" must be logical")
				}
				args = args[:n-2]
			}
		}
		dims, err := c.DimsOf(args)
		if err != nil {
			return nil, err
		}
		if b {
			return one(value.Ones(value.Logical, dims...)), nil
		}
		return one(value.Zeros(value.Logical, dims...)), nil
	}
}

func biEye(c *interp.Call) ([]value.Value, error) {
	args, cls, err := trailingLike(c, value.Double)
	if err != nil {
		return nil, err
	}
	dims, err := c.DimsOf(args)
	if err != nil {
		return nil, err
	}
	if len(dims) != 2 {
		return nil, c.InvalidCall()
	}
	r, cols := dims[0], dims[1]
	if err := allocN(mulInt(r, cols), szFloat); err != nil {
		return nil, err
	}
	data := make([]float64, r*cols)
	for k := 0; k < min(r, cols); k++ {
		data[k+k*r] = 1
	}
	v := value.Value(value.New([]int{r, cols}, data))
	if cls != value.Double {
		cv, err := value.Convert(v, cls)
		if err != nil {
			return nil, err
		}
		v = cv
	}
	if a, ok := v.(*value.Array); ok && (cls == value.Double || cls == value.Single) {
		value.MarkDiagMatrix(a) // eye(n) is a diagonal matrix to display
	}
	return one(v), nil
}

func oneErr(v value.Value, err error) ([]value.Value, error) {
	if err != nil {
		return nil, err
	}
	return one(v), nil
}

func biCell(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) > 1 {
		for _, a := range c.Args {
			arr, ok := a.(*value.Array)
			if !ok || arr.Numel() != 1 || arr.Class() == value.Char {
				return nil, c.Errorf("dimension must be a scalar integer")
			}
		}
	} else if len(c.Args) == 1 && value.IsString(c.Args[0]) {
		return nil, interp.Errorf("", "invalid conversion from string to real N-D array")
	} else if len(c.Args) == 1 {
		if cl, ok := c.Args[0].(*value.Cell); ok {
			return one(cl), nil // cell (C) is C
		}
	}
	dims, err := c.Dims(0)
	if err != nil {
		return nil, err
	}
	if len(c.Args) == 0 {
		dims = []int{0, 0}
	}
	return one(value.NewCell(dims...)), nil
}

// constant implements pi, e, Inf, NaN, ... with optional size and class
// arguments.
func constant(x float64) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if len(c.Args) == 0 {
			return one(num(x)), nil
		}
		args, cls, err := c.TrailingClass(value.Double, value.Double, value.Single)
		if err != nil {
			return nil, err
		}
		dims, err := c.DimsOf(args)
		if err != nil {
			return nil, err
		}
		return one(value.Filled(cls, x, dims...)), nil
	}
}

func biEps(c *interp.Call) ([]value.Value, error) {
	const eps32 = 1.1920928955078125e-07
	if len(c.Args) == 1 && !value.IsString(c.Args[0]) {
		a, ok := c.Args[0].(*value.Array)
		if ok && a.Class().IsFloat() {
			single := a.Class() == value.Single
			return oneErr(value.MapFloat(a, func(x float64) float64 {
				x = math.Abs(x)
				if math.IsNaN(x) || math.IsInf(x, 0) {
					return math.NaN()
				}
				if single {
					f := float32(x)
					return float64(math.Nextafter32(f, float32(math.Inf(1))) - f)
				}
				return math.Nextafter(x, math.Inf(1)) - x
			}))
		}
	}
	if len(c.Args) == 0 {
		return one(num(linalgEps)), nil
	}
	args, cls, err := c.TrailingClass(value.Double, value.Double, value.Single)
	if err != nil {
		return nil, err
	}
	dims, err := c.DimsOf(args)
	if err != nil {
		return nil, err
	}
	x := linalgEps
	if cls == value.Single {
		x = eps32
	}
	return one(value.Filled(cls, x, dims...)), nil
}

const linalgEps = 2.220446049250313e-16

func floatLimit(dbl, sgl float64) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if len(c.Args) == 0 {
			return one(num(dbl)), nil
		}
		if c.Name == "flintmax" && len(c.Args) > 0 && c.IsString(len(c.Args)-1) {
			if name, _ := c.String(len(c.Args) - 1); name != "double" && name != "single" {
				return nil, c.Errorf("not defined for class '%s'", name)
			}
		}
		args, cls, err := c.TrailingClass(value.Double, value.Double, value.Single)
		if err != nil {
			return nil, err
		}
		if len(args) == 1 && len(c.Args) == 1 {
			// realmax(x): class of x
			if a, ok := args[0].(*value.Array); ok && a.Class() == value.Single {
				return one(value.ScalarOf(value.Single, sgl)), nil
			}
		}
		dims, err := c.DimsOf(args)
		if err != nil {
			return nil, err
		}
		x := dbl
		if cls == value.Single {
			x = sgl
		}
		return one(value.Filled(cls, x, dims...)), nil
	}
}

func intLimit(hi bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(0, 1); err != nil {
			return nil, err
		}
		cls := value.Int32
		if len(c.Args) == 1 {
			if c.IsString(0) {
				name, _ := c.String(0)
				k, ok := value.ClassByName(name)
				if !ok || !k.IsInteger() {
					return nil, c.Errorf("not defined for '%s' objects", name)
				}
				cls = k
			} else if c.Args[0].Class().IsInteger() {
				cls = c.Args[0].Class()
			} else {
				return nil, c.Errorf("argument must be a string or integer variable")
			}
		}
		lo, up := value.IntRange(cls)
		x := lo
		if hi {
			x = up
		}
		// Saturating conversion yields the exact extreme even for the
		// 64-bit classes, whose limits are not representable as doubles.
		return one(value.ScalarOf(cls, x)), nil
	}
}

// naValue is Octave's NA ("missing value"): a NaN with the payload 1954
// in its low word, as in R. isna tells it apart from an ordinary NaN.
var naValue = math.Float64frombits(0x7FF00000000007A2)

// isNA reports whether x is the NA value.
func isNA(x float64) bool {
	b := math.Float64bits(x)
	return x != x && uint32(b) == 1954
}
