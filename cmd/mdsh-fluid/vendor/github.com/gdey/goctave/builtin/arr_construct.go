package builtin

import (
	"math"
	"sort"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// Array family: construction (linspace, repmat, grids, special matrices,
// diag/triu/tril, padding, accumarray, histc).

func registerArrConstruct(in *interp.Interp) {
	regM(in, arrLinspace, "linspace")
	regM(in, arrLogspace, "logspace")
	regM(in, arrRepmat, "repmat")
	regM(in, arrMeshgrid, "meshgrid")
	regM(in, arrNdgrid, "ndgrid")
	regM(in, arrMagic, "magic")
	regM(in, arrHilb, "hilb")
	regM(in, arrVander, "vander")
	regM(in, arrToeplitz, "toeplitz")
	regM(in, arrPascal, "pascal")
	regM(in, arrHankel, "hankel")
	regM(in, arrInvhilb, "invhilb")
	regM(in, arrHadamard, "hadamard")
	regM(in, arrRosser, "rosser")
	regM(in, arrWilkinson, "wilkinson")
	regM(in, arrGallery, "gallery")
	regM(in, arrDiag, "diag")
	regM(in, arrBlkdiag, "blkdiag")
	regM(in, arrTriu, "triu", "tril")
	regM(in, arrResize, "resize")
	regM(in, arrPad, "postpad", "prepad")
	regM(in, arrVec, "vec")
	regM(in, arrFull, "full")
	regM(in, arrSparse, "sparse")
	regM(in, arrIssparse, "issparse")
	regM(in, arrAccumarray, "accumarray")
	regM(in, arrHistc, "histc")
}

// arrSpaced computes n points from a to b for every (a, b) pair, one row
// per pair, in column-major order. The end points are exact and the
// interior is filled symmetrically from both ends (base + i*delta in the
// first half, limit - i*delta in the second), as Octave does.
func arrSpaced(as, bs []complex128, n int) []complex128 {
	rows := len(as)
	out := make([]complex128, rows*n)
	if n == 0 {
		return out
	}
	for r := range as {
		a, b := as[r], bs[r]
		isReal := imag(a) == 0 && imag(b) == 0
		var delta complex128
		if n > 1 {
			if isReal {
				delta = complex((real(b)-real(a))/float64(n-1), 0)
			} else {
				delta = (b - a) / complex(float64(n-1), 0)
			}
		}
		step := func(i int) complex128 {
			if isReal {
				return complex(float64(i)*real(delta), 0)
			}
			return complex(float64(i), 0) * delta
		}
		sub := func(x, y complex128) complex128 {
			if isReal {
				return complex(real(x)-real(y), 0)
			}
			return x - y
		}
		add := func(x, y complex128) complex128 {
			if isReal {
				return complex(real(x)+real(y), 0)
			}
			return x + y
		}
		out[r] = a
		for i := 1; i <= (n-1)/2; i++ {
			out[r+i*rows] = add(a, step(i))
			out[r+(n-1-i)*rows] = sub(b, step(i))
		}
		out[r+(n-1)*rows] = b
	}
	return out
}

// arrLinArgs reads the (start, end, n) arguments of linspace/logspace.
func arrLinArgs(c *interp.Call, defN int) (as, bs []complex128, n int, cls value.Class, err error) {
	if err = c.NArgs(2, 3); err != nil {
		return
	}
	a, aok := c.Args[0].(*value.Array)
	b, bok := c.Args[1].(*value.Array)
	if !aok || !bok {
		err = c.Errorf("START, END must be numeric")
		return
	}
	n = defN
	if len(c.Args) == 3 {
		na, ok := c.Args[2].(*value.Array)
		if !ok || na.Numel() != 1 {
			err = c.Errorf("N must be a scalar")
			return
		}
		x := na.Float(0)
		if x != x {
			err = c.Errorf("N must not be NaN")
			return
		}
		n = int(math.Floor(math.Min(x, 1<<31)))
	}
	if n < 1 {
		n = 0 // Octave 11: fewer than one point gives an empty result
	}
	if err = allocN(mulInt(n, max(a.Numel(), b.Numel())), szComplex); err != nil {
		return
	}
	if !arrIsVector(a) || !arrIsVector(b) {
		err = c.Errorf("START, END must be scalars or vectors")
		return
	}
	as, bs = a.Complex128s(), b.Complex128s()
	switch {
	case len(as) == len(bs):
	case len(as) == 1:
		as = slicesRepeatC(as[0], len(bs))
	case len(bs) == 1:
		bs = slicesRepeatC(bs[0], len(as))
	default:
		err = c.Errorf("vectors must be of equal length")
		return
	}
	cls = value.Double
	if a.Class() == value.Single || b.Class() == value.Single {
		cls = value.Single
	}
	return
}

func slicesRepeatC(z complex128, n int) []complex128 {
	out := make([]complex128, n)
	for i := range out {
		out[i] = z
	}
	return out
}

func arrComplexResult(dims []int, zs []complex128, cls value.Class) ([]value.Value, error) {
	v := value.Narrow(value.ComplexMatrix(dims, zs))
	if cls == value.Single {
		s, err := value.Convert(v, value.Single)
		return one(s), err
	}
	return one(v), nil
}

func arrLinspace(c *interp.Call) ([]value.Value, error) {
	as, bs, n, cls, err := arrLinArgs(c, 100)
	if err != nil {
		return nil, err
	}
	return arrComplexResult([]int{len(as), n}, arrSpaced(as, bs, n), cls)
}

func arrLogspace(c *interp.Call) ([]value.Value, error) {
	as, bs, n, cls, err := arrLinArgs(c, 50)
	if err != nil {
		return nil, err
	}
	rows := len(as)
	out := make([]complex128, rows*n)
	for r := range as {
		a, b := as[r], bs[r]
		var pts []complex128
		if b == complex(math.Pi, 0) {
			// Documented special case: points between 10^a and pi.
			pts = arrSpaced([]complex128{a}, []complex128{complex(math.Log10(math.Pi), 0)}, n)
		} else {
			pts = arrSpaced([]complex128{a}, []complex128{b}, n)
		}
		for k, p := range pts {
			if imag(p) == 0 {
				out[r+k*rows] = complex(math.Pow(10, real(p)), 0)
			} else {
				m := math.Pow(10, real(p))
				ang := imag(p) * math.Ln10
				out[r+k*rows] = complex(m*math.Cos(ang), m*math.Sin(ang))
			}
		}
	}
	return arrComplexResult([]int{rows, n}, out, cls)
}

func arrRepmat(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	v := c.Args[0]
	if _, ok := v.(*value.FuncHandle); ok {
		return nil, c.Errorf("invalid argument of type 'function handle'")
	}
	var reps []int
	for i := 1; i < len(c.Args); i++ {
		xs, err := c.Floats(i)
		if err != nil {
			return nil, c.Errorf("M, N must be numeric")
		}
		if len(c.Args) > 2 && len(xs) == 0 {
			continue
		}
		for _, x := range xs {
			if x != math.Trunc(x) {
				return nil, &interp.Error{Message: "conversion of " + mathNumText(x) + " to int64_t value failed"}
			}
			reps = append(reps, int(math.Max(math.Min(x, 1<<31), 0)))
		}
	}
	switch len(reps) {
	case 0:
		return nil, c.Errorf("invalid dimensional argument")
	case 1:
		reps = append(reps, reps[0])
	}
	nd := max(len(reps), len(v.Dims()))
	ad := arrPadDims(v.Dims(), nd)
	for len(reps) < nd {
		reps = append(reps, 1)
	}
	rd := make([]int, nd)
	for i := range rd {
		rd[i] = mulInt(ad[i], reps[i])
	}
	n := prodInts(rd...)
	if err := allocN(n, szInt); err != nil {
		return nil, err
	}
	pos := make([]int, n)
	sub := make([]int, nd)
	tk := ticker{c: c}
	for k := 0; k < n; k++ {
		if err := tk.tick(); err != nil {
			return nil, err
		}
		src, stride := 0, 1
		for d := 0; d < nd; d++ {
			src += (sub[d] % ad[d]) * stride
			stride *= ad[d]
		}
		pos[k] = src
		for d := 0; d < nd; d++ {
			sub[d]++
			if sub[d] < rd[d] {
				break
			}
			sub[d] = 0
		}
	}
	r, err := arrGather(v, pos, rd)
	return one(r), err
}

// arrGrid returns grid output k: an array with dimensions dims whose
// element at subscript s is element s[axis] of the vector src.
func arrGrid(src value.Value, dims []int, axis int) (value.Value, error) {
	n := prodInts(dims...)
	if err := allocN(n, szInt); err != nil {
		return nil, err
	}
	stride := 1
	for i := 0; i < axis; i++ {
		stride *= dims[i]
	}
	pos := make([]int, n)
	if m := dims[axis]; m > 0 {
		for k := range pos {
			pos[k] = (k / stride) % m
		}
	}
	return arrGather(src, pos, dims)
}

func arrGridVector(c *interp.Call, i int) (value.Value, error) {
	v := c.Args[i]
	if _, ok := v.(*value.Array); !ok {
		return nil, c.Errorf("arguments must be numeric vectors")
	}
	if !arrIsVector(v) && v.Numel() != 0 {
		return nil, c.Errorf("arguments must be vectors")
	}
	return v, nil
}

func arrMeshgrid(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	if err := c.NArgout(3); err != nil {
		return nil, err
	}
	vecs := make([]value.Value, 3)
	for i, v := range c.Args {
		switch v.(type) {
		case *value.Array, *value.Cell:
		default:
			return nil, c.Errorf("wrong type argument '%s'", value.TypeName(v))
		}
		if !arrIsVector(v) || v.Numel() == 0 {
			if len(c.Args) == 3 {
				return nil, c.Errorf("X, Y, and Z must be vectors")
			}
			return nil, c.Errorf("X and Y must be vectors")
		}
		vecs[i] = v
	}
	three := len(c.Args) == 3 || c.Nargout == 3
	switch len(c.Args) {
	case 1:
		vecs[1], vecs[2] = vecs[0], vecs[0]
	case 2:
		if three {
			return nil, c.InvalidCall()
		}
	}
	nx, ny := vecs[0].Numel(), vecs[1].Numel()
	dims := []int{ny, nx}
	if three {
		dims = append(dims, vecs[2].Numel())
	}
	axes := []int{1, 0, 2}
	nout := max(c.Nargout, 1)
	out := make([]value.Value, nout)
	for k := 0; k < nout; k++ {
		g, err := arrGrid(vecs[k], dims, axes[k])
		if err != nil {
			return nil, err
		}
		out[k] = g
	}
	return out, nil
}

func arrNdgrid(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	vecs := make([]value.Value, len(c.Args))
	for i := range c.Args {
		v, err := arrGridVector(c, i)
		if err != nil {
			return nil, err
		}
		vecs[i] = v
	}
	if len(vecs) == 1 {
		for len(vecs) < c.Nargout {
			vecs = append(vecs, vecs[0])
		}
	}
	if c.Nargout > len(vecs) {
		return nil, c.Errorf("function called with too many outputs")
	}
	dims := make([]int, len(vecs))
	for i, v := range vecs {
		dims[i] = v.Numel()
	}
	if len(dims) == 1 {
		dims = append(dims, 1)
	}
	nout := max(c.Nargout, 1)
	out := make([]value.Value, nout)
	for k := 0; k < nout; k++ {
		g, err := arrGrid(vecs[k], dims, k)
		if err != nil {
			return nil, err
		}
		out[k] = g
	}
	return out, nil
}

// arrMagicSquare returns the n x n magic square (column-major) built with
// the classical constructions: the siamese method for odd n, complement
// swapping for doubly even n, and the LUX-style quadrant construction for
// singly even n.
func arrMagicSquare(n int) []float64 {
	m := make([]float64, n*n)
	at := func(i, j int) *float64 { return &m[i+j*n] }
	switch {
	case n == 0:
	case n%2 == 1:
		for i := 1; i <= n; i++ {
			for j := 1; j <= n; j++ {
				a := ((i+j-(n+3)/2)%n + n) % n
				b := ((i+2*j-2)%n + n) % n
				*at(i-1, j-1) = float64(n*a + b + 1)
			}
		}
	case n%4 == 0:
		for i := 1; i <= n; i++ {
			for j := 1; j <= n; j++ {
				x := (i-1)*n + j
				if (i%4)/2 == (j%4)/2 {
					x = n*n + 1 - x
				}
				*at(i-1, j-1) = float64(x)
			}
		}
	default:
		p := n / 2
		q := arrMagicSquare(p)
		pp := float64(p * p)
		for i := 0; i < p; i++ {
			for j := 0; j < p; j++ {
				x := q[i+j*p]
				*at(i, j) = x
				*at(i, j+p) = x + 2*pp
				*at(i+p, j) = x + 3*pp
				*at(i+p, j+p) = x + pp
			}
		}
		k := (n - 2) / 4
		swap := func(i, j int) {
			a, b := at(i, j), at(i+p, j)
			*a, *b = *b, *a
		}
		var cols []int
		for j := 0; j < k; j++ {
			cols = append(cols, j)
		}
		for j := n - k + 1; j < n; j++ {
			cols = append(cols, j)
		}
		for _, j := range cols {
			for i := 0; i < p; i++ {
				swap(i, j)
			}
		}
		swap(k, 0)
		if k != 0 {
			swap(k, k)
		}
	}
	return m
}

func arrSmallInt(c *interp.Call, i int, what string) (int, error) {
	a, ok := c.Arg(i).(*value.Array)
	if !ok || a.Numel() != 1 || a.IsComplex() {
		return 0, c.Errorf("%s must be a scalar integer", what)
	}
	x := a.Float(0)
	if x != x {
		return 0, c.Errorf("%s must be a scalar integer", what)
	}
	x = math.Trunc(x)
	if x > 1<<31 {
		return 0, errOutOfMemory()
	}
	if x < -(1 << 31) {
		x = -(1 << 31)
	}
	return int(x), nil
}

func arrMagic(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	n, err := arrSmallInt(c, 0, "N")
	if err != nil {
		return nil, err
	}
	if n < 0 {
		return nil, c.Errorf("N must be non-negative")
	}
	if err := allocDims(szFloat, n, n); err != nil {
		return nil, err
	}
	if a := c.Args[0].(*value.Array); a.Class().IsInteger() {
		return one(mathFromFloats(a.Class(), []int{n, n}, arrMagicSquare(n))), nil
	}
	return one(value.Matrix(n, n, arrMagicSquare(n))), nil
}

func arrHilb(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	n, err := arrSmallInt(c, 0, "N")
	if err != nil {
		return nil, err
	}
	n = max(n, 0)
	if err := allocDims(szFloat, n, n); err != nil {
		return nil, err
	}
	m := make([]float64, n*n)
	for j := 0; j < n; j++ {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		for i := 0; i < n; i++ {
			m[i+j*n] = 1 / float64(i+j+1)
		}
	}
	return one(value.Matrix(n, n, m)), nil
}

func arrVander(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || !arrIsVector(a) || a.Numel() == 0 {
		return nil, c.Errorf("polynomial C must be a vector")
	}
	zs := a.Complex128s()
	m := len(zs)
	n := m
	if len(c.Args) == 2 {
		k, err := arrSmallInt(c, 1, "N")
		if err != nil {
			return nil, err
		}
		n = max(k, 0)
	}
	if err := allocDims(szComplex, m, n); err != nil {
		return nil, err
	}
	out := make([]complex128, m*n)
	for i, z := range zs {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		p := complex(1, 0)
		for j := n - 1; j >= 0; j-- {
			out[i+j*m] = p
			p *= z
		}
	}
	cls := value.Double
	if a.Class() == value.Single {
		cls = value.Single
	}
	return arrComplexResult([]int{m, n}, out, cls)
}

func arrToeplitz(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	col, ok := c.Args[0].(*value.Array)
	if !ok || !(arrIsVector(col) || col.Numel() == 0) {
		return nil, c.Errorf("C must be a vector")
	}
	var colV, rowV value.Value = col, col
	if len(c.Args) == 2 {
		r, ok := c.Args[1].(*value.Array)
		if !ok || !(arrIsVector(r) || r.Numel() == 0) {
			return nil, c.Errorf("R must be a vector")
		}
		rowV = r
	} else if col.IsComplex() {
		// One argument: Hermitian result whose first row is C.
		cj, err := value.Conj(col)
		if err != nil {
			return nil, err
		}
		colV = cj
	}
	m, n := colV.Numel(), rowV.Numel()
	ext, err := value.VertCat(value.Flatten(colV), value.Flatten(rowV))
	if err != nil {
		return nil, err
	}
	if err := allocDims(szInt, m, n); err != nil {
		return nil, err
	}
	pos := make([]int, m*n)
	for j := 0; j < n; j++ {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		for i := 0; i < m; i++ {
			switch {
			case i >= j:
				pos[i+j*m] = i - j
			default:
				pos[i+j*m] = m + j - i
			}
		}
	}
	if len(c.Args) == 1 && col.IsComplex() {
		// The diagonal keeps C(1) itself.
		for i := 0; i < min(m, n); i++ {
			pos[i+i*m] = m
		}
	}
	r, err := arrGather(ext, pos, []int{m, n})
	return one(r), err
}

func arrPascal(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	n, err := arrSmallInt(c, 0, "N")
	if err != nil {
		return nil, err
	}
	n = max(n, 0)
	t := 0
	if len(c.Args) == 2 {
		if t, err = arrSmallInt(c, 1, "T"); err != nil {
			return nil, err
		}
		if t < -1 || t > 2 {
			return nil, c.Errorf("T must be -1, 0, 1, or 2")
		}
	}
	// Lower-triangular Pascal matrix (binomial coefficients).
	if err := allocDims(3*szFloat, n, n); err != nil {
		return nil, err
	}
	l := make([]float64, n*n)
	for i := 0; i < n; i++ {
		l[i] = 1
		for j := 1; j <= i; j++ {
			l[i+j*n] = l[i-1+(j-1)*n] + l[i-1+j*n]
		}
	}
	out := make([]float64, n*n)
	switch t {
	case -1:
		copy(out, l)
	case 0:
		for i := 0; i < n; i++ {
			if err := c.Poll(); err != nil {
				return nil, err
			}
			for j := 0; j < n; j++ {
				s := 0.0
				for k := 0; k <= min(i, j); k++ {
					s += l[i+k*n] * l[j+k*n]
				}
				out[i+j*n] = s
			}
		}
	default:
		signed := make([]float64, n*n)
		for i := 0; i < n; i++ {
			for j := 0; j <= i; j++ {
				x := l[i+j*n]
				if j%2 == 1 {
					x = -x
				}
				signed[i+j*n] = x
			}
		}
		if t == 1 {
			copy(out, signed)
			break
		}
		// t == 2: the signed factor rotated clockwise, a cube root of
		// the identity.
		sign := 1.0
		if n%2 == 0 {
			sign = -1
		}
		for i := 0; i < n; i++ {
			for j := 0; j < n; j++ {
				if x := signed[n-1-j+i*n]; x != 0 {
					out[i+j*n] = sign * x
				}
			}
		}
	}
	return one(value.Matrix(n, n, out)), nil
}

func arrDiag(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	a := c.Args[0]
	switch a.(type) {
	case *value.Array, *value.Cell:
	default:
		return nil, c.Errorf("wrong type argument '%s'", value.TypeName(a))
	}
	d := a.Dims()
	if len(d) != 2 {
		return nil, &interp.Error{Message: "Matrix must be 2-dimensional"}
	}
	// A diagonal matrix built from a floating-point vector is one of
	// Octave's special "Diagonal Matrix" values.
	mark := func(r value.Value, err error) ([]value.Value, error) {
		if err != nil {
			return nil, err
		}
		if ra, ok := r.(*value.Array); ok && ra.Class().IsFloat() && ra.Numel() > 0 {
			if src, ok := a.(*value.Array); ok && src.Class().IsFloat() {
				r = value.MarkDiagMatrix(ra)
			}
		}
		return one(r), nil
	}
	if len(c.Args) == 3 {
		m, err1 := arrSmallInt(c, 1, "M")
		n, err2 := arrSmallInt(c, 2, "N")
		if err1 != nil || err2 != nil || m < 0 || n < 0 {
			return nil, c.Errorf("invalid dimensions")
		}
		if !arrIsVector(a) {
			return nil, c.Errorf("V must be a vector")
		}
		k := a.Numel()
		if k > min(m, n) {
			return nil, c.Errorf("dimension mismatch")
		}
		if err := allocDims(szInt, m, n); err != nil {
			return nil, err
		}
		pos := make([]int, m*n)
		for i := range pos {
			pos[i] = -1
		}
		for i := 0; i < k; i++ {
			pos[i+i*m] = i
		}
		return mark(arrGatherFill(a, pos, []int{m, n}, nil))
	}
	k := 0
	if len(c.Args) == 2 {
		ka, ok := c.Args[1].(*value.Array)
		if !ok || ka.Numel() != 1 || ka.Float(0) != math.Trunc(ka.Float(0)) {
			return nil, c.Errorf("invalid argument K")
		}
		if math.Abs(ka.Float(0)) > 1<<31 {
			return nil, errOutOfMemory()
		}
		k = int(ka.Float(0))
	}
	absK := max(k, -k)
	rowOff, colOff := max(-k, 0), max(k, 0)
	if d[0] == 1 || d[1] == 1 || (a.Numel() == 0 && d[0] == 0 && d[1] == 0 && k != 0) {
		// Vector -> matrix.
		nv := a.Numel()
		if d[0] == 0 || d[1] == 0 {
			nv = 0
		}
		n := nv + absK
		if err := allocDims(szInt, n, n); err != nil {
			return nil, err
		}
		pos := make([]int, n*n)
		for i := range pos {
			pos[i] = -1
		}
		for i := 0; i < nv; i++ {
			pos[(i+rowOff)+(i+colOff)*n] = i
		}
		if k == 0 {
			return mark(arrGatherFill(a, pos, []int{n, n}, nil))
		}
		r, err := arrGatherFill(a, pos, []int{n, n}, nil)
		return one(r), err
	}
	// Matrix -> column of the k-th diagonal.
	m, n := d[0], d[1]
	var pos []int
	for i, j := rowOff, colOff; i < m && j < n; i, j = i+1, j+1 {
		pos = append(pos, i+j*m)
	}
	if m == 0 && n == 0 {
		return one(a), nil
	}
	r, err := arrGather(a, pos, []int{len(pos), 1})
	return one(r), err
}

func arrBlkdiag(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	rows, cols := 0, 0
	for _, v := range c.Args {
		if _, ok := v.(*value.Array); !ok || len(v.Dims()) != 2 {
			return nil, c.Errorf("all arguments must be 2-dimensional matrices")
		}
		rows += v.Dims()[0]
		cols += v.Dims()[1]
	}
	var out value.Value = value.Zeros(value.Double, rows, cols)
	r0, c0 := 0, 0
	for _, v := range c.Args {
		d := v.Dims()
		if v.Numel() > 0 {
			var err error
			out, err = value.IndexAssign(out, []value.Idx{value.IdxRange(r0+1, r0+d[0]), value.IdxRange(c0+1, c0+d[1])}, v)
			if err != nil {
				return nil, err
			}
		}
		r0 += d[0]
		c0 += d[1]
	}
	return one(out), nil
}

func arrTriu(c *interp.Call) ([]value.Value, error) {
	args, opts := arrOptions(c.Args)
	if len(args) < 1 || len(args) > 2 {
		return nil, c.InvalidCall()
	}
	for _, o := range opts {
		if o != "unpack" {
			return nil, c.Errorf("option '%s' is not implemented", o)
		}
	}
	v := args[0]
	if _, ok := v.(*value.FuncHandle); ok {
		return nil, c.Errorf("need a 2-D matrix")
	}
	if _, ok := v.(*value.Struct); ok {
		return nil, c.Errorf("need a 2-D matrix")
	}
	d := v.Dims()
	if len(d) != 2 {
		return nil, c.Errorf("need a 2-D matrix")
	}
	k := 0
	if len(args) == 2 {
		ka, ok := args[1].(*value.Array)
		if !ok || ka.Numel() != 1 || ka.Float(0) != math.Trunc(ka.Float(0)) {
			return nil, c.Errorf("K must be an integer")
		}
		k = int(math.Max(math.Min(ka.Float(0), 1<<40), -(1 << 40)))
	}
	upper := c.Name == "triu"
	m, n := d[0], d[1]
	if err := allocDims(szInt, m, n); err != nil {
		return nil, err
	}
	pos := make([]int, m*n)
	for j := 0; j < n; j++ {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		for i := 0; i < m; i++ {
			keep := j-i >= k
			if !upper {
				keep = j-i <= k
			}
			if keep {
				pos[i+j*m] = i + j*m
			} else {
				pos[i+j*m] = -1
			}
		}
	}
	r, err := arrGatherFill(v, pos, d, nil)
	return one(r), err
}

func arrResize(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, -1); err != nil {
		return nil, err
	}
	dims, err := c.DimsOf(c.Args[1:])
	if err != nil {
		return nil, err
	}
	r, err := value.Resize(c.Args[0], dims...)
	return one(r), err
}

