package builtin

import (
	"math"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// registerCoreTypes registers class queries, conversions and predicates.
func registerCoreTypes(in *interp.Interp) {
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if len(c.Args) == 0 {
			return nil, c.InvalidCall()
		}
		if len(c.Args) > 1 {
			// class (S, ID, ...) creates an object, which is only valid
			// inside a class constructor.
			if c.IsString(1) {
				id, _ := c.String(1)
				return nil, c.Errorf("'%s' is invalid as a class name in this context", id)
			}
			return nil, c.InvalidCall()
		}
		return one(str(c.Args[0].Class().String())), nil
	}, "class")
	reg(in, biIsa, "isa")

	for _, cls := range []value.Class{value.Double, value.Single, value.Int8, value.Int16, value.Int32,
		value.Int64, value.UInt8, value.UInt16, value.UInt32, value.UInt64} {
		cls := cls
		reg(in, func(c *interp.Call) ([]value.Value, error) {
			if err := c.NArgs(1, 1); err != nil {
				return nil, err
			}
			a, ok := c.Args[0].(*value.Array)
			if !ok || (a.IsComplex() && cls.IsInteger()) {
				return nil, interp.Errorf("", "invalid conversion from %s to %s", value.TypeName(c.Args[0]), cls)
			}
			return oneErr(value.Convert(c.Args[0], cls))
		}, cls.String())
	}
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		if _, ok := c.Args[0].(*value.Array); !ok {
			return nil, c.Errorf("wrong type argument '%s'", typeDesc(c.Args[0]))
		}
		return oneErr(value.ToLogical(c.Args[0]))
	}, "logical")
	reg(in, biChar, "char")
	reg(in, biCellstr, "cellstr")
	reg(in, mapPred(isNA, func(z complex128) bool { return isNA(real(z)) || isNA(imag(z)) }), "isna")

	pred(in, "isnumeric", value.IsNumeric)
	pred(in, "ischar", value.IsString)
	pred(in, "iscell", func(v value.Value) bool { return v.Class() == value.CellClass })
	pred(in, "isstruct", func(v value.Value) bool { return v.Class() == value.StructClass })
	pred(in, "islogical", func(v value.Value) bool { return v.Class() == value.Logical })
	pred(in, "isbool", func(v value.Value) bool { return v.Class() == value.Logical })
	pred(in, "isreal", value.IsReal)
	pred(in, "iscomplex", value.IsComplex)
	pred(in, "isfloat", func(v value.Value) bool { return v.Class().IsFloat() })
	pred(in, "isinteger", func(v value.Value) bool { return v.Class().IsInteger() })
	pred(in, "is_function_handle", func(v value.Value) bool { return v.Class() == value.FuncHandleClass })
	pred(in, "iscellstr", func(v value.Value) bool {
		c, ok := v.(*value.Cell)
		if !ok {
			return false
		}
		for i := 0; i < c.Numel(); i++ {
			if !value.IsString(c.Peek(i)) {
				return false
			}
		}
		return true
	})
	pred(in, "isscalar", value.IsScalar)
	// isvector: 2-D with one dimension of length 1 (1x0 and 0x1 included).
	pred(in, "isvector", func(v value.Value) bool {
		d := v.Dims()
		return len(d) == 2 && (d[0] == 1 || d[1] == 1)
	})
	pred(in, "isrow", value.IsRow)
	pred(in, "iscolumn", value.IsColumn)
	pred(in, "ismatrix", value.IsMatrix)
	pred(in, "issquare", value.IsSquare)
	reg(in, biIsfield, "isfield")
	reg(in, mapPred(math.IsNaN, func(z complex128) bool { return math.IsNaN(real(z)) || math.IsNaN(imag(z)) }), "isnan")
	reg(in, mapPred(func(x float64) bool { return math.IsInf(x, 0) },
		func(z complex128) bool { return math.IsInf(real(z), 0) || math.IsInf(imag(z), 0) }), "isinf")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(2, -1); err != nil {
			return nil, err
		}
		for _, a := range c.Args[1:] {
			if !value.Equal(c.Args[0], a) {
				return one(boolVal(false)), nil
			}
		}
		return one(boolVal(true)), nil
	}, "isequal")

	in.MarkNonRetaining("class", "isa", "isnumeric", "ischar", "iscell", "isstruct", "islogical",
		"isbool", "isreal", "iscomplex", "isfloat", "isinteger", "is_function_handle", "iscellstr",
		"isscalar", "isvector", "isrow", "iscolumn", "ismatrix", "issquare", "isfield", "isnan",
		"isinf", "isequal")
}

// typeDesc names a non-array value for "wrong type argument" errors.
func typeDesc(v value.Value) string { return value.TypeName(v) }

func biIsa(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	cls := c.Args[0].Class()
	test := func(name string) bool {
		switch name {
		case "numeric":
			return cls.IsNumeric()
		case "float":
			return cls.IsFloat()
		case "integer":
			return cls.IsInteger()
		}
		return cls.String() == name
	}
	if cell, ok := c.Args[1].(*value.Cell); ok {
		names, err := value.CellStrings(cell)
		if err != nil {
			return nil, c.Errorf("CLASSNAME must be a string or cell array of strings")
		}
		out := make([]bool, len(names))
		for i, n := range names {
			out[i] = test(n)
		}
		return one(value.New(cell.Dims(), out)), nil
	}
	name, err := c.String(1)
	if err != nil {
		return nil, c.Errorf("CLASSNAME must be a string or cell array of strings")
	}
	return one(boolVal(test(name))), nil
}

