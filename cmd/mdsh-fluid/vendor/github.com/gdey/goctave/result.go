package goctave

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/parser"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/plot/svg"
)

// Result is what one Eval produced. Eval always returns a non-nil Result,
// also when it returns an error: output and figures produced before the
// error are kept.
type Result struct {
	// Output is everything the code printed (including warnings, unless
	// WithStderr was used). It is recorded also when WithStdout streams
	// the output; only WithCapture(false) leaves it empty.
	Output string
	// Figures holds the final state of every figure created or modified
	// during this Eval, in order of first modification.
	Figures []*Figure
	// Events lists output, warnings, figures and the error in the order
	// they happened, each with the line span of the top-level statement
	// that produced it; see the package documentation. Not recorded with
	// WithCapture(false).
	Events []Event
	// Values lists every result that was displayed automatically because
	// its statement did not end with a semicolon ("x = 5" printed for
	// `x = 5`), in order: the name, the value itself, the source line and
	// the text that was printed for it. At most 10000 values are recorded
	// per evaluation. Not recorded with WithCapture(false).
	Values []DisplayedValue
	// Ans is the value of the variable ans when this evaluation assigned
	// it (an expression statement such as `3 + 4`, displayed or not), and
	// nil otherwise.
	Ans Value
	// Diagnostics lists the syntax errors of the source. When it is not
	// empty nothing was executed.
	Diagnostics []Diagnostic
	// Err is the error that stopped the evaluation, or nil. It is the
	// same value Eval returns as its error.
	Err *Error
	// Quit reports that the code called exit or quit; ExitStatus is the
	// status it asked for. This is not an error.
	Quit       bool
	ExitStatus int
	// Duration is the wall-clock time of the evaluation.
	Duration time.Duration
}

// DisplayedValue is one automatically displayed result of an evaluation.
type DisplayedValue struct {
	// Name is the name the value was displayed under: the variable name,
	// or "ans".
	Name string
	// Value is the displayed value.
	Value Value
	// Line is the line of the top-level statement that displayed it.
	Line int
	// Text is exactly what was printed for it, e.g. "x = 5\n" or
	// "A =\n\n   1   2\n   3   4\n\n". It is a part of Result.Output.
	Text string
}

// Timeline returns Events condensed for display: every figure appears
// once, in its final state, at the position of its last change, and the
// output around dropped intermediate snapshots is merged into one
// EventOutput. Warnings and the error are kept as they are.
func (r *Result) Timeline() []Event {
	out := make([]Event, 0, len(r.Events))
	for _, ev := range r.Events {
		if ev.Kind == EventFigure && !ev.Final {
			continue
		}
		if n := len(out); ev.Kind == EventOutput && n > 0 && out[n-1].Kind == EventOutput {
			out[n-1].Text += ev.Text
			continue
		}
		out = append(out, ev)
	}
	return out
}

// EventKind classifies an Event.
type EventKind int

// The event kinds.
const (
	// EventOutput is printed text.
	EventOutput EventKind = iota
	// EventFigure is a figure that was created or changed.
	EventFigure
	// EventError is the error that stopped the evaluation (always last).
	EventError
	// EventWarning is a warning message ("warning: ...\n").
	EventWarning
)

// String returns "output", "figure", "error" or "warning".
func (k EventKind) String() string {
	switch k {
	case EventOutput:
		return "output"
	case EventFigure:
		return "figure"
	case EventError:
		return "error"
	case EventWarning:
		return "warning"
	}
	return "unknown"
}

// Event is one item of the ordered record of an evaluation.
type Event struct {
	Kind EventKind
	// Text is the printed text (EventOutput), the warning line including
	// "warning: " and the newline (EventWarning) or the error text
	// "error: ..." (EventError).
	Text string
	// Figure is set for EventFigure: a snapshot of the figure at the time
	// of the event.
	Figure *Figure
	// Final is set on the last EventFigure of each figure number in
	// Result.Events. A notebook-style UI that wants every figure once, in
	// its finished state, shows only the final ones. It is always false in
	// events passed to an event handler (the future is not known yet).
	Final bool
	// Err is set for EventError.
	Err *Error
	// Line and EndLine are the 1-based first and last source line of the
	// top-level statement that produced the event (0 when unknown, e.g.
	// for output printed during Call). Output of a loop or of a function
	// called by the statement belongs to that statement. For EventFigure
	// it is the last statement that changed the figure before it was
	// flushed; for EventError the statement that failed (see Error.Inner
	// for the position inside a function).
	Line, EndLine int
}

// Diagnostic is a syntax error with its source range. Lines and columns
// are 1-based (columns count bytes); offsets are 0-based byte offsets;
// the range is half-open.
type Diagnostic struct {
	File              string
	Message           string
	Line, Col         int
	EndLine, EndCol   int
	Offset, EndOffset int
}

