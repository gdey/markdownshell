package goctave

import (
	"io"
	"io/fs"
	"time"

	"github.com/gdey/goctave/stdlib"
)

// Limits bounds each Eval, Call and RunBlock. A zero field means
// "unlimited", except MaxCallDepth whose zero value selects the default of
// 256.
//
// New applies SafeLimits unless WithLimits is given. WithLimits replaces
// the whole set: to change one limit and keep the other safe defaults,
// start from SafeLimits():
//
//	l := goctave.SafeLimits()
//	l.Timeout = 5 * time.Second
//	in := goctave.New(goctave.WithLimits(l))
type Limits struct {
	// MaxSteps is the maximum number of statements, loop iterations and
	// function-handle calls one Eval may execute.
	MaxSteps int64
	// MaxCallDepth is the maximum depth of nested user-function calls.
	MaxCallDepth int
	// MaxOutputBytes is the maximum number of bytes one Eval may print.
	MaxOutputBytes int64
	// Timeout is the wall-clock budget of one Eval or Call. It is applied
	// as a context deadline on top of the context the caller passes.
	Timeout time.Duration
	// MaxBytes is the memory budget for array, cell, struct and string
	// storage: the persistent workspace plus everything one evaluation
	// allocates. A script that exceeds it gets Octave's "out of memory or
	// dimension too large for Octave's index type" error.
	MaxBytes int64
	// MaxFigures is the maximum number of figures that may be open.
	MaxFigures int
	// MaxPlotPoints is the maximum number of data points per figure.
	// Figure data is not counted against MaxBytes: budget roughly 50
	// bytes per point for the model, its snapshot and rendering, so the
	// worst case is about MaxFigures * MaxPlotPoints * 50 bytes.
	MaxPlotPoints int
	// MaxSVGBytes is the maximum size of one rendered figure. Figure.SVG,
	// Figure.WriteSVG and RunBlock fail with ErrFigureTooLarge instead of
	// producing a larger document. It is recorded in each figure snapshot
	// when the snapshot is taken.
	MaxSVGBytes int64
}

// SafeLimits returns the limits New applies by default. They are sized for
// notebook-style use (a person runs a block and waits for it) and keep a
// hostile or broken script from hanging the host or exhausting its memory:
//
//	Timeout        30 s
//	MaxSteps       5e8
//	MaxBytes       256 MiB
//	MaxOutputBytes 4 MiB
//	MaxFigures     64
//	MaxPlotPoints  5e5 per figure
//	MaxSVGBytes    32 MiB per rendered figure
//	MaxCallDepth   256
func SafeLimits() Limits {
	return Limits{
		Timeout:        30 * time.Second,
		MaxSteps:       500_000_000,
		MaxCallDepth:   256,
		MaxOutputBytes: 4 << 20,
		MaxBytes:       256 << 20,
		MaxFigures:     64,
		MaxPlotPoints:  500_000,
		MaxSVGBytes:    32 << 20,
	}
}

// Unlimited is the Limits value without any bound (apart from the default
// call depth): WithLimits(goctave.Unlimited) restores the behaviour of
// goctave before limits became the default. Use it only for scripts you
// trust.
var Unlimited = Limits{}

// FigureSink receives figures as they are flushed (see the package
// documentation, "Events and figure ordering"). Show is called on the
// goroutine that runs Eval.
type FigureSink interface {
	Show(fig *Figure)
}

// FigureSinkFunc adapts a function to the FigureSink interface.
type FigureSinkFunc func(fig *Figure)

// Show calls f(fig).
func (f FigureSinkFunc) Show(fig *Figure) { f(fig) }

// Option configures an Interpreter created by New.
type Option func(*config)

type config struct {
	stdout, stderr io.Writer
	limits         Limits
	hasLimits      bool
	noCapture      bool
	sink           FigureSink
	handler        func(Event)
	seed           int64
	hasSeed        bool
	randomSeed     bool
	width          int
	resolver       *stdlib.Resolver
	pathSetup      []func(r *stdlib.Resolver) error
	scriptRoots    []string
	builtins       []namedBuiltin
}

type namedBuiltin struct {
	name string
	fn   func(c *Call) ([]Value, error)
}

// WithStdout streams printed output to w as it is produced. The output is
// still captured in Result.Output and Result.Events; a host that only
// streams (a command-line tool running long scripts) switches capturing
// off with WithCapture(false).
//
// Changed in the hardening release: WithStdout used to disable capturing.
func WithStdout(w io.Writer) Option { return func(c *config) { c.stdout = w } }

// WithStderr sends warnings to w. Without it warnings go where printed
// output goes (the WithStdout writer and Result.Output), interleaved as
// on a terminal. With it, warnings are not part of Result.Output; they are
// still recorded as EventWarning in Result.Events.
func WithStderr(w io.Writer) Option { return func(c *config) { c.stderr = w } }

