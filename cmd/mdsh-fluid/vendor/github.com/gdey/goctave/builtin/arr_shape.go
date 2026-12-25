package builtin

import (
	"math"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// Array family: reshaping, flipping, rotating, shifting, subscript
// conversion and size queries.

func registerArrShape(in *interp.Interp) {
	regM(in, arrReshape, "reshape")
	regM(in, arrSqueeze, "squeeze")
	regM(in, arrPermute, "permute", "ipermute")
	regM(in, arrShiftdim, "shiftdim")
	regM(in, arrFlip, "flip", "fliplr", "flipud")
	regM(in, arrRot90, "rot90")
	regM(in, arrCircshift, "circshift")
	regM(in, arrSizeEqual, "size_equal")
	regM(in, arrSub2ind, "sub2ind")
	regM(in, arrInd2sub, "ind2sub")
	regM(in, arrCommonSize, "common_size")
}

func arrReshape(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	v := c.Args[0]
	var dims []int
	toDim := func(x float64) (int, error) {
		if x != x {
			return 0, c.Errorf("SIZE must be integers")
		}
		x = math.Trunc(x) // a fractional size is truncated
		if x < 0 {
			return 0, c.Errorf("SIZE must be non-negative")
		}
		if x > 1<<40 {
			return 0, c.ErrorID("Octave:out-of-memory", "out of memory or dimension too large for Octave's index type")
		}
		return int(x), nil
	}
	if len(c.Args) == 2 {
		xs, err := c.Floats(1)
		if err != nil {
			return nil, c.Errorf("SIZE must be numeric")
		}
		if len(xs) < 2 {
			return nil, c.Errorf("SIZE must have 2 or more dimensions")
		}
		for _, x := range xs {
			d, err := toDim(x)
			if err != nil {
				return nil, err
			}
			dims = append(dims, d)
		}
	} else {
		hole := false
		for i := 1; i < len(c.Args); i++ {
			a, ok := c.Args[i].(*value.Array)
			if !ok {
				return nil, c.Errorf("SIZE must be numeric")
			}
			switch a.Numel() {
			case 0:
				if hole {
					return nil, c.Errorf("only a single dimension can be unknown")
				}
				hole = true
				dims = append(dims, -1)
			case 1:
				d, err := toDim(a.Float(0))
				if err != nil {
					return nil, err
				}
				dims = append(dims, d)
			default:
				return nil, c.Errorf("SIZE must be a scalar or empty")
			}
		}
	}
	r, err := value.Reshape(v, dims...)
	return one(r), err
}

func arrSqueeze(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	return one(value.Squeeze(c.Args[0])), nil
}

// arrShiftdim implements y = shiftdim(x), [y, ns] = shiftdim(x) (remove
// leading singleton dimensions) and shiftdim(x, n): rotate the dimensions
// left by n > 0, or add -n leading singleton dimensions for n < 0.
func arrShiftdim(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	x := c.Args[0]
	dims := x.Dims()
	nd := len(dims)
	lead := 0
	for lead < nd-1 && dims[lead] == 1 {
		lead++
	}
	if x.Numel() == 1 {
		lead = 0
	}
	n := lead
	if len(c.Args) == 2 {
		na, ok := c.Args[1].(*value.Array)
		if !ok || na.Numel() != 1 || na.Float(0) != math.Trunc(na.Float(0)) {
			return nil, c.Errorf("N must be a scalar integer")
		}
		n = int(na.Float(0))
	}
	var r value.Value = x
	var err error
	switch {
	case n < 0:
		nd2 := append(make([]int, 0, nd-n), dims...)
		shape := make([]int, -n, nd-n)
		for i := range shape {
			shape[i] = 1
		}
		r, err = value.Reshape(x, append(shape, nd2...)...)
	case n > 0:
		k := n % nd
		perm := make([]int, nd)
		for i := range perm {
			perm[i] = (i+k)%nd + 1
		}
		r, err = value.Permute(x, perm)
	}
	if err != nil {
		return nil, err
	}
	if c.Nargout >= 2 {
		return []value.Value{r, value.Scalar(float64(lead))}, nil
	}
	return one(r), nil
}

func arrPermute(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	xs, err := c.Floats(1)
	if err != nil {
		return nil, c.Errorf("PERM is not a valid permutation vector")
	}
	if len(xs) < len(c.Args[0].Dims()) {
		return nil, c.InvalidCall()
	}
	perm := make([]int, len(xs))
	seen := make([]bool, len(xs))
	for i, x := range xs {
		if x != math.Trunc(x) || x < 1 || int(x) > len(xs) {
			return nil, c.Errorf("PERM contains an invalid element")
		}
		if seen[int(x)-1] {
			return nil, c.Errorf("permutation vector cannot contain identical elements")
		}
		perm[i] = int(x)
		seen[perm[i]-1] = true
	}
	if c.Name == "ipermute" {
		inv := make([]int, len(perm))
		for i, p := range perm {
			inv[p-1] = i + 1
		}
		perm = inv
	}
	r, err := value.Permute(c.Args[0], perm)
	if err != nil {
		return nil, c.Errorf("PERM is not a valid permutation vector")
	}
	return one(r), nil
}

func arrContainer(c *interp.Call, v value.Value) error {
	if _, ok := v.(*value.FuncHandle); ok || v == nil {
		return c.Errorf("invalid argument of type 'function handle'")
	}
	return nil
}

func arrFlip(c *interp.Call) ([]value.Value, error) {
	hi := 1
	if c.Name == "flip" {
		hi = 2
	}
	if err := c.NArgs(1, hi); err != nil {
		return nil, err
	}
	v := c.Args[0]
	if err := arrContainer(c, v); err != nil {
		return nil, err
	}
	dim := 0
	switch c.Name {
	case "fliplr":
		dim = 1
	case "flip":
		dim = arrDefaultDim(v.Dims())
		if len(c.Args) == 2 {
			d, err := arrDimArg(c, 1)
			if err != nil {
				return nil, err
			}
			dim = d
		}
	}
	n := arrPadDims(v.Dims(), dim+1)[dim]
	r, err := arrRemapDim(v, dim, n, func(i int) int { return n - 1 - i }, nil)
	return one(r), err
}

func arrRot90(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	v := c.Args[0]
	if err := arrContainer(c, v); err != nil {
		return nil, err
	}
	d := v.Dims()
	if len(d) != 2 {
		return nil, c.Errorf("A must be a 2-D array")
	}
	k := 1
	if len(c.Args) == 2 {
		ka, ok := c.Args[1].(*value.Array)
		if !ok || ka.Numel() != 1 || ka.Float(0) != math.Trunc(ka.Float(0)) {
			return nil, c.Errorf("K must be a single real integer")
		}
		k = int(math.Mod(ka.Float(0), 4))
	}
	k = ((k % 4) + 4) % 4
	m, n := d[0], d[1]
	rm, rn := m, n
	if k%2 == 1 {
		rm, rn = n, m
	}
	if err := allocN(mulInt(m, n), szInt); err != nil {
		return nil, err
	}
	pos := make([]int, m*n)
	for j := 0; j < rn; j++ {
		for i := 0; i < rm; i++ {
			var si, sj int
			switch k {
			case 0:
				si, sj = i, j
			case 1: // counterclockwise: out(i,j) = in(j, n-1-i)
				si, sj = j, n-1-i
			case 2:
				si, sj = m-1-i, n-1-j
			default: // clockwise: out(i,j) = in(m-1-j, i)
				si, sj = m-1-j, i
			}
			pos[i+j*rm] = si + sj*m
		}
	}
	r, err := arrGather(v, pos, []int{rm, rn})
	return one(r), err
}

func arrCircshift(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	v := c.Args[0]
	if err := arrContainer(c, v); err != nil {
		return nil, err
	}
	xs, err := c.Floats(1)
	if err != nil {
		return nil, c.Errorf("N must be a vector of integers")
	}
	for _, x := range xs {
		if x != math.Trunc(x) || math.IsInf(x, 0) {
			return nil, c.Errorf("all values of N must be integers")
		}
	}
	if len(c.Args) == 3 {
		if d, ok := c.Args[2].(*value.Array); ok && d.Numel() == 1 && d.Float(0) > float64(len(v.Dims())) {
			return nil, c.Errorf("N must be a vector, no longer than the number of dimensions in X")
		}
	}
	if v.Numel() == 0 {
		return one(v), nil
	}
	shift := func(v value.Value, dim int, by float64) (value.Value, error) {
		n := arrPadDims(v.Dims(), dim+1)[dim]
		if n <= 1 {
			return v, nil
		}
		s := int(math.Mod(by, float64(n)))
		if s < 0 {
			s += n
		}
		if s == 0 {
			return v, nil
		}
		return arrRemapDim(v, dim, n, func(i int) int { return ((i-s)%n + n) % n }, nil)
	}
	if len(c.Args) == 3 {
		dim, err := arrDimArg(c, 2)
		if err != nil {
			return nil, err
		}
		if len(xs) != 1 {
			return nil, c.Errorf("N must be a scalar when DIM is also specified")
		}
		r, err := shift(v, dim, xs[0])
		return one(r), err
	}
	if len(xs) == 1 {
		r, err := shift(v, arrDefaultDim(v.Dims()), xs[0])
		return one(r), err
	}
	if len(xs) > len(v.Dims()) {
		return nil, c.Errorf("N must be a vector, no longer than the number of dimensions in X")
	}
	r := v
	for dim, x := range xs {
		if r, err = shift(r, dim, x); err != nil {
			return nil, err
		}
	}
	return one(r), nil
}

func arrSizeEqual(c *interp.Call) ([]value.Value, error) {
	for i := 1; i < len(c.Args); i++ {
		if !arrSameDims(c.Args[0].Dims(), c.Args[i].Dims()) {
			return one(value.Bool(false)), nil
		}
	}
	return one(value.Bool(true)), nil
}

// arrDimsVector reads the DIMS argument of sub2ind/ind2sub.
func arrDimsVector(c *interp.Call) ([]int, error) {
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.IsComplex() || a.Numel() == 0 || !arrIsVector(a) {
		return nil, c.Errorf("DIMS must contain integers")
	}
	xs := a.Float64s()
	dims := make([]int, len(xs))
	for i, x := range xs {
		if x != math.Trunc(x) || x < 0 || x > 1<<40 {
			return nil, c.Errorf("DIMS must contain integers")
		}
		dims[i] = int(x)
	}
	return dims, nil
}

// arrFoldDims folds dims to exactly n entries: trailing dimensions are
// multiplied into the last one, missing ones are 1.
func arrFoldDims(dims []int, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = 1
	}
	for i, d := range dims {
		if i < n {
			out[i] = d
		} else {
			out[n-1] *= d
		}
	}
	return out
}

