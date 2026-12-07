package value

// Unboxed scalar access for the interpreter's compiled statements, which
// keep real double scalars as plain float64 between operations instead of
// allocating an *Array for every intermediate result.

// ScalarF64 returns the value of v when v is a real double 1x1 array with
// no display marks (not a range, diagonal or permutation matrix): exactly
// the operands scalarBinary computes on directly.
func ScalarF64(v Value) (float64, bool) {
	a, ok := v.(*Array)
	if !ok || a.class != Double || a.rng != nil || a.diag || a.perm || len(a.dims) != 2 {
		return 0, false
	}
	d, ok := a.data.(vec[float64])
	if !ok || len(d) != 1 {
		return 0, false
	}
	return d[0], true
}

// SetScalarF64 stores x into v in place when v is a real double scalar
// (as ScalarF64) that is not shared, and reports whether it did. Under
// the ownership protocol an unshared value has a single holder, so the
// caller, that holder, may reuse it instead of allocating a new scalar.
func SetScalarF64(v Value, x float64) bool {
	a, ok := v.(*Array)
	if !ok || a.class != Double || a.rng != nil || a.diag || a.perm || len(a.dims) != 2 || a.isShared() {
		return false
	}
	d, ok := a.data.(vec[float64])
	if !ok || len(d) != 1 {
		return false
	}
	d[0] = x
	return true
}

// OwnedScalarF64 reports whether v is a real double scalar that is not
// shared (one SetScalarF64 may overwrite).
func OwnedScalarF64(v Value) bool {
	a, ok := v.(*Array)
	if !ok || a.class != Double || a.rng != nil || a.diag || a.perm || len(a.dims) != 2 || a.isShared() {
		return false
	}
	d, ok := a.data.(vec[float64])
	return ok && len(d) == 1
}

// BoolScalar returns the shared logical scalar b, the value scalar
// comparisons produce.
func BoolScalar(b bool) *Array { return sharedBool(b) }
