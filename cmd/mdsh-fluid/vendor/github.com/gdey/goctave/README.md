# goctave

A pure-Go parser and interpreter for the GNU Octave language, built to be
embedded: show a script as syntax-highlighted source, run it, and collect what
it prints and plots.

- **Self-contained.** Standard library plus gonum (linear algebra), both pure
  Go: no cgo, no other external modules, no Octave installation at run time.
- **Safe to embed.** No file, network or process access unless the host opts
  in; every run is bounded by default (time, steps, memory, output, figures)
  and can be interrupted. See [Limits and safety](#limits-and-safety).
- **Made for notebooks.** `RunBlock` runs one code block of a document and
  returns the text for its output fence, Markdown tables for displayed
  values, and figures as SVG or PNG files, all deterministic (on a given CPU
  architecture) so that stored results diff cleanly. See [Notebook quick start](#notebook-quick-start).
- **Output you can show.** Printed results follow Octave's formatting; plots
  are an object model with built-in SVG and PNG renderers (light and dark
  themes).
- **Clean room.** Nothing is derived from Octave's sources, and none of
  Octave's GPL code is shipped. See [CONTRIBUTING.md](CONTRIBUTING.md).

goctave is an independent project and is not affiliated with GNU Octave.

## Status and limitations

Early development (`v0.1.0-dev`). Please read this list before relying on it.

- **A growing subset.** The parser covers the whole language; the interpreter
  runs scripts, functions, control flow, cells, structs, function handles,
  `try`/`catch`, and several hundred built-in functions. Anything else fails
  with a clear error (`'name' undefined` or `not implemented: ...`), never
  silently. `classdef`, sparse matrices and calls written as `pkg.fn(...)`
  (other than `containers.Map`) are not supported.
- **Compatibility is verified only where tested.** The conformance corpus in
  `testdata/conformance` is compared with real GNU Octave output; behaviour
  outside that corpus (rarely used options, exact wording of unusual error
  messages, display of unusual values) may differ from Octave. Files still
  listed in `testdata/conformance/UNVERIFIED.txt` have not been checked.
- **No file I/O.** `load`, `save`, `fopen` and friends do not exist. Function
  files (`.m`) are read only from locations the host passes explicitly
  (`WithLoadPath`, `WithFS`); scripts cannot add other directories or read
  other files unless the host allows it with `WithScriptPathAccess`.
- **2-D plots only**, rendered as SVG or PNG. No 3-D plots, no interactive
  figures.
- **No package system.** `pkg load NAME` is accepted and does nothing.
- **Performance**: an interpreter, with compiled statements that keep scalar
  arithmetic unboxed: a loop such as `s = s + mod(i, 7)` runs about
  15 million iterations a second natively and under a million under
  WebAssembly; matrix work runs in gonum kernels. See `bench/`.
- The API of the root package may still change before v1.

## Install

Requires Go 1.27 or newer.

```
go get github.com/gdey/goctave            # the library
go install github.com/gdey/goctave/cmd/goctave@latest   # the command-line tool
```

## Embedding quick start

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/gdey/goctave"
)

func main() {
	limits := goctave.SafeLimits() // the default; shown here to change one field
	limits.Timeout = 5 * time.Second
	in := goctave.New(goctave.WithLimits(limits))
	in.Set("rate", 0.07) // Go values in ...

	src := "years = 0:10;\nvalue = 100 * (1 + rate) .^ years;\n" +
		"printf(\"after 10 years: %.2f\\n\", value(end));\nplot(years, value); title('Growth');"
	fmt.Println(goctave.HighlightHTML(src)) // the source as HTML (style: goctave.HighlightCSS)

	res, err := in.Eval(context.Background(), src)
	fmt.Print(res.Output) // what the script printed
	for _, fig := range res.Figures { // what it plotted
		svg, _ := fig.SVG(goctave.SVGTheme(goctave.ThemeLight))
		os.WriteFile(fmt.Sprintf("figure%d.svg", fig.Number), []byte(svg), 0o644)
	}
	var oe *goctave.Error
	if errors.As(err, &oe) { // why it stopped, if it did
		fmt.Println(oe, "(line", oe.Line, "kind", oe.Kind, ")")
	}
	v, _ := in.Get("value") // ... and Octave values out
	fmt.Println(goctave.ToGo(v))
}
```

What else the root package offers (see `go doc github.com/gdey/goctave`, the
runnable examples in [example_test.go](example_test.go) and
[docs/EMBEDDING.md](docs/EMBEDDING.md)):

- `Result.Events` / `Result.Timeline()` give output, warnings and figures in
  the order the script produced them, each with the source lines of the
  statement that produced it. `Result.Values` lists every auto-displayed
  result as a value (name, value, line, printed text); `Result.Ans` is `ans`.
- `Register` and `RegisterFunc` expose Go functions to scripts; `Call` calls
  Octave functions from Go.
- `Set`/`Get`, `FromGo`/`ToGo` and typed getters (`GetFloat`, `GetString`,
  `GetMatrix`, ...) move values between Go and Octave: slices and maps of
  the usual Go types, lossless `int64`/`uint64`, `containers.Map`.
- `WithFS` / `WithLoadPath` add directories of `.m` function files.
- `WithStdout` streams output while it is also captured in the `Result`
  (`WithCapture(false)` for streaming only).
- `Check` reports syntax errors with line and column; `Tokens` gives
  classified source spans for your own renderer.
- An `Interpreter` keeps its workspace between `Eval` calls (`Reset` clears
  it). It is not safe for concurrent use - create one per session, document
  or request; separate interpreters are independent - except `Interrupt()`,
  which stops the running evaluation from another goroutine.

[examples/embed](examples/embed) is a complete small web application built
this way (with the precautions a server needs: concurrency cap, tight
limits, response-size caps, CSP), and [examples/notebook](examples/notebook)
a Markdown-notebook runner:

```
go run ./examples/embed --addr 127.0.0.1:8080
go run ./examples/notebook -o out.md examples/notebook/testdata/sample.md
```

## Notebook quick start

A notebook host keeps one interpreter per document and runs its code blocks
in order with `RunBlock`:

```go
in := goctave.New() // safe limits, fixed random seed

br, err := in.RunBlock(ctx, "x = 0:4\nA = [x; x.^2]'\nplot(x, x.^2); title('squares')", goctave.BlockOptions{
	Name:      "squares",           // block id: used in traces and file names
	FirstLine: 12,                  // line of the block in the .md file: errors report file lines
	Markdown:  true,                // also produce Markdown
	FigureDir: "notes.md.assets",   // "" keeps figures in memory (br.Figures[i].Data)
})
if err != nil { /* host-side failure: a figure could not be rendered or written */ }

br.Text      // exact text for the output fence (ends with "error: ..." if the block failed)
br.Markdown  // displayed matrices / cells / structs as tables, the rest as fenced text
br.Figures   // []SavedFigure{Number, Path: "notes.md.assets/squares-fig1.svg", MIME, Data, Alt}
br.Err       // *goctave.Error of a failed block: Line (in the file), Inner (frame in a function), Kind
```

- `FigureFormat: goctave.FigurePNG` writes PNG instead of SVG; `Theme`
  selects light or dark; `Writer` (a one-method interface) lets the host
  decide where files go; `Timeout` overrides the time limit for one block.
- A failing block is a normal result (`br.Err`, error text inside `br.Text`),
  not a Go error.
- `in.Interrupt()` may be called from another goroutine to stop the running
  block; the interpreter stays usable.

### Markdown tables

`MarkdownTable` renders a value as a GitHub-flavoured table: matrices
(numbers formatted per column in the style of Octave's short format), cell
arrays, struct arrays (fields as columns), scalar structs and
`containers.Map` (key/value rows), char matrices. Cell text is escaped, and
large values are cut with a note (`… 1000 more rows`).

```go
v, _ := in.Get("A")
md, _ := goctave.MarkdownTable(v, goctave.MDColumnNames("x", "x^2"))
// | x | x^2 |
// |--:|--:|
// | 0 | 0 |
// | 1 | 1 |
// ...
```

### Figures: SVG and PNG

```go
svg, err := fig.SVG(goctave.SVGTheme(goctave.ThemeDark))        // string; also WriteSVG, SVGContext(ctx, ...)
png, err := fig.PNG(goctave.PNGScale(2), goctave.PNGTheme(goctave.ThemeLight)) // []byte; also WritePNG, PNGContext
data, mime, err := fig.Encode(ctx, goctave.FigurePNG, goctave.ThemeLight)       // either format, by value
```

SVG documents are self-contained (no external fonts or scripts) and
byte-for-byte reproducible. PNG is rendered by the pure-Go package
`plot/png`. Both honour `Limits.MaxSVGBytes` (`ErrFigureTooLarge`) and the
context.

### Determinism

The same blocks, run in the same order in a fresh interpreter, produce
byte-identical `Text`, `Markdown` and figure files on every run: the random
number generator starts from a fixed seed (`WithSeed` changes it,
`WithRandomSeed` opts out), and the library adds nothing time-dependent to
the output. Scripts that print the time (`clock`, `toc`) are of course not
reproducible. This is tested for every script under `examples/`.

Across CPU architectures (amd64 vs arm64) the last digit of some
floating-point results can differ, because Go's math functions and the
compiler's use of fused multiply-add on arm64 round differently. A document
re-run on another architecture may therefore show an occasional one-digit
change in printed numbers.

## Limits and safety

`goctave.New()` applies `goctave.SafeLimits()` (changed in this release:
earlier versions applied no limits by default):

| limit | default | when exceeded |
|:--|:--|:--|
| `Timeout` | 30 s | error of kind `CancelledError` |
| `MaxSteps` | 5e8 statements, loop iterations, handle calls | `LimitError` |
| `MaxBytes` | 256 MiB of value storage | Octave's "out of memory" error (`LimitError` when uncaught) |
| `MaxOutputBytes` | 4 MiB of printed text | `LimitError` |
| `MaxFigures` / `MaxPlotPoints` | 64 figures / 5e5 points each | Octave error (`LimitError` when uncaught) |
| `MaxSVGBytes` | 32 MiB per rendered figure | `ErrFigureTooLarge` |
| `MaxCallDepth` | 256 | Octave's recursion error |

`WithLimits` replaces the whole set (start from `SafeLimits()` to change one
field); `WithLimits(goctave.Unlimited)` removes every bound for scripts you
trust.

What this does and does not give you:

- A script cannot read or write files, start processes, read the
  environment or use the network: those built-ins do not exist. `.m` files
  are loaded only from directories the host put on the load path; `addpath`,
  `source` and `run` refuse everything else unless the host passes
  `WithScriptPathAccess(roots...)`.
- Runaway loops, deep recursion, endless output, huge allocations and huge
  figures end with an error, and the interpreter remains usable. Internal
  panics are recovered and reported as `InternalError`.
- The memory limit is an accounting budget for the values a script holds or
  creates, not an operating-system limit: temporaries of some numerical
  routines, captured output and figures come on top. Figure data in
  particular is bounded by `MaxFigures` x `MaxPlotPoints` (about 50 bytes per
  point, so up to roughly 1.5 GB at the defaults for a script that fills
  every figure to the brim), not by `MaxBytes`: lower those two for
  documents you do not trust, and give the process several times `MaxBytes`.
- `MaxBytes` bounds the storage of Octave values, not the Go heap: the
  garbage collector needs headroom on top. Under WebAssembly, where linear
  memory is never returned, give the module about four times `MaxBytes` and
  set `GOMEMLIMIT` below that; see [docs/EMBEDDING.md](docs/EMBEDDING.md#webassembly)
  for what a wasm host must provide (a real monotonic clock for timeouts,
  memory, call stack).
- The timeout is cooperative: loops and long built-ins poll it and the run
  returns promptly, but natively a linear-algebra kernel that was already
  started is abandoned, not killed (on wasm, where that is impossible, a
  kernel that cannot finish in the time left is refused before it starts): it finishes in the background and keeps using CPU
  and memory until then. Kernels far too expensive for the remaining time
  are refused up front.
- goctave is an interpreter, not an operating-system sandbox. A service
  that must survive arbitrary hostile input should additionally isolate runs
  in a process with OS-level limits.

## Command line

```
goctave script.m other.m            run scripts (in one session)
goctave -e 'x = magic(4); disp(sum(x))'
goctave                             interactive session (">> " prompt)
goctave --svg-dir out script.m      write figures as out/script-fig1.svg, ...
goctave --png-dir out script.m      write figures as out/script-fig1.png, ...
goctave --markdown script.m         print the output as Markdown (tables, image links)
goctave highlight --html script.m   highlighted source (--ansi for terminals, --css for the style sheet)
goctave check script.m              syntax check; exit status 1 on errors
```

Flags: `--path dir` (repeatable; the `GOCTAVE_PATH` environment variable adds
a list of directories), `--rpath dir` (a directory and all its
subdirectories), `--allow-path dir` (scripts may `addpath`/`source`/`run`
there; the working directory and the scripts' directories always are),
`--timeout 10s`, `--max-steps n`, `--max-memory 2G` (default 1G, 0 for no
limit), `--max-figures n`, `--seed n` (default: a different seed each run),
`--dark`, `--version`. Flags may also follow the file names. Without
`--svg-dir` or `--png-dir`, the number of figures a script produced is
reported on standard error.

## Using Octave's own function library

A large part of Octave's functions is written in Octave itself (the `.m` files
in the `scripts` directory of the Octave source or installation). Those files
are licensed under the GPL and are **not shipped** with goctave. If you have a
copy, point goctave at it yourself:

```go
in := goctave.New(goctave.WithLoadPathRecursive("/usr/share/octave/9.2.0/m"))
```

```
goctave --rpath /usr/share/octave/9.2.0/m script.m
```

Functions found on the load path take precedence over built-ins, as in
Octave. Many library files depend on built-ins goctave does not have yet; to
see which ones matter most for a directory of scripts, run

```
go run ./tools/usage [--path dir]... [--missing] dir...
```

It parses every `.m` file and prints a ranked table of the functions that are
called but not defined there, with the number of call sites and whether
goctave provides them. Whether your use of GPL files is compatible with your
application's licence is for you to decide.

## Tests

```
go vet ./...
go test ./...
go test -race . ./stdlib ./examples/embed    # concurrency checks
go test ./internal/conformance               # scripts vs. golden output
```

The golden files in `testdata/conformance` hold the exact output expected from
each script. To compare them with a real GNU Octave (only ever run as a black
box), install Octave and run

```
tools/oracle.sh check      # diff Octave's output against the goldens
tools/oracle.sh update     # rewrite the goldens from Octave's output
```

## Project layout

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the design and
[docs/PLAN.md](docs/PLAN.md) for the roadmap. In short: `lexer`, `parser`,
`ast` (front end), `value`, `linalg` (data model and numerics), `interp`,
`builtin`, `display` (evaluation), `plot`, `plot/svg`, `plot/png` (figures),
`highlight`, `stdlib` (`.m` load path), and the root package `goctave` as the
embedding API. [docs/EMBEDDING.md](docs/EMBEDDING.md) is the guide for
notebook-style hosts.

## Clean-room policy

goctave must not be a derivative work of GNU Octave: contributors do not read
or translate Octave's sources, and work from public documentation and
black-box observation only. The full rule is in
[CONTRIBUTING.md](CONTRIBUTING.md).

## Licence

MIT, see [LICENSE](LICENSE).