func arrSub2ind(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	dims, err := arrDimsVector(c)
	if err != nil {
		return nil, err
	}
	nsub := len(c.Args) - 1
	fd := arrFoldDims(dims, nsub)
	var shape []int
	var out []float64
	stride := 1.0
	for k := 0; k < nsub; k++ {
		a, ok := c.Args[k+1].(*value.Array)
		if !ok || a.IsComplex() {
			return nil, c.Errorf("subscripts must be either integers 1 to (2^63)-1 or logicals")
		}
		xs := a.Float64s()
		if k == 0 {
			shape = a.Dims()
			out = make([]float64, len(xs))
			for i := range out {
				out[i] = 1
			}
		} else if !arrSameDims(shape, a.Dims()) {
			return nil, c.Errorf("all subscripts must be of the same size")
		}
		for i, x := range xs {
			// These are the interpreter's own index errors (no "sub2ind:").
			if x != math.Trunc(x) || x != x || x < 1 {
				return nil, interp.Errorf("Octave:bad-index",
					"index (%s%s%s): subscripts must be either integers 1 to (2^63)-1 or logicals",
					arrSubHead(k), mathNumText(x), arrSubTail(k, nsub))
			}
			if x > float64(fd[k]) {
				return nil, interp.Errorf("Octave:index-out-of-bounds", "index (%s%s%s): out of bound %d (dimensions are %s)",
					arrSubHead(k), mathNumText(x), arrSubTail(k, nsub), fd[k], value.DimsString(dims))
			}
			out[i] += (x - 1) * stride
		}
		stride *= float64(fd[k])
	}
	return one(value.New(append([]int(nil), shape...), out)), nil
}

