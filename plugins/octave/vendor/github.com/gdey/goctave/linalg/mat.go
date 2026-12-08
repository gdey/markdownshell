package linalg

import (
	"errors"
	"fmt"
	"math"
)

// Eps is the double-precision machine epsilon (2^-52), Octave's eps.
const Eps = 2.220446049250313e-16

// Mat is a dense real matrix stored in column-major order: element (i,j)
// lives at Data[i+j*Rows].
type Mat struct {
	Rows, Cols int
	Data       []float64
}

// Typed errors returned by the package.
var (
	// ErrNotSquare reports that an operation needs a square matrix.
	ErrNotSquare = errors.New("linalg: matrix must be square")
	// ErrNoConvergence reports that an iterative algorithm hit its iteration limit.
	ErrNoConvergence = errors.New("linalg: iteration failed to converge")
	// ErrNonFinite reports that the input contains Inf or NaN where the
	// algorithm cannot handle them (eigenvalue and singular value problems).
	ErrNonFinite = errors.New("linalg: matrix contains Inf or NaN values")
	// ErrBadShape reports a nil matrix or one whose Data length is not Rows*Cols.
	ErrBadShape = errors.New("linalg: malformed matrix (nil, negative size or wrong data length)")
	// ErrNotImplemented reports a documented gap in the package.
	ErrNotImplemented = errors.New("linalg: not implemented")
	// ErrSingular reports an exactly singular matrix where no result can be given.
	ErrSingular = errors.New("linalg: matrix is singular")
)

// ErrDimMismatch reports nonconformant operands.
type ErrDimMismatch struct {
	Op     string // operation name, e.g. "Mul", "LeftDivide"
	R1, C1 int    // size of the first operand
	R2, C2 int    // size of the second operand
}

// Error implements error.
func (e ErrDimMismatch) Error() string {
	return fmt.Sprintf("linalg: %s: nonconformant arguments (op1 is %dx%d, op2 is %dx%d)", e.Op, e.R1, e.C1, e.R2, e.C2)
}

// ErrNotPosDef reports that a Cholesky factorisation failed. Index is the
// 1-based order of the leading minor that is not positive definite (the p
// output of Octave's [R, p] = chol(A)).
type ErrNotPosDef struct {
	Index int
}

// Error implements error.
func (e ErrNotPosDef) Error() string {
	return fmt.Sprintf("linalg: matrix not positive definite (leading minor %d)", e.Index)
}

// New returns a zero-filled r-by-c matrix. Negative sizes are treated as 0.
func New(r, c int) *Mat {
	if r < 0 {
		r = 0
	}
	if c < 0 {
		c = 0
	}
	return &Mat{Rows: r, Cols: c, Data: make([]float64, r*c)}
}

// NewFromData wraps column-major data (not copied) as an r-by-c matrix.
func NewFromData(r, c int, data []float64) (*Mat, error) {
	if r < 0 || c < 0 || len(data) != r*c {
		return nil, ErrBadShape
	}
	return &Mat{Rows: r, Cols: c, Data: data}, nil
}

// FromRows builds a matrix from row slices (convenient in tests). Short rows
// are padded with zeros to the longest row.
func FromRows(rows [][]float64) *Mat {
	c := 0
	for _, r := range rows {
		if len(r) > c {
			c = len(r)
		}
	}
	m := New(len(rows), c)
	for i, r := range rows {
		for j, v := range r {
			m.Data[i+j*m.Rows] = v
		}
	}
	return m
}

// Identity returns the n-by-n identity matrix.
func Identity(n int) *Mat {
	m := New(n, n)
	for i := 0; i < m.Rows; i++ {
		m.Data[i+i*m.Rows] = 1
	}
	return m
}

// Diag returns a square matrix with d on its diagonal.
func Diag(d []float64) *Mat {
	m := New(len(d), len(d))
	for i, v := range d {
		m.Data[i+i*m.Rows] = v
	}
	return m
}

// At returns element (i,j); out-of-range indices yield NaN.
func (m *Mat) At(i, j int) float64 {
	if i < 0 || j < 0 || i >= m.Rows || j >= m.Cols {
		return math.NaN()
	}
	return m.Data[i+j*m.Rows]
}

// Set stores v at (i,j); out-of-range indices are ignored.
func (m *Mat) Set(i, j int, v float64) {
	if i < 0 || j < 0 || i >= m.Rows || j >= m.Cols {
		return
	}
	m.Data[i+j*m.Rows] = v
}

// Clone returns a deep copy.
func (m *Mat) Clone() *Mat {
	c := &Mat{Rows: m.Rows, Cols: m.Cols, Data: make([]float64, len(m.Data))}
	copy(c.Data, m.Data)
	return c
}

// T returns the transpose.
func (m *Mat) T() *Mat {
	t := New(m.Cols, m.Rows)
	for j := 0; j < m.Cols; j++ {
		for i := 0; i < m.Rows; i++ {
			t.Data[j+i*t.Rows] = m.Data[i+j*m.Rows]
		}
	}
	return t
}

// IsEmpty reports whether the matrix has no elements.
func (m *Mat) IsEmpty() bool { return m.Rows == 0 || m.Cols == 0 }

// IsSquare reports whether Rows == Cols.
func (m *Mat) IsSquare() bool { return m.Rows == m.Cols }

// col returns column j as a slice view.
func (m *Mat) col(j int) []float64 { return m.Data[j*m.Rows : (j+1)*m.Rows] }

// ToComplex converts to a complex matrix with zero imaginary part.
func (m *Mat) ToComplex() *CMat {
	c := NewC(m.Rows, m.Cols)
	for i, v := range m.Data {
		c.Data[i] = complex(v, 0)
	}
	return c
}

func (m *Mat) valid() bool {
	return m != nil && m.Rows >= 0 && m.Cols >= 0 && len(m.Data) == m.Rows*m.Cols
}

func checkMats(ms ...*Mat) error {
	for _, m := range ms {
		if !m.valid() {
			return ErrBadShape
		}
	}
	return nil
}

func (m *Mat) allFinite() bool {
	for _, v := range m.Data {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// nrm2 is an overflow-safe Euclidean norm.
func nrm2(x []float64) float64 {
	mx := 0.0
	for _, v := range x {
		if a := math.Abs(v); a > mx {
			mx = a
		} else if a != a {
			return math.NaN()
		}
	}
	if mx == 0 || math.IsInf(mx, 0) {
		return mx
	}
	if mx > 1e-140 && mx < 1e140 {
		s := 0.0
		for _, v := range x {
			s += v * v
		}
		return math.Sqrt(s)
	}
	s := 0.0
	for _, v := range x {
		t := v / mx
		s += t * t
	}
	return mx * math.Sqrt(s)
}

// house computes a Householder reflector H = I - tau*v*v' with v[0] = 1 such
// that H*x = beta*e1. On return x[1:] holds v[1:] and x[0] holds beta.
func house(x []float64) (beta, tau float64) {
	if len(x) == 0 {
		return 0, 0
	}
	alpha := x[0]
	xn := nrm2(x[1:])
	if xn == 0 {
		return alpha, 0
	}
	beta = -math.Copysign(math.Hypot(alpha, xn), alpha)
	tau = (beta - alpha) / beta
	sc := 1 / (alpha - beta)
	for i := 1; i < len(x); i++ {
		x[i] *= sc
	}
	x[0] = beta
	return beta, tau
}
