package interp

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/gdey/goctave/value"
)

// This file holds the argument helpers built-in functions use. They
// produce Octave-style error messages prefixed with the function name.

// Errorf returns an error whose message is prefixed with the name the
// built-in was called by: "NAME: ...".
func (c *Call) Errorf(format string, args ...any) *Error {
	return &Error{Message: c.Name + ": " + fmt.Sprintf(format, args...)}
}

// ErrorID is Errorf with an error identifier.
func (c *Call) ErrorID(id, format string, args ...any) *Error {
	return &Error{Identifier: id, Message: c.Name + ": " + fmt.Sprintf(format, args...)}
}

// InvalidCall returns Octave's usage error: "Invalid call to NAME",
// followed by the documented call forms when the interpreter knows them
// (see SetUsageLookup), as print_usage prints them.
func (c *Call) InvalidCall() *Error { return c.Interp.invalidCall(c.Name) }

// InvalidCallError is the bare usage error of the function called name:
// "Invalid call to NAME" with the identifier Octave:invalid-fun-call.
func InvalidCallError(name string) *Error {
	return &Error{Identifier: "Octave:invalid-fun-call", Message: "Invalid call to " + name}
}

// SetUsageLookup installs the function that returns the call forms
// print_usage shows for a built-in ("N = numel (A)", ...); InvalidCall
// appends them to its message. The lookup belongs to this interpreter
// only. nil removes it.
func (in *Interp) SetUsageLookup(f func(name string) []string) { in.usage = f }

func (in *Interp) invalidCall(name string) *Error {
	e := InvalidCallError(name)
	if in == nil || in.usage == nil {
		return e
	}
	if forms := in.usage(name); len(forms) > 0 {
		var b strings.Builder
		b.WriteString(e.Message)
		b.WriteString(".  Correct usage is:\n")
		for _, f := range forms {
			b.WriteString("\n -- ")
			b.WriteString(f)
		}
		e.Message = b.String()
	}
	return e
}

// NArgs checks the number of arguments: at least lo and at most hi
// (hi < 0 means no upper bound). The error is "Invalid call to NAME".
func (c *Call) NArgs(lo, hi int) error {
	if n := len(c.Args); n < lo || (hi >= 0 && n > hi) {
		return c.InvalidCall()
	}
	return nil
}

// NArgout is kept for built-ins that used to reject surplus outputs. A
// built-in asked for more outputs than it produces simply returns what it
// has; the caller then reports "element number N undefined in return
// list" at the first output left without a value, as Octave does.
func (c *Call) NArgout(hi int) error { return nil }

// ArgText returns the source text of argument i (0-based) in Octave's
// normalised form ("[1, 2, 3]" is "([1, 2, 3])", "f(x)" is "f (x)"), or ""
// when it is not known (the call did not come from source code, or a
// cs-list was expanded into the arguments). assert uses it for its
// "assert (cond) failed" messages.
func (c *Call) ArgText(i int) string {
	if i < 0 || i >= len(c.argExprs) || c.argExprs[i] == nil {
		return ""
	}
	return Unparse(c.argExprs[i])
}

// Arg returns argument i (0-based) or nil when it was not given.
func (c *Call) Arg(i int) value.Value {
	if i < 0 || i >= len(c.Args) {
		return nil
	}
	return c.Args[i]
}

// Float returns argument i as a real scalar.
func (c *Call) Float(i int) (float64, error) {
	v := c.Arg(i)
	if v == nil {
		return 0, c.InvalidCall()
	}
	a, ok := v.(*value.Array)
	if !ok || a.Numel() != 1 {
		return 0, c.Errorf("argument %d must be a real scalar", i+1)
	}
	return a.Float(0), nil
}

// Int returns argument i as an integer-valued real scalar.
func (c *Call) Int(i int) (int, error) {
	x, err := c.Float(i)
	if err != nil {
		return 0, err
	}
	if x != math.Trunc(x) || math.IsInf(x, 0) || math.IsNaN(x) {
		return 0, c.Errorf("argument %d must be an integer", i+1)
	}
	return int(x), nil
}

// Bool returns argument i as a truth value (nonzero scalar).
func (c *Call) Bool(i int) (bool, error) {
	x, err := c.Float(i)
	return x != 0, err
}

// String returns argument i as a string (a char row vector or ”).
func (c *Call) String(i int) (string, error) {
	v := c.Arg(i)
	if v == nil {
		return "", c.InvalidCall()
	}
	if !value.IsString(v) {
		return "", c.Errorf("argument %d must be a string", i+1)
	}
	s, err := value.StringValue(v)
	if err != nil {
		return "", c.Errorf("argument %d must be a string", i+1)
	}
	return s, nil
}

