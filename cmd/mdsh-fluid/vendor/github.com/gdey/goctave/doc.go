// Package goctave is a pure-Go parser and interpreter for the GNU Octave
// language, designed for embedding in Go applications: show a script as
// syntax-highlighted source, run it, and display what it prints and plots.
//
// This package is a small facade over the implementation packages
// (parser, interp, value, plot, highlight, stdlib); ordinary hosts need to
// import nothing else.
//
// # Quick start
//
//	in := goctave.New()
//	res, err := in.Eval(ctx, `x = 0:4; printf("%g\n", x * x'); plot(x, x.^2)`)
//	fmt.Print(res.Output)             // what the script printed
//	for _, fig := range res.Figures { // what it plotted
//		svg, _ := fig.SVG()
//		...
//	}
//	if err != nil { ... }             // why it stopped, if it did
//
// The workspace persists between Eval calls, like a REPL session; Reset
// clears it. Go values go in and out with Set, Get and Call; Go functions
// become Octave functions with Register and RegisterFunc.
//
// # Notebooks
//
// A host that runs the code blocks of a document (a Markdown notebook)
// keeps one Interpreter per document and runs each block with RunBlock,
// which returns exactly what such a host stores: the text for the block's
// output, optionally the output as Markdown (displayed matrices, cells and
// structs as tables, see MarkdownTable), and the figures rendered as SVG
// or PNG, in memory or written through a FileWriter:
//
//	br, err := in.RunBlock(ctx, src, goctave.BlockOptions{
//		Name: "fit", FirstLine: 42, Markdown: true, FigureDir: "notes.md.assets",
//	})
//	// br.Text, br.Markdown, br.Figures, br.Err; err: host-side failures only
//
// Line numbers of events, displayed values and errors are lines of the
// document (FirstLine). Result.Values lists every automatically displayed
// result as a value. Interrupt stops a running block from another
// goroutine.
//
// Results are deterministic: the same blocks give byte-identical text,
// Markdown and figure files on every run and machine. In particular the
// random number generator starts from a fixed seed (DefaultSeed; see
// WithSeed and WithRandomSeed), and nothing the library adds to the output
// depends on the time.
//
// # Error contract
//
// Eval, EvalNamed and EvalFile always return a non-nil *Result, and an
// error that is nil or an *Error (also stored in Result.Err):
//
//	res, err := in.Eval(ctx, src)
//	var oe *goctave.Error
//	if errors.As(err, &oe) {
//		switch oe.Kind {
//		case goctave.ParseError:     // syntax errors: res.Diagnostics; nothing ran
//		case goctave.RuntimeError:   // uncaught Octave error: oe.Identifier, oe.Message, oe.Stack, oe.Line
//		case goctave.LimitError:     // errors.Is(err, goctave.ErrStepLimit) or ErrOutputLimit
//		case goctave.CancelledError: // errors.Is(err, context.DeadlineExceeded) or context.Canceled
//		case goctave.InternalError:  // a bug (recovered panic) or an unreadable file
//		}
//	}
//
// err.Error() is the text Octave prints, "error: <message>". The output
// and figures produced before the error are in the Result. The error text
// is not added to Result.Output; the host decides how to show it (it is the
// last entry of Result.Events). Limit, cancellation and internal errors
// cannot be caught by the script's try/catch. A script that calls exit or
// quit ends without error and sets Result.Quit.
//
// # Events and figure ordering
//
// A notebook-like host wants output and plots in the order they were
// produced. Result.Events (and the callback set with WithEventHandler)
// provide that order by one simple rule:
//
//   - Every figure that was created or changed since the last flush is
//     flushed, as a snapshot, immediately before the next piece of output
//     (or warning) is recorded, and at the end of the evaluation, also
//     when it ends with an error. Several figures flushed together come in
//     figure-number order.
//
// So in "plot(x, y); title('a'); disp('done')" the figure, complete with
// its title, precedes "done". A figure that is changed again after output
// was printed is flushed again and appears as a second, newer snapshot;
// the last snapshot of each figure has Event.Final set, and Result.Figures
// holds exactly those final snapshots. Hosts that want each figure once
// use Result.Timeline, which keeps only the final snapshots and merges the
// output around the dropped ones. Consecutive output is merged into one
// EventOutput in Result.Events (an event handler receives each write as it
// happens). A figure that is closed before it is flushed is not reported.
//
// # Safety
//
// The interpreter does not read or write files, start processes or use the
// network. Functions are loaded from .m files only from the locations the
// host passes with WithLoadPath (host directories) or WithFS (any fs.FS).
// Scripts can use addpath, source and run inside those locations; any
// other host directory or file is refused with an Octave error unless the
// host lists a root that contains it with WithScriptPathAccess.
//
// Evaluation is bounded by the context and by Limits. New applies
// SafeLimits by default (30 s, 5e8 steps, 256 MiB of values, 4 MiB of
// output, 64 figures, 5e5 points per figure, 32 MiB per rendered figure);
// WithLimits replaces them and WithLimits(Unlimited) removes them. A
// script that exceeds a limit ends with an error and leaves the
// interpreter usable. The memory limit is an accounting budget for value
// storage, not an operating-system limit, and the timeout is cooperative:
// see docs/EMBEDDING.md for what exactly is and is not bounded. Methods of
// a nil or zero-value Interpreter return ErrNotInitialized.
//
// # Stability
//
// The identifiers of this package are the supported API. A few of them
// expose implementation packages for advanced hosts and are not covered by
// the compatibility promise: Interpreter.Interp, Interpreter.Resolver,
// WithResolver, Figure.Model, and the type aliases Value (value.Value),
// Call (interp.Call) and Frame (interp.Frame). Prefer FromGo, ToGo and the
// To* helpers over the types of package value.
//
// # Concurrency
//
// An Interpreter is not safe for concurrent use: run one Eval or Call at a
// time. The one exception is Interrupt, which may be called from any
// goroutine to stop the evaluation in progress. Separate Interpreters are fully independent and may be used from
// different goroutines at the same time; a server typically creates one
// per request or per session. The package-level functions (HighlightHTML,
// Tokens, Check, FromGo, ToGo, ...) are safe for concurrent use. Values
// are immutable and may be shared between goroutines and interpreters. A
// stdlib.Resolver passed to several interpreters with WithResolver is
// shared safely.
//
// # Licence note on Octave's function library
//
// goctave is an independent clean-room implementation and ships none of
// GNU Octave's code. Many Octave functions are implemented in Octave's own
// .m files (GPL); a user who has a copy can point WithLoadPathRecursive at
// its "scripts" directory.
package goctave
