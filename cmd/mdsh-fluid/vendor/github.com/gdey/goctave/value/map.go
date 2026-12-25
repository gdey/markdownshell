package value

import (
	"math"
	"sort"
	"strconv"
)

// Messages and identifiers of the errors raised by containers.Map, as
// Octave 11 words them (every message carries the "containers.Map: "
// prefix).
//
// UNVERIFIED: MapErrBadValueType, MapErrKeysNotCell, MapErrBadKeys,
// MapErrIndex, MapErrHorzCat and MapErrCatKeyType do not occur in the
// conformance goldens.
const (
	// MapErrMissingKey is the format of the IDOutOfBounds error of m(key)
	// for a key the map does not hold; the verb is the key's text.
	MapErrMissingKey = "containers.Map: specified key <%s> does not exist"
	// MapErrMissingKeyIn is the format of the same error raised by
	// values(m, keys).
	MapErrMissingKeyIn = "containers.Map: key <%s> does not exist"
	// MapErrKeyType is raised when a key of the wrong kind is used.
	MapErrKeyType = "containers.Map: specified key type does not match the type of this container"
	// MapErrValueType is raised when a value does not fit ValueType.
	MapErrValueType = "containers.Map: specified value type does not match the type of this container"
	// MapErrCountMismatch is raised by the constructor.
	MapErrCountMismatch = "containers.Map: the number of keys and values must match"
	// MapErrBadKeyType is raised for an unknown 'KeyType' option.
	MapErrBadKeyType = "containers.Map: unsupported KeyType"
	// MapErrBadValueType is raised for an unknown 'ValueType' option.
	MapErrBadValueType = "containers.Map: unsupported ValueType"
	// MapErrNumInputs is raised by the constructor for an argument list
	// that fits none of its forms.
	MapErrNumInputs = "containers.Map: incorrect number of inputs specified"
	// MapErrKeysNotCell is raised by values(m, keys) and friends.
	MapErrKeysNotCell = "containers.Map: input argument 'KeySet' must be a cell"
	// MapErrBadKeys is raised by the constructor for keys that are neither
	// all strings nor all real numeric scalars.
	MapErrBadKeys = "containers.Map: when using multiple keys, all must share the same type"
	// MapErrIndex is raised for any indexing other than m(key).
	MapErrIndex = "only '()' indexing with exactly one key is supported by containers.Map"
	// MapErrHorzCat is raised by [m1, m2].
	MapErrHorzCat = "containers.Map: horizontal concatenation is not supported by containers.Map"
	// MapErrCatKeyType is raised by [m1; m2] for maps of different key kinds.
	MapErrCatKeyType = "containers.Map: when concatenating maps, all must have the same KeyType"

	// IDMapKeyType is the identifier of MapErrKeyType and MapErrValueType.
	IDMapKeyType = "Octave:containers-map:type-mismatch" // UNVERIFIED: Octave may use no identifier
)

// Map is a containers.Map object. Unlike every other value it has REFERENCE
// semantics: assigning it, passing it to a function or storing it in a cell
// copies the reference, and a mutation through any reference is visible
// through all of them. Share, Own and Clone therefore return the same
// pointer.
//
// Keys are either strings (KeyType "char") or real numeric scalars (any
// numeric KeyType) and are kept sorted: strings in byte order, numbers
// ascending. As a Value a Map is a 1x1 object (Dims 1x1, Numel 1); the
// Octave-level numel, length and isempty of a map report Count instead and
// are implemented by the built-ins on top of [Map.Count].
//
// A Map is not safe for concurrent mutation.
type Map struct {
	keyType string
	valType string
	numeric bool
	skeys   []string
	nkeys   []float64
	vals    []Value
}

var mapDims = []int{1, 1}

// NewMap returns an empty map with the given KeyType ("char", "double",
// "single", "int8" ... "uint64") and ValueType ("any", "char", "logical"
// or a numeric class name). Empty strings select the defaults "char" and
// "any".
func NewMap(keyType, valueType string) (*Map, error) {
	if keyType == "" {
		keyType = "char"
	}
	if valueType == "" {
		valueType = "any"
	}
	kc, ok := ClassByName(keyType)
	if !ok || !(kc == Char || kc.IsNumeric()) {
		return nil, errf("%s", MapErrBadKeyType)
	}
	if valueType != "any" {
		vc, ok := ClassByName(valueType)
		if !ok || !(vc == Char || vc == Logical || vc.IsNumeric()) {
			return nil, errf("%s", MapErrBadValueType)
		}
	}
	return &Map{keyType: keyType, valType: valueType, numeric: kc != Char}, nil
}

