package builtin

import (
	"encoding/binary"
	"math"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// Array family: sorting and set operations.

func registerArrSortSet(in *interp.Interp) {
	regM(in, arrSort, "sort")
	regM(in, arrSortrows, "sortrows")
	regM(in, arrIssorted, "issorted")
	regM(in, arrUnique, "unique")
	regM(in, arrSetOp, "union", "intersect", "setdiff", "setxor")
	regM(in, arrIsmember, "ismember")
}

func arrSort(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	v := c.Args[0]
	desc := false
	dim := -1
	seenMode := false
	for i := 1; i < len(c.Args); i++ {
		if value.IsString(c.Args[i]) {
			s, _ := value.StringValue(c.Args[i])
			switch s {
			case "ascend":
				desc = false
			case "descend":
				desc = true
			default:
				return nil, c.Errorf(`MODE must be either "ascend" or "descend"`)
			}
			seenMode = true
			continue
		}
		if seenMode {
			return nil, c.Errorf("DIM argument must precede MODE argument")
		}
		d, err := arrDimArg(c, i)
		if err != nil {
			return nil, c.Errorf("DIM must be a positive scalar integer")
		}
		dim = d
	}
	o, err := arrOrderOf(c, v)
	if err != nil {
		return nil, err
	}
	if dim < 0 {
		dim = arrDefaultDim(v.Dims())
	}
	cmp := o.cmp
	if desc {
		cmp = func(i, j int) int { return o.cmp(j, i) }
	}
	if v.Numel() == 0 {
		// Nothing to order (possibly with huge empty dimensions).
		out := []value.Value{v}
		if c.Nargout == 2 {
			out = append(out, value.Zeros(value.Double, v.Dims()...))
		}
		return out, nil
	}
	f := arrFibersOf(v.Dims(), dim)
	tk := ticker{c: c}
	if xa, ok := v.(*value.Array); ok && c.Nargout < 2 && xa.Class().IsFloat() && !xa.IsComplex() {
		// Values only: sort the data itself, one copy plus the merge
		// buffer instead of permutation tables.
		if err := allocN(xa.Numel(), 2*szFloat); err != nil {
			return nil, err
		}
		xs := append([]float64(nil), xa.Float64s()...)
		var sortErr error
		var fb []float64
		if f.stride != 1 {
			fb = make([]float64, f.n)
		}
		err = f.each(tk.tick, func(base int) {
			if sortErr != nil {
				return
			}
			if f.stride == 1 {
				sortErr = sortFloatsNaN(xs[base:base+f.n], desc, c.Poll)
				return
			}
			for i := range fb {
				fb[i] = xs[base+i*f.stride]
			}
			sortErr = sortFloatsNaN(fb, desc, c.Poll)
			for i, x := range fb {
				xs[base+i*f.stride] = x
			}
		})
		if err == nil {
			err = sortErr
		}
		if err != nil {
			return nil, err
		}
		r, err := arrFromFloats(xa.Dims(), xs, xa.Class())
		return one(r), err
	}
	// Permutation tables, the merge buffer and the gathered result.
	if err := allocN(v.Numel(), 5*szInt); err != nil {
		return nil, err
	}
	pos := make([]int, v.Numel())
	idx := make([]float64, v.Numel())
	buf := make([]int, f.n)
	var sortErr error
	err = f.each(tk.tick, func(base int) {
		if sortErr != nil {
			return
		}
		for i := range buf {
			buf[i] = base + i*f.stride
		}
		sortErr = sortPermPoll(buf, cmp, c.Poll)
		for i, p := range buf {
			q := base + i*f.stride
			pos[q] = p
			idx[q] = float64((p-base)/f.stride + 1)
		}
	})
	if err == nil {
		err = sortErr
	}
	if err != nil {
		return nil, err
	}
	s, err := arrGather(v, pos, v.Dims())
	if err != nil {
		return nil, err
	}
	out := []value.Value{s}
	if c.Nargout == 2 {
		out = append(out, value.New(append([]int(nil), v.Dims()...), idx))
	}
	return out, nil
}

// arrRowsOf returns rows sel (0-based) of the 2-D value v.
func arrRowsOf(v value.Value, sel []int) (value.Value, error) {
	p1 := make([]int, len(sel))
	for i, p := range sel {
		p1[i] = p + 1
	}
	return value.Index(v, []value.Idx{value.IdxInts(p1...), value.Colon()})
}

func arrSortrows(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	v := c.Args[0]
	d := v.Dims()
	if len(d) != 2 {
		return nil, c.Errorf("only cell arrays of character strings may be sorted")
	}
	o, err := arrOrderOf(c, v)
	if err != nil {
		return nil, err
	}
	m, n := d[0], d[1]
	type colSpec struct {
		col  int
		sign int
	}
	var specs []colSpec
	if len(c.Args) == 2 {
		xs, err := c.Floats(1)
		if err != nil {
			return nil, c.Errorf("invalid column specification")
		}
		for _, x := range xs {
			k := int(math.Abs(x))
			if x != math.Trunc(x) || k < 1 || k > n {
				return nil, c.Errorf("invalid column specification")
			}
			sg := 1
			if x < 0 {
				sg = -1
			}
			specs = append(specs, colSpec{k - 1, sg})
		}
	} else {
		for k := 0; k < n; k++ {
			specs = append(specs, colSpec{k, 1})
		}
	}
	perm := make([]int, m)
	for i := range perm {
		perm[i] = i
	}
	if err := sortPermPoll(perm, func(i, j int) int {
		for _, s := range specs {
			if r := o.cmp(i+s.col*m, j+s.col*m); r != 0 {
				return r * s.sign
			}
		}
		return 0
	}, c.Poll); err != nil {
		return nil, err
	}
	s, err := arrRowsOf(v, perm)
	if err != nil {
		return nil, err
	}
	out := []value.Value{s}
	if c.Nargout == 2 {
		out = append(out, arrIndexVec(perm, false))
	}
	return out, nil
}

func arrIssorted(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	v := c.Args[0]
	mode := "ascend"
	rows := false
	for i := 1; i < len(c.Args); i++ {
		s, err := c.String(i)
		if err != nil {
			return nil, c.Errorf("second argument must be a string")
		}
		switch s {
		case "rows":
			rows = true
		case "ascend", "ascending":
			mode = "ascend"
		case "descend", "descending":
			mode = "descend"
		case "either":
			mode = "either"
		default:
			return nil, c.Errorf(`MODE must be "ascend", "descend", or "either"`)
		}
	}
	o, err := arrOrderOf(c, v)
	if err != nil {
		return nil, err
	}
	if rows {
		d := v.Dims()
		if len(d) != 2 {
			return nil, c.Errorf("needs a 2-D object")
		}
		o = o.rows(d[0], d[1])
	} else if !arrIsVector(v) && v.Numel() != 0 {
		return nil, c.Errorf("needs a vector")
	}
	asc, desc := true, true
	for i := 0; i+1 < o.n; i++ {
		switch r := o.cmp(i, i+1); {
		case r > 0:
			asc = false
		case r < 0:
			desc = false
		}
	}
	res := asc
	switch mode {
	case "descend":
		res = desc
	case "either":
		res = asc || desc
	}
	return one(value.Bool(res)), nil
}

// arrSetOpts parses the trailing option strings of the set functions.
type arrSetOpts struct {
	rows, stable, legacy, first, last bool
}

func arrParseSetOpts(c *interp.Call, args []value.Value, allowFirstLast bool) (arrSetOpts, error) {
	var o arrSetOpts
	for _, a := range args {
		s, err := value.StringValue(a)
		if err != nil || !value.IsString(a) {
			return o, c.Errorf("options must be strings")
		}
		switch s {
		case "rows":
			o.rows = true
		case "sorted":
			o.stable = false
		case "stable":
			o.stable = true
		case "legacy":
			o.legacy = true
		case "first", "last":
			if !allowFirstLast {
				return o, c.Errorf(`invalid option: %s`, s)
			}
			o.first, o.last = s == "first", s == "last"
		default:
			return o, c.Errorf(`invalid option: %s`, s)
		}
	}
	return o, nil
}

func arrSetOperand(c *interp.Call, v value.Value) error {
	switch v.(type) {
	case *value.Array:
		return nil
	case *value.Cell:
		if arrIsCellStr(v) {
			return nil
		}
	}
	return c.Errorf("A and B must be arrays or cell arrays of strings")
}

func arrUnique(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	if err := c.NArgout(3); err != nil {
		return nil, err
	}
	v := c.Args[0]
	opts, err := arrParseSetOpts(c, c.Args[1:], true)
	if err != nil {
		return nil, err
	}
	switch v.(type) {
	case *value.Array:
	case *value.Cell:
		if !arrIsCellStr(v) {
			return nil, c.Errorf("X must be an array or cell array of strings")
		}
		opts.rows = false
	default:
		return nil, c.Errorf("X must be an array or cell array of strings")
	}
	d := v.Dims()
	if opts.rows && (len(d) != 2) {
		return nil, c.Errorf(`"rows" is only valid for 2-D arrays`)
	}
	o, err := arrOrderOf(c, v)
	if err != nil {
		return nil, err
	}
	if opts.rows {
		o = o.rows(d[0], d[1])
	}
	groups, err := o.groups()
	if err != nil {
		return nil, err
	}
	useLast := opts.last || (opts.legacy && !opts.first)
	if opts.stable {
		gp := make([]int, len(groups))
		for i := range gp {
			gp[i] = i
		}
		if err := sortPermPoll(gp, func(a, b int) int { return groups[a][0] - groups[b][0] }, c.Poll); err != nil {
			return nil, err
		}
		sortedGroups := make([][]int, len(groups))
		for i, g := range gp {
			sortedGroups[i] = groups[g]
		}
		groups = sortedGroups
	}
	reps := make([]int, len(groups))
	jmap := make([]int, o.n)
	utk := ticker{c: c}
	for g, members := range groups {
		if err := utk.tick(); err != nil {
			return nil, err
		}
		reps[g] = members[0]
		if useLast {
			reps[g] = members[len(members)-1]
		}
		for _, i := range members {
			jmap[i] = g
		}
	}
	isRow := len(d) == 2 && d[0] == 1
	var u value.Value
	switch {
	case opts.rows:
		u, err = arrRowsOf(v, reps)
	case len(d) == 2 && d[0] == 0 && d[1] == 0:
		u = v
	case v.Numel() == 0:
		// Any other empty input gives an empty column.
		u, err = arrGather(v, nil, []int{0, 1})
	case isRow:
		u, err = arrGather(v, reps, []int{1, len(reps)})
	default:
		u, err = arrGather(v, reps, []int{len(reps), 1})
	}
	if err != nil {
		return nil, err
	}
	out := []value.Value{u}
	idxRow := opts.legacy && isRow && !opts.rows
	if c.Nargout >= 2 {
		out = append(out, arrSetIndex(reps, idxRow, v))
	}
	if c.Nargout >= 3 {
		out = append(out, arrSetIndex(jmap, idxRow, v))
	}
	return out, nil
}

// arrSetIndex builds an index output; an index into a 0x0 input is 0x0.
func arrSetIndex(pos []int, row bool, src value.Value) value.Value {
	if d := src.Dims(); len(pos) == 0 && len(d) == 2 && d[0] == 0 && d[1] == 0 {
		return value.Empty()
	}
	return arrIndexVec(pos, row)
}

func arrIsEmpty00(v value.Value) bool {
	d := v.Dims()
	return len(d) == 2 && d[0] == 0 && d[1] == 0
}

// arrSetOp implements union, intersect, setdiff and setxor.
func arrSetOp(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	maxOut := 3
	if c.Name == "setdiff" {
		maxOut = 2
	}
	if err := c.NArgout(maxOut); err != nil {
		return nil, err
	}
	opts, err := arrParseSetOpts(c, c.Args[2:], false)
	if err != nil {
		return nil, err
	}
	a, b := c.Args[0], c.Args[1]
	_, aCell := a.(*value.Cell)
	_, bCell := b.(*value.Cell)
	if aCell || bCell {
		// A string combined with a cellstr is a one-element cellstr.
		if !aCell && value.IsString(a) {
			a = value.CellRow(a)
		}
		if !bCell && value.IsString(b) {
			b = value.CellRow(b)
		}
		if !arrIsCellStr(a) || !arrIsCellStr(b) {
			return nil, c.Errorf("cell array of strings cannot be combined with a nonstring value")
		}
		opts.rows = false
	}
	if err := arrSetOperand(c, a); err != nil {
		return nil, err
	}
	if err := arrSetOperand(c, b); err != nil {
		return nil, err
	}
	var all value.Value
	var na int
	ncols := 0
	if opts.rows {
		ad, bd := a.Dims(), b.Dims()
		if len(ad) != 2 || len(bd) != 2 {
			return nil, c.Errorf("A and B must be 2-dimensional matrices with \"rows\"")
		}
		if ad[1] != bd[1] && a.Numel() != 0 && b.Numel() != 0 {
			return nil, c.Errorf("number of columns in A and B must match")
		}
		switch {
		case a.Numel() == 0 && ad[1] != bd[1]:
			all, na = b, 0
		case b.Numel() == 0 && ad[1] != bd[1]:
			all, na = a, ad[0]
		default:
			if all, err = value.VertCat(a, b); err != nil {
				return nil, err
			}
			na = ad[0]
		}
		ncols = all.Dims()[1]
	} else {
		if all, err = value.VertCat(value.Flatten(a), value.Flatten(b)); err != nil {
			return nil, err
		}
		na = a.Numel()
	}
	o, err := arrOrderOf(c, all)
	if err != nil {
		return nil, err
	}
	if opts.rows {
		o = o.rows(all.Dims()[0], ncols)
	}
	groups, err := o.groups()
	if err != nil {
		return nil, err
	}
	var sel, ia, ib []int
	tk := ticker{c: c}
	for _, g := range groups {
		if err := tk.tick(); err != nil {
			return nil, err
		}
		// Members are in increasing index order: those of A first.
		nA := 0
		for _, i := range g {
			if i < na {
				nA++
			}
		}
		firstB := -1
		if nA < len(g) {
			firstB = g[nA]
		}
		switch c.Name {
		case "union":
			sel = append(sel, g[0])
		case "intersect":
			if nA > 0 && firstB >= 0 {
				sel = append(sel, g[0])
				ib = append(ib, firstB-na)
			}
		case "setdiff":
			if firstB < 0 {
				sel = append(sel, g[0])
			}
		case "setxor":
			if nA == 0 || firstB < 0 {
				sel = append(sel, g[0])
			}
		}
	}
	if opts.stable {
		if c.Name == "intersect" {
			order := make([]int, len(sel))
			for i := range order {
				order[i] = i
			}
			if err := sortPermPoll(order, func(x, y int) int { return sel[x] - sel[y] }, c.Poll); err != nil {
				return nil, err
			}
			s2, b2 := make([]int, len(sel)), make([]int, len(sel))
			for i, k := range order {
				s2[i], b2[i] = sel[k], ib[k]
			}
			sel, ib = s2, b2
		} else {
			if err := sortPermPoll(sel, func(x, y int) int { return x - y }, c.Poll); err != nil {
				return nil, err
			}
		}
	}
	if c.Name == "intersect" {
		ia = sel
	} else {
		for _, i := range sel {
			if i < na {
				ia = append(ia, i)
			} else {
				ib = append(ib, i-na)
			}
		}
	}
	// Result orientation.
	rowLike := func(v value.Value) bool { return arrIsRowVec(v) || v.Numel() == 0 }
	isRow := rowLike(a) && rowLike(b)
	switch c.Name {
	case "setdiff":
		isRow = arrIsRowVec(a)
	case "union", "setxor":
		// Observed: union([], [1 2]) is a column and union([], []) is
		// 0x1 - only two row vectors give a row.
		isRow = arrIsRowVec(a) && arrIsRowVec(b)
	}
	var res value.Value
	switch {
	case opts.rows:
		res, err = arrRowsOf(all, sel)
	case len(sel) == 0 && c.Name != "union" && ((arrIsEmpty00(a) && (arrIsEmpty00(b) || c.Name == "setdiff")) ||
		(c.Name == "intersect" && (a.Numel() == 0 || b.Numel() == 0))):
		res, err = arrGather(all, nil, []int{0, 0})
	case isRow:
		res, err = arrGather(all, sel, []int{1, len(sel)})
	default:
		res, err = arrGather(all, sel, []int{len(sel), 1})
	}
	if err != nil {
		return nil, err
	}
	out := []value.Value{res}
	if c.Nargout >= 2 {
		out = append(out, arrIndexVec(ia, false))
	}
	if c.Nargout >= 3 {
		out = append(out, arrIndexVec(ib, false))
	}
	return out, nil
}

func arrFloatKey(buf []byte, x float64) []byte {
	if x == 0 {
		x = 0 // -0 and +0 are the same member
	}
	return binary.LittleEndian.AppendUint64(buf, math.Float64bits(x))
}

func arrIsmember(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	rows := false
	if len(c.Args) == 3 {
		s, err := c.String(2)
		if err != nil || s != "rows" {
			return nil, c.Errorf(`third argument must be "rows"`)
		}
		rows = true
	}
	a, s := c.Args[0], c.Args[1]
	result := func(dims []int, tf []bool, idx []float64) ([]value.Value, error) {
		out := []value.Value{value.New(append([]int(nil), dims...), tf)}
		if c.Nargout == 2 {
			out = append(out, value.New(append([]int(nil), dims...), idx))
		}
		return out, nil
	}
	_, aCell := a.(*value.Cell)
	_, sCell := s.(*value.Cell)
	if aCell || sCell {
		if !sCell {
			if !value.IsString(s) {
				return nil, c.Errorf("A and B must be arrays or cell arrays of strings")
			}
			s = value.CellRow(s)
		}
		if !arrIsCellStr(s) {
			return nil, c.Errorf("A and B must be arrays or cell arrays of strings")
		}
		set, _ := value.CellStrings(s)
		first := make(map[string]int, len(set))
		for i, str := range set {
			first[str] = i + 1 // the last occurrence wins, as in Octave
		}
		var keys []string
		var oks []bool
		dims := []int{1, 1}
		if ac, ok := a.(*value.Cell); ok {
			dims = ac.Dims()
			for i := 0; i < ac.Numel(); i++ {
				str, err := value.StringValue(ac.Peek(i))
				keys = append(keys, str)
				oks = append(oks, err == nil && value.IsString(ac.Peek(i)))
			}
		} else {
			if !value.IsString(a) {
				return nil, c.Errorf("A and B must be arrays or cell arrays of strings")
			}
			str, err := value.StringValue(a)
			keys, oks = []string{str}, []bool{err == nil}
		}
		tf := make([]bool, len(keys))
		idx := make([]float64, len(keys))
		for i, k := range keys {
			if p, ok := first[k]; ok && oks[i] {
				tf[i], idx[i] = true, float64(p)
			}
		}
		return result(dims, tf, idx)
	}
	aa, aok := a.(*value.Array)
	sa, sok := s.(*value.Array)
	if !aok || !sok {
		return nil, c.Errorf("A and B must be arrays or cell arrays of strings")
	}
	az, sz := aa.Complex128s(), sa.Complex128s()
	key := func(buf []byte, z complex128) ([]byte, bool) {
		if real(z) != real(z) || imag(z) != imag(z) {
			return buf, false
		}
		return arrFloatKey(arrFloatKey(buf, real(z)), imag(z)), true
	}
	if rows {
		ad, sd := aa.Dims(), sa.Dims()
		if len(ad) != 2 || len(sd) != 2 {
			return nil, c.Errorf("A and S must be 2-dimensional matrices with \"rows\"")
		}
		if ad[1] != sd[1] {
			return nil, c.Errorf("number of columns in A and S must match")
		}
		rowKey := func(zs []complex128, m, i int) (string, bool) {
			var buf []byte
			for k := 0; k < ad[1]; k++ {
				var ok bool
				if buf, ok = key(buf, zs[i+k*m]); !ok {
					return "", false
				}
			}
			return string(buf), true
		}
		first := make(map[string]int, sd[0])
		for i := 0; i < sd[0]; i++ {
			if k, ok := rowKey(sz, sd[0], i); ok {
				if _, dup := first[k]; !dup {
					first[k] = i + 1
				}
			}
		}
		tf := make([]bool, ad[0])
		idx := make([]float64, ad[0])
		for i := range tf {
			if k, ok := rowKey(az, ad[0], i); ok {
				if p, found := first[k]; found {
					tf[i], idx[i] = true, float64(p)
				}
			}
		}
		return result([]int{ad[0], 1}, tf, idx)
	}
	first := make(map[string]int, len(sz))
	var buf []byte
	tk := ticker{c: c}
	for i, z := range sz {
		if err := tk.tick(); err != nil {
			return nil, err
		}
		var ok bool
		if buf, ok = key(buf[:0], z); ok {
			first[string(buf)] = i + 1 // the last occurrence wins, as in Octave
		}
	}
	tf := make([]bool, len(az))
	idx := make([]float64, len(az))
	for i, z := range az {
		if err := tk.tick(); err != nil {
			return nil, err
		}
		var ok bool
		if buf, ok = key(buf[:0], z); ok {
			if p, found := first[string(buf)]; found {
				tf[i], idx[i] = true, float64(p)
			}
		}
	}
	return result(aa.Dims(), tf, idx)
}
