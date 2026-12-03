package goctave

import (
	"context"
	"errors"
	"io"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/plot/svg"
)

// renderSVG renders model to w, stopping when ctx ends or more than limit
// bytes (limit > 0) would be written.
func renderSVG(ctx context.Context, w io.Writer, model *plot.Figure, o svg.Options, limit int64) error {
	// The renderer polls ctx and enforces MaxBytes itself; the guard
	// writer is the second line of defence at the facade's boundary.
	g := &guardWriter{w: w, ctx: ctx, left: limit, limit: limit > 0}
	if limit > 0 {
		o.MaxBytes = limit
	}
	err := svg.RenderContext(ctx, g, model, o)
	switch {
	case g.err != nil:
		return g.err
	case errors.Is(err, svg.ErrTooLarge):
		return ErrFigureTooLarge
	}
	return err
}

// Sentinel causes of the resource limits enforced inside the interpreter.
var (
	// ErrMemoryLimit is the cause of the out-of-memory error raised when
	// Limits.MaxBytes (or the hard per-allocation cap) is exceeded. The
	// error is an ordinary Octave error ("out of memory or dimension too
	// large for Octave's index type", identifier Octave:out-of-memory)
	// that a script can catch with try/catch; uncaught, it ends the
	// evaluation with Kind LimitError.
	ErrMemoryLimit = interp.ErrMemoryLimit
	// ErrFigureLimit is the cause of the error raised when
	// Limits.MaxFigures or Limits.MaxPlotPoints is exceeded (identifier
	// Octave:plot-limit; a script can catch it). Uncaught, it ends the
	// evaluation with Kind LimitError.
	ErrFigureLimit = interp.ErrFigureLimit
)

// isLimitCause reports whether err was caused by one of the Limits.
func isLimitCause(err error) bool {
	return errors.Is(err, interp.ErrStepLimit) || errors.Is(err, interp.ErrOutputLimit) ||
		errors.Is(err, interp.ErrMemoryLimit) || errors.Is(err, interp.ErrFigureLimit)
}

// installDisplayDone connects the interpreter's "value was printed" hook.
func installDisplayDone(ip *Interpreter) {
	ip.in.SetDisplayDoneHook(func(interp.DisplayInfo) { ip.onDisplayDone() })
}

func init() { pngRender = renderPNG }
