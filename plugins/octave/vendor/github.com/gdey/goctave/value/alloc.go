package value

import (
	"github.com/gdey/goctave/internal/watomic"
	"math"
	"sync"
	"unsafe"
)

// This file is the allocation choke point of the package: every slice
// whose length depends on script data is made by mk / mkCap (or checked
// with chargeAlloc), which
//
//   - reject negative, overflowing or absurd sizes instead of letting the
//     Go runtime panic ("makeslice: len out of range") or die of a fatal,
//     unrecoverable out-of-memory condition, and
//   - charge the memory budget of the evaluation running on the calling
//     goroutine (see Budget).
//
// A rejected allocation unwinds with a panic that carries Octave's
// "out of memory or dimension too large for Octave's index type" error.
// The exported functions of this package that return an error convert it
// back into that error (RecoverAlloc); constructors without an error
// result (Zeros, NewCell, ...) let it propagate, and the interpreter turns
// it into an ordinary, catchable Octave error at the built-in call
// boundary. Code that prefers an error to a panic calls CheckAlloc or
// CheckDims first.

// DefaultMaxAllocBytes is the default hard cap on a single allocation.
const DefaultMaxAllocBytes = 2 << 30

// allocOverhead approximates the fixed cost of one value (header,
// dimension vector, boxed slice header). It is charged once per Array
// (newArray) and once per slice of Values (the body of a cell or of a
// struct field).
const allocOverhead = 128

var maxAllocBytes watomic.Int64

func init() { maxAllocBytes.Store(DefaultMaxAllocBytes) }

// SetMaxAllocBytes sets the process-wide hard cap on the size of a single
// allocation made by this package and returns the previous cap. It applies
// with or without a Budget. n <= 0 restores the default.
func SetMaxAllocBytes(n int64) int64 {
	if n <= 0 {
		n = DefaultMaxAllocBytes
	}
	return maxAllocBytes.Swap(n)
}

// MaxAllocBytes returns the hard cap on a single allocation.
func MaxAllocBytes() int64 { return maxAllocBytes.Load() }

// ErrOutOfMemory returns Octave's error for a request that is too large:
// "out of memory or dimension too large for Octave's index type".
func ErrOutOfMemory() *Error {
	return &Error{ID: "Octave:out-of-memory", Msg: "out of memory or dimension too large for Octave's index type"}
}

func errOutOfMemory() *Error { return ErrOutOfMemory() }

// allocPanic is the panic value of a rejected allocation or of a stop
// request seen by checkPoll.
type allocPanic struct{ err error }

// AllocPanicError reports whether r, a value returned by recover(), is the
// panic of a rejected allocation (the error is then an *Error) or of a
// stop request raised by the Poll callback of the Budget (the error is
// then whatever Poll returned), and returns the error.
func AllocPanicError(r any) (error, bool) {
	if p, ok := r.(allocPanic); ok {
		return p.err, true
	}
	return nil, false
}

// RecoverAlloc converts the panic of a rejected allocation into *errp. Use
// it as
//
//	defer value.RecoverAlloc(&err)
//
// in a function that calls constructors of this package with sizes taken
// from script data. Other panics are passed on.
func RecoverAlloc(errp *error) {
	if r := recover(); r != nil {
		if p, ok := r.(allocPanic); ok {
			*errp = p.err
			return
		}
		panic(r)
	}
}

// Budget is the memory account of one interpreter. While it is entered on
// a goroutine (Enter), every allocation this package makes on that
// goroutine is charged to it. The estimate of live bytes only grows with
// the charges; when it passes Limit the Recount callback is asked for the
// number of bytes that are really reachable, and the allocation fails only
// when that, plus the bytes still in flight (Temp), plus the request
// exceeds Limit.
//
// A Budget must only be used by the goroutine it is entered on.
type Budget struct {
	// Limit is the budget in bytes; 0 disables the check (charges are
	// still counted).
	Limit int64
	// Recount returns the number of bytes reachable from the owner's
	// long-lived roots (workspaces); see Sizer. It may be nil, and it may
	// return a negative number to decline (the estimate then stands and
	// the allocation fails).
	Recount func() int64
	// Poll, when non-nil, is called from the long-running loops of this
	// package (matrix products, comparisons of large nested values); a
	// non-nil result stops the operation, which then returns that error
	// (or, where it has no error result, unwinds like a rejected
	// allocation, see AllocPanicError).
	Poll func() error

	used  int64 // upper estimate of live bytes
	temp  int64 // bytes charged by the scopes that are still open
	total int64 // all bytes ever charged
	busy  bool
}

