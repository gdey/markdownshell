// Package builtin implements goctave's built-in function library and
// registers it with an interpreter.
//
// # Layout
//
// One file per family: core_*.go (this wave: sizes, constructors,
// conversions, predicates, printing, errors, eval, time, random numbers,
// operator function forms), and later math.go, array.go, string.go,
// cellstruct.go, linalg.go, plot.go, ... Each family file has an
// unexported registerXxx(in *interp.Interp) that RegisterAll calls.
// NAMES.md lists every implemented name by family; append to it when you
// add functions.
//
// # Writing a built-in
//
// A built-in is an interp.Builtin: func(c *interp.Call) ([]value.Value,
// error). The usual shape is
//
//	func registerMath(in *interp.Interp) {
//		reg(in, biHypot, "hypot")
//	}
//
//	func biHypot(c *interp.Call) ([]value.Value, error) {
//		if err := c.NArgs(2, 2); err != nil {
//			return nil, err // "Invalid call to hypot"
//		}
//		v, err := value.BroadcastFloat("hypot", c.Args[0], c.Args[1], math.Hypot)
//		return one(v), err
//	}
//
// Helpers (see interp/call.go for the methods on *interp.Call):
//
//   - c.NArgs(lo, hi) / c.NArgout(hi): argument count checks producing
//     "Invalid call to NAME" (hi < 0: unbounded).
//   - c.Arg(i), c.Float(i), c.Int(i), c.Bool(i), c.String(i), c.Floats(i),
//     c.IsString(i): typed argument getters with "NAME: ..." errors.
//   - c.Dims(from) / c.DimsOf(args): size arguments in every form
//     (zeros(2,3), zeros([2 3]), zeros(2), zeros()).
//   - c.TrailingClass(def, allowed...): optional trailing class name.
//   - c.Errorf(format, ...) / c.ErrorID(id, format, ...): errors prefixed
//     with "NAME: "; c.InvalidCall().
//   - one(v), none(), boolVal(b), num(x), str(s) in this package build
//     result lists.
//   - c.Interp.Stdout() is the writer to print to; c.Interp.Warn(id,
//     format, ...) prints a warning; c.Interp.CallFunction(c.Interp.
//     Context(), fn, args, nargout) calls back into the interpreter;
//     c.Interp.DisplayOptions(), Plots(), Rand() expose shared state.
//
// Rules: treat c.Args as immutable (never use the value.*InPlace functions
// on them); return errors, never panic; call value.Share on a value you
// return in two outputs or store in two places; honour c.Nargout (0 means
// "called as a statement": a function that only prints must return no
// values, otherwise the result is shown as ans).
package builtin

import (
	"sync"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

var hooksOnce sync.Once

// RegisterAll registers every built-in function with in and wires the
// linear-algebra kernels: value.Hooks (process-wide, set once) and the
// interpreter's operator hooks, which add Octave's singular-matrix warning.
func RegisterAll(in *interp.Interp) {
	hooksOnce.Do(wireValueHooks)
	wireInterpHooks(in)
	registerCoreSize(in)
	registerCoreTypes(in)
	registerCoreIO(in)
	registerCoreEval(in)
	registerCoreSystem(in)
	registerCoreOps(in)
	registerExtra(in)
	applyUsage(in)
}

// extraFamilies collects the register functions of families added by
// later waves; a family file adds itself from an init function:
//
//	func init() { addFamily(registerMath) }
var extraFamilies []func(in *interp.Interp)

// addFamily makes RegisterAll call register. Call it from an init
// function of the family's file.
func addFamily(register func(in *interp.Interp)) {
	extraFamilies = append(extraFamilies, register)
}

func registerExtra(in *interp.Interp) {
	for _, f := range extraFamilies {
		f(in)
	}
}

// reg registers fn under every given name.
func reg(in *interp.Interp, fn interp.Builtin, names ...string) {
	for _, n := range names {
		in.Register(n, fn)
	}
}

// one wraps a single result.
func one(v value.Value) []value.Value {
	if v == nil {
		return nil
	}
	return []value.Value{v}
}

// none is the result of a function that returns nothing.
func none() []value.Value { return nil }

// num returns a double scalar result value.
func num(x float64) value.Value { return value.Scalar(x) }

// str returns a char row result value.
func str(s string) value.Value { return value.Str(s) }

// boolVal returns a logical scalar result value.
func boolVal(b bool) value.Value { return value.Bool(b) }

// pred registers a one-argument predicate returning a logical scalar.
func pred(in *interp.Interp, name string, f func(v value.Value) bool) {
	in.Register(name, func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		return one(value.Bool(f(c.Args[0]))), nil
	})
}
