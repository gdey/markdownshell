package value

import (
	"math"
	"strconv"
	"strings"
)

// Idx is one subscript of an index expression: a colon, a list of 1-based
// positions with a shape, or a logical mask. Build one with Colon, IdxOf,
// IdxInt, IdxInts, IdxRange or IdxMask. `end` is resolved by the interpreter
// before the subscript is built.
type Idx struct {
	all  bool
	pos  []int // zero-based positions; negative for values <= 0
	dims []int // shape of the subscript
}

// Colon returns the magic colon subscript (`:`).
func Colon() Idx { return Idx{all: true} }

// IdxInt returns a scalar subscript; i is 1-based.
func IdxInt(i int) Idx { return Idx{pos: []int{i - 1}, dims: []int{1, 1}} }

// IdxInts returns a row-vector subscript of 1-based positions.
func IdxInts(is ...int) Idx {
	pos := make([]int, len(is))
	for k, i := range is {
		pos[k] = i - 1
	}
	return Idx{pos: pos, dims: []int{1, len(is)}}
}

// IdxRange returns the row-vector subscript lo:hi (1-based, inclusive).
func IdxRange(lo, hi int) Idx {
	n := max(hi-lo+1, 0)
	pos := mk[int](n)
	for k := range pos {
		pos[k] = lo - 1 + k
	}
	return Idx{pos: pos, dims: []int{1, n}}
}

// IdxMask returns a logical-mask subscript shaped as a row.
func IdxMask(mask []bool) Idx {
	return maskIdx(mask, []int{1, len(mask)})
}

func maskIdx(mask []bool, dims []int) Idx {
	var pos []int
	for i, b := range mask {
		if b {
			pos = append(pos, i)
		}
	}
	if pos == nil {
		pos = []int{}
	}
	d := []int{len(pos), 1}
	if len(dims) == 2 && dims[0] == 1 {
		d = []int{1, len(pos)}
	}
	if len(dims) == 2 && dims[0] == 0 && dims[1] == 0 {
		d = []int{0, 0}
	}
	if len(mask) == 1 && len(pos) == 0 {
		d = []int{0, 0} // x(false) is 0x0
	}
	return Idx{pos: pos, dims: d}
}

// Subs returns one scalar subscript per argument: Subs(2, 3) is (2,3).
func Subs(is ...int) []Idx {
	out := make([]Idx, len(is))
	for k, i := range is {
		out[k] = IdxInt(i)
	}
	return out
}

// badIdxMsg is the tail of Octave's invalid-subscript error.
const badIdxMsg = "subscripts must be either integers 1 to (2^63)-1 or logicals"

func badIdxErr(val string) *Error {
	return &Error{ID: IDBadIndex, Msg: "index (" + val + "): " + badIdxMsg, IdxVal: val}
}