func arrFmtIdx(x float64) string {
	return value.DimsString([]int{int(x)})
}

func arrSubHead(k int) string {
	s := ""
	for i := 0; i < k; i++ {
		s += "_,"
	}
	return s
}

func arrSubTail(k, n int) string {
	s := ""
	for i := k + 1; i < n; i++ {
		s += ",_"
	}
	if n == 1 {
		return ""
	}
	return s
}

func arrInd2sub(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	dims, err := arrDimsVector(c)
	if err != nil {
		return nil, err
	}
	a, ok := c.Args[1].(*value.Array)
	if !ok || a.IsComplex() {
		return nil, c.Errorf("invalid index")
	}
	xs := a.Float64s()
	nout := max(c.Nargout, 1)
	fd := arrFoldDims(dims, nout)
	total := 1.0
	for _, d := range dims {
		total *= float64(d)
	}
	outs := make([][]float64, nout)
	for k := range outs {
		outs[k] = make([]float64, len(xs))
	}
	for i, x := range xs {
		if x != math.Trunc(x) || x != x || x < 1 {
			return nil, c.ErrorID("Octave:bad-index", "invalid index index %s: subscripts must be either integers 1 to (2^63)-1 or logicals", mathNumText(x))
		}
		// An index beyond the array is not an error: the last
		// subscript absorbs the overflow.
		r := int(math.Min(x, 1<<52)) - 1
		for k := 0; k < nout; k++ {
			if k == nout-1 {
				outs[k][i] = float64(r + 1)
				break
			}
			if fd[k] == 0 {
				outs[k][i] = 1
				continue
			}
			outs[k][i] = float64(r%fd[k] + 1)
			r /= fd[k]
		}
	}
	res := make([]value.Value, nout)
	for k := range res {
		res[k] = value.New(append([]int(nil), a.Dims()...), outs[k])
	}
	return res, nil
}

func arrCommonSize(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	var dims []int
	ok := true
	for _, v := range c.Args {
		if v.Numel() == 1 {
			if _, isFn := v.(*value.FuncHandle); !isFn {
				continue
			}
		}
		if dims == nil {
			dims = v.Dims()
		} else if !arrSameDims(dims, v.Dims()) {
			ok = false
		}
	}
	out := make([]value.Value, 0, len(c.Args)+1)
	if !ok {
		out = append(out, value.Scalar(1))
		for _, v := range c.Args {
			out = append(out, value.Share(v))
		}
		return out[:max(min(c.Nargout, len(out)), 1)], nil
	}
	out = append(out, value.Scalar(0))
	for _, v := range c.Args {
		if dims != nil && v.Numel() == 1 && !arrSameDims(dims, v.Dims()) {
			if _, isFn := v.(*value.FuncHandle); !isFn {
				if err := allocN(arrNumel(dims), szInt); err != nil {
					return nil, err
				}
				e, err := arrGather(v, make([]int, arrNumel(dims)), dims)
				if err != nil {
					return nil, err
				}
				out = append(out, e)
				continue
			}
		}
		out = append(out, value.Share(v))
	}
	return out[:max(min(c.Nargout, len(out)), 1)], nil
}
