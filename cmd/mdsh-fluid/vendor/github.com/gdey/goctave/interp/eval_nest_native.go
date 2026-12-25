//go:build !wasm

package interp

// maxEvalNest: native goroutine stacks may grow to 1 GB.
const maxEvalNest = 200000