// idxValText renders a subscript value that is not a positive integer the
// way Octave's index errors do: "0", "-1", "1.5", "nan", "inf", and
// "2+1e-07" for a value that is only just off an integer.
func idxValText(x float64) string {
	switch {
	case math.IsNaN(x):
		return "nan"
	case math.IsInf(x, 1):
		return "inf"
	case math.IsInf(x, -1):
		return "-inf"
	case x == math.Trunc(x):
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	s := strconv.FormatFloat(x, 'g', 6, 64)
	if f, err := strconv.ParseFloat(s, 64); err == nil && f == math.Trunc(f) {
		// The six-digit rendering hides the fraction: show it explicitly.
		r := math.Round(x)
		d := strconv.FormatFloat(x-r, 'g', 6, 64)
		if !strings.HasPrefix(d, "-") {
			d = "+" + d
		}
		return strconv.FormatFloat(r, 'f', -1, 64) + d
	}
	return s
}

// IdxOf converts an Octave value to a subscript. Logical arrays are masks;
// other real arrays hold 1-based positions and must be positive integers,
// otherwise the error is Octave's "index (VAL): subscripts must be either
// integers 1 to (2^63)-1 or logicals" (see IdxErrAt and WithVarName for
// placing the value and naming the variable).
func IdxOf(v Value) (Idx, error) {
	a, ok := v.(*Array)
	if !ok {
		return Idx{}, badIdxErr("<" + TypeName(v) + ">")
	}
	if a.IsComplex() {
		z := a.ComplexAt(0)
		for i := 0; i < a.Numel(); i++ {
			if c := a.ComplexAt(i); imag(c) != 0 {
				z = c
				break
			}
		}
		im := strconv.FormatFloat(imag(z), 'g', 6, 64)
		if !strings.HasPrefix(im, "-") {
			im = "+" + im
		}
		val := strconv.FormatFloat(real(z), 'g', 6, 64) + im + "i"
		return Idx{}, &Error{ID: IDBadIndex, Msg: "index (" + val + "): subscripts must be real (forgot to initialize i or j?)", IdxVal: val}
	}
	if b, isBool := a.data.(vec[bool]); isBool {
		return maskIdx(b, a.dims), nil
	}
	xs := storeF64(a.data)
	pos := mk[int](len(xs))
	for i, x := range xs {
		if x != math.Trunc(x) || x != x || x < 1 || math.IsInf(x, 0) {
			return Idx{}, badIdxErr(idxValText(x))
		}
		if x > 1e18 {
			x = 1e18
		}
		pos[i] = int(x) - 1
	}
	return Idx{pos: pos, dims: a.dims}, nil
}

// IsColon reports whether the subscript is the magic colon.
func (ix Idx) IsColon() bool { return ix.all }

// Len returns the number of positions selected along a dimension of length
// n.
func (ix Idx) Len(n int) int {
	if ix.all {
		return n
	}
	return len(ix.pos)
}

// Max returns the largest 1-based position, or 0 for a colon or an empty
// subscript.
func (ix Idx) Max() int {
	m := 0
	for _, p := range ix.pos {
		m = max(m, p+1)
	}
	return m
}

// subPos formats the position part of an index error: which of k subscripts
// holds value val, e.g. "(_,5)".
func subPos(val, which, k int) string { return subPosText(strconv.Itoa(val), which, k) }

func subPosText(val string, which, k int) string {
	var sb strings.Builder
	sb.WriteByte('(')
	for i := 0; i < k; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		if i == which {
			sb.WriteString(val)
		} else {
			sb.WriteByte('_')
		}
	}
	sb.WriteByte(')')
	return sb.String()
}

// oobErr builds an out-of-bound index error for the 1-based value val in
// subscript `which` of k, with bound ext and array dimensions dims.
func oobErr(val, which, k, ext int, dims []int) *Error {
	if val <= 0 {
		return &Error{ID: IDBadIndex, Msg: "index " + subPos(val, which, k) + ": " + badIdxMsg, IdxVal: strconv.Itoa(val)}
	}
	return errID(IDOutOfBounds, "index %s: out of bound %d (dimensions are %s)", subPos(val, which, k), ext, DimsString(dims))
}

// checkBounds validates the positions of subscript `which` of k against
// the extent ext. A non-positive position is an invalid subscript; of the
// positions past the end Octave reports the largest.
func checkBounds(pos []int, which, k, ext int, dims []int) *Error {
	mx := -1
	for _, p := range pos {
		if p < 0 {
			return oobErr(p+1, which, k, ext, dims)
		}
		if p >= ext && p > mx {
			mx = p
		}
	}
	if mx >= 0 {
		return oobErr(mx+1, which, k, ext, dims)
	}
	return nil
}

// foldDims returns dims viewed through k subscripts: the first k-1
// dimensions, then the product of the rest (padded with ones if k exceeds
// the number of dimensions).
func foldDims(dims []int, k int) []int {
	ed := make([]int, k)
	for i := 0; i < k; i++ {
		switch {
		case i >= len(dims):
			ed[i] = 1
		case i == k-1:
			ed[i] = numelOf(dims[i:])
		default:
			ed[i] = dims[i]
		}
	}
	return ed
}

func isVecDims(d []int) bool { return len(d) == 2 && (d[0] == 1 || d[1] == 1) }

func seq(n int) []int {
	out := mk[int](n)
	for i := range out {
		out[i] = i
	}
	return out
}

