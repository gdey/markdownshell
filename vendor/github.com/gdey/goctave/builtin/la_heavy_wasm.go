//go:build wasm

package builtin

// On wasm there is one thread and no preemption, so a kernel running on a
// second goroutine would keep the deadline from firing until it finished:
// abandoning it is impossible. Heavy kernels therefore run inline, and the
// up-front refusal is the only protection, so it uses a realistic speed
// and no slack: a kernel is refused unless it is expected to finish within
// the time left.
const (
	heavyAsync = false
	// heavyFlopsPerSec is the slow end of what wazero 1.12 measured on an
	// x86-64 host (0.7e9 for eig, 1.7e9 for a linear solve, in cost units
	// per second).
	heavyFlopsPerSec = 7e8
	heavySlack       = 1
)