// String formats the diagnostic as "file:line:col: message".
func (d Diagnostic) String() string {
	if d.File != "" {
		return fmt.Sprintf("%s:%d:%d: %s", d.File, d.Line, d.Col, d.Message)
	}
	return fmt.Sprintf("%d:%d: %s", d.Line, d.Col, d.Message)
}

func diagnosticsOf(errs []*parser.Error) []Diagnostic {
	if len(errs) == 0 {
		return nil
	}
	out := make([]Diagnostic, len(errs))
	for i, e := range errs {
		out[i] = Diagnostic{
			File: e.File, Message: e.Msg,
			Line: e.Span.Start.Line, Col: e.Span.Start.Col,
			EndLine: e.Span.End.Line, EndCol: e.Span.End.Col,
			Offset: e.Span.Start.Offset, EndOffset: e.Span.End.Offset,
		}
	}
	return out
}

// ErrorKind says why an evaluation stopped.
type ErrorKind int

// The error kinds.
const (
	// RuntimeError is an uncaught Octave error (error(...), an undefined
	// name, a bad index, too deep a recursion, ...).
	RuntimeError ErrorKind = iota
	// ParseError means the source has syntax errors; see
	// Result.Diagnostics.
	ParseError
	// LimitError means one of the Limits was exceeded: MaxSteps
	// (ErrStepLimit), MaxOutputBytes (ErrOutputLimit), MaxBytes
	// (ErrMemoryLimit) or MaxFigures / MaxPlotPoints (ErrFigureLimit).
	// The last three are raised as Octave errors that a script may catch;
	// the kind applies when they end the evaluation.
	LimitError
	// CancelledError means the context was cancelled or its deadline (or
	// Limits.Timeout) passed.
	CancelledError
	// InternalError is a bug in goctave or in a host function (a
	// recovered panic), or a host-side failure such as an unreadable file.
	InternalError
)

// String names the kind.
func (k ErrorKind) String() string {
	switch k {
	case RuntimeError:
		return "runtime"
	case ParseError:
		return "parse"
	case LimitError:
		return "limit"
	case CancelledError:
		return "cancelled"
	case InternalError:
		return "internal"
	}
	return "unknown"
}

// Sentinel causes; test with errors.Is(err, goctave.ErrStepLimit).
var (
	// ErrStepLimit is the cause of a Limits.MaxSteps violation.
	ErrStepLimit = interp.ErrStepLimit
	// ErrOutputLimit is the cause of a Limits.MaxOutputBytes violation.
	ErrOutputLimit = interp.ErrOutputLimit
	// ErrInternal is the cause of an error produced by a recovered panic.
	ErrInternal = interp.ErrInternal
)

// Frame is one entry of an error's call stack: function name ("" for
// top-level code), source name, line and column (1-based, 0 if unknown).
//
// Advanced: Frame is an alias of interp.Frame; only its fields Name, File,
// Line and Column are covered by the compatibility promise.
type Frame = interp.Frame

// Error is the error type returned by Eval, EvalNamed, EvalFile and Call.
type Error struct {
	// Kind says why the evaluation stopped.
	Kind ErrorKind
	// Identifier is the Octave error identifier ("Octave:undefined-function",
	// "MyPkg:myid", ...) or "".
	Identifier string
	// Message is the message without the "error: " prefix.
	Message string
	// Stack is the Octave call stack where the error was raised,
	// innermost frame first.
	Stack []Frame
	// Line and Column locate the error in the evaluated source: the
	// position of the syntax error, or the top-level statement that was
	// running (0 when unknown). EndLine is the last line of that
	// statement. With RunBlock and BlockOptions.FirstLine these are lines
	// of the enclosing document.
	Line, Column int
	EndLine      int
	// Inner is the innermost frame of Stack: where the error was raised.
	// For an error inside a function it names the function and the line
	// in the source that defines it, while Line stays the top-level
	// statement that led there. It is the zero Frame when there is no
	// stack (syntax errors, host-side failures).
	Inner Frame

	cause error
}

// Error returns what Octave prints: "error: <message>".
func (e *Error) Error() string { return "error: " + e.Message }

// Unwrap returns the cause for host-level failures: context.Canceled or
// context.DeadlineExceeded, ErrInterrupted, ErrStepLimit, ErrOutputLimit,
// ErrMemoryLimit, ErrFigureLimit, ErrInternal or ErrNotInitialized.
func (e *Error) Unwrap() error { return e.cause }