// subsToLinear expands per-dimension position lists (nil means all of that
// dimension) into linear positions for an array with dimensions ed.
func subsToLinear(ed []int, lists [][]int) []int {
	k := len(ed)
	cnt := make([]int, k)
	total := 1
	for i := 0; i < k; i++ {
		if lists[i] == nil {
			cnt[i] = ed[i]
		} else {
			cnt[i] = len(lists[i])
		}
		total *= cnt[i]
	}
	pos := mk[int](total)
	if total == 0 {
		return pos
	}
	stride := make([]int, k)
	s := 1
	for i := 0; i < k; i++ {
		stride[i] = s
		s *= ed[i]
	}
	at := func(i, c int) int {
		if lists[i] == nil {
			return c
		}
		return lists[i][c]
	}
	c := make([]int, k)
	base := 0
	for i := 1; i < k; i++ {
		base += at(i, 0) * stride[i]
	}
	l0 := lists[0]
	n0 := cnt[0]
	for j := 0; j < total; j += n0 {
		if l0 == nil {
			for r := 0; r < n0; r++ {
				pos[j+r] = base + r
			}
		} else {
			for r, p := range l0 {
				pos[j+r] = base + p
			}
		}
		for i := 1; i < k; i++ {
			base -= at(i, c[i]) * stride[i]
			c[i]++
			if c[i] < cnt[i] {
				base += at(i, c[i]) * stride[i]
				break
			}
			c[i] = 0
			base += at(i, 0) * stride[i]
		}
	}
	return pos
}

// resolveIndex computes, for reading v(idx...), the linear source positions
// and the dimensions of the result.
func resolveIndex(dims []int, idx []Idx) (pos []int, rd []int, err error) {
	k := len(idx)
	if k == 1 {
		n := numelOf(dims)
		ix := idx[0]
		if ix.all {
			return seq(n), []int{n, 1}, nil
		}
		if err := checkBounds(ix.pos, 0, 1, n, dims); err != nil {
			return nil, nil, err
		}
		cnt := len(ix.pos)
		srcVec := isVecDims(dims) && !(dims[0] == 1 && dims[1] == 1)
		if srcVec && isVecDims(ix.dims) {
			if dims[0] == 1 {
				return ix.pos, []int{1, cnt}, nil
			}
			return ix.pos, []int{cnt, 1}, nil
		}
		if numelOf(ix.dims) != cnt || len(ix.dims) < 2 {
			return ix.pos, []int{1, cnt}, nil // zero-value or hand-built Idx
		}
		return ix.pos, normDims(ix.dims), nil
	}
	ed := foldDims(dims, k)
	lists := make([][]int, k)
	rd = make([]int, k)
	for i, ix := range idx {
		if ix.all {
			rd[i] = ed[i]
			continue
		}
		if err := checkBounds(ix.pos, i, k, ed[i], dims); err != nil {
			return nil, nil, err
		}
		lists[i] = ix.pos
		rd[i] = len(ix.pos)
	}
	return subsToLinear(ed, lists), normDims(rd), nil
}

// Index implements v(idx...) for every class. With no subscripts v itself is
// returned. For arrays the result has fresh storage; for cells and structs
// the result is a new container whose elements are shared with v.
//
// Index errors use the form "index (5,_): out of bound 3 (dimensions are
// 3x3)"; see WithVarName to substitute the variable name.
func Index(v Value, idx []Idx) (_ Value, err error) {
	defer RecoverAlloc(&err)
	if len(idx) == 0 {
		return v, nil
	}
	if _, ok := v.(*FuncHandle); ok {
		return nil, errf("'()' undefined for arguments of type 'function handle'")
	}
	if _, ok := v.(*Map); ok {
		// m(key) is Map.Get; positional subscripts do not apply.
		return nil, errf("%s", MapErrIndex)
	}
	pos, rd, err := resolveIndex(v.Dims(), idx)
	if err != nil {
		return nil, err
	}
	out := gatherValue(v, pos, rd)
	if src, ok := v.(*Array); ok && src.diag && len(idx) == 2 {
		markDiagIndex(src, idx, out)
	}
	return out, nil
}

