package builtin

import (
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// containers.Map: the constructor (registered under the dotted name, which
// the interpreter resolves as a package function), the function forms of
// its methods, and dispatch of numel/length/isempty/isobject on the map.
// The object itself is value.Map; the method bodies are interp.MapMethod,
// shared with the m.name(...) syntax.

func init() { addFamily(registerMap) }

func registerMap(in *interp.Interp) {
	reg(in, mapConstruct, "containers.Map")
	for _, name := range []string{"keys", "values", "isKey", "remove"} {
		reg(in, mapOnly, name)
	}
	// Existing built-ins that must report Count for a map.
	// (numel of a map is 1, like any object; size is [Count 1].)
	for _, name := range []string{"length", "isempty"} {
		mapWrap(in, name)
	}
	if prev, ok := in.Builtin("size"); ok {
		in.Register("size", func(c *interp.Call) ([]value.Value, error) {
			if len(c.Args) >= 1 {
				if m, isMap := c.Args[0].(*value.Map); isMap {
					cc := *c
					cc.Args = append([]value.Value{value.Zeros(value.Double, m.Count(), 1)}, c.Args[1:]...)
					return prev(&cc)
				}
			}
			return prev(c)
		})
	}
	if prev, ok := in.Builtin("isobject"); ok {
		in.Register("isobject", func(c *interp.Call) ([]value.Value, error) {
			if len(c.Args) == 1 {
				if _, isMap := c.Args[0].(*value.Map); isMap {
					return one(boolVal(true)), nil
				}
			}
			return prev(c)
		})
	}
	in.MarkNonRetaining("keys", "isKey")
}

// mapOnly is a function that exists only as a containers.Map method.
func mapOnly(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) == 0 {
		return nil, c.InvalidCall()
	}
	m, ok := c.Args[0].(*value.Map)
	if !ok {
		return nil, interp.Errorf("Octave:undefined-function", "'%s' undefined", c.Name)
	}
	v, err := interp.MapMethod(m, c.Name, c.Args[1:])
	return one(v), err
}

// mapWrap makes the built-in name dispatch to the map method of the same
// name when its only argument is a containers.Map.
func mapWrap(in *interp.Interp, name string) {
	prev, ok := in.Builtin(name)
	if !ok {
		reg(in, mapOnly, name)
		return
	}
	in.Register(name, func(c *interp.Call) ([]value.Value, error) {
		if len(c.Args) == 1 {
			if m, isMap := c.Args[0].(*value.Map); isMap {
				v, err := interp.MapMethod(m, name, nil)
				return one(v), err
			}
		}
		return prev(c)
	})
}

// mapOption returns the canonical name of a containers.Map constructor
// option, or "".
func mapOption(v value.Value) string {
	if !value.IsString(v) {
		return ""
	}
	s, err := value.StringValue(v)
	if err != nil {
		return ""
	}
	for _, o := range []string{"KeyType", "ValueType", "UniformValues"} {
		if strings.EqualFold(s, o) {
			return o
		}
	}
	return ""
}

// mapConstruct implements containers.Map(...):
//
//	containers.Map()
//	containers.Map('KeyType', kt, 'ValueType', vt)
//	containers.Map(key, value)
//	containers.Map(keys, values)
//	containers.Map(keys, values, 'UniformValues', false)
func mapConstruct(c *interp.Call) ([]value.Value, error) {
	args := c.Args
	if len(args) == 0 {
		m, err := value.NewMap("", "")
		return one(m), err
	}
	// Option-only form: the first argument is 'KeyType' or 'ValueType'.
	// (containers.Map ('UniformValues', false) is a map with one key.)
	first0 := mapOption(args[0])
	optsOnly := len(args)%2 == 0 && (first0 == "KeyType" || first0 == "ValueType")
	first := 2
	if optsOnly {
		first = 0
	}
	if len(args) < first || (len(args)-first)%2 != 0 {
		return nil, interp.Errorf("", "%s", value.MapErrNumInputs)
	}
	keyType, valType, uniform := "", "", true
	for i := first; i < len(args); i += 2 {
		opt := mapOption(args[i])
		switch opt {
		case "KeyType", "ValueType":
			if !optsOnly {
				// UNVERIFIED: Octave may accept the types next to keys.
				return nil, interp.Errorf("", "%s", value.MapErrNumInputs)
			}
			s, err := value.StringValue(args[i+1])
			if err != nil || !value.IsString(args[i+1]) {
				if opt == "KeyType" {
					return nil, interp.Errorf("", "%s", value.MapErrBadKeyType)
				}
				return nil, interp.Errorf("", "%s", value.MapErrBadValueType)
			}
			if opt == "KeyType" {
				keyType = strings.ToLower(s)
			} else {
				valType = strings.ToLower(s)
			}
		case "UniformValues":
			a, ok := args[i+1].(*value.Array)
			if !ok || a.Numel() != 1 || a.Class() == value.Char {
				return nil, interp.Errorf("", "containers.Map: 'UniformValues' must be a logical scalar") // UNVERIFIED
			}
			uniform = a.Float(0) != 0
		default:
			return nil, interp.Errorf("", "%s", value.MapErrNumInputs)
		}
	}
	if optsOnly {
		m, err := value.NewMap(keyType, valType)
		return one(m), err
	}
	m, err := value.NewMapFrom(args[0], args[1], uniform)
	return one(m), err
}