// IsScriptError reports whether the error was caused by the code itself
// (a syntax error or an uncaught Octave error) rather than by a limit, a
// cancellation or an internal failure.
func (e *Error) IsScriptError() bool { return e.Kind == RuntimeError || e.Kind == ParseError }

// convertError turns an interpreter error into the public form. quit
// reports exit/quit, which is not an error.
func convertError(err error, topFile string) (e *Error, quit bool, status int) {
	if err == nil {
		return nil, false, 0
	}
	var q *interp.QuitError
	if errors.As(err, &q) {
		return nil, true, q.Status
	}
	if errors.Is(err, interp.ErrQuit) {
		return nil, true, 0
	}
	ie := interp.AsError(err)
	e = &Error{Identifier: ie.Identifier, Message: ie.Message, Stack: ie.Stack, cause: ie.Unwrap()}
	if len(e.Stack) > 0 {
		e.Inner = e.Stack[0]
	}
	switch {
	case isLimitCause(err), ie.Identifier == "Octave:plot-limit":
		e.Kind = LimitError
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		e.Kind = CancelledError
	case errors.Is(err, interp.ErrInternal):
		e.Kind = InternalError
	case !ie.Catchable():
		e.Kind = InternalError
	}
	// The outermost frame is the top-level statement of the evaluated
	// source.
	for i := len(e.Stack) - 1; i >= 0; i-- {
		fr := e.Stack[i]
		if fr.Line > 0 && fr.Name == "" && fr.File == topFile {
			e.Line, e.Column = fr.Line, fr.Column
			break
		}
	}
	if e.Line == 0 && len(e.Stack) > 0 {
		last := e.Stack[len(e.Stack)-1]
		e.Line, e.Column = last.Line, last.Column
	}
	return e, false, 0
}

// ----- figures -----

// Figure is a snapshot of a plot figure taken when it was flushed. It does
// not change when the script goes on modifying the figure.
type Figure struct {
	// Number is the figure number (figure(n)).
	Number int
	// Name is the figure's name property, usually "".
	Name string
	// Line and EndLine are the line span of the last top-level statement
	// that changed the figure before the snapshot (0 when unknown).
	Line, EndLine int

	model  *plot.Figure
	maxSVG int64 // Limits.MaxSVGBytes at snapshot time
}

// Model returns the figure's object model for hosts that render figures
// themselves. The model belongs to the snapshot and may be modified. It
// returns nil for a nil Figure.
//
// Advanced: package plot is not covered by the compatibility promise of
// the root package.
func (f *Figure) Model() *plot.Figure {
	if f == nil {
		return nil
	}
	return f.model
}

// Title returns the title of the figure's first axes that has one, or "".
func (f *Figure) Title() string {
	if f == nil || f.model == nil {
		return ""
	}
	for _, ax := range f.model.Axes {
		if ax != nil && ax.Title.Text != "" {
			return ax.Title.Text
		}
	}
	return ""
}

// ErrFigureTooLarge is returned by Figure.SVG, WriteSVG and SVGContext
// (and wrapped by RunBlock) when the rendered document would exceed
// Limits.MaxSVGBytes or the SVGMaxBytes option.
var ErrFigureTooLarge = errors.New("goctave: rendered figure exceeds the size limit")

// Theme selects the colours of a rendered figure.
type Theme int

// The themes.
const (
	// ThemeLight draws dark axes and text on a white background.
	ThemeLight Theme = iota
	// ThemeDark draws light axes and text on a dark background.
	ThemeDark
)

// SVGOption configures Figure.SVG and Figure.WriteSVG.
type SVGOption func(*svgConfig)

type svgConfig struct {
	svg.Options
	maxBytes int64
	hasMax   bool
}

// SVGTheme selects the light or dark theme.
func SVGTheme(t Theme) SVGOption {
	return func(o *svgConfig) {
		if t == ThemeDark {
			o.Theme = svg.ThemeDark
		} else {
			o.Theme = svg.ThemeLight
		}
	}
}

// SVGSize overrides the figure size in pixels (a non-positive value keeps
// the figure's own width or height).
func SVGSize(width, height float64) SVGOption {
	return func(o *svgConfig) { o.Width, o.Height = width, height }
}

// SVGTransparent omits the figure background so the page shows through.
func SVGTransparent() SVGOption { return func(o *svgConfig) { o.Transparent = true } }

// SVGIDPrefix sets the prefix of all element ids. Ids must be unique when
// several figures are inlined in one HTML page; the default prefix is
// "fig<number>", so set one when a page shows the same figure number more
// than once (several runs, or several snapshots of one figure).
func SVGIDPrefix(prefix string) SVGOption { return func(o *svgConfig) { o.IDPrefix = prefix } }

// SVGFontFamily sets the CSS font-family of all text.
func SVGFontFamily(family string) SVGOption { return func(o *svgConfig) { o.FontFamily = family } }

