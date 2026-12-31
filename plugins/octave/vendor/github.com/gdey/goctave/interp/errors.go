package interp

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/gdey/goctave/ast"
	"github.com/gdey/goctave/value"
)

// Frame is one entry of an error's call stack, innermost first.
type Frame struct {
	// Name is the function name; "" for top-level code.
	Name string
	// File is the name of the source the code came from.
	File string
	// Line and Column locate the statement being executed (1-based; 0 when
	// unknown).
	Line, Column int
}

// TraceName returns the name the frame has in Octave's "called from"
// traces: the function name, or for top-level code of a script file
// (File ends in ".m") the script name. It is "" for top-level code that
// did not come from a script file; such frames are not listed in traces.
func (f Frame) TraceName() string {
	if f.Name != "" {
		return f.Name
	}
	return scriptName(f.File)
}

// scriptName returns the script name of a source name ending in ".m"
// ("dir/foo.m" gives "foo"), or "".
func scriptName(file string) string {
	if !strings.HasSuffix(file, ".m") {
		return ""
	}
	base := strings.TrimSuffix(file, ".m")
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	return base
}

// traceLines renders the frames of a stack the way Octave lists them under
// "called from": one "    NAME at line L column C" line per named frame.
func traceLines(stack []Frame) string {
	var sb strings.Builder
	for _, f := range stack {
		name := f.TraceName()
		if name == "" {
			continue
		}
		if f.Line > 0 {
			fmt.Fprintf(&sb, "    %s at line %d column %d\n", name, f.Line, f.Column)
		} else {
			fmt.Fprintf(&sb, "    %s\n", name)
		}
	}
	return sb.String()
}

// Error is an Octave-level run-time error.
type Error struct {
	// Identifier is the Octave error identifier ("Octave:undefined-function",
	// "MyPkg:myid", ...) or "".
	Identifier string
	// Message is the error message without the "error: " prefix.
	Message string
	// Stack is the call stack at the point the error was raised, innermost
	// frame first.
	Stack []Frame

	// NoTrace suppresses the "error: called from" trace of the uncaught
	// error, as a message ending in a newline does in Octave.
	NoTrace bool

	// fatal errors (limits, cancellation, quit, internal errors) are not
	// catchable by try/catch.
	fatal bool
	cause error
}

// Error returns the text Octave prints for an uncaught error:
// "error: <message>".
func (e *Error) Error() string { return "error: " + e.Message }

// Report returns everything Octave prints for the uncaught error, each
// line ending in a newline: "error: <message>" and, when the error was
// raised inside a function or a script file, the trace
//
//	error: called from
//	    NAME at line L column C
//
// with one line per function or script on the call stack, innermost
// first. Errors the script cannot catch (limits, quit, ...) have no trace.
func (e *Error) Report() string {
	out := e.Error() + "\n"
	if e.fatal || e.NoTrace {
		return out
	}
	if tr := traceLines(e.Stack); tr != "" {
		out += "error: called from\n" + tr
	}
	return out
}

// Unwrap returns the underlying cause (ctx.Err() for a cancellation,
// ErrQuit for exit, one of the Err*Limit sentinels for a limit), or nil.
func (e *Error) Unwrap() error { return e.cause }

// Catchable reports whether a script's try/catch can catch the error.
// Limit, cancellation, quit and internal errors are not catchable.
func (e *Error) Catchable() bool { return !e.fatal }

// Sentinel causes of uncatchable errors; test with errors.Is.
var (
	// ErrQuit is the cause of the error returned when the script calls
	// exit or quit.
	ErrQuit = errors.New("quit")
	// ErrStepLimit is the cause of a Limits.MaxSteps violation.
	ErrStepLimit = errors.New("step limit exceeded")
	// ErrOutputLimit is the cause of a Limits.MaxOutputBytes violation.
	ErrOutputLimit = errors.New("output limit exceeded")
	// ErrInternal is the cause of an error produced by a recovered panic.
	ErrInternal = errors.New("internal error")
	// ErrFigureLimit is the cause of an error raised because of
	// Limits.MaxFigures or Limits.MaxPlotPoints (see LimitError).
	ErrFigureLimit = errors.New("figure limit exceeded")
)

