package builtin

import (
	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// mathMFileMaxArgs lists functions that are .m files in Octave with their
// declared number of inputs: calling one with more arguments fails in the
// interpreter with "NAME: function called with too many inputs" before
// the function body runs.
var mathMFileMaxArgs = map[string]int{
	"magic": 1, "trace": 1, "rank": 2, "fliplr": 1, "flipud": 1, "flip": 2,
	"rot90": 2, "circshift": 3, "mode": 2, "cross": 3, "accumarray": 6,
	"histc": 3, "trapz": 3, "cumtrapz": 3, "polyfit": 3, "polyval": 4,
	"conv": 3, "deconv": 2, "nchoosek": 2, "primes": 1, "isprime": 1,
	"factor": 1, "factorial": 1, "logspace": 3, "hilb": 1, "invhilb": 1,
	"vander": 2, "toeplitz": 2, "pascal": 2, "hankel": 2, "rosser": 0,
	"wilkinson": 1, "hadamard": 1, "idivide": 3, "polyder": 2, "polyint": 2,
	"roots": 1, "poly": 1, "null": 2, "orth": 2, "nthroot": 2, "realsqrt": 1,
	"reallog": 1, "realpow": 2, "deg2rad": 1, "rad2deg": 1, "polyout": 2,
	"polyreduce": 1, "polyaffine": 3, "shiftdim": 2, "nextpow2": 1,
	"bitcmp": 1, "bitget": 2,
	"bitset": 3,
}

// withMaxArgs wraps fn with the too-many-inputs check of an .m function.
func withMaxArgs(fn interp.Builtin, hi int) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if len(c.Args) > hi {
			return nil, c.ErrorID("Octave:invalid-fun-call", "function called with too many inputs")
		}
		return fn(c)
	}
}

// regM registers fn under each name like reg, adding the too-many-inputs
// check of the functions that are .m files in Octave. Usage forms are
// attached to every built-in by applyUsage (usage_table.go).
func regM(in *interp.Interp, fn interp.Builtin, names ...string) {
	for _, name := range names {
		f := fn
		if hi, ok := mathMFileMaxArgs[name]; ok {
			f = withMaxArgs(f, hi)
		}
		reg(in, f, name)
	}
}