// markDiagIndex carries the display mark of a diagonal matrix through
// D(i, j): with two colons, or a colon and a scalar, the result is still
// shown as a diagonal matrix; with a colon and a permutation of the whole
// dimension it is a permutation matrix (when D is an identity matrix).
func markDiagIndex(src *Array, idx []Idx, outv Value) {
	out, ok := outv.(*Array)
	if !ok || len(out.dims) != 2 || out.Numel() <= 1 {
		return
	}
	a, b := idx[0], idx[1]
	switch {
	case a.all && b.all:
		out.diag = true
	case (a.all && len(b.pos) == 1) || (b.all && len(a.pos) == 1):
		out.diag = true
	case a.all || b.all:
		other, n := b, src.dims[1]
		if b.all {
			other, n = a, src.dims[0]
		}
		if src.dims[0] != src.dims[1] || len(other.pos) != n {
			return
		}
		seen := mk[bool](n)
		for _, p := range other.pos {
			if p < 0 || p >= n || seen[p] {
				return
			}
			seen[p] = true
		}
		xs := storeF64(src.data)
		for i := 0; i < n; i++ {
			if xs[i+i*n] != 1 {
				return
			}
		}
		out.perm = true
	}
}

// gatherValue builds a value of v's kind from the elements at pos.
func gatherValue(v Value, pos []int, rd []int) Value {
	switch x := v.(type) {
	case *Array:
		out := newArray(x.class, rd, x.data.gather(pos))
		out.dq = x.dq
		if n := narrowArr(out); n != nil {
			return n
		}
		return out
	case *Cell:
		data := gatherSlice(x.data, pos)
		shareAll(data)
		return &Cell{dims: rd, data: data}
	case *Struct:
		out := &Struct{dims: rd, keys: append([]string(nil), x.keys...), vals: make([][]Value, len(x.keys))}
		for f := range x.keys {
			out.vals[f] = gatherSlice(x.vals[f], pos)
			shareAll(out.vals[f])
		}
		return out
	}
	return v
}

func squeezedEqual(a, b []int) bool {
	i, j := 0, 0
	for {
		for i < len(a) && a[i] == 1 {
			i++
		}
		for j < len(b) && b[j] == 1 {
			j++
		}
		if i >= len(a) || j >= len(b) {
			return i >= len(a) && j >= len(b)
		}
		if a[i] != b[j] {
			return false
		}
		i++
		j++
	}
}

func resizeErr() *Error {
	return errID(IDOutOfBounds, "Invalid resizing operation or ambiguous assignment to an out-of-bounds array element")
}

