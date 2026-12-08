package value

import "github.com/gdey/goctave/internal/watomic"

// Struct is an N-d struct array with ordered field names. A scalar struct is
// 1x1.
type Struct struct {
	dims   []int
	keys   []string
	vals   [][]Value // vals[field][element]
	shared watomic.Bool
}

// NewStruct returns a 1x1 struct with no fields.
func NewStruct() *Struct { return &Struct{dims: []int{1, 1}} }

// NewStructArray returns a struct array of the given dimensions with the
// given fields, every field value set to [].
func NewStructArray(dims []int, fields ...string) *Struct {
	s := &Struct{dims: normDims(dims)}
	for _, f := range fields {
		s.addField(f)
	}
	return s
}

// Class returns StructClass.
func (s *Struct) Class() Class { return StructClass }

// Dims returns the dimension vector; it must not be modified.
func (s *Struct) Dims() []int { return s.dims }

// Numel returns the number of struct elements.
func (s *Struct) Numel() int { return numelOf(s.dims) }

// IsEmpty reports whether the struct array has no elements.
func (s *Struct) IsEmpty() bool { return s.Numel() == 0 }

func (s *Struct) markShared()    { s.shared.Store(true) }
func (s *Struct) isShared() bool { return s.shared.Load() }

func (s *Struct) fieldIndex(name string) int {
	for i, k := range s.keys {
		if k == name {
			return i
		}
	}
	return -1
}

// addField appends a field (if missing) filled with [] and returns its index.
func (s *Struct) addField(name string) int {
	if i := s.fieldIndex(name); i >= 0 {
		return i
	}
	col := mk[Value](s.Numel())
	for i := range col {
		col[i] = nullMatrix
	}
	s.keys = append(s.keys, name)
	s.vals = append(s.vals, col)
	return len(s.keys) - 1
}

// Fields returns a copy of the field names in order.
func (s *Struct) Fields() []string { return append([]string(nil), s.keys...) }

// NumFields returns the number of fields.
func (s *Struct) NumFields() int { return len(s.keys) }

// Has reports whether the struct has the named field.
func (s *Struct) Has(name string) bool { return s.fieldIndex(name) >= 0 }

// Get returns the named field of the first element (the field of a scalar
// struct), marked shared. ok is false when the field does not exist or the
// array is empty.
func (s *Struct) Get(name string) (v Value, ok bool) { return s.GetAt(0, name) }

// GetAt returns the named field of element i (0-based), marked shared.
func (s *Struct) GetAt(i int, name string) (v Value, ok bool) {
	v = s.Peek(i, name)
	if v == nil {
		return nil, false
	}
	return Share(v), true
}

// Peek returns the named field of element i without marking it shared, or
// nil. It is meant only for the nested in-place update recipe in the package
// documentation.
func (s *Struct) Peek(i int, name string) Value {
	f := s.fieldIndex(name)
	if f < 0 || i < 0 || i >= len(s.vals[f]) {
		return nil
	}
	return s.vals[f][i]
}

// Set stores v in the named field of the first element, creating the field
// if needed. It MUTATES the struct and is meant for building fresh structs;
// it returns s for chaining. It does nothing on an empty struct array.
func (s *Struct) Set(name string, v Value) *Struct { return s.SetAt(0, name, v) }

// SetAt stores v in the named field of element i (0-based), creating the
// field if needed. It MUTATES the struct; out-of-range i is ignored.
func (s *Struct) SetAt(i int, name string, v Value) *Struct {
	if i < 0 || i >= s.Numel() {
		return s
	}
	if v == nil {
		v = nullMatrix
	}
	s.vals[s.addField(name)][i] = v
	return s
}

// Elem returns element i (0-based) as a 1x1 struct, or nil if out of range.
func (s *Struct) Elem(i int) *Struct {
	if i < 0 || i >= s.Numel() {
		return nil
	}
	out := &Struct{dims: []int{1, 1}, keys: append([]string(nil), s.keys...), vals: make([][]Value, len(s.keys))}
	for f := range s.keys {
		out.vals[f] = []Value{Share(s.vals[f][i])}
	}
	return out
}

func (s *Struct) cloneStruct() *Struct {
	out := &Struct{dims: append([]int(nil), s.dims...), keys: append([]string(nil), s.keys...), vals: make([][]Value, len(s.keys))}
	for f, col := range s.vals {
		shareAll(col)
		out.vals[f] = cpSlice(col)
	}
	return out
}

// sameFields reports whether t has exactly the fields of s (in any order).
func (s *Struct) sameFields(t *Struct) bool {
	if len(s.keys) != len(t.keys) {
		return false
	}
	for _, k := range s.keys {
		if t.fieldIndex(k) < 0 {
			return false
		}
	}
	return true
}

// FieldNames returns the field names of a struct in order, or nil for any
// other value.
func FieldNames(v Value) []string {
	if s, ok := v.(*Struct); ok {
		return s.Fields()
	}
	return nil
}

// IsField reports whether v is a struct with the named field.
func IsField(v Value, name string) bool {
	s, ok := v.(*Struct)
	return ok && s.Has(name)
}