// arrRemapDim rebuilds v with length newLen along the 0-based dimension
// dim; element i of each new fiber is element src(i) of the old fiber, or
// fill when src(i) is negative.
func arrRemapDim(v value.Value, dim, newLen int, src func(i int) int, fill value.Value) (value.Value, error) {
	od := arrPadDims(v.Dims(), dim+1)
	rd := append([]int(nil), od...)
	rd[dim] = newLen
	fi := arrFibersOf(od, dim)
	fo := arrFibersOf(rd, dim)
	total := prodInts(rd...)
	if err := allocN(total, szInt); err != nil {
		return nil, err
	}
	pos := make([]int, total)
	if total == 0 {
		return arrGatherFill(v, pos, rd, fill)
	}
	for o := 0; o < fo.outer; o++ {
		for s := 0; s < fo.stride; s++ {
			ib := o*fi.stride*fi.n + s
			ob := o*fo.stride*fo.n + s
			for i := 0; i < newLen; i++ {
				if k := src(i); k >= 0 {
					pos[ob+i*fo.stride] = ib + k*fi.stride
				} else {
					pos[ob+i*fo.stride] = -1
				}
			}
		}
	}
	return arrGatherFill(v, pos, rd, fill)
}

func arrPad(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 4); err != nil {
		return nil, err
	}
	v := c.Args[0]
	switch v.(type) {
	case *value.Array, *value.Cell:
	default:
		return nil, c.Errorf("wrong type argument '%s'", value.TypeName(v))
	}
	la, ok := c.Args[1].(*value.Array)
	if !ok || la.Numel() != 1 || la.Float(0) < 0 || la.Float(0) != math.Trunc(la.Float(0)) {
		return nil, c.Errorf("length L must be a non-negative integer")
	}
	if la.Float(0) > 1<<40 {
		return nil, errOutOfMemory()
	}
	l := int(la.Float(0))
	var fill value.Value
	if len(c.Args) >= 3 && c.Args[2].Numel() != 0 {
		fa, ok := c.Args[2].(*value.Array)
		if !ok || fa.Numel() != 1 {
			return nil, c.Errorf("third argument must be empty or a scalar")
		}
		fill = fa
		if _, isCell := v.(*value.Cell); isCell {
			fill = value.CellRow(fa)
		}
	}
	dim := arrDefaultDim(v.Dims())
	if len(c.Args) == 4 {
		d, err := arrDimArg(c, 3)
		if err != nil {
			return nil, c.Errorf("DIM must be an integer and a valid dimension")
		}
		dim = d
	}
	n := arrPadDims(v.Dims(), dim+1)[dim]
	src := func(i int) int {
		if i < n {
			return i
		}
		return -1
	}
	if c.Name == "prepad" {
		src = func(i int) int { return i - (l - n) }
	}
	r, err := arrRemapDim(v, dim, l, src, fill)
	return one(r), err
}

