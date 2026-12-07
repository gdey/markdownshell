package value

import "unsafe"

// Building a scalar's store interface without the separate allocation Go
// makes when a slice value is converted to an interface.
//
// A non-empty interface value is two words: the itab of the dynamic type
// and a pointer to the value. Converting a vec[T] (a slice header, three
// words) to store copies the header to a new heap object and points the
// interface at it. A scalar keeps the header inside its own allocation
// instead (scalarF64.hdr) and points the interface there, saving one
// allocation per scalar: the most frequent allocation of scalar loops,
// which matters most under WebAssembly, where allocation and garbage
// collection are expensive.
//
// This relies only on the interface layout every Go release has used. It
// is safe because the pointed-to header is never modified after the
// interface is built (code replaces a.data as a whole), and the garbage
// collector keeps the containing object alive through the interior
// pointer. TestStoreInPlace checks that such an interface behaves exactly
// like a converted one.

// ifaceWords is the layout of a non-empty interface value.
type ifaceWords struct {
	tab  unsafe.Pointer
	data unsafe.Pointer
}

// itabOf returns the itab word of s.
func itabOf(s store) unsafe.Pointer { return (*ifaceWords)(unsafe.Pointer(&s)).tab }

var (
	tabVecF64  = itabOf(vec[float64]{})
	tabVecBool = itabOf(vec[bool]{})
)

// setStoreInPlace makes *dst the store interface whose dynamic type has
// itab tab and whose value is the slice header at hdr.
func setStoreInPlace(dst *store, tab unsafe.Pointer, hdr unsafe.Pointer) {
	w := (*ifaceWords)(unsafe.Pointer(dst))
	w.tab = tab
	w.data = hdr
}