// WithCapture switches the recording of Result.Output, Result.Events and
// Result.Values on or off (default on). RunBlock always captures.
func WithCapture(on bool) Option { return func(c *config) { c.noCapture = !on } }

// WithLimits sets the evaluation limits, replacing SafeLimits (all of
// them: see Limits). WithLimits(goctave.Unlimited) removes every limit.
func WithLimits(l Limits) Option { return func(c *config) { c.limits, c.hasLimits = l, true } }

// WithLoadPath appends directories of the host file system to the function
// load path (NAME.m lookup, see package stdlib). Directories that do not
// exist are skipped (see Interpreter.PathError).
//
// The directories are chosen by the host and nothing else becomes
// reachable: scripts can call functions defined there, addpath
// subdirectories of them and source/run files inside them, but they cannot
// add other host directories or read other host files (see
// WithScriptPathAccess).
//
// Changed in the hardening release: WithLoadPath used to let scripts
// addpath any host directory and source any host file.
func WithLoadPath(dirs ...string) Option {
	return func(c *config) {
		for _, d := range dirs {
			c.pathSetup = append(c.pathSetup, func(r *stdlib.Resolver) error { return r.AddDir(d, false) })
		}
	}
}

// WithLoadPathRecursive is WithLoadPath for each directory and all of its
// subdirectories, like addpath(genpath(dir)). Point it at a copy of GNU
// Octave's scripts directory to use Octave's own .m library.
func WithLoadPathRecursive(dirs ...string) Option {
	return func(c *config) {
		for _, d := range dirs {
			c.pathSetup = append(c.pathSetup, func(r *stdlib.Resolver) error { return r.AddDirRecursive(d) })
		}
	}
}

// WithFS appends directories of fsys (an embed.FS, for example) to the
// function load path. With no dirs the top of fsys is added. Scripts can
// source files and addpath directories inside fsys.
func WithFS(fsys fs.FS, dirs ...string) Option {
	return func(c *config) {
		c.pathSetup = append(c.pathSetup, func(r *stdlib.Resolver) error { r.AddFS(fsys, dirs...); return nil })
	}
}

// WithScriptPathAccess lets scripts reach the host file system themselves,
// restricted to the listed root directories: addpath and genpath accept
// directories inside a root, source and run read files inside a root.
// Symbolic links are resolved before the check, so a link that points out
// of the roots is refused. The option adds nothing to the load path.
//
// Without it (the default) those functions work only on what the host put
// on the load path with WithLoadPath, WithFS or WithResolver, and fail
// with an Octave error for anything else.
func WithScriptPathAccess(roots ...string) Option {
	return func(c *config) { c.scriptRoots = append(c.scriptRoots, roots...) }
}

// WithResolver starts the load path from a clone of r, sharing its cache
// of parsed files. A server that creates one Interpreter per request can
// build one Resolver for a large .m library at start-up and pass it to
// every New call.
//
// Advanced: package stdlib is not covered by the compatibility promise of
// the root package.
func WithResolver(r *stdlib.Resolver) Option { return func(c *config) { c.resolver = r } }

// WithFigureSink sets the receiver of flushed figures.
func WithFigureSink(s FigureSink) Option { return func(c *config) { c.sink = s } }

// WithEventHandler sets a function that is called, on the goroutine running
// Eval, for every event as it happens: each chunk of output, each warning,
// each flushed figure and the final error.
func WithEventHandler(h func(Event)) Option { return func(c *config) { c.handler = h } }

// DefaultSeed is the seed of the random number generator when neither
// WithSeed nor WithRandomSeed is given.
const DefaultSeed int64 = 42

// WithSeed seeds the random number generator (rand, randn, randi,
// randperm, ...). Two interpreters with the same seed produce the same
// random sequence. The default seed is fixed (DefaultSeed), so a script
// prints the same "random" numbers on every run and on every machine,
// which keeps stored notebook output stable; Reset re-seeds.
func WithSeed(seed int64) Option {
	return func(c *config) { c.seed, c.hasSeed, c.randomSeed = seed, true, false }
}

// WithRandomSeed seeds the random number generator differently for every
// interpreter and every Reset, as Octave itself does. Output of scripts
// that use random numbers is then not reproducible.
func WithRandomSeed() Option { return func(c *config) { c.randomSeed = true } }

// WithTerminalWidth sets the width in columns used to wrap displayed
// matrices (default 80).
func WithTerminalWidth(cols int) Option { return func(c *config) { c.width = cols } }

// WithBuiltin registers a host function, see Interpreter.Register.
func WithBuiltin(name string, fn func(c *Call) ([]Value, error)) Option {
	return func(c *config) { c.builtins = append(c.builtins, namedBuiltin{name, fn}) }
}