// planAssign computes, for v(idx...) = rhs, the dimensions of the result and
// the linear destination positions within them. all reports the A(:) = X
// form (every element, pos nil). rdims are the dimensions of rhs.
func planAssign(dims []int, idx []Idx, rdims []int) (nd []int, pos []int, all bool, err error) {
	k := len(idx)
	rn := numelOf(rdims)
	if k == 0 {
		return nil, nil, false, errf("invalid empty index list in indexed assignment")
	}
	if k == 1 {
		n := numelOf(dims)
		ix := idx[0]
		if ix.all {
			if rn != 1 && rn != n {
				return nil, nil, false, errID(IDNonconformant, "=: nonconformant arguments (op1 is %dx1, op2 is %s)", n, DimsString(rdims))
			}
			return dims, nil, true, nil
		}
		cnt := len(ix.pos)
		mx := 0
		for _, p := range ix.pos {
			if p < 0 {
				return nil, nil, false, oobErr(p+1, 0, 1, n, dims)
			}
			mx = max(mx, p+1)
		}
		if rn != 1 && rn != cnt {
			return nil, nil, false, errID(IDNonconformant, "=: nonconformant arguments (op1 is %dx1, op2 is %s)", cnt, DimsString(rdims))
		}
		if mx <= n {
			return dims, ix.pos, false, nil
		}
		switch {
		case len(dims) == 2 && dims[1] == 1 && dims[0] > 1:
			nd = []int{mx, 1}
		case len(dims) == 2 && (dims[0] == 1 || n == 0):
			nd = []int{1, mx}
		default:
			return nil, nil, false, resizeErr()
		}
		return nd, ix.pos, false, nil
	}
	ed := foldDims(dims, k)
	folded := len(dims) > k
	lhsNull := len(dims) == 2 && dims[0] == 0 && dims[1] == 0
	// Dimensions of rhs that colons over zero-length dimensions take when
	// the destination is empty: rhs non-singleton extents not claimed by
	// explicit subscripts, in order.
	var free []int
	if lhsNull && rn != 1 {
		used := mk[bool](len(idx))
		for _, d := range rdims {
			if d == 1 {
				continue
			}
			claimed := false
			for i, ix := range idx {
				if !ix.all && !used[i] && len(ix.pos) == d {
					used[i] = true
					claimed = true
					break
				}
			}
			if !claimed {
				free = append(free, d)
			}
		}
	}
	lists := make([][]int, k)
	cnt := make([]int, k)
	ne := make([]int, k)
	grew := false
	for i, ix := range idx {
		ne[i] = ed[i]
		if ix.all {
			cnt[i] = ed[i]
			if ed[i] == 0 && lhsNull && rn != 1 {
				if len(free) > 0 {
					cnt[i] = free[0]
					free = free[1:]
				} else if rn != 0 {
					cnt[i] = 1
				}
				if cnt[i] != ed[i] {
					ne[i] = cnt[i]
					grew = true
				}
			}
			continue
		}
		for _, p := range ix.pos {
			if p < 0 {
				return nil, nil, false, oobErr(p+1, i, k, ed[i], dims)
			}
			if p+1 > ne[i] {
				ne[i] = p + 1
				grew = true
			}
		}
		lists[i] = ix.pos
		cnt[i] = len(ix.pos)
	}
	if rn != 1 && !squeezedEqual(cnt, rdims) {
		return nil, nil, false, errID(IDNonconformant, "=: nonconformant arguments (op1 is %s, op2 is %s)", DimsString(normDims(cnt)), DimsString(rdims))
	}
	nd = dims
	if grew {
		if folded {
			return nil, nil, false, resizeErr()
		}
		nd = normDims(ne)
	}
	return nd, subsToLinear(ne, lists), false, nil
}

// IndexAssign implements v(idx...) = rhs and returns the new value; v is not
// modified. Arrays grow as needed and are padded with the class's zero (0,
// false, "\0", [] for cells, empty fields for structs). v may be nil (an
// undefined variable), which behaves like [].
//
// Class rules: an empty double [] adopts the class of rhs; otherwise an
// integer class wins (the destination's if both are integers), then single,
// char only if both are char, logical only if both are logical, else
// double. Complex widens. A cell destination accepts a cell rhs (or wraps any
// other value); a struct destination needs a struct rhs with the same
// fields.
//
// This function does not treat rhs == [] as deletion; the interpreter calls
// Delete for `x(idx) = []`.
func IndexAssign(v Value, idx []Idx, rhs Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	return indexAssign(v, idx, rhs, false)
}

// IndexAssignInPlace is IndexAssign that reuses and mutates v's storage when
// v is not marked shared (see the package documentation). v must not be used
// afterwards. Appending one element at a time to a vector is amortised O(1).
// On error v is unchanged.
func IndexAssignInPlace(v Value, idx []Idx, rhs Value) (_ Value, err error) {
	defer RecoverAlloc(&err)
	return indexAssign(v, idx, rhs, true)
}