// LimitError returns an ordinary (catchable) error with the given message
// whose cause is one of the limit sentinels, so that a host can classify
// it with errors.Is. The plotting built-ins use it with ErrFigureLimit.
func LimitError(cause error, format string, args ...any) *Error {
	return &Error{Message: fmt.Sprintf(format, args...), cause: cause}
}

// QuitError is the cause attached to the error produced by exit/quit; it
// carries the requested exit status and satisfies errors.Is(err, ErrQuit).
type QuitError struct{ Status int }

// Error implements error.
func (q *QuitError) Error() string { return fmt.Sprintf("quit (status %d)", q.Status) }

// Is makes errors.Is(err, ErrQuit) true.
func (q *QuitError) Is(target error) bool { return target == ErrQuit }

// Errorf creates an error with the given identifier (may be "") and a
// message formatted with fmt.Sprintf.
func Errorf(id, format string, args ...any) *Error {
	return &Error{Identifier: id, Message: fmt.Sprintf(format, args...)}
}

// NewError creates an error with a literal message.
func NewError(id, msg string) *Error { return &Error{Identifier: id, Message: msg} }

// Fatal creates an error that the script cannot catch, wrapping cause
// (which may be nil). Built-ins use it for exit/quit:
// interp.Fatal(&interp.QuitError{Status: n}, "quit").
func Fatal(cause error, msg string) *Error {
	return &Error{Message: msg, fatal: true, cause: cause}
}

// AsError converts any error returned by a built-in or by package value
// into an *Error (nil stays nil). value.Error keeps its identifier and
// message; other errors use their Error() text, minus a leading
// "error: " or "linalg: " prefix.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var ve *value.Error
	if errors.As(err, &ve) {
		if ve.ID == "Octave:out-of-memory" {
			return outOfMemory()
		}
		return &Error{Identifier: ve.ID, Message: ve.Msg}
	}
	if errors.Is(err, io.ErrShortWrite) || errors.Is(err, ErrOutputLimit) {
		return &Error{Message: "output limit exceeded", fatal: true, cause: ErrOutputLimit}
	}
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "error: ")
	msg = strings.TrimPrefix(msg, "linalg: ")
	return &Error{Message: msg, cause: err}
}

// undefinedErr is the error for an identifier that is neither a variable
// nor a function.
func undefinedErr(name string) *Error {
	return &Error{Identifier: value.IDUndefined, Message: "'" + name + "' undefined"}
}

// unimplemented lists Matlab functions Octave knows about but does not
// provide; calling one adds a note to the "undefined" error.
var unimplemented = map[string]bool{
	"MException": true,
	"throw":      true,
}

// unimplementedNote returns the note Octave appends to the "undefined"
// error for such a function, or "".
func unimplementedNote(name string) string {
	if !unimplemented[name] {
		return ""
	}
	return "\n\nThe \u2018" + name + "\u2019 function is not yet implemented in Octave.\n\n" +
		"Please read <https://www.octave.org/missing.html> to learn how you can\n" +
		"contribute missing functionality."
}

// undefinedAt is undefinedErr for an identifier written in source: Octave
// appends the position of the identifier, "'x' undefined near line 3,
// column 7" (relative to the eval'd text inside an eval string), except
// for code typed at the prompt, where the message is just "'x'
// undefined". When the
// resolver failed to load the file defining name, that error is reported
// instead.
func (in *Interp) undefinedAt(id *ast.Ident) *Error {
	if e := in.takeResolveErr(); e != nil {
		return e
	}
	e := undefinedErr(id.Name)
	if in.atPrompt() {
		return e
	}
	if p := id.Span().Start; p.IsValid() {
		e.Message += fmt.Sprintf(" near line %d, column %d", p.Line, p.Col)
	}
	e.Message += unimplementedNote(id.Name)
	return e
}

// atPrompt reports whether the running statement is top-level code that
// came neither from a script file nor from an eval string nor from a
// function body: what Octave treats as command-line input.
func (in *Interp) atPrompt() bool {
	f := in.cur
	if f != in.frames[0] || f.freeze > 0 {
		return false
	}
	if n := len(f.scripts); n > 0 {
		sc := f.scripts[n-1]
		return sc.name == "" && scriptName(sc.file) == ""
	}
	return true
}