// IsString reports whether argument i exists and is a char array.
func (c *Call) IsString(i int) bool {
	v := c.Arg(i)
	return v != nil && value.IsString(v)
}

// Floats returns the elements of argument i (a real array) in
// column-major order. The slice must not be modified.
func (c *Call) Floats(i int) ([]float64, error) {
	v := c.Arg(i)
	if v == nil {
		return nil, c.InvalidCall()
	}
	xs, err := value.AsFloat64s(v)
	if err != nil {
		return nil, c.Errorf("argument %d must be a numeric array", i+1)
	}
	return xs, nil
}

// Dims interprets the arguments from index `from` to the end as a size
// specification, the way zeros, ones, cell, rand, ... do:
//
//	f()        -> 1x1
//	f(n)       -> n x n
//	f(r, c, ...) -> r x c x ...
//	f([r c ...]) -> r x c x ...
//
// Negative sizes are clamped to 0. Use TrailingClass first to strip an
// optional class name.
func (c *Call) Dims(from int) ([]int, error) {
	return c.DimsOf(c.Args[min(from, len(c.Args)):])
}

// DimsOf is Dims for an explicit argument slice.
func (c *Call) DimsOf(args []value.Value) ([]int, error) {
	toDim := func(x float64) (int, error) {
		if math.IsNaN(x) {
			return 0, &Error{Message: "conversion of nan to octave_idx_type value failed"}
		}
		if x != math.Trunc(x) {
			kind := "octave_idx_type"
			if c.Name == "eye" {
				kind = "int64_t"
			}
			return 0, &Error{Message: fmt.Sprintf("conversion of %s to %s value failed", strconv.FormatFloat(x, 'g', -1, 64), kind)}
		}
		if x < 0 {
			return 0, nil
		}
		if x > 1<<40 {
			return 0, outOfMemory()
		}
		return int(x), nil
	}
	switch len(args) {
	case 0:
		return []int{1, 1}, nil
	case 1:
		xs, err := value.AsFloat64s(args[0])
		if err != nil {
			return nil, c.Errorf("dimensions must be a scalar or array of integers")
		}
		if len(xs) == 1 {
			n, err := toDim(xs[0])
			return []int{n, n}, err
		}
		if len(xs) == 0 {
			return []int{0, 0}, nil
		}
		dims := make([]int, len(xs))
		for i, x := range xs {
			if dims[i], err = toDim(x); err != nil {
				return nil, err
			}
		}
		return checkTotal(c, dims)
	}
	dims := make([]int, len(args))
	for i, a := range args {
		arr, ok := a.(*value.Array)
		if !ok || arr.Numel() != 1 {
			return nil, c.Errorf("dimensions must be scalar integers")
		}
		var err error
		if dims[i], err = toDim(arr.Float(0)); err != nil {
			return nil, err
		}
	}
	return checkTotal(c, dims)
}

func checkTotal(c *Call, dims []int) ([]int, error) {
	total := 1.0
	for _, d := range dims {
		total *= float64(d)
	}
	if total > float64(value.MaxAllocBytes()) {
		return nil, outOfMemory()
	}
	return dims, nil
}

// TrailingClass strips an optional trailing class-name argument (as in
// zeros(2, 3, "int32")). It returns the remaining arguments, the class
// (def when absent) and an error when the name is not allowed. allowed
// lists the acceptable classes; nil accepts every numeric class.
func (c *Call) TrailingClass(def value.Class, allowed ...value.Class) (rest []value.Value, cls value.Class, err error) {
	rest, cls = c.Args, def
	n := len(rest)
	if n == 0 || !value.IsString(rest[n-1]) {
		return rest, cls, nil
	}
	name, _ := value.StringValue(rest[n-1])
	k, ok := value.ClassByName(name)
	if !ok || k == value.CellClass || k == value.StructClass || k == value.FuncHandleClass {
		// Not the name of a numeric, logical or char class at all.
		return nil, def, &Error{Message: "invalid data type specified"}
	}
	if len(allowed) == 0 {
		ok = k.IsNumeric() || k == value.Logical
	} else {
		ok = false
		for _, a := range allowed {
			if a == k {
				ok = true
			}
		}
	}
	if !ok {
		return nil, def, c.Errorf("invalid class name")
	}
	return rest[:n-1], k, nil
}