func biChar(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) == 0 {
		return one(value.NewChar([]int{0, 0}, nil)), nil
	}
	if len(c.Args) == 1 {
		if a, ok := c.Args[0].(*value.Array); ok {
			if a.Class() == value.Char {
				return one(a), nil
			}
			return oneErr(value.ToChar(charRangeCheck(c, a)))
		}
	}
	var rows []string
	for _, a := range c.Args {
		switch t := a.(type) {
		case *value.Cell:
			for i := 0; i < t.Numel(); i++ {
				r, err := charRowsOf(c, t.Peek(i))
				if err != nil {
					return nil, err
				}
				rows = append(rows, r...)
			}
		default:
			r, err := charRowsOf(c, a)
			if err != nil {
				return nil, err
			}
			rows = append(rows, r...)
		}
	}
	return one(value.CharMatrix(rows)), nil
}

// charRowsOf returns the rows a char() argument contributes; an empty
// string contributes one blank row.
func charRowsOf(c *interp.Call, v value.Value) ([]string, error) {
	a, ok := v.(*value.Array)
	if !ok {
		return nil, interp.Errorf("", "octave_base_value::convert_to_str_internal (): wrong type argument '%s'", value.TypeName(v))
	}
	if a.Class() != value.Char {
		a = charRangeCheck(c, a)
		cv, err := value.ToChar(a)
		if err != nil {
			return nil, err
		}
		a = cv.(*value.Array)
	}
	if a.Numel() == 0 {
		return []string{""}, nil
	}
	return value.CharRows(a)
}

func biIsfield(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	if cell, ok := c.Args[1].(*value.Cell); ok {
		out := make([]bool, cell.Numel())
		for i := range out {
			if e := cell.Peek(i); value.IsString(e) {
				name, _ := value.StringValue(e)
				out[i] = value.IsField(c.Args[0], name)
			}
		}
		return one(value.New(cell.Dims(), out)), nil
	}
	if !c.IsString(1) {
		return one(boolVal(false)), nil
	}
	name, _ := c.String(1)
	return one(boolVal(value.IsField(c.Args[0], name))), nil
}

func mapPred(fr func(float64) bool, fc func(complex128) bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		a, ok := c.Args[0].(*value.Array)
		if !ok {
			return nil, c.Errorf("wrong type argument '%s'", typeDesc(c.Args[0]))
		}
		if a.IsComplex() {
			zs := a.Complex128s()
			out := make([]bool, len(zs))
			for i, z := range zs {
				out[i] = fc(z)
			}
			return one(value.New(a.Dims(), out)), nil
		}
		return oneErr(value.MapBool(a, fr))
	}
}

// biCellstr implements cellstr: the rows of a char matrix become the
// elements of a column cell array with trailing whitespace removed; a
// cell array of strings is returned unchanged and ” gives {”}.
func biCellstr(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	switch a := c.Args[0].(type) {
	case *value.Cell:
		for i := 0; i < a.Numel(); i++ {
			if !value.IsString(a.Peek(i)) {
				return nil, c.Errorf("argument STRING must be a 2-D character array")
			}
		}
		return one(a), nil
	case *value.Array:
		if a.Class() != value.Char && a.Numel() == 0 {
			return one(value.CellFrom([]int{1, 1}, []value.Value{str("")})), nil
		}
		dims := a.Dims()
		if a.Class() != value.Char || len(dims) != 2 {
			break
		}
		rows, cols := dims[0], dims[1]
		if rows == 0 {
			return one(value.CellFrom([]int{1, 1}, []value.Value{str("")})), nil
		}
		raw, _ := value.Data[uint8](a)
		elems := make([]value.Value, rows)
		for i := 0; i < rows; i++ {
			row := make([]byte, cols)
			for j := 0; j < cols; j++ {
				row[j] = raw[j*rows+i]
			}
			elems[i] = str(strings.TrimRight(string(row), " \t\n\v\f\r\x00"))
		}
		return one(value.CellFrom([]int{rows, 1}, elems)), nil
	}
	return nil, c.Errorf("argument STRING must be a 2-D character array")
}

// charRangeCheck prepares a numeric array for conversion to char: values
// that do not round to 0..255 become \0, with Octave's warning.
func charRangeCheck(c *interp.Call, a *value.Array) *value.Array {
	if a.IsComplex() || a.Class() == value.Char {
		return a
	}
	xs, err := value.AsFloat64s(a)
	if err != nil {
		return a
	}
	bad := false
	for _, x := range xs {
		if r := math.Round(x); r < 0 || r > 255 || x != x {
			bad = true
			break
		}
	}
	if !bad {
		return a
	}
	c.Interp.Warn("", "range error for conversion to character value")
	ys := make([]float64, len(xs))
	for i, y := range xs {
		if q := math.Round(y); q >= 0 && q <= 255 {
			ys[i] = q
		}
	}
	return value.New(a.Dims(), ys)
}
