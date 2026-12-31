package builtin

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// registerCsValidate registers assert and validateattributes.
func registerCsValidate(in *interp.Interp) {
	reg(in, csAssert, "assert")
	reg(in, csValidateattributes, "validateattributes")
	in.MarkNonRetaining("assert", "validateattributes")
}

// ----- assert -----

// csAssertRow is one line of the table of an assert failure.
type csAssertRow struct {
	loc, observed, expected, reason string
}

// csAssertArgs is how the failing call is quoted: the source text of the
// arguments joined by commas when the interpreter knows it, and Octave's
// fallback (the parameter names of assert.m) otherwise, e.g. for a call
// made through a function handle.
func csAssertArgs(c *interp.Call, fallback string) string {
	parts := make([]string, len(c.Args))
	for i := range parts {
		if parts[i] = c.ArgText(i); parts[i] == "" {
			return fallback
		}
	}
	return strings.Join(parts, ",")
}

// csCenter centres s in a column of the given width (the extra blank
// goes to the right).
func csCenter(s string, width int) string {
	left := max((width-len(s))/2, 0)
	right := max(width-left-len(s), 0)
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}

// csAssertMessage renders the failure table for the call quoted as args.
func csAssertMessage(args string, rows []csAssertRow) string {
	var sb strings.Builder
	sb.WriteString("ASSERT errors for:  assert (" + args + ")\n\n")
	sb.WriteString("  Location  |  Observed  |  Expected  |  Reason")
	for _, r := range rows {
		sb.WriteString("\n")
		sb.WriteString(csCenter(r.loc, 12))
		sb.WriteString(" ")
		sb.WriteString(csCenter(r.observed, 12))
		sb.WriteString(" ")
		sb.WriteString(csCenter(r.expected, 12))
		sb.WriteString("   ")
		sb.WriteString(r.reason)
	}
	return sb.String()
}

func csDimsTag(prefix string, v value.Value) string {
	return prefix + "(" + value.DimsString(v.Dims()) + ")"
}

// csLoc formats the subscripts of element i (0-based) of an array.
func csLoc(dims []int, i int) string {
	if csNumel(dims) == 1 {
		return "()"
	}
	if len(dims) == 2 && (dims[0] == 1 || dims[1] == 1) {
		return fmt.Sprintf("(%d)", i+1)
	}
	parts := make([]string, len(dims))
	for k, d := range dims {
		parts[k] = fmt.Sprint(i%d + 1)
		i /= d
	}
	return "(" + strings.Join(parts, ",") + ")"
}

func csG(x float64) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "Inf"
	case math.IsInf(x, -1):
		return "-Inf"
	}
	return fmt.Sprintf("%.5g", x)
}

func csGC(z complex128, isComplex bool) string {
	if !isComplex {
		return csG(real(z))
	}
	im := csG(imag(z))
	if !strings.HasPrefix(im, "-") {
		im = "+" + im
	}
	return csG(real(z)) + im + "i"
}

// csAssertInner is how Octave quotes the recursive call assert makes for
// the elements of a cell array.
const csAssertInner = "cond {i},expected {i},tol"

