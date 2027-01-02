//go:build wasm

package interp

// maxEvalNest is lower on wasm, where every Go call is a call of the wasm
// host's engine and the host's call stack is the limit (wazero allows 400
// MB); 200000 nested evaluations overflow it there, 60000 do not.
const maxEvalNest = 50000
