package builtin

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdey/goctave/interp"
)

// Cost guard for kernels that cannot be interrupted.
//
// The dense kernels (LU, QR, eigen and singular value decompositions,
// matrix functions, ...) run inside gonum or in tight native loops and
// cannot poll for cancellation. A script could therefore keep the host
// busy long after its deadline with a single call such as svd(rand(1500)).
//
// Every kernel call of the built-in library goes through a method of
// heavy (la_heavy_gen.go), which estimates the work in floating-point
// operations:
//
//   - below heavyInline the kernel runs inline, as before;
//   - when the evaluation has a deadline and even an optimistic estimate
//     of the run time exceeds the remaining time many times over, the
//     call is refused at once;
//   - otherwise the kernel runs in a goroutine on private copies of its
//     inputs while the interpreter waits for it or for cancellation. On
//     cancellation the built-in returns the cancellation error promptly
//     and the kernel is abandoned: it runs to completion in the
//     background and its result is dropped.
//
// The leak is bounded: an abandoned kernel holds one goroutine and its
// private matrices until it finishes, and while an interpreter has an
// abandoned kernel still running it refuses to start another heavy one
// ("... is still running"), so a script (or a host that keeps re-running
// it) cannot pile up background work. Kernels below heavyInline are not
// affected.

const (
	// heavyInline is the estimated cost (flops) below which a kernel runs
	// inline; it corresponds to roughly a tenth of a second.
	heavyInline = 2e8
	// heavyHostKey is the interp.HostData key of the per-interpreter
	// state.
	heavyHostKey = "builtin.heavy"
)

// heavyState is the per-interpreter record of abandoned kernels.
type heavyState struct {
	abandoned atomic.Int32 // kernels still running after their call returned
}

// heavy runs kernels for one interpreter.
type heavy struct {
	in   *interp.Interp
	name string // function name for error messages
}

// laH returns the kernel runner of a built-in call.
func laH(c *interp.Call) heavy { return heavy{in: c.Interp, name: c.Name} }

// opH returns the kernel runner of an operator hook.
func opH(in *interp.Interp, op string) heavy { return heavy{in: in, name: "operator " + op} }

func (h heavy) state() *heavyState {
	if st, ok := h.in.HostData(heavyHostKey).(*heavyState); ok {
		return st
	}
	st := &heavyState{}
	h.in.SetHostData(heavyHostKey, st)
	return st
}

// isHeavy reports whether a kernel of the given cost must go through run.
// A runner without an interpreter (value-level hooks) never offloads.
func (h heavy) isHeavy(cost float64) bool { return h.in != nil && cost >= heavyInline }

// run executes kernel, which must only touch private data, and waits for
// it or for the cancellation of the evaluation.
func (h heavy) run(cost float64, kernel func()) error {
	if err := h.in.Poll(); err != nil {
		return err
	}
	st := h.state()
	if st.abandoned.Load() > 0 {
		return interp.Errorf("Octave:interrupt",
			"%s: a computation abandoned by an earlier cancelled evaluation is still running; try again later", h.name)
	}
	ctx := h.in.Context()
	if ctx == nil {
		kernel()
		return nil
	}
	if dl, ok := ctx.Deadline(); ok {
		remaining := time.Until(dl).Seconds()
		if remaining < 0 {
			remaining = 0
		}
		if cost/heavyFlopsPerSec > heavySlack*remaining+0.05 {
			return interp.Errorf("Octave:interrupt",
				"%s: computation too large for the time limit of this evaluation", h.name)
		}
	}
	if !heavyAsync {
		return h.inline(kernel)
	}
	var (
		mu        sync.Mutex
		finished  bool
		abandoned bool
		panicked  any
	)
	done := make(chan struct{})
	go func() {
		defer func() {
			r := recover()
			mu.Lock()
			finished, panicked = true, r
			if abandoned {
				st.abandoned.Add(-1)
			}
			mu.Unlock()
			close(done)
		}()
		kernel()
	}()
	select {
	case <-done:
		if panicked != nil {
			return interp.Errorf("", "%s: internal error in numerical kernel: %v", h.name, panicked)
		}
		return nil
	case <-ctx.Done():
	}
	// Abandon the kernel unless it finished in the meantime.
	mu.Lock()
	if !finished {
		abandoned = true
		st.abandoned.Add(1)
	}
	mu.Unlock()
	if err := h.in.Poll(); err != nil {
		return err
	}
	return ctx.Err()
}

// inline runs kernel on the calling goroutine, turning a panic into an
// error as the goroutine path does.
func (h heavy) inline(kernel func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = interp.Errorf("", "%s: internal error in numerical kernel: %v", h.name, r)
		}
	}()
	kernel()
	return nil
}

// cube2 is the cost unit of a factorisation of an r x c matrix:
// max(r,c) * min(r,c)^2 flops.
func cube2(r, c int) float64 {
	lo, hi := float64(min(r, c)), float64(max(r, c))
	return hi * lo * lo
}

// work3 is the cost of a product-like kernel with loop bounds a, b, c.
func work3(a, b, c int) float64 { return float64(a) * float64(b) * float64(c) }
