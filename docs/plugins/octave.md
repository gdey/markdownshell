# Octave as a run plugin

Status: design, Dec 6, 2026, against main after the controls plugin
(#407). Open questions, with recommendations, are at the end; nothing
is built until j answers them.

`octave` blocks run Octave code in [goctave](https://github.com/gdey/goctave),
a pure-Go interpreter built into mdsh (#380, #381). This doc moves them
out into a WebAssembly plugin: the first plugin that **runs** a fence
rather than drawing one, the class [design.md](design.md) left for
later and the inventory (#402) flagged as needing a design of its own.
It follows [controls.md](controls.md)'s shape: what octave does today,
what stays native and what moves, the ABI, then security, audit, the
child process, performance, and phases.

## Why move it

- **A release for every goctave change.** goctave is young and moves
  fast (the vendored copy is a Dec 2 pseudo-version). Today each fix
  to the interpreter is an mdsh release. As a plugin it updates on its
  own, and a user can pin or roll back one without the other.
- **It is the shape of every future language.** Python, Lua, a SQL
  engine, a calculator: anything that runs a fence and writes output
  back needs exactly what octave needs. Building the run class around
  octave, which we know end to end, is the cheapest way to get it
  right.
- **Size.** goctave with its fonts and PNG path is about 10 MB of
  native binary (a Go program holding only goctave is 12.3 MB). The
  plugin's wasm is 15.9 MB, 4.0 MB gzipped, and a user who never writes
  Octave can turn it off or remove it.

The cost is speed: a sandboxed interpreter is slower than a native one.
"Performance" below has the numbers; they are the biggest open
question.

## What octave does today

| Concern | Where | Notes |
|---|---|---|
| Is it an octave block? | `doc.Block.IsOctave`, `doc.OctaveLang` | By language; an include is never one |
| Attributes it may not take | `doc/octave.go` `checkOctave` | `env`, `share`, `wd`, `tty`, `background` are parse errors; `out=` is `text`, `markdown`, `image` or `file`; the default is `markdown` (`run.outKind`) |
| Runnable, no shell | `run.Runnable`, `run.UsesShell`, `run/side.go` | Runs in the session's goroutine, never on a side shell, never typed at a terminal (`RunTyped` sends it to `RunBlock`) |
| The workspace | `run.octave` in `run/session.go` | One `goctave.Interpreter` per session, started by the first octave block, kept until the session ends or Stop drops it; a kill makes the next block start a new one |
| Running a block | `run.runOctave` | `RunBlock` with the block's id and first line, a `timeout=` deadline (default 30s, goctave's `SafeLimits`), PNG figures, Markdown when `out=markdown` |
| What the block reads | `octaveEnviron`, `setGetenv` | `getenv('NAME')` reads the top-level shell's environment as `env.share` filters it, plus `MDSH_BLOCK`, `MDSH_FILE`, `MDSH_DIR`, `MDSH_MODE` and every input's `MDSH_VAR_` |
| What prose reads back | `octaveVars`, `Result.Vars`, `Session.wanted` | `{{#id/env(x)}}` reads a variable the block left: a `char` as it is, anything else through `num2str` |
| Output | `splitOctave`, `withoutError`, `withBlockFrame` | Text or Markdown to `Result.Stdout`; the error and its `called from` trace, ending with the block and the document's line, to `Result.Stderr` with status 1; `exit(n)` sets the status |
| Figures | `figureAsset`, `saveAsset` | Each figure the block drew or changed, as `<doc>.assets/<id>-fig<N>.png`, linked in the Markdown; `out=image` saves the first as the block's image (SVG if the path says so) and warns about the rest |
| Limits | goctave `SafeLimits` | 30s, 5e8 steps, 256 MiB of values, 4 MiB of output, 64 figures, 5e5 points a figure; a fixed random seed |
| Stop | `Session.Kill` → `octave.kill` | Interrupts the evaluation, cancels its context, drops the workspace |
| Audit | `logStart`, `logEnd` | `block.start` and `block.end` as for any block |
| Spilled output | `spill` | `out=file` as for a `sh` block |
| Elsewhere | `web/src/highlight.ts`, `web/src/markdown.ts`, `tui`, `docs/mcp/design.md`, `lsp` | Highlighting (`octave`, `matlab`), Insert › octave block, Markdown output previews, `mdsh_env` refused for octave, the LSP's attribute checks |

Two things stand out, as they did for controls. First, **everything
around the interpreter is already mdsh's**: the attribute rules, the
dependency chain, `confirm`, `timeout=`, the output region, saving
figures, the audit log, Stop. Only `runOctave`'s middle, from
`RunBlock` to `br`, is goctave. Second, **goctave already has the
sandbox the plugin needs**: no file I/O, no processes, no network, a
budget on memory and steps. The wasm sandbox adds a second wall behind
the first, and the ability to update the interpreter alone.

## The split

**mdsh keeps the block. The plugin keeps the workspace.**

| Stays native | Moves to the plugin |
|---|---|
| Which fences run, and with what attributes (a table, as controls have) | Parsing and evaluating Octave |
| `depends=`, `confirm`, `run=`, `skip`, `on_error=`, `nosave`, `history=`, `show-output=`, `collapse-output`, `out=file` | The workspace: variables, functions, open figures |
| The `timeout=` clock and the kill | Formatting: Octave's text, the Markdown tables and `name = value` spans |
| Building the environment table `getenv` reads, with `MDSH_VAR_` from inputs | Rendering figures to PNG or SVG bytes |
| Saving figures under `<doc>.assets`, linking them, `out=image` | Reading variables back for `{{#id/env(x)}}` and making text of them (`num2str`) |
| Writing output back, spilling, the output region | The error message and its trace |
| `block.start`, `block.end`, the Events tab, the Processes tab | Its own events, if any |
| Stop, and the Processes tab's Kill | |

So a run plugin **writes no files and reads none**: figures come back
as bytes and mdsh saves them where it saves them today. That is why
octave needs none of the capabilities (files, hosts, environment) that
design.md expected run plugins to want. They stay designed-for, not
built; see "Grants".

### The run table

`doc` learns which languages run, and how, the way it learned controls:
a table passed to `doc.ParseWith`. Today `ParseWith(src, controls)`;
it grows a second table:

```go
// Runner is how a run plugin's language runs: what mdsh checks at
// parse time, from the plugin's manifest alone.
type Runner struct {
	Lang string
	// Out are the out= kinds it takes, the first the default when
	// out= is absent. For octave: markdown, text, image, file.
	Out []string
	// Workspace means every block of this language in a document
	// shares state, so env=, share= and wd= make no sense and are
	// refused, as octave refuses them today.
	Workspace bool
}
```

`DefaultRunners` holds `octave` with today's rules, so a document means
the same with or without the bundled plugin, as `DefaultControls` does
for `textbox` and `choice`. `IsOctave` becomes "its language is in the
runners table", `checkOctave` becomes `checkRunner` driven by the
entry, and `Runnable`, `UsesShell`, `RunTyped` and `side.go` read the
table instead of naming octave. That refactor is phase 1 and changes
no behaviour.

### A run no plugin runs

With `octave` in the default table, an `octave` fence always parses as
a block that runs. If no enabled plugin runs it, **fail closed**, as
controls decided (controls.md, decision 3): the block fails without
running, with "nothing here runs `octave`: turn the octave plugin on in
Settings › Plugins", status 1, and its `on_error` decides what the run
does next. It is never silently skipped, and it never falls back to
highlighted code, because a block that looks like it ran and didn't is
the thing `SECURITY.md` is about. `mdsh -n` and `mdsh --list` still
show it as a block.

## The manifest

```toml
name = "octave"
version = "0.1.0"
summary = "Runs Octave code with goctave: one workspace per file, tables and plots written back"
homepage = "https://github.com/gdey/markdownshell/tree/main/plugins/octave"
abi = 2                            # the run protocol; render plugins stay at 1

langs = ["octave"]
outputs = []                       # it draws nothing on open

[needs]
run = true                         # "Run code blocks": see Grants

[[run]]
lang = "octave"
out = ["markdown", "text", "image", "file"]
workspace = true

[[settings]]
name = "seed"
kind = "int"
label = "Random seed"
default = 42
```

A `[[run]]` lang must be in `langs`. `octave` leaves `Reserved` for a
plugin that declares it in `[[run]]`, and only then, as `textbox` left
it for a `[[control]]`. `sh`, `zsh` and `http` stay reserved for every
class: they are the shell and its client, and a plugin in their place
would hide what runs. A plugin can be both: `[[run]]` for `octave` and
`outputs` for a picture of the code on open is allowed, though the
bundled one does neither. One plugin per language holds: the Settings
checkbox that gives `octave` to one plugin takes it from any other.

## The protocol

A run plugin is still a WASI command, with one change: **its `_start`
loops.** It reads a request, runs it, writes a response, and reads the
next, until stdin closes. Each request names its op:

```go
// RunRequest is one line of a run plugin's stdin.
type RunRequest struct {
	V    int    `json:"v"`    // 2
	Op   string `json:"op"`   // "run", "vars" or "close"
	Lang string `json:"lang"`
	ID   string `json:"id"`
	Name string `json:"name"`
	Body string `json:"body"`
	// Line is the document line the body starts on, so errors name
	// the file's lines.
	Line  int               `json:"line"`
	Attrs map[string]string `json:"attrs"`
	// Out is the out= kind mdsh will write back: one of the manifest's.
	// Figures is how mdsh wants figures: "png" or "svg".
	Out     string `json:"out"`
	Figures string `json:"figures,omitempty"`
	// Timeout is the block's budget, in milliseconds. The plugin stops
	// the block at it and keeps its workspace; mdsh kills the process
	// a little after it (see Timeouts).
	Timeout int `json:"timeout"`
	// Env is what getenv reads: the only environment the plugin has.
	Env map[string]string `json:"env,omitempty"`
	// Vars are the variables prose reads after the block, by name.
	Vars     []string       `json:"vars,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
}

// RunResponse is the line it writes back.
type RunResponse struct {
	// Stdout is the output in the Out kind asked for: text, or
	// Markdown; Stderr the error and its trace, if the block failed.
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr,omitempty"`
	Status int    `json:"status"`
	// TimedOut says the block hit Timeout; mdsh marks it as it marks
	// a shell block's.
	TimedOut bool `json:"timed_out,omitempty"`
	// Figures are what the block drew or changed, in order: mdsh saves
	// each and links it. Data is base64.
	Figures []Figure `json:"figures,omitempty"`
	// Vars are the values asked for, as text, "" for one not set.
	Vars   map[string]string `json:"vars,omitempty"`
	Events []Event           `json:"events,omitempty"`
	Note   string            `json:"note,omitempty"`
}

type Figure struct {
	Number int    `json:"number"`
	MIME   string `json:"mime"` // image/png or image/svg+xml
	Alt    string `json:"alt"`
	Data   string `json:"data"`
}
```

`op: "run"` is a block. `op: "vars"` asks for variables without running
anything, for the operator API later. `op: "close"` lets the plugin end
cleanly; mdsh sends it when the session's shells end, then closes
stdin and kills the process if it is still there a second later.

The Markdown the plugin returns is **mdsh's Markdown** once it is
written back, laid out by goldmark with the document's extensions as
an `out=markdown` shell block's is today, so a figure link in it is
rewritten by mdsh to the path it saved the figure at: the plugin
returns `![alt](fig:1)` and mdsh substitutes. The plugin never knows
the document's path.

Where the ABI stays as it is: `events`, `note` and `settings` mean what
they mean for a render; the types and limits live in `pluginabi`, under
`Version2`; the request is JSON Lines rather than one object only
because there are several of them.

### Why a loop, not reactor mode

design.md expected a run plugin to want reactor mode (`//go:wasmexport`,
one instance with exported functions). A looping command gets the same
thing, a workspace that lives across blocks, with none of the new
tooling: it is the render plugin's `main` with a `for` around it,
`pluginabi.ReadRequest` already reads one JSON value at a time, and a
Rust or TinyGo author needs nothing new either. Blocking on stdin
costs nothing in wazero. Reactor mode's one real advantage, calling a
second export while the first runs (an interrupt), isn't needed:
stopping a block is killing the process (below), as it is for a shell.

### The process

**One child process per document session**, started by the first
block of its language and kept until the session's shells end, Stop
drops it, or a fault ends it. It is `plugin.Host.runChild` (#395) with
the stdin and stdout kept open and the ready line meaning "waiting for
a request". It appears in the Processes tab under "plugins" for as long
as it lives, with the block it is running or "idle", and its Kill is
Stop.

That matches today exactly: `octave.kill` drops the workspace and the
next block starts a new one; killing the process does the same. A
session's `Close` sends `close` and then kills, as it kills its shells.
A render plugin keeps its one-process-per-render shape; nothing in
#395 changes for it.

### Timeouts

Two clocks, so the common case keeps the workspace and the bad case
can't hang:

1. The plugin gets `timeout` in the request and stops the block at it
   (goctave's `BlockOptions.Timeout`), answering `timed_out: true`.
   The workspace survives, as it does today when `timeout=` fires.
2. mdsh kills the process at `timeout` plus a grace of 5 seconds, or
   when Stop is pressed. The block is a `timeout` or `killed` fault
   and the workspace is gone, which the next block's card says.

For the first clock to work the module needs a monotonic clock that
moves. Render plugins get wazero's fakes; run plugins get the real
monotonic clock (`WithSysNanotime`) and still a **fixed wall clock**, so
`clock`, `now` and `datestr` print the same on every run, as goctave's
`BlockResult.Text` promises today ("nothing that depends on the time or
the machine"). A plugin that wants the real time asks for a need that
doesn't exist yet.

### Limits

| Limit | Render plugin | Run plugin |
|---|---|---|
| Time | 10s per render | `timeout=`, default 30s, per block; the process lives on |
| Memory | 256 MiB | **1 GiB of wasm memory** (16384 pages); the plugin's own budget (goctave's 256 MiB of values) is the limit a script sees. See "Performance": Go's wasm runtime needs headroom over the live set |
| Request | 1 MiB body | 1 MiB body, plus `env`, capped at 1 MiB together as a `ctl` line is |
| Response | 8 MiB | 8 MiB of text; figures count apart, 32 MiB together (goctave's `MaxSVGBytes` per figure) |
| Stderr | 64 KiB | 64 KiB per block |
| Processes | One render per plugin at a time | One process per language per session; a document with octave and, one day, lua has two |

Past a limit the block fails with the fault's note, the process is
killed and the workspace is lost. Past a goctave limit (steps, values,
output) the block fails with Octave's error and the workspace stays,
as today.

## Output and variables

The flow around a block is unchanged; only the middle of `runOctave`
is replaced by a request and a response.

1. `Session.run` finds the block's runner and its plugin process,
   starting one if there is none (`plugin.load` on the first).
2. mdsh builds `env` exactly as `octaveEnviron` does: `TopEnv` as
   `env.share` filters it, the `MDSH_` names, and every bound input's
   `MDSH_VAR_`. It is JSON in the request, never WASI's `environ`, so
   the module's own `os.Getenv` sees nothing.
3. `vars` is `Session.wanted[b.ID]`: the names prose and conditions
   read after this block.
4. The response's `stdout` becomes `Result.Stdout` and is emitted as
   one `Stdout` event, as today. `stderr` becomes `Result.Stderr`.
   `status` and `timed_out` set `Result.Status` and `Result.TimedOut`.
5. Figures are saved with `saveAsset` under `<doc>.assets`, the
   `fig:N` links rewritten; `out=image` takes the first and notes the
   rest, as now.
6. `vars` become `Result.Vars`, which `{{#id/env(x)}}` and `run=`
   read.

**No streaming in v1.** Today `runOctave` emits output once, at the
end; the plugin does the same. A later version can add `{"stream":
"stdout", "data": ...}` lines before the response, which the loop makes
easy; nothing in v1 closes it.

**Secret blocks.** A `secret` octave block runs, so it is handed to the
plugin (render plugins never see one). Its output is masked as today.
The values of `secret` inputs are another matter: see "Grants".

**The operator API and MCP.** `mdsh_env` stays refused for octave:
there is no shell to read. `op: "vars"` is there so a later `mdsh_vars`
could read the workspace without running a block; not built now.

## Security model

design.md's model holds, with one more party: a run plugin **produces
values that later blocks run with**. A render plugin's worst case is a
misleading picture. A run plugin's `vars` feed `run=` conditions and
prose, and its `stdout` is written into the file. A malicious plugin
could answer `vars: {ok: "yes"}` so that a `sh` block guarded by
`run={{#check/env(ok)}}` runs. That is the same power the interpreter
binary has today, and the same power an installed Octave would have;
what changes is that it comes from a file the user installed rather
than from mdsh's own build. So:

- **Running is a grant.** A new need, `run`: "Run code blocks". A
  plugin with `[[run]]` and without it, or with it not allowed, runs
  nothing: its blocks fail closed with "octave isn't allowed to run
  blocks: allow it in Settings › Plugins". A bundled plugin's `run`
  comes allowed, as cast's and controls' needs do; an installed one's
  never does. Each grant is a `plugin.grant` event.
- **Hash pinned, as every plugin.** A plugin whose files changed is
  not loaded and loses `run` until re-approved, so an update to the
  interpreter is seen before it runs anything.
- **The document can't choose the plugin.** No front matter key; a
  fence names a language and Settings names the plugin, as for
  renders.
- **The sandbox is the render sandbox** plus a moving monotonic clock:
  no WASI filesystem, no network, no `environ`, no arguments, random
  from the host. goctave's own refusal of files and processes is a
  second wall inside it. Figures leave as bytes and are written by
  mdsh under the document's own `.assets`, where it writes them today.
- **The document drives the plugin.** A crafted fence can hang or
  crash it: the process is killed, the block is a fault, the workspace
  is lost, the session's shells and other blocks are untouched. The
  document's other octave blocks run in a new workspace.
- **What a plugin learns.** More than a render plugin: the body, the
  environment as `env.share` lets it through, every input's value, and
  the names prose reads. That is what the native interpreter is given
  today. It still cannot see other blocks' output, the control socket,
  or any other document.
- **Secret inputs.** A `secret` input's value reaches a `sh` block as
  `$MDSH_VAR_x`, and today reaches octave's `getenv`. For an installed
  run plugin the value could leave through `events`, which mdsh logs,
  or `stdout`, which it writes to the file. The rule from controls:
  **secrets reach a bundled run plugin only.** An installed plugin
  gets `""` for a secret input and a `plugin.refused` with `what:
  secret` says so once per block. (`plugin.HandedControl`'s
  `BundledOnly` rule, again.)
- **Nothing runs on open.** Opening a document starts no plugin
  process; the first block to run does. `--html`, `--pdf`, `-n` and
  `-i`'s open never touch a run plugin.

### Grants, and the needs that aren't built

design.md foresaw `Needs` growing `Files`, `Hosts` and `Env`. Octave
needs none, so **they are named and not built**: the manifest parser
knows `needs.files`, `needs.hosts` and `needs.env` as reserved words
that make a plugin "need a newer mdsh", so a future plugin that asks
for them can't be installed by mistake into a build that would ignore
the ask. Their design (WASI preopens under the document's folder,
scoped read or write; a host-side HTTP client as `http` blocks have;
named environment variables) waits for a plugin that wants one.

Settings › Plugins shows the one new need as "Run code blocks", with
the README's reason beside it, and the row for a run plugin says which
languages it runs, as a control plugin's does.

## Audit and events

A block run by a plugin logs what any block logs, and the plugin logs
what any plugin does:

| Event | Fields | When |
|---|---|---|
| `block.start`, `block.end` | As today, plus `plugin` and `version` | Every block; `block.end` has `exit`, `ms`, `error` as now |
| `plugin.load` | `plugin`, `version`, `hashes`, `langs`, `ms` | The process started and answered ready, once per session |
| `plugin.run` | `plugin`, `block`, `lang`, `ms`, `exit`, `bytes`, `figures`, `vars` (names, never values) | Every block: there is no cache to hide behind, and a run is what the log is for |
| `plugin.fault` | `plugin`, `block`, `reason` (`timeout`, `killed`, `memory`, `trap`, `exit`, `output`, `bad-response`), `note` | The process died or answered badly |
| `plugin.workspace` | `plugin`, `lang`, `reason` (`stop`, `fault`, `timeout`, `closed`) | The workspace was dropped: the next block starts fresh, which the user should be able to find in the log |
| `plugin.refused` | `plugin`, `block`, `what` (`secret`, `event-rate`, `run`) | A secret kept back, too many events, or a run with no grant |
| `plugin.event` | `plugin`, `block`, `name`, fields | The plugin's own, from the response, under the same caps |
| `plugin.grant`, `plugin.revoke` | `what: run` | Settings or `mdsh plugin allow|deny NAME run` |

`plugin.run` is `plugin.render`'s sibling rather than the same event,
so a tool reading the log can tell a drawing from a run without
looking at the plugin. Values never go in the log: `vars` lists names,
`env` isn't logged at all, and `stdout` is in the file.

## Performance

The question that decided `d2` (design.md, "`d2` stays native"). goctave
builds for `GOOS=wasip1 GOARCH=wasm` with no patch, so the numbers
could be measured before any design: a Go program that runs one block
through `RunBlock`, built natively and as wasm, run under wazero 1.12
with a compilation cache, Go 1.27, in the Linux container this doc was
written in. Times are wall clock around the module's run, instantiation
included for wasm.

| Script | Native | wasm | Ratio |
|---|---|---|---|
| Set a few variables, show a 4×2 table | 0.2 ms | 68 ms | mostly instantiation (~50 ms) |
| `for` loop, 20,000 iterations with `mod` | 24 ms | 345 ms | 14× |
| `fib(22)`, recursive user function | 68 ms | 996 ms | 15× |
| Two plots, 2,000 points each, to PNG | 76 ms | 522 ms | 7× |
| `rand(400)` twice | 2 ms | 85 ms | 40× |
| `A \ B(:,1)` on 400×400 | 13 ms | 228 ms | 18× |
| `A*B` on 400×400 | 38 ms | 3.86 s | **100×** |
| `for` loop, 2,000,000 iterations | 1.7 s | **out of memory** after 14.7 s at 256 MiB | |
| First compile of the 15.9 MB wasm | | 5.5 to 6.4 s; 68 MB in the cache | |
| Compile from the cache | | ~200 ms per process | |

Three findings, in order of importance:

1. **goctave's goroutine key makes wasm 1,000× slower, and a one-line
   fix removes it.** goctave charges each allocation to the budget of
   the goroutine that made it, found by `value.goroutineKey`: assembly
   on amd64 and arm64, and `runtime.Stack` everywhere else. On wasm
   that is a stack trace per allocation: the 20,000-iteration loop
   took 22.7 s before the fix and 345 ms after, and `fib(22)` didn't
   finish in 170 s. The fix is a `goid_wasm.go` returning a constant
   (one goroutine runs the interpreter in a plugin) and `&& !wasm` on
   the fallback's build line. It goes upstream to goctave first; every
   number above is with it.
2. **The Go runtime in wasm needs memory headroom.** The two-million
   step loop allocates a scalar a step and dies at the 256 MiB page
   limit, where natively it finishes in 1.7 s with a small live set.
   Go's wasm runtime grows linear memory and never returns it, and
   with no `GOMEMLIMIT` the collector lets the heap run to the cap.
   Two knobs to try in phase 2: a larger page limit (1 GiB, as the
   limits table proposes) and `GOMEMLIMIT` set below it through the
   module's environment, which is otherwise empty. Until measured, a
   long loop that works natively may fail as a plugin.
3. **Dense linear algebra is the worst case.** `A*B` at 100× is goctave's
   `la_heavy` kernel, a plain Go triple loop, with no SIMD in Go's
   wasm target and wazero's bounds checks on every load. Interpreter
   bound code (loops, calls, plotting) is 7 to 15×, in line with what
   wazero's optimizing compiler usually gives.

What that means for an octave block as people write them: the example
file's blocks, a handful of statements and a plot, go from under a
millisecond to tens of milliseconds, which a person doesn't notice.
A block that natively takes a second takes ten. A block that natively
takes three takes the default 30 s and times out. So the plugin is fine
for the notebook use goctave's limits are sized for, and worse for
numerics, which is what a user with real numerics would run real
Octave for; there is no `out=` kind that reaches an installed Octave
and this doc doesn't add one.

The `d2` finding that `WithCloseOnContextDone` cost 3× doesn't apply:
the process is killed from outside, so the module runs at full speed.
The per-process costs (an exec, ~200 ms reading the compile cache,
~50 ms instantiating) are paid once per session rather than per block,
which is the other reason for a long-lived process.

## Where the code goes

| Package | Change |
|---|---|
| `pluginabi` | `Version2`, `RunRequest`, `RunResponse`, `Figure`, the run limits; `ReadRequests` for a loop. Its own commit, then required by pseudo-version |
| `plugin` | `[[run]]` in the manifest, `NeedRun`, `Reserved` relaxed for a `[[run]]` lang, `Host.Runners()` (as `Controls()`), `Host.Session(lang)` giving a `*Runner` with `Run`, `Vars`, `Close`, `Kill`; the long-lived child in `child.go`; `Running` gains `Idle`; the new events |
| `doc` | `Runner`, `DefaultRunners`, `ParseWith(src, controls, runners)`; `octave.go`'s checks driven by the table |
| `run` | `Session.runners map[string]*plugin.Runner`; `runPlugin` replacing the middle of `runOctave`; `Kill` and `Close` kill them; `UsesShell` and friends read the table |
| `notebook`, `ui`, `web` | Processes tab shows the long-lived process with its block or idle; Settings › Plugins shows "Run code blocks" and the run row; `SyncControls` also syncs runners; the fail-closed card text |
| `cmd/mdsh` | `mdsh plugin allow NAME run`; `mdsh plugin info` lists what it runs |
| `plugins/octave` | A module of its own on goctave, `go generate`d into `plugin/bundled` as `run.wasm.gz` (4 MB); CI rebuilds and diffs it, as for mermaid |
| `go.mod`, `vendor` | goctave leaves, in its own commit, in the phase that removes the native runner |
| `docs` | spec.md's Octave blocks paragraph names the plugin; writing.md gains "Run plugins"; a `docs/security` entry; the changelog with screenshots of the Settings row and the Processes tab |

## Phases

0. **goctave.** The wasm goroutine key fix upstream, and a benchmark
   program in `plugins/octave/bench` that produces the table above, so
   the numbers can be re-run as goctave and wazero move. No mdsh
   change. The `GOMEMLIMIT` and page limit experiment belongs here
   too, since it decides a limit.
1. **The run table.** `doc.Runner`, `DefaultRunners`, `ParseWith`'s
   third argument, and `run` reading the table instead of `IsOctave`.
   Every octave test passes untouched. (The controls phase 1 pattern.)
2. **The run class.** `pluginabi` v2, `[[run]]`, the `run` need, the
   long-lived child, `Host.Session`, the Processes tab, the events, the
   fail-closed and secret rules; a test plugin in `plugin/testdata`
   that echoes, keeps a counter across blocks, times out and dies on
   cue. Native octave is untouched and still runs `octave`; a test
   plugin declaring a made-up language proves the class.
3. **`plugins/octave`.** Built on goctave, bundled with `run` allowed,
   **on for `octave` by default**. `run/octave_test.go` runs twice, once
   against each runner, and must pass both. The native runner stays
   for this release behind Settings › Plugins › octave: "Run with: the
   plugin / built in", default the plugin, so a user who hits the
   speed wall has a switch and we hear about it. Screenshots in the PR
   and the changelog. The security review entry.
4. **Remove the native runner.** `run/octave.go`, `doc/octave.go`'s
   special cases, goctave from `go.mod` and `vendor` (its own commit),
   the setting. Gated on phase 3's release having been out without the
   switch being needed.

## Open questions

Each with a recommendation. Phase 1 can start before any is answered;
nothing else should.

1. **Go ahead at these speeds?** 7 to 15× on ordinary blocks, 100× on
   dense matrix products, and a memory question still open. The
   alternative is `d2`'s: keep octave native and say so. *Recommend:
   go ahead.* The blocks people write in a runbook are small, the
   first run plugin is worth more than octave's speed, and phase 3
   keeps a switch back to native until the numbers are seen in use.
2. **One process per session, or per block?** Per block is the render
   shape and would need the workspace serialized between blocks, which
   goctave can't do (function handles, open figures). *Recommend: per
   session*, living as long as the shells, killed by Stop, as the
   native workspace is today.
3. **A looping command, or reactor mode?** *Recommend: the loop.* Same
   effect, no new tooling, and nothing a render plugin author doesn't
   already know.
4. **Timeouts: who stops the block?** *Recommend: both.* The plugin
   stops it at `timeout=` and keeps the workspace; mdsh kills the
   process five seconds later or on Stop, and the workspace goes.
5. **Clocks.** *Recommend: a real monotonic clock, a fixed wall clock*,
   so timeouts work and output stays reproducible. A need for the real
   time can come later.
6. **Memory.** *Recommend: 1 GiB of wasm pages for run plugins, and
   `GOMEMLIMIT` set below it*, measured in phase 0 with the two-million
   step loop; if that doesn't fix it, the loop is a documented limit.
7. **Bundled and on by default?** *Recommend: yes*, as mermaid, cast
   and controls are, so an `octave` fence runs after an upgrade with no
   step. Otherwise every existing octave document stops working until
   the user finds Settings.
8. **Keep the native runner for a release?** *Recommend: yes*, behind
   a per-plugin setting, default the plugin, removed in phase 4. It
   costs the goctave dependency staying one more release and buys a
   way out if the speed hurts someone.
9. **Secret inputs to an installed run plugin?** *Recommend: bundled
   only*, as for controls; an installed plugin reads `""` and the log
   says so.
10. **Stream output while a block runs?** *Recommend: not in v1.* The
    native runner emits once at the end today; the loop leaves room.
11. **Build `files`, `hosts` and `env` needs now?** *Recommend: reserve
    the names, build none.* Octave needs none and a design without a
    user tends to be wrong.
12. **Who formats a variable for prose?** *Recommend: the plugin*, with
    `num2str`, as the native runner does; mdsh has no Octave to do it.
13. **A fence with no runner: fail closed, or skip?** *Recommend: fail
    closed*, as controls decided for an unbound variable, with
    `on_error` deciding the rest of the run.
