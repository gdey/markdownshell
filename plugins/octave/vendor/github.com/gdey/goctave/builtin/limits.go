package builtin

import (
	"math"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// This file is the one place where the built-in library talks to the
// host-safety machinery of the interpreter: the allocation check every
// script-sized allocation goes through, overflow-safe dimension
// arithmetic, and the cancellation poll for long loops.
//
// Rules for built-ins:
//
//   - Before a make whose length is computed from script-controlled
//     numbers (a size argument, a product of input sizes, a repetition
//     count), call allocN / allocDims. Sizes that are at most a small
//     constant times the size of an existing input need no check.
//   - Compute products of dimensions with mulInt / prodInts, never with
//     plain multiplication: they saturate instead of wrapping.
//   - Loops whose trip count depends on script data call ticker.tick
//     (or c.Poll directly when one iteration is expensive).

// overflowed is the value mulInt and prodInts return when the true result
// does not fit in an int; allocN rejects it.
const overflowed = -1

// mulInt returns a*b, or overflowed when either factor is negative or the
// product does not fit in an int.
func mulInt(a, b int) int {
	if a < 0 || b < 0 {
		return overflowed
	}
	if a == 0 || b == 0 {
		return 0
	}
	if a > math.MaxInt/b {
		return overflowed
	}
	return a * b
}

// prodInts is the overflow-safe product of dims: 0 when any entry is 0,
// overflowed when an entry is negative or the product does not fit.
func prodInts(dims ...int) int {
	n := 1
	zero := false
	for _, d := range dims {
		if d == 0 {
			zero = true
		}
		if d < 0 {
			return overflowed
		}
	}
	if zero {
		return 0
	}
	for _, d := range dims {
		if n = mulInt(n, d); n == overflowed {
			return overflowed
		}
	}
	return n
}

// Element sizes for allocN.
const (
	szFloat   = 8
	szComplex = 16
	szInt     = 8
	szByte    = 1
	szValue   = 16 // an interface word pair: cell elements, []value.Value
)

// allocN must be called before allocating n elements of elemSize bytes
// when n depends on script data. It returns Octave's "out of memory or
// dimension too large for Octave's index type" error when n is negative
// (see mulInt), exceeds the hard cap of package value, or does not fit in
// the memory budget of the evaluation.
func allocN(n, elemSize int) error {
	return value.CheckAlloc(int64(n), elemSize)
}

// allocDims is allocN for an array with the given dimensions.
func allocDims(elemSize int, dims ...int) error {
	return allocN(prodInts(dims...), elemSize)
}

// errOutOfMemory is the error of a refused allocation.
func errOutOfMemory() error {
	return value.CheckAlloc(-1, 1)
}

// ticker spreads cancellation polls over the iterations of a tight loop:
// tick returns c.Poll() on every 4096th call and nil otherwise, so it is
// cheap enough for per-element loops.
type ticker struct {
	c *interp.Call
	n uint32
}

// tick counts one iteration and polls now and then.
func (t *ticker) tick() error {
	t.n++
	if t.n&4095 != 0 {
		return nil
	}
	return t.c.Poll()
}

// add counts k iterations at once (for inner loops too hot to tick in)
// and polls when a multiple of 4096 was crossed.
func (t *ticker) add(k int) error {
	old := t.n
	t.n += uint32(k)
	if k >= 4096 || t.n>>12 != old>>12 {
		return t.c.Poll()
	}
	return nil
}

// pollFn returns a poll function for kernels that do not see the call:
// it polls on every 4096th invocation.
func pollFn(c *interp.Call) func() error {
	t := &ticker{c: c}
	return t.tick
}

// isLimitErr reports whether err is a cancellation, limit or
// out-of-memory error. Such errors must reach the interpreter unchanged:
// wrappers that prefix messages with the function name pass them through.
func isLimitErr(err error) bool {
	if err == nil {
		return false
	}
	e := interp.AsError(err)
	return !e.Catchable() || e.Identifier == "Octave:out-of-memory" || e.Identifier == "Octave:interrupt"
}

// maxNestDepth bounds the recursion of built-ins that walk nested cells
// and structs, so that a deeply nested value cannot overflow the Go stack
// (which is fatal, not recoverable).
const maxNestDepth = 512

// nestGuard protects a recursive walk over nested containers: it caps the
// depth and polls for cancellation at every node, and the allocation
// check of each visited cell bounds the work on values that share
// sub-trees (x = {x, x} repeated n times has 2^n leaves).
type nestGuard struct {
	c     *interp.Call
	depth int
}

func newNestGuard(c *interp.Call) *nestGuard { return &nestGuard{c: c} }

// enter counts one level of nesting; every successful enter must be
// paired with leave.
func (g *nestGuard) enter() error {
	if g.depth >= maxNestDepth {
		return g.c.Errorf("nesting of cell arrays or structures too deep (limit %d)", maxNestDepth)
	}
	if err := g.c.Poll(); err != nil {
		return err
	}
	g.depth++
	return nil
}

func (g *nestGuard) leave() { g.depth-- }

// mapCell applies f to every element of cell and returns a cell of the
// same dimensions; f may recurse through the guard.
func (g *nestGuard) mapCell(cell *value.Cell, f func(v value.Value) (value.Value, error)) (value.Value, error) {
	if err := g.enter(); err != nil {
		return nil, err
	}
	defer g.leave()
	n := cell.Numel()
	if err := allocN(n, szValue+64); err != nil {
		return nil, err
	}
	out := make([]value.Value, n)
	for i := 0; i < n; i++ {
		v, err := f(cell.At(i))
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return value.CellFrom(strDims(cell.Dims()), out), nil
}
