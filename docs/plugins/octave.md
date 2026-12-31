# Octave as a run plugin

Status: agreed (j, Dec 6, evening); phases 0 to 2 built (Dec 7), phases 3 and 4 built (Dec 8). j's decisions are
at the end, and the first round of open questions is kept there with
them. Against main after the controls plugin (#407).

`octave` blocks run Octave code in [goctave](https://github.com/gdey/goctave),
a pure-Go interpreter built into mdsh (#380, #381). This doc moves them
out into a WebAssembly plugin: the first plugin that **runs** a fence
rather than drawing one, the class [design.md](design.md) left for
later and the inventory (#402) flagged as needing a design of its own.
It is also the first plugin **published by us and installed by the
user**, not bundled: j wants octave off by default and out of the
binary, with a signature that lets mdsh tell a plugin from us apart
from any other, so that it can be given what a bundled plugin gets. It
follows [controls.md](controls.md)'s shape: what octave does today,
what stays native and what moves, the ABI, then security, signing,
audit, the child process, performance, and phases.

## Why move it

- **A release for every goctave change.** goctave is young and moves
  fast (three rounds of fixes landed on Dec 6 alone). Today each fix to
  the interpreter is an mdsh release. As a plugin it updates on its
  own, and a user can pin or roll back one without the other.
- **It is the shape of every future language.** Python, Lua, a SQL
  engine, a calculator: anything that runs a fence and writes output
  back needs exactly what octave needs. Building the run class around
  octave, which we know end to end, is the cheapest way to get it
  right.
- **It is the shape of every future plugin from us.** A plugin we
  publish but don't bundle needs a way to be known as ours. Octave is
  the first; a signature and the gate behind it serve every one after.
- **Size.** goctave with gonum, its fonts and PNG path is about 10 MB
  of native binary. The plugin's wasm is 15.7 MB, 4.0 MB gzipped, and
  a user who never writes Octave carries none of it.

The cost is speed: a sandboxed interpreter is slower than a native one.
"Performance" below has the numbers; j's answer is to go ahead and keep
the native interpreter available behind a build tag.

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
| Output | `splitOctave`, `withoutError`, `withBlockFrame` | Text or Markdown to `Result.Stdout`, emitted once at the end; the error and its `called from` trace, ending with the block and the document's line, to `Result.Stderr` with status 1; `exit(n)` sets the status |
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
| Writing output back, spilling, the output region, the live card | The error message and its trace |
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
the same with or without the plugin, as `DefaultControls` does for
`textbox` and `choice`: an `octave` fence is always a block that runs,
never highlighted code. `IsOctave` becomes "its language is in the
runners table", `checkOctave` becomes `checkRunner` driven by the
entry, and `Runnable`, `UsesShell`, `RunTyped` and `side.go` read the
table instead of naming octave. That refactor is phase 1 and changes
no behaviour.

### A run no plugin runs

With octave off by default (decision 1), this is what a new user's
first `octave` fence meets, so its message matters. **Fail closed**, as
controls decided (controls.md, decision 3): the block fails without
running, with

> nothing here runs `octave`. Install the octave plugin:
> `mdsh plugin install https://github.com/gdey/markdownshell/releases/download/octave-v0.1.0/mdsh-plugin-octave-0.1.0.tar.gz`
> and allow it to run blocks in Settings › Plugins.

status 1, and its `on_error` decides what the run does next. It is
never silently skipped, and it never falls back to highlighted code,
because a block that looks like it ran and didn't is the thing
`SECURITY.md` is about. `mdsh -n` and `mdsh --list` still show it as a
block. In the window the card carries the same text with an Install
button, which goes through the same install as the command, including
its signature check, and the Settings row after it. The URL is the
latest release's, carried by mdsh at build time, so an old mdsh
installs the plugin version it was released with.

### Native, behind a build tag

j (decision 1): the native interpreter stays, for those who want the
speed, but not in the binaries we ship. `go build -tags mdsh_octave`
compiles `run/octave.go` and goctave in; the default build has neither
(`//go:build mdsh_octave`, and a stub that reports no native runner).
The release binaries, the Homebrew tap and mdsh-gui are default builds.
`go install ./cmd/mdsh` users add the tag.

With the tag, an `octave` fence runs natively **unless** an enabled
plugin runs `octave`, in which case the plugin wins and the Settings
row says so, as design.md says for a built-in and a plugin that share a
language. `mdsh --version` lists `octave: built in` when the tag is on.
goctave stays in `go.mod` and `vendor` for the tagged build; it leaves
the default binary with the build constraint, not with a dependency
change.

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
stream = true                      # sends output while a block runs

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
`outputs` for a picture of the code on open is allowed, though ours
does neither. One plugin per language holds: the Settings checkbox that
gives `octave` to one plugin takes it from any other, and from the
native runner in a tagged build.

Beside the manifest, a plugin from us carries `plugin.sig`; see
"Signing".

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

// RunResponse is the line that ends a run.
type RunResponse struct {
	// Stdout is the output in the Out kind asked for: text, or
	// Markdown; Stderr the error and its trace, if the block failed.
	// Both are complete: they replace anything streamed.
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

### Streaming

j (decision 10): output shows while a block runs, as a shell block's
does. Before its response, a plugin with `stream = true` may write any
number of stream lines:

```go
// Stream is a line a run plugin writes while a block runs. A line is
// one of Stdout, Stderr or Figure.
type Stream struct {
	Stream string  `json:"stream"`           // "stdout", "stderr", "figure"
	Data   string  `json:"data,omitempty"`   // text, for stdout and stderr
	Figure *Figure `json:"figure,omitempty"` // for "figure"
}
```

mdsh emits each as the `Stdout`, `Stderr` or figure event a shell
block's `run` emits, so the live card, `mdsh`'s printout and the TUI
show the text as it prints and a plot as it is shown, with `copyable`'s
buttons and the fold for long output as for any block. A line is at
most 64 KiB; what streams counts toward the response limit. **The
response is authoritative**: when it arrives, its `stdout`, `stderr`
and `figures` replace what streamed, so the Markdown written back is
goctave's whole `BlockResult.Markdown` with its tables, not the raw
text that scrolled by, and a figure `hold on` added to is saved once
in its final state. That is how an `out=markdown` shell block already
behaves: it streams raw and writes back whole.

For the octave plugin, the stream is goctave's stdout writer and
`FigureSink`, which fire as the script prints and shows. The plugin
owns the mapping; mdsh only relays lines.

A plugin without `stream` writes the response alone, and mdsh shows
its output at the end, as the native runner does today.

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
the machine"). goctave's `docs/EMBEDDING.md` ("What a WebAssembly host
must provide") asks for exactly this. A plugin that wants the real
time asks for a need that doesn't exist yet.

### Limits

| Limit | Render plugin | Run plugin |
|---|---|---|
| Time | 10s per render | `timeout=`, default 30s, per block; the process lives on |
| Memory | 256 MiB | **1 GiB of wasm memory** (16384 pages) and `GOMEMLIMIT=900MiB` in the module's otherwise empty environment, as goctave's embedding guide asks; the plugin's own budget (goctave's 256 MiB of values) is the limit a script sees |
| Request | 1 MiB body | 1 MiB body, plus `env`, capped at 1 MiB together as a `ctl` line is |
| Response | 8 MiB | 8 MiB of text, streamed lines included; figures count apart, 32 MiB together (goctave's `MaxSVGBytes` per figure) |
| Stderr | 64 KiB | 64 KiB per block |
| Processes | One render per plugin at a time | One process per language per session; a document with octave and, one day, lua has two |

Past a limit the block fails with the fault's note, the process is
killed and the workspace is lost. Past a goctave limit (steps, values,
output) the block fails with Octave's error and the workspace stays,
as today.

## Output and variables

The flow around a block is unchanged; only the middle of `runOctave`
is replaced by a request, a stream and a response.

1. `Session.run` finds the block's runner and its plugin process,
   starting one if there is none (`plugin.load` on the first).
2. mdsh builds `env` exactly as `octaveEnviron` does: `TopEnv` as
   `env.share` filters it, the `MDSH_` names, and every bound input's
   `MDSH_VAR_` (less secrets, for a plugin that isn't ours: see
   "Grants").
3. `vars` is `Session.wanted[b.ID]`: the names prose and conditions
   read after this block.
4. Stream lines are emitted as they arrive. The response's `stdout`
   becomes `Result.Stdout`; `stderr` becomes `Result.Stderr`. `status`
   and `timed_out` set `Result.Status` and `Result.TimedOut`.
5. Figures are saved with `saveAsset` under `<doc>.assets`, the
   `fig:N` links rewritten; `out=image` takes the first and notes the
   rest, as now.
6. `vars` become `Result.Vars`, which `{{#id/env(x)}}` and `run=`
   read.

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
  blocks: allow it in Settings › Plugins". It is never allowed by
  install, not even for a plugin from us: the user clicks it, once,
  and it is a `plugin.grant` event. The install's last line and the
  fail-closed card both say so.
- **Hash pinned, as every plugin.** A plugin whose files changed is
  not loaded and loses `run` until re-approved, so an update to the
  interpreter is seen before it runs anything.
- **Signed, when it is ours.** A plugin we publish carries a signature
  over its hashes that mdsh verifies with a key it carries; a verified
  plugin is **ours** for the gates below, an unsigned or badly signed
  one is any other installed plugin. See "Signing".
- **The document can't choose the plugin.** No front matter key; a
  fence names a language and Settings names the plugin, as for
  renders.
- **The sandbox is the render sandbox** plus a moving monotonic clock:
  no WASI filesystem, no network, an `environ` holding only
  `GOMEMLIMIT`, no arguments, random from the host. goctave's own
  refusal of files and processes is a second wall inside it. Figures
  leave as bytes and are written by mdsh under the document's own
  `.assets`, where it writes them today.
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
  `$MDSH_VAR_x`, and today reaches octave's `getenv`. For a plugin not
  ours the value could leave through `events`, which mdsh logs, or
  `stdout`, which it writes to the file. j (decision 9): **secrets
  reach a plugin signed by us, or bundled, only.** Any other plugin
  gets `""` for a secret input and a `plugin.refused` with `what:
  secret` says so once per block.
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
languages it runs, as a control plugin's does, and "Signed by mdsh"
when it is.

## Signing

j (decision 1): the octave plugin is our first official plugin that
isn't bundled, and mdsh needs to know it is ours, so that it can be
given what a bundled plugin gets. Today that gate is one bit,
`Store.IsBundled`, read by `plugin.HandedControl` (secret controls),
`Player.Menu` and `Player.Focus` (`BundledOnly`), and the window's
`data-bundled` asks. Signing widens it to two sources of trust and one
gate.

### What is signed

A detached Ed25519 signature over the plugin's **hash manifest**: the
plugin's name, version and the sorted `file: sha256` lines that
`Install` already computes and the store already keeps as
`Grant.Hashes`. Signing the hashes rather than an archive means the
same signature holds however the plugin arrived (a `.tar.gz`, a
`.zip`, a folder, a list entry) and can be checked again from the
store at any time, since the hashes are what the store verifies on
every load anyway.

```
plugin.sig                    beside plugin.toml; not itself hashed
  mdsh-plugin-signature v1
  key: 2026-12               the key's id, so keys can rotate
  sig: base64(ed25519(canonical hash manifest))
```

The canonical text is one line per entry, `name\n`, `version\n`, then
`path sha256\n` for each file except `plugin.sig`, sorted by path, UTF-8,
LF. Fifty lines of Go with `crypto/ed25519`, no dependency.

### Keys

- **mdsh carries the public keys**, one to a `*.pub` file in
  `plugin/keys/`, embedded with `go:embed` (j, Dec 7: adding or
  replacing a key is replacing a file, never code), each with its id
  and, once it is being retired, `until:`, the day it stops signing. Several may be live so that a key
  can be rotated: a new key is added in one mdsh release, used for
  plugin releases after the next, and the old one's end date passes:
  `mdsh plugin sign` refuses it after that day, and plugins it signed
  keep verifying, since a signature carries no date.
  A plugin signed by a key an mdsh doesn't know is installed as any
  other plugin, with a note ("signed by a key this mdsh doesn't know:
  update mdsh to have it treated as mdsh's").
- **The private key lives in the repository's secrets**
  (`MDSH_PLUGIN_SIGNING_KEY`), as the macOS certificate does
  (`docs/signing.md`), and nowhere else; the keys and their
  fingerprints are documented in [signing.md](signing.md). The release workflow signs;
  a pull request from a fork, which sees no secrets, builds an unsigned
  plugin and the check says so. `mdsh plugin sign DIR --key FILE`
  signs by hand and `mdsh plugin sign --new-key FILE --id ID` makes a
  key pair (FILE and FILE.pub); signing refuses a key file others can
  read. j makes the first key on their own machine (Dec 7).
- **Losing or leaking the key** means an mdsh release that deletes its
  file from `plugin/keys/`, which revokes every plugin it signed: they keep
  running as installed plugins and lose the gates. A plugin can't be
  re-signed to a key its signer doesn't have, so there is no way for a
  leaked key to be laundered through re-approval.

### What verification gives

`Install` and `Approve` verify `plugin.sig` when it is there and record
the result in the grant, `Signer: "mdsh"` with the key id, or nothing.
A `plugin.sig` that doesn't verify is an install **error**, not a
downgrade to unsigned: a plugin that claims to be ours and isn't is
refused, with the reason, and a `plugin.refused` with `what:
signature`. Every load checks the hashes against the grant as today,
so a signed plugin whose files change loses `Signer` with its grants
until re-approved, and re-approval verifies the signature again.

```go
// Trusted reports whether the plugin name is one mdsh vouches for:
// bundled, or signed by a key mdsh carries. It is the gate
// IsBundled was.
func (st *Store) Trusted(name string) bool
```

`HandedControl`, `Player.Menu`, `Player.Focus` and the window's
bundled-only asks read `Trusted` where they read `IsBundled`. Run
plugins read it for secret inputs. `IsBundled` stays for what is really
about bundling: whose files mdsh may replace on an upgrade, whose needs
come allowed on first install. **A signed plugin's needs do not come
allowed**: it is installed by the user, so the user allows `run`, as
for any installed plugin. What the signature buys is the secrets gate
and the bundled-only asks, not a shortcut past Settings.

Settings › Plugins shows "Signed by mdsh (key 2026-12)" on the row and
in the README panel's header; `mdsh plugin list` and `info` print it;
`plugin.install` gains `signer` and `key`. A plugin that isn't signed
shows nothing, not "unsigned": most plugins won't be, and that is
fine.

### Publishing the octave plugin

`plugins/octave` is a module in this repo, as `plugins/mermaid` is, but
it is **not** embedded in `plugin/bundled`. A tag `octave-vX.Y.Z` runs
a workflow that builds `run.wasm` with the pinned Go, writes
`plugin.toml`, `README.md` and `LICENSES`, signs, and attaches
`mdsh-plugin-octave-X.Y.Z.tar.gz` and its `.sha256` to a GitHub
release. `mdsh plugin install URL` takes it from there; the release
page is what the fail-closed message and the docs point at. The list
of plugins design.md leaves for later is where this entry goes when
the list exists; its `url` and `sha256` fields are what a release
already produces.

The plugin's version moves with goctave's, independently of mdsh's.
`plugins/octave/go.mod` requires goctave by tag (goctave's first tag is
coming), and `pluginabi` by version.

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
| `plugin.refused` | `plugin`, `block`, `what` (`secret`, `event-rate`, `run`, `signature`) | A secret kept back, too many events, a run with no grant, or a signature that didn't verify |
| `plugin.event` | `plugin`, `block`, `name`, fields | The plugin's own, from the response, under the same caps |
| `plugin.install` | As today, plus `signer`, `key` | Install or re-approve of a signed plugin |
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
included for wasm (about 30 ms).

The first measurement (Dec 6, morning, goctave as vendored on Dec 2)
found three problems, and j had goctave fixed the same day; the table
is goctave at `8f79677` (Dec 6, evening), with the first numbers beside
it. Native times moved too between the two runs, so compare the ratios.

| Script | Native | wasm | Ratio | wasm, Dec 2 goctave |
|---|---|---|---|---|
| Set a few variables, show a 4×2 table | 3 ms | 69 ms | mostly instantiation | 68 ms |
| `for` loop, 20,000 iterations with `mod` | 14 ms | 200 ms | 14× | 345 ms (22.7 s before the key fix) |
| `fib(22)`, recursive user function | 26 ms | 436 ms | 17× | 996 ms |
| Two plots, 2,000 points each, to PNG | 93 ms | 605 ms | 7× | 522 ms |
| `A \ B(:,1)` on 400×400 | 14 ms | 294 ms | 21× | 228 ms |
| `A*B` on 400×400 | 33 ms | 184 ms | **6×** | 3.86 s |
| `for` loop, 2,000,000 iterations | 0.85 s | 13.1 s | 15× | out of memory at 256 MiB after 14.7 s |
| First compile of the 15.7 MB wasm | | 5.9 s; 66 MB in the cache | | 5.5 to 6.4 s |
| Compile from the cache | | ~200 ms per process | | |

What was found and what goctave did about it:

1. **The goroutine key.** goctave charges each allocation to the budget
   of the goroutine that made it, found by `value.goroutineKey`:
   assembly on amd64 and arm64, and `runtime.Stack` everywhere else,
   which on wasm was a stack trace per allocation and made the 20,000
   step loop take 22.7 s. goctave now reads the `g` register in wasm
   assembly too (`goid_wasm.s`), so wasm pays what native pays.
2. **Dense linear algebra.** `A*B` was 100× native: a plain triple loop
   with no SIMD and a bounds check per load. goctave's `linalg` now has
   a gonum backend and a `fastblas_wasm.go` path, and `A*B` is 6×. The
   `la_heavy` pre-check that refuses work too large for the deadline
   has a wasm value of `heavyFlopsPerSec` (7e8 against 2e10 native),
   so it refuses honestly under wasm instead of admitting a kernel
   that would time out.
3. **Memory.** The two-million step loop allocated a scalar a step and
   died at wazero's 256 MiB page limit, where natively it finished
   with a small live set. goctave now yields to the scheduler every
   4096 steps so the collector runs, and the loop completes in 13 s
   under the same limit. goctave's `docs/EMBEDDING.md` ("What a
   WebAssembly host must provide") now says what a host should give
   it: about four times `MaxBytes` of linear memory (1 GiB for the
   default 256 MiB) and `GOMEMLIMIT` a little below that, which is
   what the limits table proposes; phase 0 confirms the pair.

### goctave v0.1.1 (Dec 7)

goctave v0.1.1 compiles hot scalar statements to closures with unboxed
scalars (`interp/compile.go`), recycles free scalars, trims the call
path, uses plain atomics under wasm and speeds up LU solves under wasm.
It ships its own harness, `bench/` in goctave: each script runs in a
fresh interpreter through `RunBlock` with PNG figures, timed inside the
process, so unlike the table above it leaves out instantiation and the
compile cache (paid once per session; see below). Both columns were
measured the same day on the same 4-core Linux container, best of
three, wazero 1.12 (its CLI), Go 1.27. The bench's `-n` flag and
scripts were run against `8f79677` too, by copying `bench/` into that
tree, so the two are the same harness. The machine is noisy; where two
runs differed, both are shown. Times in ms.

| Script | wasm, `8f79677` | wasm, v0.1.1 | Native, v0.1.1 | Ratio, v0.1.1 |
|---|---|---|---|---|
| `small`: a few assignments, a 4×2 matrix | 0.5 | 0.6 | 0.0 | |
| `loop20k`: `s = s + mod(i, 7)` 20,000 times | 148 | 25 | 3.4 | 7× |
| `loop2m`: the same, 2,000,000 times | 16,326 | 2,544 | 221 | 12× |
| `funcs`: `fib(22)`, recursive | 448 to 476 | 199 to 207 | 10 to 12 | ~17× |
| `rand`: `rand(400)` and `rand(400, 1)` | 16.5 | 6.9 | 1.4 | 5× |
| `solve`: `A \ b`, 400×400 | 93 | 52 | 9.9 | 5× |
| `matrix`: `A*B`, `A \ b`, `det`, `norm`, 400×400 | 656 to 672 | 438 to 530 | 83 to 87 | 5 to 6× |
| `linalg`: `svd`, `eig`, `qr`, 300×300 | 735 | 524 | 97 | 5× |
| `plot`: two 2,000-point plots to PNG | 380 to 412 | 335 to 352 | 70 to 76 | ~5× |
| `timeout`: a busy loop under a 2 s `timeout=` | stops at 2.00 s | stops at 2.00 s | 2.00 s | |

Under wasm, v0.1.1 is about 6× faster on scalar loops, 2.3× on
recursive functions, 1.3 to 1.8× on matrix work, and a little faster on
plots. Native got faster too (`loop2m` went from 1.1 s to 0.22 s), so
the ratios fell less than the wasm times did: 5 to 7× on most scripts,
12× on the long loop and about 17× on recursive calls. What matters for
the plugin is the wasm time itself: a loop under wasm now runs about as
fast as it did natively before v0.1.1, and the two-million-step loop
takes 2.5 s rather than 16, well inside the default 30 s.

What that means for an octave block as people write them: the example
file's blocks, a handful of statements and a plot, go from a few
milliseconds to tens of milliseconds, which a person doesn't notice.
With v0.1.1, most code is 5 to 7× native, recursive user functions
about 17× and long scalar loops about 12×. A block that natively takes
a second takes five to seventeen; one that natively takes two to six
reaches the default 30 s and times out, depending on what it does. So
the plugin is fine for the notebook use goctave's limits are sized for,
and worse for heavy numerics, which is why the native interpreter stays
available behind the build tag.

The `d2` finding that `WithCloseOnContextDone` cost 3× doesn't apply:
the process is killed from outside, so the module runs at full speed.
The per-process costs (an exec, ~200 ms reading the compile cache,
~30 ms instantiating) are paid once per session rather than per block,
which is the other reason for a long-lived process.

## Where the code goes

| Package | Change |
|---|---|
| `pluginabi` | `Version2`, `RunRequest`, `RunResponse`, `Stream`, `Figure`, the run limits; `ReadRequests` for a loop. Its own commit, then required by pseudo-version |
| `plugin` | `[[run]]` in the manifest, `NeedRun`, `Reserved` relaxed for a `[[run]]` lang, `Host.Runners()` (as `Controls()`), `Host.Session(lang)` giving a `*Runner` with `Run` (taking a stream callback), `Vars`, `Close`, `Kill`; the long-lived child in `child.go`; `Running` gains `Idle`; `plugin.sig`, `keys/*.pub`, `Store.Trusted`, `Grant.Signer`; the new events; `Install` from the latest release's URL for the card's button |
| `doc` | `Runner`, `DefaultRunners`, `ParseWith(src, controls, runners)`; `octave.go`'s checks driven by the table |
| `run` | `Session.runners map[string]*plugin.Runner`; `runPlugin` replacing the middle of `runOctave`, emitting stream lines; `Kill` and `Close` kill them; `UsesShell` and friends read the table; `run/octave.go` behind `//go:build mdsh_octave` with a stub beside it |
| `notebook`, `ui`, `web` | Processes tab shows the long-lived process with its block or idle; Settings › Plugins shows "Run code blocks", "Signed by mdsh", the run row; `SyncControls` also syncs runners; the fail-closed card with Install |
| `cmd/mdsh` | `mdsh plugin allow NAME run`, `mdsh plugin sign`, `info` and `list` showing the signer and what it runs; `--version` saying `octave: built in` under the tag |
| `plugins/octave` | A module of its own on goctave, built and signed by `.github/workflows/plugin-octave.yml` on an `octave-v*` tag into a GitHub release; **not** in `plugin/bundled` |
| `.github/workflows` | The plugin release workflow; `MDSH_PLUGIN_SIGNING_KEY`; `go.yml` builds both with and without `mdsh_octave` |
| `go.mod`, `vendor` | goctave stays, for the tagged build; at v0.1.1 since Dec 7 |
| `docs` | spec.md's Octave blocks paragraph says the plugin and how to install it; writing.md gains "Run plugins" and "Signing"; a `docs/security` entry; `docs/plugins/signing.md` for the plugin keys; the changelog with screenshots of the fail-closed card, the Settings row and the Processes tab; the octave entry, still unreleased, says the plugin and how to install it, and `-tags mdsh_octave` |

## Phases

0. **goctave.** Done in goctave on Dec 6 for the three performance
   findings, and tagged v0.1.1 on Dec 7 with the compiler and wasm
   speed-ups above; mdsh requires v0.1.1, vendored in its own commit.
   What's left is confirming the 1 GiB of pages with `GOMEMLIMIT` under
   mdsh's child.
1. **The run table.** `doc.Runner`, `DefaultRunners`, `ParseWith`'s
   third argument, and `run` reading the table instead of `IsOctave`.
   Every octave test passes untouched. (The controls phase 1 pattern.)
2. **Signing.** Built Dec 7. `plugin.sig`, `plugin/keys/` with the first key, `Trusted`
   replacing `IsBundled` at the gates, `mdsh plugin sign`, the install
   and approve checks, the Settings badge, the events. Tested with a
   test key pair in `plugin/testdata`. Stands on its own: cast and
   controls behave as before, since bundled is trusted.
3. **The run class.** Built Dec 8. `pluginabi` v2, `[[run]]`, the `run` need, the
   long-lived child, streaming, `Host.Session`, the Processes tab, the
   events, the fail-closed and secret rules; a test plugin in
   `plugin/testdata` that echoes, streams, keeps a counter across
   blocks, times out and dies on cue. Native octave is untouched and
   still runs `octave`; a test plugin declaring a made-up language
   proves the class.
   As built: the test plugin is `plugin/testdata/tally`. A figure a
   plugin streams is checked and counted but not shown until the
   block ends, since no front end has a figure event yet; text shows
   as it prints. `op: "vars"` is in the protocol and not yet sent.
   Run plugins run whether or not `--render-plugins` draws fences,
   since running is gated by the `run` grant, not by drawing. The
   protocol's types live in `run` as an interface (`run.Plugins`),
   since `plugin` already imports `run` through `render`.
4. **`plugins/octave` and the release workflow.** Built on goctave,
   signed, released as `octave-v0.1.0`. `run/octave_test.go` runs
   twice, once against each runner, and must pass both. Screenshots in
   the PR and the changelog. The security review entry.
   As built: `plugins/octave` is the same code as `run/octave.go`
   around a `RunReader` loop, so both runners give the same bytes;
   `package.sh` builds `run.wasm` reproducibly (same hash on any
   machine) with `LICENSES`, and `.github/workflows/plugin-octave.yml`
   tests, builds, signs and releases it on a tag `octave-vX.Y.Z` that
   matches `plugin.toml` and is on main, as a release not marked
   latest, so mdsh's own stays latest; a pull request builds it
   unsigned. In a build with the native interpreter, a plugin enabled
   for `octave` runs it instead. The plugin variants of the octave
   tests are skipped under `-race`, where compiling the module in the
   race-built test binary takes minutes; CI runs them without it. The
   plugin streams text, not figures, since no front end shows a
   streamed figure yet and they would count twice against
   `MaxFigures`. The `seed` setting applies from the next workspace.
   The tag itself is pushed by hand once this merges. The security
   entry is [docs/security/octave-plugin.md](../security/octave-plugin.md).
5. **Native behind the tag.** `//go:build mdsh_octave` on
   `run/octave.go`, the stub, the fail-closed card's Install button
   pointing at the release, `--version`, the changelog's octave entry.
   Ships in the same release as phase 4 or not at all: a release with
   neither a bundled plugin nor a native runner and no way to install
   is the one state to avoid. Nothing breaks for anyone: octave blocks
   have only ever been on main, never in a release (spec.md lists them
   as unreleased), so the plugin is how they first ship.

## What j decided (Dec 6)

1. **Go ahead**, at 14 to 17× native on ordinary blocks. The native
   interpreter stays **behind a build tag** (`mdsh_octave`) for those
   who want the speed, and leaves the binaries we ship. Octave is
   **off by default and not bundled**: it is our first official plugin
   that the user installs, so plugins from us are **signed**, mdsh
   verifies the signature, and a verified plugin is given what a
   bundled one gets, which needs the `Trusted` gate above.
2. **One process per session.**
3. **A looping command**, not reactor mode.
4. **Timeouts: both.** The plugin stops the block at `timeout=` and
   keeps the workspace; mdsh kills the process 5 s later or on Stop.
5. **Clocks:** real monotonic, fixed wall clock.
6. **Memory:** 1 GiB of wasm pages for run plugins, `GOMEMLIMIT` below
   it.
7. **Not bundled, not on by default** (see 1).
8. **No per-plugin switch back to native**; the build tag is the way
   back (see 1).
9. **Secret inputs reach a plugin signed by us, or bundled, only.**
10. **Stream output while a block runs: yes.**
11. **`files`, `hosts` and `env` needs: reserve the names, build none.**
12. **The plugin formats a variable for prose**, with `num2str`.
13. **A fence no plugin runs fails closed**, with `on_error` deciding
    the rest of the run.

### The questions as first asked

Kept so the decisions above read in context.

1. **Go ahead at these speeds?** 14 to 17× on ordinary blocks, 6 to
   21× on matrix work, after goctave's Dec 6 fixes. The alternative is
   `d2`'s: keep octave native and say so. *Recommended: go ahead*, with
   a switch back to native for one release.
2. **One process per session, or per block?** Per block is the render
   shape and would need the workspace serialized between blocks, which
   goctave can't do (function handles, open figures). *Recommended:
   per session*.
3. **A looping command, or reactor mode?** *Recommended: the loop.*
4. **Timeouts: who stops the block?** *Recommended: both.*
5. **Clocks.** *Recommended: a real monotonic clock, a fixed wall
   clock.*
6. **Memory.** *Recommended: 1 GiB of wasm pages for run plugins, and
   `GOMEMLIMIT` set below it*, as goctave's embedding guide asks.
7. **Bundled and on by default?** *Recommended: yes*, as mermaid, cast
   and controls are. **Declined:** off by default, installed, signed.
8. **Keep the native runner for a release?** *Recommended: yes*, behind
   a per-plugin setting. **Changed:** behind a build tag, for good.
9. **Secret inputs to an installed run plugin?** *Recommended: bundled
   only.* **Widened** to bundled or signed by us.
10. **Stream output while a block runs?** *Recommended: not in v1.*
    **Overruled:** yes.
11. **Build `files`, `hosts` and `env` needs now?** *Recommended:
    reserve the names, build none.*
12. **Who formats a variable for prose?** *Recommended: the plugin.*
13. **A fence with no runner: fail closed, or skip?** *Recommended:
    fail closed.*
