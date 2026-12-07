//go:build wasm

package value

// HardwareFMA is false on wasm, which has no fused multiply-add
// instruction: math.FMA is emulated in software there and is roughly two
// orders of magnitude slower than a multiply and an add. See fma_hw.go.
const HardwareFMA = false
