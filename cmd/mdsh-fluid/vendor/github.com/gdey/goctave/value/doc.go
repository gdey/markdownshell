// Package value implements goctave's run-time value model: dense N-d arrays
// of every Octave numeric class (plus logical and char), cell arrays, struct
// arrays and function handles, together with the operators, indexing,
// assignment, concatenation and conversion rules of the Octave language.
//
// The package depends only on the standard library. Linear-algebra kernels
// (matrix division, general matrix power) are supplied by the embedding
// program through [Hooks].
//
// # Storage
//
// Arrays are column-major. Dims always has at least two entries and never has
// trailing singleton dimensions beyond the second. Integer classes use their
// native Go type; int64 and uint64 arithmetic never round-trips through
// float64. Complex double/single arrays are Class Double/Single with
// IsComplex() true; operator results whose imaginary parts are all zero are
// narrowed to real.
//
// # Value semantics and the ownership protocol
//
// Values are immutable to their holders. Every function in this package
// leaves its arguments observably unchanged, EXCEPT the functions whose name
// ends in InPlace and the builder methods documented as mutating (Cell.Set,
// Struct.Set, Struct.SetAt), which exist for constructing fresh values.
//
// To let the interpreter run `x(i) = v` and `x(end+1) = v` without copying x
// each time, every container value carries a sticky "shared" mark:
//
//   - [Share] sets the mark. The holder of a value MUST call Share whenever it
//     creates a second reference to it: when a variable is read as a whole
//     value (`y = x`, `f(x)`, `{x}`), when a built-in returns the same Value
//     twice, or stores one Value in two places.
//   - The InPlace functions ([IndexAssignInPlace], [CellAssignInPlace],
//     [SetFieldInPlace], [SetFieldIndexedInPlace], [DeleteInPlace]) mutate
//     their first argument when it is not marked shared, and otherwise work
//     on a private copy. Either way the result is exclusively owned by the
//     caller and the argument must no longer be used. Growth of a vector by
//     one element is amortised O(1) (capacity doubling).
//   - The element getters that hand out the Values stored in a cell or struct
//     ([CellIndex], [GetField], Cell.At, Cell.Elems, Struct.Get, Struct.GetAt,
//     and Index on a cell/struct) mark the returned elements shared, so they
//     are always safe to bind elsewhere.
//   - Copying a container marks its children shared (copy-on-write, one level
//     at a time).
//
// Nested updates such as `s.x(end+1) = v` or `c{3}(2) = v` stay amortised O(1)
// with this recipe:
//
//	s = value.Own(s)                  // exclusive (copies only if shared)
//	elem := s.(*value.Struct).Peek(0, "x") // no shared mark
//	elem, err = value.IndexAssignInPlace(elem, idx, v)
//	s, err = value.SetFieldInPlace(s, "x", elem)
//
// Functions without the InPlace suffix never mutate, never return storage
// that aliases an argument's storage, and may return an argument itself
// (same pointer) when nothing changes.
//
// # Reference objects
//
// [Map] (containers.Map) is the one exception to value semantics: it is a
// handle object. Share, Own and Clone return the same *Map, a map always
// reports itself shared, and Map.Set / Map.Remove mutate it for every
// holder. The values stored in a map are ordinary values and are marked
// shared when stored.
//
// # Allocation, memory budget and cancellation
//
// Scripts decide how big values get, so every slice this package makes
// whose length depends on script data comes from one choke point (mk and
// friends in alloc.go). The choke point
//
//   - computes sizes without overflow (an element count that overflows
//     saturates) and rejects negative sizes and sizes above the hard cap
//     ([MaxAllocBytes], 2 GiB by default, see [SetMaxAllocBytes]), so that
//     no request can make the Go runtime panic or die of memory exhaustion;
//   - charges the [Budget] entered on the calling goroutine, if any. A
//     budget keeps an upper estimate of live bytes that only grows; when
//     it passes Budget.Limit the owner's Recount callback measures what is
//     really reachable (see [Sizer]) and the allocation fails only if
//     that, the bytes still in flight and the request exceed the limit.
//
// A rejected request is Octave's error "out of memory or dimension too
// large for Octave's index type" (identifier Octave:out-of-memory, see
// [ErrOutOfMemory]). The functions of this package that return an error
// return it. The constructors without an error result (Zeros, NewCell,
// Scalar, Str, ...) cannot: they unwind with a panic whose value
// [AllocPanicError] recognises; [RecoverAlloc] turns it into an error
// (`defer value.RecoverAlloc(&err)`), and package interp does that at the
// boundary of every built-in call and statement, so that scripts see an
// ordinary, catchable error. Code that makes its own script-sized slices
// (and wraps them with [New], [CellFrom], ...) calls [CheckAlloc] or
// [CheckDims] first: they apply the same checks and charges and return
// the error instead of unwinding.
//
// Budgets are bound to goroutines ([Budget.Enter], [Budget.Leave]), not
// passed as arguments, so the hundreds of functions of this package keep
// their signatures and concurrent interpreters are charged separately.
// The binding is looked up through the address of the runtime's goroutine
// descriptor, read by a three-instruction assembly stub on amd64 and
// arm64 (goid_*.s); other platforms parse the goroutine id from
// runtime.Stack, which is slower but equivalent. Without an entered
// budget only the hard cap applies.
//
// The budget also carries a Poll callback: the long-running loops of this
// package (the matrix product, [Equal] on large nested values) call it
// from time to time and stop when it reports cancellation; [PollNow] is
// the same check for other packages. Recursive walks over values ([Equal],
// [Sizer]) are iterative and remember the shared containers they have
// seen, so neither deep nesting nor values that share substructure
// (x = {x, x} repeated) cost stack or exponential time.
//
// # Errors
//
// All errors caused by Octave-level mistakes are *[Error] values whose
// message follows Octave's wording and whose ID is the Octave error
// identifier when one is known.
package value
