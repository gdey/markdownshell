package builtin

import (
	"fmt"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// This file holds the helpers shared by the cell / struct / functional
// family (cs_*.go): option parsing and the mapping engine behind cellfun,
// arrayfun and structfun.

func init() { addFamily(registerCs) }

// registerCs registers the cell, struct and functional built-ins.
func registerCs(in *interp.Interp) {
	registerCsCell(in)
	registerCsStruct(in)
	registerCsFunc(in)
	registerCsValidate(in)
	applySignatures(in, csArity)
}

// csMapOpts are the trailing name/value options of cellfun and friends.
type csMapOpts struct {
	uniform bool
	handler value.Value // ErrorHandler or nil
}

// csIsFunc reports whether v can be called: a function handle or a name.
func csIsFunc(v value.Value) bool {
	if _, ok := v.(*value.FuncHandle); ok {
		return true
	}
	return value.IsString(v)
}

// csSameDims reports whether two dimension vectors are equal.
func csSameDims(a, b []int) bool {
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

// csCopyDims returns a private copy of dims.
func csCopyDims(dims []int) []int { return append([]int(nil), dims...) }

// csNumel is the number of elements of an array with the given size.
func csNumel(dims []int) int {
	return prodInts(dims...)
}

// csMapOptions strips trailing "UniformOutput"/"ErrorHandler" pairs from
// args (the arguments after the function). Option names are matched
// without regard to case and may be abbreviated. Like Octave, options are
// only looked for while the call has more than three arguments in total.
func csMapOptions(c *interp.Call, args []value.Value) ([]value.Value, csMapOpts, error) {
	opts := csMapOpts{uniform: true}
	for len(args) >= 3 && value.IsString(args[len(args)-2]) {
		name, err := value.StringValue(args[len(args)-2])
		if err != nil {
			break
		}
		val := args[len(args)-1]
		low := strings.ToLower(name)
		switch {
		case low != "" && strings.HasPrefix("uniformoutput", low):
			t, err := value.IsTrue(val)
			if err != nil {
				return nil, opts, c.Errorf("UniformOutput must be a logical value")
			}
			opts.uniform = t
		case low != "" && strings.HasPrefix("errorhandler", low):
			if !csIsFunc(val) {
				return nil, opts, c.Errorf("invalid function NAME: %s", "ErrorHandler")
			}
			opts.handler = val
		default:
			return nil, opts, c.Errorf("unrecognized parameter %s", name)
		}
		args = args[:len(args)-2]
	}
	return args, opts, nil
}

// csMap calls fn once per element. argsAt returns the arguments of call i
// (0-based); n is the number of calls and dims the shape of the results.
// It implements the output conventions shared by cellfun, arrayfun and
// structfun: nargout handling, UniformOutput collection and ErrorHandler.
// For non-uniform output it returns one []value.Value of length n per
// output (wrap decides how they are packaged).
func csMap(c *interp.Call, fn value.Value, n int, opts csMapOpts, argsAt func(i int) ([]value.Value, error)) (cols [][]value.Value, err error) {
	in := c.Interp
	nout := max(c.Nargout, 1)
	if err := allocN(mulInt(n, nout), szValue); err != nil {
		return nil, err
	}
	cols = make([][]value.Value, nout)
	for k := range cols {
		cols[k] = make([]value.Value, n)
	}
	noValue := false
	for i := 0; i < n; i++ {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		args, err := argsAt(i)
		if err != nil {
			return nil, err
		}
		out, err := in.CallFunction(in.Context(), fn, args, c.Nargout)
		if err != nil {
			ie := interp.AsError(err)
			if opts.handler == nil || !ie.Catchable() {
				return nil, err
			}
			es := value.NewStruct()
			es.Set("identifier", value.Str(ie.Identifier))
			es.Set("message", value.Str(ie.Message))
			es.Set("index", value.Scalar(float64(i+1)))
			hargs := append([]value.Value{es}, args...)
			out, err = in.CallFunction(in.Context(), opts.handler, hargs, c.Nargout)
			if err != nil {
				return nil, err
			}
		}
		if len(out) == 0 && c.Nargout == 0 {
			noValue = true
			continue
		}
		if len(out) < nout || noValue {
			return nil, c.Errorf("function returned fewer than nargout values")
		}
		for k := 0; k < nout; k++ {
			v := out[k]
			if v == nil {
				return nil, c.Errorf("function returned fewer than nargout values")
			}
			if opts.uniform {
				if v.Numel() != 1 {
					return nil, csMapErrorf(c, "all values must be scalars when UniformOutput = true")
				}
			}
			cols[k][i] = v
		}
	}
	if noValue {
		return nil, nil
	}
	return cols, nil
}

// csMapErrorf builds an error of the cellfun family. structfun is built on
// cellfun in Octave, so its collection errors carry cellfun's name.
func csMapErrorf(c *interp.Call, format string, args ...any) error {
	name, id := c.Name, ""
	switch name {
	case "structfun":
		name = "cellfun"
	case "arrayfun":
		id = "Octave:invalid-fun-call"
	}
	return interp.Errorf(id, "%s: %s", name, fmt.Sprintf(format, args...))
}

// csUniform packs scalar results into an array of the given shape. All
// values must have the class of the first one.
func csUniform(c *interp.Call, vals []value.Value, dims []int) (value.Value, error) {
	if len(vals) == 0 {
		return value.Zeros(value.Double, dims...), nil
	}
	cls := vals[0].Class()
	allReal := true
	for _, v := range vals {
		if v.Class() != cls {
			return nil, csMapErrorf(c, "all values should be of the same type when UniformOutput = true")
		}
		if a, ok := v.(*value.Array); !ok || a.IsComplex() {
			allReal = false
		}
	}
	if cls == value.Char && len(vals) > 1 && c.Name == "cellfun" {
		// Octave quirk (seen in its output): cellfun refuses to collect
		// more than one char result, arrayfun accepts them.
		return nil, csMapErrorf(c, "all values should be of the same type when UniformOutput = true")
	}
	switch {
	case cls == value.Double && allReal:
		data := make([]float64, len(vals))
		for i, v := range vals {
			data[i] = v.(*value.Array).Float(0)
		}
		return value.New(csCopyDims(dims), data), nil
	case cls == value.Logical:
		data := make([]bool, len(vals))
		for i, v := range vals {
			data[i] = v.(*value.Array).Float(0) != 0
		}
		return value.New(csCopyDims(dims), data), nil
	}
	row, err := value.HorzCat(vals...)
	if err != nil {
		return nil, err
	}
	return value.Reshape(row, dims...)
}

// csMapResults turns the columns produced by csMap into the result list
// of cellfun / arrayfun.
func csMapResults(c *interp.Call, cols [][]value.Value, dims []int, opts csMapOpts) ([]value.Value, error) {
	if cols == nil {
		return none(), nil
	}
	out := make([]value.Value, len(cols))
	for k, col := range cols {
		if !opts.uniform {
			out[k] = value.CellFrom(csCopyDims(dims), col)
			continue
		}
		v, err := csUniform(c, col, dims)
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

// csElemGetter returns a function giving element i (0-based) of v the way
// arrayfun passes it: a 1x1 array, 1x1 cell or 1x1 struct.
func csElemGetter(v value.Value) func(i int) (value.Value, error) {
	switch t := v.(type) {
	case *value.Array:
		if t.Class() == value.Double && !t.IsComplex() {
			return func(i int) (value.Value, error) { return value.Scalar(t.Float(i)), nil }
		}
		return func(i int) (value.Value, error) {
			return value.Index(t, []value.Idx{value.IdxInt(i + 1)})
		}
	case *value.Cell:
		return func(i int) (value.Value, error) {
			return value.CellFrom([]int{1, 1}, []value.Value{t.At(i)}), nil
		}
	case *value.Struct:
		return func(i int) (value.Value, error) { return t.Elem(i), nil }
	}
	return func(int) (value.Value, error) { return v, nil }
}

// csNames converts a string, a char matrix or a cell array of strings to
// a list of names; ok is false for anything else.
func csNames(v value.Value) (names []string, ok bool) {
	switch t := v.(type) {
	case *value.Cell:
		names, err := value.CellStrings(t)
		if err != nil {
			return nil, false
		}
		return names, true
	case *value.Array:
		if t.Class() != value.Char {
			return nil, false
		}
		if t.Numel() == 0 {
			return []string{""}, true
		}
		rows, err := value.CharRows(t)
		if err != nil {
			return nil, false
		}
		if len(rows) > 1 {
			for i := range rows {
				rows[i] = strings.TrimRight(rows[i], " ")
			}
		}
		return rows, true
	}
	return nil, false
}

// csCellCol returns an n x 1 cell array of strings.
func csCellCol(names []string) *value.Cell {
	elems := make([]value.Value, len(names))
	for i, s := range names {
		elems[i] = value.Str(s)
	}
	return value.CellFrom([]int{len(names), 1}, elems)
}
