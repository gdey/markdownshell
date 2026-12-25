package goctave

import (
	"fmt"
	"reflect"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// Register adds (or replaces) a host function that Octave code can call
// by name. fn receives the evaluated arguments in c.Args and returns the
// output values; return an error made with c.Errorf to raise an Octave
// error ("NAME: message"). Any other error is raised with its text as the
// message. A nil fn removes the function.
//
// Inside fn use c.Interp (the low-level interpreter) to call back into
// Octave code; do not call Eval or Call of the Interpreter.
func (ip *Interpreter) Register(name string, fn func(c *Call) ([]Value, error)) {
	if !ip.ok() {
		return
	}
	if fn == nil {
		ip.in.Register(name, nil)
		return
	}
	ip.in.Register(name, interp.Builtin(fn))
}

var (
	errorType = reflect.TypeOf((*error)(nil)).Elem()
	valueType = reflect.TypeOf((*Value)(nil)).Elem()
)

// RegisterFunc registers an ordinary Go function as a host function,
// converting arguments and results automatically. Supported parameter
// types are float64, int, bool, string, []float64 and Value; the last
// parameter may be variadic over one of them. The function may return any
// number of values of the types FromGo accepts, optionally followed by an
// error, which becomes the Octave error "NAME: <error text>".
//
//	in.RegisterFunc("hypot3", func(x, y, z float64) float64 { ... })
//	in.RegisterFunc("lookup", func(key string) (string, error) { ... })
//
// Octave code must pass exactly the declared number of arguments (at
// least the fixed ones for a variadic function); []float64 parameters
// accept any real array (its elements in column-major order), int
// parameters require integer values.
func (ip *Interpreter) RegisterFunc(name string, fn any) error {
	if !ip.ok() {
		return ErrNotInitialized
	}
	rv := reflect.ValueOf(fn)
	if !rv.IsValid() || rv.Kind() != reflect.Func || rv.IsNil() {
		return fmt.Errorf("goctave: RegisterFunc(%q): not a function: %T", name, fn)
	}
	rt := rv.Type()
	nin := rt.NumIn()
	variadic := rt.IsVariadic()
	for i := 0; i < nin; i++ {
		t := rt.In(i)
		if variadic && i == nin-1 {
			t = t.Elem()
		}
		if !supportedParam(t) {
			return fmt.Errorf("goctave: RegisterFunc(%q): unsupported parameter type %s", name, t)
		}
	}
	nout := rt.NumOut()
	hasErr := nout > 0 && rt.Out(nout-1) == errorType
	if hasErr {
		nout--
	}
	for i := 0; i < nout; i++ {
		if rt.Out(i) == errorType {
			return fmt.Errorf("goctave: RegisterFunc(%q): error must be the last result", name)
		}
	}
	fixed := nin
	if variadic {
		fixed--
	}
	ip.in.Register(name, func(c *interp.Call) ([]value.Value, error) {
		if len(c.Args) < fixed || (!variadic && len(c.Args) > fixed) {
			return nil, c.InvalidCall()
		}
		args := make([]reflect.Value, len(c.Args))
		for i, a := range c.Args {
			var t reflect.Type
			if i >= fixed {
				t = rt.In(nin - 1).Elem()
			} else {
				t = rt.In(i)
			}
			av, err := toParam(a, t)
			if err != nil {
				return nil, c.Errorf("argument %d: %v", i+1, err)
			}
			args[i] = av
		}
		outs := rv.Call(args)
		if hasErr {
			if e := outs[nout]; !e.IsNil() {
				err := e.Interface().(error)
				if _, ok := err.(*interp.Error); ok {
					return nil, err
				}
				return nil, c.Errorf("%v", err)
			}
		}
		vals := make([]value.Value, nout)
		for i := 0; i < nout; i++ {
			v, err := FromGo(outs[i].Interface())
			if err != nil {
				return nil, c.Errorf("result %d: %v", i+1, err)
			}
			vals[i] = v
		}
		return vals, nil
	})
	return nil
}

func supportedParam(t reflect.Type) bool {
	if t == valueType {
		return true
	}
	switch t.Kind() {
	case reflect.Float64, reflect.Int, reflect.Bool, reflect.String:
		return true
	case reflect.Slice:
		return t.Elem().Kind() == reflect.Float64
	}
	return false
}

func toParam(v value.Value, t reflect.Type) (reflect.Value, error) {
	if t == valueType {
		return reflect.ValueOf(&v).Elem(), nil
	}
	var out any
	var err error
	switch t.Kind() {
	case reflect.Float64:
		out, err = ToFloat64(v)
	case reflect.Int:
		if _, ok := v.(*value.Array); !ok {
			err = fmt.Errorf("expected an integer, got a %s", v.Class())
		} else {
			out, err = value.ScalarInt(v)
		}
	case reflect.Bool:
		if v.Numel() != 1 {
			err = fmt.Errorf("expected a scalar truth value")
		} else {
			out, err = value.IsTrue(v)
		}
	case reflect.String:
		out, err = ToString(v)
	case reflect.Slice:
		out, err = ToFloat64s(v)
	}
	if err != nil {
		return reflect.Value{}, err
	}
	return reflect.ValueOf(out).Convert(t), nil
}
