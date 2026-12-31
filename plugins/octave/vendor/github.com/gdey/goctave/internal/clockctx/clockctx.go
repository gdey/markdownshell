// Package clockctx makes context deadlines visible to busy code on
// platforms that cannot preempt it.
package clockctx

import (
	"context"
	"time"
)

// clockDeadline is a context whose Err also reports the deadline as
// exceeded once the clock has passed it, without waiting for the
// context's timer to fire.
//
// The timer that marks a deadline context as done runs on its own
// goroutine. Where the runtime cannot preempt a busy goroutine (wasm,
// which has a single thread and no preemption) that timer never gets to
// run while an evaluation loops, so a check of ctx.Err() alone would never
// see the deadline. Comparing with the clock makes every cancellation
// check in the interpreter honour Limits.Timeout and BlockOptions.Timeout
// on every platform; it needs a clock that moves (on wasm, a host that
// supplies a real monotonic clock).
type clockDeadline struct {
	context.Context
	deadline time.Time
}

// With returns ctx, wrapped so that its Err reports
// context.DeadlineExceeded as soon as the clock has passed ctx's deadline.
// A context without a deadline is returned unchanged. Err reads the clock,
// which is a call into the host under wasm: callers on very hot paths
// should check less often (the interpreter does so for function calls).
func With(ctx context.Context) context.Context {
	if dl, ok := ctx.Deadline(); ok {
		return clockDeadline{Context: ctx, deadline: dl}
	}
	return ctx
}

func (c clockDeadline) Err() error {
	if err := c.Context.Err(); err != nil {
		return err
	}
	if !time.Now().Before(c.deadline) {
		return context.DeadlineExceeded
	}
	return nil
}
