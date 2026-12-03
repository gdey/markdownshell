// Package linalg provides dense linear-algebra kernels for goctave.
//
// The package depends on the Go standard library and on gonum
// (gonum.org/v1/gonum, a pure-Go BLAS and LAPACK) and knows nothing about
// the interpreter's value types: matrices are plain column-major slices
// wrapped in [Mat] (real) and [CMat] (complex).
//
// Every kernel has a native implementation written from standard textbook
// descriptions (Golub & Van Loan, "Matrix Computations"; Higham, "Functions
// of Matrices" and "Accuracy and Stability of Numerical Algorithms"). By
// default ([BackendGonum]) the real matrix product, LU, solve, inverse,
// Cholesky, QR, general eigenproblem, Hessenberg and Schur forms, SVD and
// the condition estimators run on gonum's LAPACK instead, which is faster
// and follows LAPACK's conventions for pivoting, signs, eigenvalue order
// and eigenvector normalisation. The native kernels still handle what
// gonum is not given: complex matrices, the symmetric eigenproblem, matrix
// functions, inputs with Inf or NaN, and exactly singular factors (whose
// Inf/NaN results are defined by the native loops). [UseBackend] switches
// everything to the native kernels, which is how the tests cross-check the
// two implementations.
//
// Conventions:
//
//   - Functions never panic on badly shaped input; they return typed errors
//     ([ErrNotSquare], [ErrDimMismatch], [ErrNoConvergence], [ErrNotPosDef],
//     [ErrNonFinite], [ErrBadShape], [ErrNotImplemented]).
//   - Inputs are never modified; results are freshly allocated.
//   - Empty matrices (0xN, Nx0) are accepted wherever that is meaningful.
package linalg
