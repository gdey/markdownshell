//go:build wasm

package interp

// yieldEvery is the number of steps (a power of two) after which a long
// evaluation yields the processor. On wasm there is one thread and no
// preemption, so the Go runtime's background garbage-collection workers
// only run when the evaluating goroutine yields; when the host's clock
// does not move (wazero's default fake clocks) nothing else makes it
// yield, and a loop that allocates a value per step exhausts linear memory
// although almost all of it is garbage.
const yieldEvery = 1 << 12
