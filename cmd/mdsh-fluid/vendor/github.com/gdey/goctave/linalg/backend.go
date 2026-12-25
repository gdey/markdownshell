package linalg

import "sync/atomic"

// Backend selects the implementation of the real dense kernels.
type Backend int32

const (
	// BackendGonum runs the real kernels (matrix product, LU, solve,
	// inverse, Cholesky, QR, the general eigenproblem, Hessenberg and Schur
	// forms, SVD and the condition estimators) on gonum's pure-Go BLAS and
	// LAPACK. It is the default. The symmetric eigensolver and everything
	// complex run on the native kernels whatever the backend.
	BackendGonum Backend = iota
	// BackendNative runs the package's own textbook kernels. They are also
	// what the gonum backend falls back to for inputs gonum is not asked to
	// handle (Inf/NaN entries, exactly singular factors, empty matrices).
	BackendNative
)

// String returns "gonum" or "native".
func (b Backend) String() string {
	switch b {
	case BackendGonum:
		return "gonum"
	case BackendNative:
		return "native"
	}
	return "unknown"
}

var (
	backend     atomic.Int32 // a Backend; the zero value is BackendGonum
	gonumPanics atomic.Int64 // gonum calls that panicked and were redone natively
)

// UseBackend selects the kernel implementation for all subsequent calls and
// returns the previous selection. An unknown value selects [BackendGonum].
// The setting is process-wide; it exists so that tests and benchmarks can
// cross-check the two implementations, and may be changed at any time.
func UseBackend(b Backend) Backend {
	if b != BackendNative {
		b = BackendGonum
	}
	return Backend(backend.Swap(int32(b)))
}

// CurrentBackend reports the backend selected by [UseBackend].
func CurrentBackend() Backend { return Backend(backend.Load()) }

func useGonum() bool { return Backend(backend.Load()) == BackendGonum }

// viaGonum runs fn, which calls into gonum, and reports whether it returned
// normally. gonum signals invalid arguments by panicking; every caller
// validates its arguments first, so a panic here means a defect, and the
// caller then redoes the work with the native kernel instead of crashing
// the interpreter. The count of such events is kept for the tests.
func viaGonum(fn func()) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			gonumPanics.Add(1)
			ok = false
		}
	}()
	fn()
	return true
}