// SVGMaxBytes overrides the size limit of the rendered document for this
// call (the default is the Limits.MaxSVGBytes of the interpreter that made
// the figure); n <= 0 removes the limit.
func SVGMaxBytes(n int64) SVGOption {
	return func(o *svgConfig) { o.maxBytes, o.hasMax = n, true }
}

// SVG renders the figure as a self-contained SVG document. It fails with
// ErrFigureTooLarge when the document would exceed the size limit.
func (f *Figure) SVG(opts ...SVGOption) (string, error) {
	return f.SVGContext(context.Background(), opts...)
}

// SVGContext is SVG under a context: rendering stops with the context's
// error when ctx is cancelled or its deadline passes. Rendering a figure
// with millions of points can take seconds; hosts that render figures of
// untrusted scripts should pass a context with a deadline.
func (f *Figure) SVGContext(ctx context.Context, opts ...SVGOption) (string, error) {
	var sb strings.Builder
	if err := f.WriteSVGContext(ctx, &sb, opts...); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// WriteSVG renders the figure as a self-contained SVG document to w. When
// it fails (size limit, write error) w has received a truncated document.
func (f *Figure) WriteSVG(w io.Writer, opts ...SVGOption) error {
	return f.WriteSVGContext(context.Background(), w, opts...)
}

// WriteSVGContext is WriteSVG under a context, see SVGContext.
func (f *Figure) WriteSVGContext(ctx context.Context, w io.Writer, opts ...SVGOption) error {
	if f == nil || f.model == nil {
		return errors.New("goctave: nil figure")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var o svgConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	limit := f.maxSVG
	if o.hasMax {
		limit = o.maxBytes
	}
	return renderSVG(ctx, w, f.model, o.Options, limit)
}

// guardWriter stops a rendering that exceeds its byte budget or whose
// context ended.
type guardWriter struct {
	w     io.Writer
	ctx   context.Context
	left  int64
	limit bool
	err   error
}

func (g *guardWriter) Write(p []byte) (int, error) {
	if g.err != nil {
		return 0, g.err
	}
	if err := g.ctx.Err(); err != nil {
		g.err = err
		return 0, err
	}
	if g.limit {
		if int64(len(p)) > g.left {
			g.err = ErrFigureTooLarge
			return 0, g.err
		}
		g.left -= int64(len(p))
	}
	return g.w.Write(p)
}

func snapshotFigure(f *plot.Figure) *Figure {
	cp := deepCopy(reflect.ValueOf(f), map[uintptr]reflect.Value{}).Interface().(*plot.Figure)
	return &Figure{Number: cp.Number, Name: cp.Name, model: cp}
}

// deepCopy copies a plot model (exported fields only, which is all the
// model has), preserving pointer aliasing such as Figure.Current.
func deepCopy(v reflect.Value, seen map[uintptr]reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		if c, ok := seen[v.Pointer()]; ok && c.Type() == v.Type() {
			return c
		}
		c := reflect.New(v.Type().Elem())
		seen[v.Pointer()] = c
		c.Elem().Set(deepCopy(v.Elem(), seen))
		return c
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		c := reflect.New(v.Type()).Elem()
		c.Set(deepCopy(v.Elem(), seen))
		return c
	case reflect.Struct:
		c := reflect.New(v.Type()).Elem()
		c.Set(v) // copies scalar fields
		for i := 0; i < v.NumField(); i++ {
			if !v.Type().Field(i).IsExported() {
				continue
			}
			if needsCopy(v.Field(i).Kind()) {
				c.Field(i).Set(deepCopy(v.Field(i), seen))
			}
		}
		return c
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		c := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		if needsCopy(v.Type().Elem().Kind()) {
			for i := 0; i < v.Len(); i++ {
				c.Index(i).Set(deepCopy(v.Index(i), seen))
			}
		} else {
			reflect.Copy(c, v)
		}
		return c
	case reflect.Array:
		c := reflect.New(v.Type()).Elem()
		c.Set(v)
		if needsCopy(v.Type().Elem().Kind()) {
			for i := 0; i < v.Len(); i++ {
				c.Index(i).Set(deepCopy(v.Index(i), seen))
			}
		}
		return c
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		c := reflect.MakeMapWithSize(v.Type(), v.Len())
		it := v.MapRange()
		for it.Next() {
			c.SetMapIndex(it.Key(), deepCopy(it.Value(), seen))
		}
		return c
	}
	return v
}

func needsCopy(k reflect.Kind) bool {
	switch k {
	case reflect.Pointer, reflect.Interface, reflect.Struct, reflect.Slice, reflect.Array, reflect.Map:
		return true
	}
	return false
}
