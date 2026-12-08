//go:build !wasm

package interp

// yieldEvery is 0: where the runtime can preempt, evaluations never need
// to yield explicitly (see yield_wasm.go).
const yieldEvery = 0
