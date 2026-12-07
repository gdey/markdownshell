//go:build !wasm

package builtin

// strBtMaxDepth: native goroutine stacks may grow to 1 GB.
const strBtMaxDepth = 100_000