// GetField implements v.name: it returns the field's value for every element
// of the struct array in column-major order (one value for a scalar struct;
// a comma-separated list otherwise). The values are marked shared.
func GetField(v Value, name string) (_ []Value, err error) {
	defer RecoverAlloc(&err)
	s, ok := v.(*Struct)
	if !ok {
		// UNVERIFIED: wording for non-struct values.
		if a, isArr := v.(*Array); isArr && IsScalar(a) {
			return nil, errf("scalar cannot be indexed with .")
		} else if isArr {
			return nil, errf("matrix cannot be indexed with .")
		}
		return nil, errf("'%s' undefined for arguments of type '%s'", ".", TypeName(v))
	}
	f := s.fieldIndex(name)
	if f < 0 {
		return nil, errf("invalid use of undefined value")
	}
	shareAll(s.vals[f])
	return cpSlice(s.vals[f]), nil
}

// SetField implements v.name = val for a scalar struct, creating the field
// (appended after the existing ones) if needed. v may be nil or an empty
// array, in which case a new 1x1 struct is created.
func SetField(v Value, name string, val Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	return setField(v, name, val, false)
}

// SetFieldInPlace is SetField that mutates v when v is an unshared struct.
// v must not be used afterwards.
func SetFieldInPlace(v Value, name string, val Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	return setField(v, name, val, true)
}

func structForAssign(v Value, inPlace bool) (*Struct, error) {
	switch x := v.(type) {
	case nil:
		return &Struct{dims: []int{0, 0}}, nil
	case *Struct:
		if !inPlace || x.isShared() {
			return x.cloneStruct(), nil
		}
		return x, nil
	case *Array:
		if x.Numel() == 0 {
			return &Struct{dims: []int{0, 0}}, nil
		}
		// UNVERIFIED: wording.
		if IsScalar(x) {
			return nil, errf("scalar cannot be indexed with .")
		}
		return nil, errf("matrix cannot be indexed with .")
	}
	return nil, errf("invalid use of a %s in indexed assignment", TypeName(v))
}

func setField(v Value, name string, val Value, inPlace bool) (Value, error) {
	if val == nil {
		val = nullMatrix
	}
	s, err := structForAssign(v, inPlace)
	if err != nil {
		return nil, err
	}
	n := s.Numel()
	if n == 0 {
		s.resizeTo([]int{1, 1})
	} else if n != 1 {
		// UNVERIFIED: wording for s.f = v on a struct array.
		return nil, errf("invalid number of output arguments for expression X.name = Y on a struct array")
	}
	s.vals[s.addField(name)][0] = val
	return s, nil
}

// resizeTo mutates s to the new dimensions, padding fields with [].
func (s *Struct) resizeTo(nd []int) {
	for f := range s.vals {
		s.vals[f] = resizeSlice(s.vals[f], s.dims, nd, Value(nullMatrix))
	}
	s.dims = append([]int(nil), nd...)
}

// SetFieldIndexed implements v(idx).name = val: the struct array grows to
// include the indexed element (new elements have [] fields) and the field is
// created in every element if missing. idx must select exactly one element.
// v may be nil or an empty array.
func SetFieldIndexed(v Value, idx []Idx, name string, val Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	return setFieldIndexed(v, idx, name, val, false)
}

// SetFieldIndexedInPlace is SetFieldIndexed that mutates v when v is an
// unshared struct. v must not be used afterwards.
func SetFieldIndexedInPlace(v Value, idx []Idx, name string, val Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	return setFieldIndexed(v, idx, name, val, true)
}

func setFieldIndexed(v Value, idx []Idx, name string, val Value, inPlace bool) (Value, error) {
	if val == nil {
		val = nullMatrix
	}
	if s0, ok := v.(*Struct); ok {
		// Validate before copying so errors leave v untouched.
		if _, _, _, err := planAssign(s0.dims, idx, []int{1, 1}); err != nil {
			return nil, err
		}
	}
	s, err := structForAssign(v, inPlace)
	if err != nil {
		return nil, err
	}
	nd, pos, all, err := planAssign(s.dims, idx, []int{1, 1})
	if err != nil {
		return nil, err
	}
	if all {
		pos = mk[int](numelOf(nd))
		for i := range pos {
			pos[i] = i
		}
	}
	if len(pos) != 1 {
		// UNVERIFIED: wording.
		return nil, errf("invalid assignment to cs-list outside multiple assignment")
	}
	if !dimsEqual(nd, s.dims) {
		s.resizeTo(nd)
	}
	s.vals[s.addField(name)][pos[0]] = val
	return s, nil
}

// RmField returns v without the named field.
func RmField(v Value, name string) (_ Value, err error) {
	defer RecoverAlloc(&err)
	s, ok := v.(*Struct)
	if !ok {
		return nil, errf("rmfield: first argument must be a struct")
	}
	f := s.fieldIndex(name)
	if f < 0 {
		return nil, errf("rmfield: structure does not contain remove field %s", name)
	}
	out := s.cloneStruct()
	out.keys = append(out.keys[:f], out.keys[f+1:]...)
	out.vals = append(out.vals[:f], out.vals[f+1:]...)
	return out, nil
}

// assignElems mutates s: s(idx) = t, where t has the same field set.
func (s *Struct) assignElems(idx []Idx, t *Struct) error {
	nd, pos, all, err := planAssign(s.dims, idx, t.dims)
	if err != nil {
		return err
	}
	if !dimsEqual(nd, s.dims) {
		s.resizeTo(nd)
	}
	for f, k := range s.keys {
		src := t.vals[t.fieldIndex(k)]
		shareAll(src)
		if all {
			if len(src) == 1 {
				for i := range s.vals[f] {
					s.vals[f][i] = src[0]
				}
			} else {
				copy(s.vals[f], src)
			}
			continue
		}
		scatterSlice(s.vals[f], pos, src)
	}
	return nil
}
