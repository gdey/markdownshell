//go:build wasm

package linalg

import "gonum.org/v1/gonum/blas/blas64"

// Under wasm gonum's BLAS runs plain Go loops; fastBLAS's blocked versions
// are about three times faster there. gonum's LAPACK reaches BLAS through
// the process-wide blas64 implementation, so it is installed there too:
// other gonum users in the same wasm module get it as well.
func init() {
	blas64.Use(fastBLAS{})
	gblas = fastBLAS{}
}