func arrVec(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	v := c.Args[0]
	if _, ok := v.(*value.FuncHandle); ok {
		return nil, c.Errorf("invalid argument of type 'function handle'")
	}
	if len(c.Args) == 1 {
		return one(value.Flatten(v)), nil
	}
	dim, err := arrDimArg(c, 1)
	if err != nil {
		return nil, c.Errorf("DIM must be greater than zero")
	}
	dims := make([]int, max(dim+1, 2))
	for i := range dims {
		dims[i] = 1
	}
	dims[dim] = v.Numel()
	r, err := value.Reshape(v, dims...)
	return one(r), err
}

func arrFull(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	// A full matrix is an ordinary one: drop the range / diagonal display marks.
	if a, ok := c.Args[0].(*value.Array); ok {
		return one(a.DropRange()), nil
	}
	return one(c.Args[0]), nil
}

func arrSparse(c *interp.Call) ([]value.Value, error) {
	return nil, c.Errorf("sparse matrices are not implemented")
}

func arrIssparse(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	return one(value.Bool(false)), nil
}

// arrAccumSubs reads the SUBS argument of accumarray: one row of 0-based
// subscripts per value.
func arrAccumSubs(c *interp.Call, nvals int) (subs [][]int, nd int, err error) {
	bad := c.Errorf("indices must be positive integers")
	conv := func(xs []float64) ([]int, error) {
		out := make([]int, len(xs))
		for i, x := range xs {
			if x != math.Trunc(x) || x < 1 || x > 1<<31 {
				return nil, bad
			}
			out[i] = int(x) - 1
		}
		return out, nil
	}
	switch s := c.Args[0].(type) {
	case *value.Cell:
		nd = s.Numel()
		if nd == 0 {
			return nil, 0, bad
		}
		cols := make([][]int, nd)
		for k := 0; k < nd; k++ {
			xs, e := value.AsFloat64s(s.Peek(k))
			if e != nil {
				return nil, 0, bad
			}
			if cols[k], err = conv(xs); err != nil {
				return nil, 0, err
			}
			if len(cols[k]) != len(cols[0]) {
				return nil, 0, c.Errorf("all SUBS must have the same number of elements")
			}
		}
		subs = make([][]int, len(cols[0]))
		for i := range subs {
			subs[i] = make([]int, nd)
			for k := range cols {
				subs[i][k] = cols[k][i]
			}
		}
		return subs, nd, nil
	case *value.Array:
		if s.IsComplex() || len(s.Dims()) != 2 {
			return nil, 0, bad
		}
		all, e := conv(s.Float64s())
		if e != nil {
			return nil, 0, e
		}
		m, n := s.Dims()[0], s.Dims()[1]
		subs = make([][]int, m)
		for i := range subs {
			subs[i] = make([]int, n)
			for k := 0; k < n; k++ {
				subs[i][k] = all[i+k*m]
			}
		}
		return subs, max(n, 1), nil
	}
	return nil, 0, bad
}