// NewMapFrom implements containers.Map(keys, values): keys is one key (a
// string or a numeric scalar), a cell of keys or a numeric array of keys;
// values is the matching single value, cell of values or array with one
// element per key. KeyType and ValueType are inferred: ValueType is
// "double" when every value is a real numeric scalar, "char" when every
// value is a string, and "any" otherwise or when uniform is false.
func NewMapFrom(keys, vals Value, uniform bool) (_ *Map, err error) {
	defer RecoverAlloc(&err)
	if keys == nil || vals == nil {
		return nil, errf("invalid use of undefined value")
	}
	var ks, vs []Value
	switch k := keys.(type) {
	case *Cell:
		ks = k.Elems()
		switch v := vals.(type) {
		case *Cell:
			vs = v.Elems()
		case *Array:
			if len(ks) == 1 {
				vs = []Value{v}
			} else {
				vs = arrayElems(v)
			}
		default:
			vs = []Value{vals}
		}
	case *Array:
		if k.class == Char || k.Numel() == 1 {
			ks, vs = []Value{k}, []Value{vals}
			break
		}
		ks = arrayElems(k)
		switch v := vals.(type) {
		case *Cell:
			vs = v.Elems()
		case *Array:
			vs = arrayElems(v)
		default:
			vs = []Value{vals}
		}
	default:
		return nil, errf("%s", MapErrBadKeys)
	}
	if len(ks) != len(vs) {
		return nil, errf("%s", MapErrCountMismatch)
	}
	keyType, err := inferKeyType(ks)
	if err != nil {
		return nil, err
	}
	valType := "any"
	if uniform && len(vs) > 0 {
		valType = inferValueType(vs)
	}
	m, err := NewMap(keyType, valType)
	if err != nil {
		return nil, err
	}
	for i := range ks {
		if err := m.Set(ks[i], vs[i]); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func arrayElems(a *Array) []Value {
	out := mk[Value](a.Numel())
	for i := range out {
		out[i] = gatherValue(a, []int{i}, []int{1, 1})
	}
	return out
}

func isStringKey(v Value) bool {
	a, ok := v.(*Array)
	if !ok || a.class != Char {
		return false
	}
	return len(a.dims) == 2 && (a.dims[0] == 1 || a.Numel() == 0)
}

func isNumericKey(v Value) bool {
	a, ok := v.(*Array)
	return ok && a.class.IsNumeric() && a.Numel() == 1 && !a.IsComplex()
}

// inferKeyType returns "char" for string keys; for numeric keys the common
// class when all keys share one, otherwise "double".
func inferKeyType(ks []Value) (string, error) {
	if len(ks) == 0 {
		return "char", nil
	}
	if isStringKey(ks[0]) {
		for _, k := range ks[1:] {
			if !isStringKey(k) {
				return "", errf("%s", MapErrBadKeys)
			}
		}
		return "char", nil
	}
	cls := Class(-1)
	for i, k := range ks {
		if !isNumericKey(k) {
			return "", errf("%s", MapErrBadKeys)
		}
		if c := k.Class(); i == 0 {
			cls = c
		} else if c != cls {
			cls = Double
		}
	}
	return cls.String(), nil
}

func inferValueType(vs []Value) string {
	allNum, allChar := true, true
	for _, v := range vs {
		a, ok := v.(*Array)
		if !ok {
			return "any"
		}
		// Numeric and logical scalars make a "double" map.
		if !((a.class.IsNumeric() || a.class == Logical) && a.Numel() == 1 && !a.IsComplex()) {
			allNum = false
		}
		if !isStringKey(a) {
			allChar = false
		}
	}
	switch {
	case allNum:
		return "double"
	case allChar:
		return "char"
	}
	return "any"
}

// Class returns MapClass, whose name is "containers.Map".
func (m *Map) Class() Class { return MapClass }

// Dims returns 1x1: a map is a scalar object.
func (m *Map) Dims() []int { return mapDims }

// Numel returns 1 (the object count, not the number of keys; see Count).
func (m *Map) Numel() int { return 1 }

// IsEmpty returns false (the object is 1x1; see Count).
func (m *Map) IsEmpty() bool { return false }

func (m *Map) markShared()    {}
func (m *Map) isShared() bool { return true }

// Count returns the number of key/value pairs.
func (m *Map) Count() int { return len(m.vals) }

// KeyType returns the KeyType property ("char", "double", ...).
func (m *Map) KeyType() string { return m.keyType }

// ValueType returns the ValueType property ("any", "char", "double", ...).
func (m *Map) ValueType() string { return m.valType }

// NumericKeys reports whether the keys are numbers rather than strings.
func (m *Map) NumericKeys() bool { return m.numeric }

// find returns the position of key (or where it would be inserted), whether
// it is present, and whether key has the right kind for this map.
func (m *Map) find(key Value) (pos int, found, valid bool) {
	if m.numeric {
		if !isNumericKey(key) {
			return 0, false, false
		}
		x := key.(*Array).Float(0)
		pos = sort.Search(len(m.nkeys), func(i int) bool { return !numLess(m.nkeys[i], x) })
		found = pos < len(m.nkeys) && (m.nkeys[pos] == x || (math.IsNaN(x) && math.IsNaN(m.nkeys[pos])))
		return pos, found, true
	}
	if !isStringKey(key) {
		return 0, false, false
	}
	s, _ := StringValue(key)
	pos = sort.SearchStrings(m.skeys, s)
	return pos, pos < len(m.skeys) && m.skeys[pos] == s, true
}

// numLess orders numeric keys ascending with NaN last.
func numLess(a, b float64) bool {
	if math.IsNaN(a) {
		return false
	}
	return a < b || math.IsNaN(b)
}

// Has reports whether key is present. A key of the wrong kind is simply
// absent.
func (m *Map) Has(key Value) bool {
	_, found, _ := m.find(key)
	return found
}

// Get implements m(key). The returned value is marked shared.
func (m *Map) Get(key Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	pos, found, valid := m.find(key)
	if !valid {
		return nil, errID(IDMapKeyType, "%s", MapErrKeyType)
	}
	if !found {
		return nil, errID(IDOutOfBounds, MapErrMissingKey, mapKeyText(key))
	}
	return m.vals[pos], nil
}

// Set implements m(key) = val: it inserts the pair or replaces the value of
// an existing key, for every holder of the map. val is validated against
// ValueType and converted to it when ValueType is a numeric class or
// "logical".
func (m *Map) Set(key, val Value) (err error) {
	defer RecoverAlloc(&err)
	if val == nil {
		return errf("invalid use of undefined value")
	}
	pos, found, valid := m.find(key)
	if !valid {
		return errID(IDMapKeyType, "%s", MapErrKeyType)
	}
	val, err = m.checkValue(val)
	if err != nil {
		return err
	}
	Share(val)
	if found {
		m.vals[pos] = val
		return nil
	}
	chargeAlloc(1, 64)
	m.vals = append(m.vals, nil)
	copy(m.vals[pos+1:], m.vals[pos:])
	m.vals[pos] = val
	if m.numeric {
		m.nkeys = append(m.nkeys, 0)
		copy(m.nkeys[pos+1:], m.nkeys[pos:])
		m.nkeys[pos] = key.(*Array).Float(0)
	} else {
		s, _ := StringValue(key)
		m.skeys = append(m.skeys, "")
		copy(m.skeys[pos+1:], m.skeys[pos:])
		m.skeys[pos] = s
	}
	return nil
}

func (m *Map) checkValue(val Value) (Value, error) {
	switch m.valType {
	case "any":
		return val, nil
	case "char":
		if a, ok := val.(*Array); ok && a.class == Char {
			return val, nil
		}
		return nil, errID(IDMapKeyType, "%s", MapErrValueType)
	}
	a, ok := val.(*Array)
	if !ok || !(a.class.IsNumeric() || a.class == Logical) || a.Numel() != 1 {
		return nil, errID(IDMapKeyType, "%s", MapErrValueType)
	}
	c, _ := ClassByName(m.valType)
	if a.class == c {
		return val, nil
	}
	return Convert(a, c)
}

// mapKeyText renders a key for an error message.
func mapKeyText(key Value) string {
	a, ok := key.(*Array)
	if !ok {
		return ""
	}
	if a.class == Char {
		s, _ := StringValue(a)
		return s
	}
	if a.Numel() == 0 {
		return ""
	}
	return strconv.FormatFloat(a.Float(0), 'g', -1, 64)
}

// Remove deletes key. Removing a key the map does not hold does nothing
// (Octave 11 raises no error for it).
func (m *Map) Remove(key Value) (err error) {
	defer RecoverAlloc(&err)
	pos, found, valid := m.find(key)
	if !valid {
		return errID(IDMapKeyType, "%s", MapErrKeyType)
	}
	if !found {
		return nil
	}
	m.vals = append(m.vals[:pos], m.vals[pos+1:]...)
	if m.numeric {
		m.nkeys = append(m.nkeys[:pos], m.nkeys[pos+1:]...)
	} else {
		m.skeys = append(m.skeys[:pos], m.skeys[pos+1:]...)
	}
	return nil
}

// RemoveKeys implements remove(m, keys): keys is one key or a cell of keys.
// Nothing is removed unless every key has the map's key kind; keys that
// are not present are skipped.
func (m *Map) RemoveKeys(keys Value) (err error) {
	defer RecoverAlloc(&err)
	c, ok := keys.(*Cell)
	if !ok {
		return m.Remove(keys)
	}
	for _, k := range c.data {
		if _, _, valid := m.find(k); !valid {
			return errID(IDMapKeyType, "%s", MapErrKeyType)
		}
	}
	for _, k := range c.data {
		if m.Has(k) { // a key listed twice is removed once
			if err := m.Remove(k); err != nil {
				return err
			}
		}
	}
	return nil
}

// Key returns the i-th key in sorted order (0-based) as a value: a string,
// or a numeric scalar of the KeyType class.
func (m *Map) Key(i int) Value {
	if !m.numeric {
		return Str(m.skeys[i])
	}
	c, _ := ClassByName(m.keyType)
	return ScalarOf(c, m.nkeys[i])
}

// Keys implements keys(m): a 1xCount cell of the keys in sorted order.
func (m *Map) Keys() *Cell {
	out := &Cell{dims: []int{1, len(m.vals)}, data: mk[Value](len(m.vals))}
	for i := range out.data {
		out.data[i] = Share(m.Key(i))
	}
	return out
}

// Values implements values(m): a 1xCount cell of the values in key order.
func (m *Map) Values() *Cell {
	return &Cell{dims: []int{1, len(m.vals)}, data: cpSlice(m.vals)}
}

// ValuesFor implements values(m, keys): keys must be a cell; the result is
// a cell of the same shape holding the value of each key.
func (m *Map) ValuesFor(keys Value) (_ *Cell, err error) {
	defer RecoverAlloc(&err)
	c, ok := keys.(*Cell)
	if !ok {
		return nil, errf("%s", MapErrKeysNotCell)
	}
	out := &Cell{dims: append([]int(nil), c.dims...), data: mk[Value](len(c.data))}
	for i, k := range c.data {
		pos, found, valid := m.find(k)
		if !valid {
			return nil, errID(IDMapKeyType, "%s", MapErrKeyType)
		}
		if !found {
			return nil, errID(IDOutOfBounds, MapErrMissingKeyIn, mapKeyText(k))
		}
		out.data[i] = m.vals[pos]
	}
	return out, nil
}

// HasKeys implements isKey(m, keys): a logical scalar for one key, or a
// logical array shaped like keys when keys is a cell.
func (m *Map) HasKeys(keys Value) Value {
	c, ok := keys.(*Cell)
	if !ok {
		return Bool(m.Has(keys))
	}
	bs := mk[bool](len(c.data))
	for i, k := range c.data {
		bs[i] = m.Has(k)
	}
	return New(append([]int(nil), c.dims...), bs)
}

// MergeMaps implements [m1; m2; ...]: a NEW map holding the pairs of all
// operands, later operands winning on duplicate keys. All operands must
// have string keys or all numeric keys; KeyType and ValueType are taken
// from the first operand when all agree, otherwise "double" and "any".
func MergeMaps(ms ...*Map) (_ *Map, err error) {
	defer RecoverAlloc(&err)
	if len(ms) == 0 {
		return NewMap("", "")
	}
	kt, vt := ms[0].keyType, ms[0].valType
	for _, m := range ms[1:] {
		if m.numeric != ms[0].numeric {
			return nil, errf("%s", MapErrCatKeyType)
		}
		if m.keyType != kt {
			kt = "double"
		}
		if m.valType != vt {
			vt = "any"
		}
	}
	out, err := NewMap(kt, vt)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		for i := range m.vals {
			if err := out.Set(m.Key(i), m.vals[i]); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// mapsEqual reports whether a and b are the same map or hold equal keys and
// values.
// catMaps handles concatenation when an operand is a Map.
func catMaps(dim int, vals []Value) (Value, error) {
	ms := make([]*Map, 0, len(vals))
	for i, v := range vals {
		m, ok := v.(*Map)
		if !ok {
			if a, isArr := v.(*Array); isArr && isNull2D(a) {
				continue
			}
			if i == 0 {
				return nil, catErr(v, vals[1])
			}
			return nil, catErr(vals[i-1], v)
		}
		ms = append(ms, m)
	}
	if len(ms) == 1 {
		return ms[0], nil
	}
	if dim != 0 {
		return nil, errf("%s", MapErrHorzCat)
	}
	return MergeMaps(ms...)
}