func indexAssign(v Value, idx []Idx, rhs Value, inPlace bool) (Value, error) {
	if rhs == nil {
		return nil, errf("invalid use of undefined value")
	}
	if v == nil {
		v = nullMatrix
	}
	switch x := v.(type) {
	case *Array:
		r, ok := rhs.(*Array)
		if !ok {
			if x.Numel() == 0 {
				switch rhs.(type) {
				case *Cell:
					return indexAssign(&Cell{dims: append([]int(nil), x.dims...)}, idx, rhs, true)
				case *Struct:
					return indexAssign(&Struct{dims: append([]int(nil), x.dims...)}, idx, rhs, true)
				}
			}
			return nil, errf("operator =: no conversion for assignment of '%s' to indexed '%s'", TypeName(rhs), assignTypeName(v))
		}
		return assignArray(x, idx, r, inPlace)
	case *Cell:
		c := x
		if !inPlace || c.isShared() {
			c = c.cloneCell()
		}
		var err error
		if rc, ok := rhs.(*Cell); ok {
			shareAll(rc.data)
			err = c.assignElems(idx, rc.dims, rc.data)
		} else {
			// UNVERIFIED: Octave stores a non-cell rhs as the element
			// (c(2) = 5 gives {.., 5}).
			err = c.assignElems(idx, []int{1, 1}, []Value{rhs})
		}
		if err != nil {
			return nil, err
		}
		return c, nil
	case *Struct:
		t, ok := rhs.(*Struct)
		if !ok {
			return nil, errf("invalid structure assignment")
		}
		if _, _, _, err := planAssign(x.dims, idx, t.dims); err != nil {
			return nil, err
		}
		s := x
		if !inPlace || s.isShared() {
			s = s.cloneStruct()
		}
		if s.Numel() == 0 && len(s.keys) == 0 {
			for _, k := range t.keys {
				s.addField(k)
			}
		}
		if !s.sameFields(t) {
			return nil, errf("incompatible fields in struct assignment")
		}
		if err := s.assignElems(idx, t); err != nil {
			return nil, err
		}
		return s, nil
	}
	return nil, errf("invalid use of a %s in indexed assignment", TypeName(v))
}

// assignClass returns the class of A after A(idx) = R. The class of A is
// kept and R converted to it (a double stored into a logical array
// becomes true or false, into a char array a character), with these
// exceptions: an empty double [] adopts the class of R; a char A becomes
// double when R is an integer or single; a complex R widens a char or
// logical A to double.
func assignClass(a, r *Array) Class {
	ac, rc := a.class, r.class
	switch {
	case a.Numel() == 0 && ac == Double && !a.IsComplex():
		return rc
	case r.IsComplex() && (ac == Char || ac == Logical):
		return Double
	case ac == Char && (rc.IsInteger() || rc == Single):
		return Double
	}
	return ac
}

// assignTypeName names the destination of an indexed assignment in the
// "no conversion" error; a string is a "matrix" there.
func assignTypeName(v Value) string {
	if x, ok := v.(*Array); ok && x.class == Char {
		return "matrix"
	}
	return TypeName(v)
}

func assignArray(a *Array, idx []Idx, r *Array, inPlace bool) (Value, error) {
	tc := assignClass(a, r)
	cplx := a.IsComplex() || r.IsComplex()
	if cplx && !tc.IsFloat() {
		return nil, errf("operator =: no conversion for assignment of '%s' to indexed '%s'", TypeName(r), assignTypeName(a))
	}
	nd, pos, all, err := planAssign(a.dims, idx, r.dims)
	if err != nil {
		return nil, err
	}
	dst := a
	if a.class != tc || a.IsComplex() != cplx {
		dst = newArray(tc, append([]int(nil), a.dims...), convertStore(a, tc, cplx))
		dst.dq = a.dq
	} else if !inPlace || a.isShared() {
		dst = a.cloneArr()
	}
	dst.rng, dst.diag, dst.perm = nil, false, false // a modified range or diagonal matrix is an ordinary array
	src := r.data
	if r.class != tc || r.IsComplex() != cplx {
		src = convertStore(r, tc, cplx)
	} else if r.class == Char && tc == Char && r.dq {
		dst.dq = true
	}
	if !dimsEqual(nd, dst.dims) {
		dst.data = dst.data.resize(dst.dims, nd)
		dst.dims = append([]int(nil), nd...)
	}
	if all {
		dst.data.fillAll(src)
	} else {
		dst.data.scatter(pos, src)
	}
	if cplx && !r.IsComplex() {
		if n := narrowArr(dst); n != nil {
			return n, nil
		}
	}
	return dst, nil
}