// undefinedName is undefinedErr for a name without a source position.
func (in *Interp) undefinedName(name string) *Error {
	if e := in.takeResolveErr(); e != nil {
		return e
	}
	return undefinedErr(name)
}

func (in *Interp) takeResolveErr() *Error {
	e := in.resolveErr
	in.resolveErr = nil
	return e
}

// notImplemented reports a language feature the interpreter cannot run.
func notImplemented(what string) *Error {
	return &Error{Identifier: "Octave:not-implemented", Message: what + " is not implemented"}
}

// limitWriter forwards to w and enforces Limits.MaxOutputBytes.
type limitWriter struct {
	in *Interp
	w  io.Writer
}

func (lw *limitWriter) Write(p []byte) (int, error) {
	in := lw.in
	if max := in.limits.MaxOutputBytes; max > 0 {
		if in.outBytes+int64(len(p)) > max {
			room := max - in.outBytes
			if room > 0 {
				n, _ := lw.w.Write(p[:room])
				in.outBytes += int64(n)
			}
			in.outTripped = true
			return 0, ErrOutputLimit
		}
	}
	n, err := lw.w.Write(p)
	in.outBytes += int64(n)
	return n, err
}

// Warn prints "warning: <message>" to the warning stream unless warnings
// are disabled globally or for id, and records the message for lastwarn
// (a disabled warning is recorded too).
// When the warning is raised inside a function or a script file, Octave's
// trace follows:
//
//	warning: called from
//	    NAME at line L column C
//	<blank line>
//
// The trace is omitted after warning("off", "backtrace").
func (in *Interp) Warn(id, format string, args ...any) {
	msg := format
	if len(args) > 0 {
		msg = fmt.Sprintf(format, args...)
	}
	in.WarnMessage(id, msg, true)
}

// WarnMessage is Warn for a literal message; trace false suppresses the
// "called from" trace (as a message ending in a newline does).
func (in *Interp) WarnMessage(id, msg string, trace bool) {
	in.lastWarnMsg, in.lastWarnID = msg, id
	if !in.WarningEnabled(id) {
		return
	}
	out := "warning: " + msg + "\n"
	if trace && !in.warnNoTrace {
		if tr := traceLines(in.captureStack()); tr != "" {
			out += "warning: called from\n" + tr + "\n"
		}
	}
	io.WriteString(in.Stderr(), out)
}

// SetWarningState enables or disables the warning with the given
// identifier; id "all" (or "") sets the global state and forgets the
// per-identifier settings.
func (in *Interp) SetWarningState(id string, on bool) {
	if id == "" || id == "all" {
		in.warnAllOff = !on
		in.warnOff = make(map[string]bool)
		return
	}
	if _, known := in.warnOff[id]; !known {
		in.budget.Add(varBytes(id))
	}
	in.warnOff[id] = !on
}

// WarningState is one entry of the warning state table.
type WarningState struct {
	ID string // "all" for the global state
	On bool
}

// WarningStates returns the warning state table: the global state first,
// then the identifiers with an explicit setting, sorted.
func (in *Interp) WarningStates() []WarningState {
	out := []WarningState{{ID: "all", On: !in.warnAllOff}}
	ids := make([]string, 0, len(in.warnOff))
	for id := range in.warnOff {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		out = append(out, WarningState{ID: id, On: !in.warnOff[id]})
	}
	return out
}

// SetWarningBacktrace enables or disables the "called from" trace printed
// after warnings (warning("on"|"off", "backtrace")); it is on by default.
func (in *Interp) SetWarningBacktrace(on bool) { in.warnNoTrace = !on }

// WarningBacktrace reports whether warnings print their trace.
func (in *Interp) WarningBacktrace() bool { return !in.warnNoTrace }

// WarningEnabled reports whether a warning with the identifier would print.
func (in *Interp) WarningEnabled(id string) bool {
	if id != "" {
		if off, ok := in.warnOff[id]; ok {
			return !off
		}
	}
	return !in.warnAllOff
}

// LastWarning returns the message and identifier of the last warning.
func (in *Interp) LastWarning() (msg, id string) { return in.lastWarnMsg, in.lastWarnID }

// SetLastWarning replaces the lastwarn state.
func (in *Interp) SetLastWarning(msg, id string) { in.lastWarnMsg, in.lastWarnID = msg, id }