// Charge accounts for n more bytes and returns the out-of-memory error
// when they do not fit in the budget.
func (b *Budget) Charge(n int64) error {
	if n < 0 || n > maxAllocBytes.Load() {
		return errOutOfMemory()
	}
	b.total += n
	b.temp += n
	b.used += n
	if b.Limit > 0 && b.used > b.Limit {
		if b.Recount != nil && !b.busy {
			b.busy = true
			live := b.Recount()
			b.busy = false
			if live >= 0 {
				b.used = live + b.temp
			}
		}
		if b.used > b.Limit {
			b.total -= n
			b.temp -= n
			b.used -= n
			return errOutOfMemory()
		}
	}
	return nil
}

// refund takes back a charge that was made only to probe the budget.
func (b *Budget) refund(n int64) {
	b.total -= n
	b.temp -= n
	b.used -= n
}

// Add counts n bytes as live without checking the limit (for values that
// already exist, such as a variable the host stores in the workspace).
func (b *Budget) Add(n int64) {
	if n > 0 {
		b.used += n
		if b.used < 0 {
			b.used = math.MaxInt64
		}
	}
}

// Used returns the current upper estimate of live bytes.
func (b *Budget) Used() int64 { return b.used }

// Total returns the number of bytes charged so far; it never decreases.
func (b *Budget) Total() int64 { return b.total }

// Temp returns the bytes charged by scopes that are still open: an upper
// bound of the memory held by values in flight (not yet stored in a
// workspace). The owner lowers it with SetTemp when a scope ends.
func (b *Budget) Temp() int64 { return b.temp }

// SetTemp sets the in-flight estimate (see Temp); negative values are
// treated as 0.
func (b *Budget) SetTemp(n int64) {
	if n < 0 {
		n = 0
	}
	b.temp = n
}

// Reset forgets every charge.
func (b *Budget) Reset() { b.used, b.temp = 0, 0 }

// ----- binding budgets to goroutines -----

// boundBudget is one entry of the list of entered budgets. The entries
// are immutable: the list is replaced as a whole (copy on write), so the
// allocation path reads it without locking.
type boundBudget struct {
	g uintptr // key of the goroutine the budget is entered on
	b *Budget
}

var (
	budgetMu     sync.Mutex
	budgetList   watomic.Pointer[[]boundBudget]
	budgetActive watomic.Int32
)

// Enter makes b the budget of the calling goroutine until the matching
// Leave. Calls nest: the innermost budget entered on a goroutine is the
// one that is charged.
func (b *Budget) Enter() {
	g := goroutineKey()
	budgetMu.Lock()
	var list []boundBudget
	if old := budgetList.Load(); old != nil {
		list = make([]boundBudget, len(*old), len(*old)+1)
		copy(list, *old)
	}
	list = append(list, boundBudget{g: g, b: b})
	budgetList.Store(&list)
	budgetActive.Store(int32(len(list)))
	budgetMu.Unlock()
}

// Leave undoes the most recent Enter of b; it must run on the same
// goroutine.
func (b *Budget) Leave() {
	g := goroutineKey()
	budgetMu.Lock()
	if old := budgetList.Load(); old != nil {
		at := -1
		for i := len(*old) - 1; i >= 0; i-- {
			if (*old)[i].b == b && (*old)[i].g == g {
				at = i
				break
			}
		}
		if at >= 0 {
			list := make([]boundBudget, 0, len(*old)-1)
			list = append(list, (*old)[:at]...)
			list = append(list, (*old)[at+1:]...)
			budgetList.Store(&list)
			budgetActive.Store(int32(len(list)))
		}
	}
	budgetMu.Unlock()
}

// currentBudget returns the budget entered on the calling goroutine, or
// nil.
func currentBudget() *Budget {
	if budgetActive.Load() == 0 {
		return nil
	}
	lp := budgetList.Load()
	if lp == nil {
		return nil
	}
	list := *lp
	if len(list) == 0 {
		return nil
	}
	g := goroutineKey()
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].g == g {
			return list[i].b
		}
	}
	return nil
}