// csAssertCompare returns the mismatches between observed and expected.
// inner is set when they were found inside a cell: Octave then reports the
// recursive call (csAssertInner) for the first differing element.
func csAssertCompare(obs, exp value.Value, tol float64) (rows []csAssertRow, inner bool) {
	add := func(loc, o, e, reason string) ([]csAssertRow, bool) {
		return append(rows, csAssertRow{loc, o, e, reason}), false
	}
	switch e := exp.(type) {
	case *value.Cell:
		o, ok := obs.(*value.Cell)
		if !ok {
			return add("()", "O", "E", "Expected cell, but observed "+obs.Class().String())
		}
		if !csSameDims(o.Dims(), e.Dims()) {
			return add("()", csDimsTag("O", o), csDimsTag("E", e), "Dimensions don't match")
		}
		for i := 0; i < e.Numel(); i++ {
			if sub, _ := csAssertCompare(o.Peek(i), e.Peek(i), tol); len(sub) > 0 {
				return sub, true
			}
		}
		return rows, false
	case *value.Struct:
		o, ok := obs.(*value.Struct)
		if !ok {
			return add("()", "O", "E", "Expected struct, but observed "+obs.Class().String())
		}
		if !csSameDims(o.Dims(), e.Dims()) || o.NumFields() != e.NumFields() {
			return add("()", csDimsTag("O", o), csDimsTag("E", e), "Structure sizes don't match")
		}
		for _, f := range e.Fields() {
			if !o.Has(f) {
				return add("()", "O", "E", "Structure fieldname mismatch")
			}
			for i := 0; i < e.Numel(); i++ {
				if sub, _ := csAssertCompare(o.Peek(i, f), e.Peek(i, f), tol); len(sub) > 0 {
					return add("()", "O", "E", "Structure configuration error")
				}
			}
		}
		return rows, false
	case *value.FuncHandle:
		if o, ok := obs.(*value.FuncHandle); !ok || o.String() != e.String() {
			return add("()", "O", "E", "Function handles don't match")
		}
		return rows, false
	}
	e := exp.(*value.Array)
	o, ok := obs.(*value.Array)
	if e.Class() == value.Char {
		if !ok || o.Class() != value.Char {
			what := "number"
			if !ok {
				what = obs.Class().String()
			}
			return add("[]", "O", "E", "Expected string, but observed "+what)
		}
		if !value.Equal(o, e) {
			os, oerr := value.StringValue(o)
			es, eerr := value.StringValue(e)
			if oerr != nil || eerr != nil {
				os, es = "O", "E"
			} else {
				os, es = "'"+os+"'", "'"+es+"'"
			}
			return add("[]", os, es, "Strings don't match")
		}
		return rows, false
	}
	if !ok {
		return add("()", "O", "E", "Class "+obs.Class().String()+" != "+e.Class().String())
	}
	if !csSameDims(o.Dims(), e.Dims()) {
		return add(".", csDimsTag("O", o), csDimsTag("E", e), "Dimensions don't match")
	}
	if tol == 0 && o.Class() != e.Class() {
		return add("()", "O", "E", "Class "+o.Class().String()+" != "+e.Class().String())
	}
	cplx := o.IsComplex() || e.IsComplex()
	ov, ev := o.Complex128s(), e.Complex128s()
	dims := e.Dims()
	nan := func(z complex128) bool { return math.IsNaN(real(z)) || math.IsNaN(imag(z)) }
	inf := func(z complex128) bool { return math.IsInf(real(z), 0) || math.IsInf(imag(z), 0) }
	for i := range ev {
		x, y := ov[i], ev[i]
		loc := csLoc(dims, i)
		xs, ys := csGC(x, cplx), csGC(y, cplx)
		switch {
		case nan(x) || nan(y):
			if nan(x) != nan(y) {
				rows = append(rows, csAssertRow{loc, xs, ys, "'NaN' mismatch"})
			}
			continue
		case inf(x) || inf(y):
			if x != y {
				rows = append(rows, csAssertRow{loc, xs, ys, "'Inf' mismatch"})
			}
			continue
		}
		d := x - y
		err := math.Hypot(real(d), imag(d))
		kind, limit := "Abs", math.Abs(tol)
		if tol < 0 {
			kind = "Rel"
			if mag := math.Hypot(real(y), imag(y)); mag != 0 {
				err /= mag
			}
		}
		if err > limit {
			rows = append(rows, csAssertRow{loc, xs, ys, fmt.Sprintf("%s err %s exceeds tol %s by %s",
				kind, csG(err), csG(limit), fmt.Sprintf("%.1g", err-limit))})
		}
	}
	return rows, false
}

func csAssert(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	cond := c.Args[0]
	if len(c.Args) == 1 || (cond.Class() == value.Logical && value.IsString(c.Args[1])) {
		ok := false
		if a, isArr := cond.(*value.Array); isArr && a.Class() != value.Char && a.Numel() > 0 {
			ok = true
			if a.IsComplex() {
				for _, z := range a.Complex128s() {
					ok = ok && z != 0
				}
			} else {
				for _, x := range a.Float64s() {
					ok = ok && x != 0
				}
			}
		}
		if ok {
			return none(), nil
		}
		failed := "assert (" + csAssertArgs(c, "cond") + ") failed"
		if len(c.Args) == 1 {
			return nil, interp.NewError("", failed)
		}
		_, err := c.Interp.CallByName(c.Interp.Context(), "error", c.Args[1:], 0)
		if err == nil {
			err = interp.NewError("", failed)
		}
		return nil, err
	}
	if len(c.Args) > 3 {
		return nil, c.InvalidCall()
	}
	tol := 0.0
	if len(c.Args) == 3 {
		t, err := value.ScalarFloat(c.Args[2])
		if err != nil {
			return nil, c.Errorf("TOL must be a real scalar")
		}
		tol = t
	}
	if rows, inner := csAssertCompare(cond, c.Args[1], tol); len(rows) > 0 {
		args := csAssertInner
		if !inner {
			args = csAssertArgs(c, "cond,expected,tol")
		}
		return nil, interp.NewError("", csAssertMessage(args, rows))
	}
	return none(), nil
}

// ----- validateattributes -----

