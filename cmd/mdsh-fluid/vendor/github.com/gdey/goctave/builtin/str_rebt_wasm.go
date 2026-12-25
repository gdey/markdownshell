//go:build wasm

package builtin

// strBtMaxDepth is lower on wasm, where the wasm host's call stack is the
// limit (see interp's eval_nest_wasm.go).
const strBtMaxDepth = 20_000
