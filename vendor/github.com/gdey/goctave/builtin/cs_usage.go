package builtin

import (
	"errors"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// withUsage wraps fn so that its bare usage error ("Invalid call to
// NAME") carries the documented call forms, as Octave's print_usage
// shows them. Any other error passes through unchanged.
func withUsage(fn interp.Builtin, forms ...string) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		out, err := fn(c)
		if err == nil {
			return out, nil
		}
		var ie *interp.Error
		if errors.As(err, &ie) && ie.Message == "Invalid call to "+c.Name {
			cp := *ie
			cp.Message += usageText(forms)
			return out, &cp
		}
		return out, err
	}
}

// tooManyInputs is the error Octave raises when a function written in
// the Octave language gets more arguments than its signature declares.
func tooManyInputs(name string) error {
	return interp.Errorf("Octave:invalid-fun-call", "%s: function called with too many inputs", name)
}

// tooManyOutputs is the matching error for output arguments.
func tooManyOutputs(name string) error {
	return interp.Errorf("Octave:invalid-fun-call", "%s: function called with too many outputs", name)
}

// libArity is the declared signature size of a library function that is
// an .m file in Octave: the interpreter itself rejects surplus arguments
// of such a function before its body (and its own usage check) runs.
// A negative count means varargin / varargout.
type libArity struct{ maxIn, maxOut int }

// applySignatures wraps the already registered built-ins named in arity
// with the arity check of an .m function.
func applySignatures(in *interp.Interp, arity map[string]libArity) {
	for name, ar := range arity {
		fn, ok := in.Builtin(name)
		if !ok {
			continue
		}
		ar := ar
		in.RegisterWrapper(name, func(c *interp.Call) ([]value.Value, error) {
			if ar.maxIn >= 0 && len(c.Args) > ar.maxIn {
				return nil, tooManyInputs(c.Name)
			}
			if ar.maxOut >= 0 && c.Nargout > ar.maxOut {
				return nil, tooManyOutputs(c.Name)
			}
			return fn(c)
		})
	}
}

// strArity lists the string functions that are .m files in Octave.
var strArity = map[string]libArity{
	"strtok": {2, 2}, "strtrim": {1, 1}, "deblank": {1, 1}, "blanks": {1, 1},
	"substr": {3, 1}, "strjust": {2, 1}, "index": {3, 1}, "rindex": {2, 1},
	"ostrsplit": {3, 1}, "strjoin": {2, 1}, "regexptranslate": {2, 1},
	"num2str": {2, 1}, "mat2str": {3, 1}, "int2str": {1, 1}, "str2num": {1, 2},
	"dec2bin": {2, 1}, "dec2hex": {2, 1}, "bin2dec": {1, 1}, "hex2dec": {1, 1},
	"base2dec": {2, 1}, "strchr": {4, 2}, "isletter": {1, 1}, "strsplit": {-1, 2},
}

// csArity lists the cell / struct functions that are .m files in Octave.
var csArity = map[string]libArity{
	"cell2mat": {1, 1}, "fieldnames": {1, 1}, "orderfields": {2, 2},
}