// csClassMatch reports whether v is of the named class, with the class
// groups "numeric", "float" and "integer" accepted like isa does.
func csClassMatch(v value.Value, name string) bool {
	cls := v.Class()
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

// csAttrState carries what the attribute checks of validateattributes
// need to know about the value.
type csAttrState struct {
	v     value.Value
	dims  []int
	xs    []float64 // real parts; nil for non-arrays
	isArr bool
	cplx  bool
}

func (s *csAttrState) all(f func(x float64) bool) bool {
	if !s.isArr {
		return false
	}
	for _, x := range s.xs {
		if !f(x) {
			return false
		}
	}
	return true
}

func (s *csAttrState) monotone(ok func(a, b float64) bool) bool {
	if !s.isArr || s.cplx {
		return false
	}
	for i := 1; i < len(s.xs); i++ {
		if math.IsNaN(s.xs[i]) || math.IsNaN(s.xs[i-1]) || !ok(s.xs[i-1], s.xs[i]) {
			return false
		}
	}
	return true
}

func csValidateattributes(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 6); err != nil {
		return nil, err
	}
	v := c.Args[0]
	classes, ok := c.Args[1].(*value.Cell)
	var classNames []string
	if ok {
		var err error
		if classNames, err = value.CellStrings(classes); err != nil {
			ok = false
		}
	}
	if !ok {
		return nil, c.Errorf("CLASSES must be a cellstr")
	}
	attrs, ok := c.Args[2].(*value.Cell)
	if !ok {
		return nil, c.Errorf("ATTRIBUTES must be a cell array")
	}
	funcName, varName := "", "input"
	rest := c.Args[3:]
	// validateattributes (A, CLASSES, ATTRS, ARG_IDX) is also accepted.
	if len(rest) > 0 && value.IsString(rest[0]) {
		name, _ := value.StringValue(rest[0])
		funcName = name + ": "
		rest = rest[1:]
		if len(rest) > 0 && value.IsString(rest[0]) {
			varName, _ = value.StringValue(rest[0])
			rest = rest[1:]
		}
	}
	if len(rest) > 0 {
		k, err := value.ScalarInt(rest[0])
		if err != nil || k < 1 || len(rest) > 1 {
			return nil, c.Errorf("ARG_IDX must be a positive integer")
		}
		varName = fmt.Sprintf("%s (argument #%d)", varName, k)
	}
	fail := func(id, format string, args ...any) ([]value.Value, error) {
		return nil, interp.Errorf("Octave:"+id, "%s%s must be %s", funcName, varName, fmt.Sprintf(format, args...))
	}

	if len(classNames) > 0 {
		match := false
		for _, name := range classNames {
			match = match || csClassMatch(v, name)
		}
		if !match {
			// The message lists the accepted classes sorted, with the
			// groups "numeric" and "float" spelled out.
			var list []string
			seen := map[string]bool{}
			for _, name := range classNames {
				group := []string{name}
				switch name {
				case "numeric":
					group = []string{"double", "int16", "int32", "int64", "int8", "single", "uint16", "uint32", "uint64", "uint8"}
				case "float":
					group = []string{"double", "single"}
				}
				for _, g := range group {
					if !seen[g] {
						seen[g] = true
						list = append(list, g)
					}
				}
			}
			sort.Strings(list)
			return nil, interp.Errorf("Octave:invalid-type", "%s%s must be of class:\n\n  %s\n\nbut was of class %s",
				funcName, varName, strings.Join(list, " "), v.Class())
		}
	}

	st := &csAttrState{v: v, dims: v.Dims()}
	if a, isArr := v.(*value.Array); isArr {
		st.isArr, st.cplx = true, a.IsComplex()
		if st.cplx {
			zs := a.Complex128s()
			st.xs = make([]float64, len(zs))
			for i, z := range zs {
				st.xs[i] = real(z)
			}
		} else {
			st.xs = a.Float64s()
		}
	}
	dims := st.dims
	n := attrs.Numel()
	next := func(i *int, name string) (value.Value, error) {
		*i++
		if *i >= n {
			return nil, c.Errorf("attribute %s requires a value", name)
		}
		return attrs.Peek(*i), nil
	}
	scalarArg := func(i *int, name string) (float64, error) {
		a, err := next(i, name)
		if err != nil {
			return 0, err
		}
		x, err := value.ScalarFloat(a)
		if err != nil {
			return 0, c.Errorf("attribute %s requires a numeric scalar value", name)
		}
		return x, nil
	}
	for i := 0; i < n; i++ {
		av := attrs.Peek(i)
		if !value.IsString(av) {
			return nil, c.Errorf("ATTRIBUTES must be strings optionally followed by values")
		}
		orig, _ := value.StringValue(av)
		name := strings.ToLower(orig)
		good := true
		switch name {
		case "2d":
			good = len(dims) == 2
		case "3d":
			good = len(dims) <= 3
		case "column":
			good = len(dims) == 2 && dims[1] == 1
		case "row":
			good = len(dims) == 2 && dims[0] == 1
		case "vector":
			good = len(dims) == 2 && (dims[0] == 1 || dims[1] == 1)
		case "scalar":
			good = csNumel(dims) == 1
		case "square":
			good = len(dims) == 2 && dims[0] == dims[1]
		case "nonempty":
			good = csNumel(dims) != 0
		case "nonsparse":
		case "binary":
			good = st.all(func(x float64) bool { return x == 0 || x == 1 }) && !st.cplx
		case "even":
			good = st.all(func(x float64) bool { return math.Mod(x, 2) == 0 }) && !st.cplx
		case "odd":
			good = st.all(func(x float64) bool { return math.Abs(math.Mod(x, 2)) == 1 }) && !st.cplx
		case "integer":
			good = st.all(func(x float64) bool { return x == math.Trunc(x) && !math.IsInf(x, 0) }) && !st.cplx
		case "real":
			good = st.isArr && !st.cplx
		case "finite":
			good = st.all(func(x float64) bool { return !math.IsInf(x, 0) && !math.IsNaN(x) })
		case "nonnan":
			good = st.all(func(x float64) bool { return !math.IsNaN(x) })
		case "nonnegative":
			good = st.all(func(x float64) bool { return x >= 0 }) && !st.cplx
		case "nonzero":
			good = st.all(func(x float64) bool { return x != 0 })
		case "positive":
			good = st.all(func(x float64) bool { return x > 0 }) && !st.cplx
		case "decreasing":
			good = st.monotone(func(a, b float64) bool { return b < a })
		case "increasing":
			good = st.monotone(func(a, b float64) bool { return b > a })
		case "nondecreasing":
			good = st.monotone(func(a, b float64) bool { return b >= a })
		case "nonincreasing":
			good = st.monotone(func(a, b float64) bool { return b <= a })
		case "size":
			a, err := next(&i, name)
			if err != nil {
				return nil, err
			}
			want, err := value.AsFloat64s(a)
			if err != nil {
				return nil, c.Errorf("attribute size requires a numeric vector value")
			}
			match := len(want) == len(dims)
			parts := make([]string, len(want))
			for k, w := range want {
				if math.IsNaN(w) {
					parts[k] = "N"
					continue
				}
				parts[k] = fmt.Sprint(int(w))
				if match && int(w) != dims[k] {
					match = false
				}
			}
			if !match {
				return fail("incorrect-size", "of size %s but was %s", strings.Join(parts, "x"), value.DimsString(dims))
			}
		case "numel":
			x, err := scalarArg(&i, name)
			if err != nil {
				return nil, err
			}
			if float64(csNumel(dims)) != x {
				return nil, interp.Errorf("Octave:incorrect-numel", "%s%s must have %d elements", funcName, varName, int(x))
			}
		case "ncols":
			x, err := scalarArg(&i, name)
			if err != nil {
				return nil, err
			}
			if float64(dims[1]) != x {
				return nil, interp.Errorf("Octave:incorrect-numcols", "%s%s must have %d columns", funcName, varName, int(x))
			}
		case "nrows":
			x, err := scalarArg(&i, name)
			if err != nil {
				return nil, err
			}
			if float64(dims[0]) != x {
				return nil, interp.Errorf("Octave:incorrect-numrows", "%s%s must have %d rows", funcName, varName, int(x))
			}
		case "ndims":
			x, err := scalarArg(&i, name)
			if err != nil {
				return nil, err
			}
			if float64(len(dims)) != x {
				return nil, interp.Errorf("Octave:incorrect-numdims", "%s%s must have %d dimensions", funcName, varName, int(x))
			}
		case ">", ">=", "<", "<=":
			x, err := scalarArg(&i, name)
			if err != nil {
				return nil, err
			}
			var cmp func(y float64) bool
			var words string
			switch name {
			case ">":
				cmp, words = func(y float64) bool { return y > x }, "greater than"
			case ">=":
				cmp, words = func(y float64) bool { return y >= x }, "greater than or equal to"
			case "<":
				cmp, words = func(y float64) bool { return y < x }, "less than"
			default:
				cmp, words = func(y float64) bool { return y <= x }, "less than or equal to"
			}
			if !st.all(cmp) {
				return fail("expected-"+strings.ReplaceAll(words, " ", "-"), "%s %f", words, x)
			}
		default:
			return nil, c.Errorf("unknown ATTRIBUTE %s", orig)
		}
		if !good {
			return fail("expected-"+name, "%s", name)
		}
	}
	return none(), nil
}
