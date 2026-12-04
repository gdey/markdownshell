package run

import (
	"context"
	"testing"
	"time"

	"github.com/gdey/markdownshell/doc"
)

// A Kill that lands after a block took the workspace but before the
// interpreter began evaluating it must still stop it. Interrupt alone
// does nothing in that gap, so the block ran on and the test that kills
// a spinning block timed out on a slow CI runner.
func TestOctaveKillBeforeEval(t *testing.T) {
	d, err := doc.Parse([]byte("```octave {#spin}\nwhile true\nend\n```\n"))
	if err != nil {
		t.Fatal(err)
	}
	b := d.Blocks[0]
	var o octave
	in, ctx := o.start(context.Background())
	if !o.kill() {
		t.Fatal("kill found nothing running")
	}
	done := make(chan *Result)
	go func() {
		r := &Result{Block: b}
		runOctave(ctx, d, b, r, Options{Dir: t.TempDir()}, in, nil, nil, func(Event) {})
		o.done()
		done <- r
	}()
	select {
	case r := <-done:
		if r.Status == 0 {
			t.Errorf("killed block didn't fail: %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a Kill before the block began evaluating didn't stop it")
	}
}