func arrAccumarray(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 6); err != nil {
		return nil, err
	}
	vals := c.Args[1]
	if _, ok := vals.(*value.Array); !ok {
		return nil, c.Errorf("VALS must be a numeric array")
	}
	subs, nd, err := arrAccumSubs(c, vals.Numel())
	if err != nil {
		return nil, err
	}
	if vals.Numel() != 1 && vals.Numel() != len(subs) {
		return nil, c.Errorf("dimension mismatch")
	}
	// Output size.
	mx := make([]int, nd)
	for _, s := range subs {
		for k, x := range s {
			mx[k] = max(mx[k], x+1)
		}
	}
	dims := append([]int(nil), mx...)
	if len(c.Args) >= 3 && c.Args[2].Numel() != 0 {
		xs, err := c.Floats(2)
		if err != nil {
			return nil, err
		}
		if len(xs) < nd || (nd == 1 && len(xs) != 2) {
			return nil, c.Errorf("dimensions mismatch")
		}
		if len(xs) > 64 {
			return nil, errOutOfMemory()
		}
		dims = make([]int, len(xs))
		for i, x := range xs {
			if x != math.Trunc(x) || x < 0 || x != x {
				return nil, c.Errorf("SZ must contain non-negative integers")
			}
			if x > 1<<40 {
				return nil, errOutOfMemory()
			}
			dims[i] = int(x)
		}
		if nd == 1 {
			// A vector result: SZ is [n 1] or [1 n].
			if dims[0] != 1 && dims[1] != 1 {
				return nil, c.Errorf("dimensions mismatch")
			}
			if max(dims[0], dims[1]) < mx[0] {
				return nil, c.Errorf("dimensions mismatch")
			}
		} else {
			for k := range mx {
				if dims[k] < mx[k] {
					return nil, c.Errorf("dimensions mismatch")
				}
			}
		}
	} else if nd == 1 {
		dims = []int{mx[0], 1}
	}
	n := arrNumel(dims)
	// The result, its hit mask and (with FCN) the per-cell bookkeeping.
	if err := allocN(n, 3*szValue); err != nil {
		return nil, err
	}
	lin := make([]int, len(subs))
	for i, s := range subs {
		p, stride := 0, 1
		for k, x := range s {
			p += x * stride
			if k < len(dims) {
				stride *= dims[k]
			}
		}
		lin[i] = p
	}
	fill := 0.0
	var fillV value.Value
	if len(c.Args) >= 5 && c.Args[4].Numel() != 0 {
		fa, ok := c.Args[4].(*value.Array)
		if !ok || fa.Numel() != 1 {
			return nil, c.Errorf("FILLVAL must be a scalar")
		}
		fill, fillV = fa.Float(0), fa
	}
	var fn value.Value
	if len(c.Args) >= 4 && c.Args[3].Numel() != 0 {
		fn = c.Args[3]
		if _, ok := fn.(*value.FuncHandle); !ok {
			return nil, c.Errorf("FCN must be a function handle")
		}
	}
	va := vals.(*value.Array)
	if fn == nil {
		if va.IsComplex() {
			zs := va.Complex128s()
			out := make([]complex128, n)
			hit := make([]bool, n)
			for i, p := range lin {
				out[p] += zs[min(i, len(zs)-1)]
				hit[p] = true
			}
			for p := range out {
				if !hit[p] {
					out[p] = complex(fill, 0)
				}
			}
			return one(value.Narrow(value.ComplexMatrix(dims, out))), nil
		}
		xs := va.Float64s()
		out := make([]float64, n)
		hit := make([]bool, n)
		for i, p := range lin {
			out[p] += xs[min(i, len(xs)-1)]
			hit[p] = true
		}
		if fill != 0 {
			for p := range out {
				if !hit[p] {
					out[p] = fill
				}
			}
		}
		var r value.Value = value.New(dims, out)
		if cls := va.Class(); cls == value.Single || cls.IsInteger() {
			if r, err = value.Convert(r, cls); err != nil {
				return nil, err
			}
		}
		return one(r), nil
	}
	// General reduction: call FCN on the column of values of each cell.
	groups := make([][]int, n)
	for i, p := range lin {
		groups[p] = append(groups[p], min(i, va.Numel()-1))
	}
	results := make([]value.Value, n)
	isCell := false
	for p, g := range groups {
		if err := c.Poll(); err != nil {
			return nil, err
		}
		if g == nil {
			continue
		}
		col, err := arrGather(va, g, []int{len(g), 1})
		if err != nil {
			return nil, err
		}
		res, err := c.Interp.CallFunction(c.Interp.Context(), fn, []value.Value{col}, 1)
		if err != nil {
			return nil, err
		}
		if len(res) != 1 || res[0].Numel() != 1 {
			return nil, c.Errorf("FCN must return a scalar value")
		}
		if _, ok := res[0].(*value.Cell); ok {
			isCell = true
		}
		results[p] = res[0]
	}
	if isCell {
		out := value.NewCell(dims...)
		for p, r := range results {
			if r == nil {
				continue
			}
			if rc, ok := r.(*value.Cell); ok {
				out.Set(p, rc.At(0))
			} else {
				out.Set(p, r)
			}
		}
		return one(out), nil
	}
	if fillV == nil {
		fillV = value.Scalar(0)
	}
	// Concatenate the scalars (so that class rules apply), then place
	// them.
	parts := make([]value.Value, 0, n+1)
	parts = append(parts, fillV)
	slot := make([]int, n)
	for p, r := range results {
		if r == nil {
			continue
		}
		if _, ok := r.(*value.Array); !ok {
			return nil, c.Errorf("FCN must return a scalar value")
		}
		slot[p] = len(parts)
		parts = append(parts, r)
	}
	all, err := value.VertCat(parts...)
	if err != nil {
		return nil, err
	}
	r, err := arrGather(all, slot, dims)
	return one(r), err
}