// Delete implements v(idx...) = []. With one subscript the selected
// elements are removed and the result is a row vector (a column if v is a
// column); `v(:) = []` gives 0x0. With several subscripts all but one must be
// colons (or cover their whole dimension) and the selected slices are
// removed.
func Delete(v Value, idx []Idx) (_ Value, err error) {
	defer RecoverAlloc(&err)
	if v == nil {
		return nil, errf("invalid use of undefined value")
	}
	if _, ok := v.(*FuncHandle); ok {
		return nil, errf("invalid use of a function handle in indexed assignment")
	}
	dims := v.Dims()
	k := len(idx)
	if k == 0 {
		return nil, errf("invalid empty index list in indexed assignment")
	}
	if k == 1 {
		n := numelOf(dims)
		ix := idx[0]
		if ix.all {
			return gatherValue(v, []int{}, []int{0, 0}), nil
		}
		if len(ix.pos) == 0 {
			return v, nil
		}
		for _, p := range ix.pos {
			if p < 0 {
				return nil, badIdxErr(strconv.Itoa(p + 1))
			}
		}
		keep, err := complement(ix.pos, n, func(p int) *Error {
			return errID(IDOutOfBounds, "A(I) = []: index out of bounds: value %d out of bound %d", p, n)
		})
		if err != nil {
			return nil, err
		}
		// Deleting one contiguous run from a matrix gives a row; any
		// other selection gives a column. A vector keeps its orientation.
		rd := []int{1, len(keep)}
		switch {
		case len(dims) == 2 && dims[1] == 1 && dims[0] != 1:
			rd = []int{len(keep), 1}
		case len(dims) == 2 && dims[0] == 1:
		default:
			contiguous := true
			first := true
			prevGone := false
			runs := 0
			for i, j := 0, 0; i < n; i++ {
				gone := j >= len(keep) || keep[j] != i
				if !gone {
					j++
				}
				if gone && (first || !prevGone) {
					runs++
				}
				first = false
				prevGone = gone
			}
			contiguous = runs <= 1
			if !contiguous {
				rd = []int{len(keep), 1}
			}
		}
		return gatherValue(v, keep, rd), nil
	}
	ed := foldDims(dims, k)
	which := -1
	var keepW []int
	nonColon := 0
	for _, ix := range idx {
		if !ix.all {
			nonColon++
		}
	}
	if nonColon > 1 {
		return nil, errf("a null assignment can only have one non-colon index")
	}
	for i, ix := range idx {
		if ix.all {
			continue
		}
		if len(ix.pos) == 0 {
			return v, nil
		}
		for _, p := range ix.pos {
			if p < 0 {
				return nil, &Error{ID: IDBadIndex, Msg: "index " + subPos(p+1, i, k) + ": " + badIdxMsg, IdxVal: strconv.Itoa(p + 1)}
			}
		}
		keep, err := complement(ix.pos, ed[i], func(p int) *Error {
			return errID(IDOutOfBounds, "A(..,I,..) = []: index out of bounds: value %d out of bound %d", p, ed[i])
		})
		if err != nil {
			return nil, err
		}
		which, keepW = i, keep
	}
	lists := make([][]int, k)
	rd := append([]int(nil), ed...)
	if which < 0 {
		// Only colons: everything goes; the first dimension becomes 0.
		rd[0] = 0
		return gatherValue(v, []int{}, normDims(rd)), nil
	}
	lists[which] = keepW
	rd[which] = len(keepW)
	return gatherValue(v, subsToLinear(ed, lists), normDims(rd)), nil
}

// DeleteInPlace is Delete for callers following the ownership protocol. It
// currently always builds a new value (deletion is O(n) anyway); v must not
// be used afterwards.
func DeleteInPlace(v Value, idx []Idx) (Value, error) { return Delete(v, idx) }

// complement returns the positions in [0,n) not listed in del, validating
// del.
func complement(del []int, n int, oob func(p int) *Error) ([]int, error) {
	gone := mk[bool](n)
	cnt := 0
	for _, p := range del {
		if p < 0 || p >= n {
			return nil, oob(p + 1)
		}
		if !gone[p] {
			gone[p] = true
			cnt++
		}
	}
	keep := mkCap[int](0, n-cnt)
	for i, g := range gone {
		if !g {
			keep = append(keep, i)
		}
	}
	return keep, nil
}
