//go:build !wasm

package value

// HardwareFMA reports whether math.FMA compiles to (or dispatches to) a
// hardware fused multiply-add on this platform. Where it does, real matrix
// products and range elements are computed with fused multiply-adds, which
// matches the BLAS of the reference Octave build bit for bit. Where it does
// not (wasm), math.FMA is a slow software emulation: range elements still
// equal the fused result (computed cheaply when the product is exact) and
// products with a short inner dimension are still fused (see GemmFused),
// but longer sums use a separate multiply and add, whose results may
// differ from Octave's in the last bit.
const HardwareFMA = true
