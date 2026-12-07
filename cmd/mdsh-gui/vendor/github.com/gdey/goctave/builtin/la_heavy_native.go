//go:build !wasm

package builtin

const (
	// heavyAsync: heavy kernels run on a goroutine that a cancelled
	// evaluation can abandon (see la_heavy.go).
	heavyAsync = true
	// heavyFlopsPerSec is an optimistic kernel throughput in cost units
	// (cube2/work3) per second, used only to refuse calls that cannot
	// possibly finish before the deadline. Native kernels on a current
	// x86-64 or arm64 core run at roughly 0.8e10 to 2e10.
	heavyFlopsPerSec = 2e10
	// heavySlack: a call is refused when its estimated time exceeds
	// heavySlack times the time left. Generous here, because a kernel that
	// overruns is abandoned at the deadline.
	heavySlack = 4
)