func arrHistc(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	if err := c.NArgout(2); err != nil {
		return nil, err
	}
	ya, ys, err := arrRealFloats(c, 0, "Y")
	if err != nil {
		return nil, err
	}
	_, edges, err := arrRealFloats(c, 1, "EDGES")
	if err != nil {
		return nil, err
	}
	ne := len(edges)
	if ne == 0 {
		return nil, c.Errorf("EDGES must not be empty")
	}
	if !sort.Float64sAreSorted(edges) {
		// Octave warns and sorts the edges.
		c.Interp.Warn("", "histc: edge values not sorted on input")
		edges = append([]float64(nil), edges...)
		sort.Float64s(edges)
	}
	dim := arrDefaultDim(ya.Dims())
	if len(c.Args) == 3 {
		if dim, err = arrDimArg(c, 2); err != nil {
			return nil, err
		}
	}
	od := arrPadDims(ya.Dims(), dim+1)
	rd := append([]int(nil), od...)
	rd[dim] = ne
	fi, fo := arrFibersOf(od, dim), arrFibersOf(rd, dim)
	if err := allocN(arrNumel(rd), szFloat); err != nil {
		return nil, err
	}
	counts := make([]float64, arrNumel(rd))
	idx := make([]float64, len(ys))
	tk := ticker{c: c}
	last := edges[ne-1]
	for o := 0; o < fi.outer; o++ {
		for s := 0; s < fi.stride; s++ {
			if err := c.Poll(); err != nil {
				return nil, err
			}
			ib := o*fi.stride*fi.n + s
			ob := o*fo.stride*fo.n + s
			for i := 0; i < fi.n; i++ {
				if err := tk.add(16); err != nil {
					return nil, err
				}
				y := ys[ib+i*fi.stride]
				if y != y || y < edges[0] || y > last {
					continue
				}
				k := sort.Search(ne, func(j int) bool { return edges[j] > y }) - 1
				counts[ob+k*fo.stride]++
				idx[ib+i*fi.stride] = float64(k + 1)
			}
		}
	}
	out := []value.Value{value.New(rd, counts)}
	if c.Nargout >= 2 {
		out = append(out, value.New(append([]int(nil), ya.Dims()...), idx))
	}
	return out, nil
}
