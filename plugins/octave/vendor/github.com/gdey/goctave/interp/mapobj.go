package interp

import (
	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/value"
)

// This file holds the interpreter side of containers.Map (value.Map): the
// only reference-typed value. m(key) and m(key) = v are routed here before
// the generic subscript machinery, which would treat the key as a position.

// mapMethods lists the names usable as m.name(...) besides the properties
// Count, KeyType and ValueType.
var mapMethods = map[string]bool{
	"keys": true, "values": true, "isKey": true, "remove": true,
	"length": true, "numel": true, "isempty": true,
}

// IsMapMethod reports whether name is a containers.Map method or property
// that MapMethod implements.
func IsMapMethod(name string) bool {
	return mapMethods[name] || name == "Count" || name == "KeyType" || name == "ValueType"
}

// MapMethod implements the methods and properties of a containers.Map,
// shared by the m.name(args) syntax and the built-ins keys, values, isKey,
// remove, length, numel and isempty: args are the arguments after the map.
func MapMethod(m *value.Map, name string, args []value.Value) (value.Value, error) {
	nargs := func(lo, hi int) error {
		if len(args) < lo || len(args) > hi {
			return Errorf("Octave:invalid-fun-call", "Invalid call to %s", name)
		}
		return nil
	}
	switch name {
	case "Count", "length", "numel":
		if err := nargs(0, 0); err != nil {
			return nil, err
		}
		return value.Scalar(float64(m.Count())), nil
	case "KeyType":
		if err := nargs(0, 0); err != nil {
			return nil, err
		}
		return value.Str(m.KeyType()), nil
	case "ValueType":
		if err := nargs(0, 0); err != nil {
			return nil, err
		}
		return value.Str(m.ValueType()), nil
	case "isempty":
		if err := nargs(0, 0); err != nil {
			return nil, err
		}
		return value.Bool(m.Count() == 0), nil
	case "keys":
		if err := nargs(0, 0); err != nil {
			return nil, err
		}
		return m.Keys(), nil
	case "values":
		if err := nargs(0, 1); err != nil {
			return nil, err
		}
		if len(args) == 0 {
			return m.Values(), nil
		}
		c, err := m.ValuesFor(args[0])
		if err != nil {
			return nil, AsError(err)
		}
		return c, nil
	case "isKey":
		if err := nargs(1, 1); err != nil {
			return nil, err
		}
		return m.HasKeys(args[0]), nil
	case "remove":
		if err := nargs(1, 1); err != nil {
			return nil, err
		}
		if err := m.RemoveKeys(args[0]); err != nil {
			return nil, AsError(err)
		}
		return m, nil
	}
	// UNVERIFIED: wording for an unknown property or method.
	return nil, Errorf("", "invalid use of a containers.Map object: unknown property or method '%s'", name)
}

// mapKey evaluates the single key of m(key).
func (in *Interp) mapKey(args []ast.Expr) (value.Value, error) {
	vals, err := in.evalArgs(args, false)
	if err != nil {
		return nil, err
	}
	if len(vals) != 1 || vals[0] == nil {
		return nil, Errorf("", "%s", value.MapErrIndex)
	}
	return vals[0], nil
}

// mapGet evaluates m(key).
func (in *Interp) mapGet(m *value.Map, args []ast.Expr) ([]value.Value, error) {
	key, err := in.mapKey(args)
	if err != nil {
		return nil, err
	}
	v, err := m.Get(key)
	if err != nil {
		return nil, AsError(err)
	}
	return []value.Value{v}, nil
}

// mapSet runs m(key) = rhs, or m(key)<rest> = rhs when rest is not empty
// (the stored value is updated as a copy and stored back). The map itself
// is mutated: every reference sees the change.
func (in *Interp) mapSet(m *value.Map, args []ast.Expr, rest []lhsOp, rhs value.Value, del bool) error {
	key, err := in.mapKey(args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		var sub value.Value
		if m.Has(key) {
			if sub, err = m.Get(key); err != nil {
				return AsError(err)
			}
		}
		if rhs, err = in.assignOps(sub, rest, rhs, del); err != nil {
			return err
		}
	}
	if err := m.Set(key, rhs); err != nil {
		return AsError(err)
	}
	return nil
}