// ----- the choke point -----

// chargeAlloc validates and charges an allocation of n elements of es
// bytes each; it panics with allocPanic when the request is rejected.
func chargeAlloc(n int, es uintptr) {
	if err := checkAlloc(int64(n), int64(es)); err != nil {
		panic(allocPanic{err})
	}
}

func checkAlloc(n, es int64) *Error {
	lim := maxAllocBytes.Load()
	if n < 0 || es < 0 || (es > 0 && n > lim/es) {
		return errOutOfMemory()
	}
	if budgetActive.Load() != 0 {
		if b := currentBudget(); b != nil {
			if err := b.Charge(n * es); err != nil {
				return err.(*Error)
			}
		}
	}
	return nil
}

// chargeBytes charges n bytes to the budget of the calling goroutine and
// unwinds when they do not fit.
func chargeBytes(n int64) {
	if b := currentBudget(); b != nil {
		if err := b.Charge(n); err != nil {
			panic(allocPanic{err})
		}
	}
}

// CheckAlloc must be called before allocating storage for n elements of
// elemSize bytes each when n depends on script data and the storage is
// not made by a constructor of this package (which checks by itself). It
// returns Octave's out-of-memory error when n is negative, the size
// overflows or exceeds the hard cap (MaxAllocBytes), or the bytes do not
// fit in the memory budget of the running evaluation; otherwise the bytes
// are charged to that budget.
func CheckAlloc(n int64, elemSize int) error {
	if err := checkAlloc(n, int64(elemSize)); err != nil {
		return err
	}
	return nil
}

// CheckDims is CheckAlloc for an array of the given dimensions: it
// rejects negative dimensions and element counts that overflow, and
// returns the element count.
func CheckDims(dims []int, elemSize int) (int, error) {
	n := numelOf(dims)
	for _, d := range dims {
		if d < 0 {
			return 0, errOutOfMemory()
		}
	}
	if err := checkAlloc(int64(n), int64(elemSize)); err != nil {
		return 0, err
	}
	return n, nil
}

// mk is make([]T, n) through the choke point.
func mk[T any](n int) []T {
	var z T
	chargeAlloc(n, unsafe.Sizeof(z))
	if _, isValue := any(&z).(*Value); isValue && budgetActive.Load() != 0 {
		// A slice of values is the body of a cell or of a struct field:
		// account for the container that goes with it.
		chargeBytes(allocOverhead)
	}
	return make([]T, n)
}

// mkCap is make([]T, n, c) through the choke point.
func mkCap[T any](n, c int) []T {
	var z T
	if c < n {
		c = n
	}
	if n < 0 {
		panic(allocPanic{errOutOfMemory()})
	}
	chargeAlloc(c, unsafe.Sizeof(z))
	return make([]T, n, c)
}

// mkVec is make(vec[T], n) through the choke point.
func mkVec[T any](n int) vec[T] { return vec[T](mk[T](n)) }

// satMul multiplies two non-negative ints, saturating at math.MaxInt.
func satMul(a, b int) int {
	if a == 0 || b == 0 {
		return 0
	}
	if a < 0 || b < 0 {
		return math.MaxInt
	}
	if a > math.MaxInt/b {
		return math.MaxInt
	}
	return a * b
}

// cpSlice returns a copy of xs made through the choke point.
func cpSlice[T any](xs []T) []T {
	out := mk[T](len(xs))
	copy(out, xs)
	return out
}

// checkPoll asks the budget of the calling goroutine whether the running
// operation must stop, and unwinds when it must.
func checkPoll() {
	if budgetActive.Load() == 0 {
		return
	}
	if b := currentBudget(); b != nil && b.Poll != nil {
		if err := b.Poll(); err != nil {
			panic(allocPanic{err})
		}
	}
}

// PollNow asks the budget entered on the calling goroutine whether the
// running evaluation must stop (cancellation, time or output limit).
func PollNow() error {
	if budgetActive.Load() == 0 {
		return nil
	}
	if b := currentBudget(); b != nil && b.Poll != nil {
		return b.Poll()
	}
	return nil
}
