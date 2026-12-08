# Writing an mdsh plugin

A plugin draws fences in languages mdsh doesn't. It is a folder with a
manifest and a WebAssembly module; see [design.md](design.md) for why
it is shaped this way and what is still to come (the GUI, `--serve`,
JavaScript players).

## The folder

```
my-plugin/
  plugin.toml   the manifest
  render.wasm   the module
  README.md     required
```

`README.md` is for the person deciding whether to install the plugin
and what to allow it: what it draws, and why it asks for each need it
asks for. `mdsh plugin install` refuses a folder without one (or with
an empty one). It is hashed with the other files. `mdsh plugin readme
NAME` prints it as text; under README in Settings › Plugins its
markdown is drawn, with fences as plain code and images from the plugin's folder (PNG, JPEG, GIF, WebP or SVG, up to
2 MiB each), such as a screenshot in `docs/`; an image from anywhere
else shows as its alt text. Links open in the browser after the user
sees where they go.

```toml
name = "dot"                     # lowercase letters, digits and -; the folder's name once installed
version = "0.1.0"
summary = "Draws Graphviz graphs"
homepage = "https://example.com/mdsh-plugin-dot"
abi = 1                          # the protocol below

langs = ["dot", "graphviz"]      # the fence languages it can draw
# What it can return, best first. mdsh asks for the ones the surface
# shows, in the surface's order, and takes what the plugin returns.
outputs = ["image/svg+xml", "image/png", "text/plain"]
```

`langs` can't name a language mdsh runs or reads itself: `sh`, `zsh`,
`http`, `octave`, `textbox`, `choice`, `tape`, `output`.

`outputs` are from `text/html`, `image/svg+xml`, `image/png`,
`text/markdown`, `text/x-ansi` and `text/plain`. What each surface asks
for, best first:

| Surface | Asks for |
| --- | --- |
| `mdsh --html` | `text/html`, `image/svg+xml`, `image/png`, `text/markdown`, `text/plain` |
| `mdsh --pdf` | `image/png`, `text/plain` |
| `mdsh -i` | `image/png`, `text/x-ansi`, `text/plain` (no PNG with `NO_COLOR`) |
| `mdsh` on a terminal | `text/x-ansi`, `text/plain` |
| `mdsh` to a file or pipe | `text/plain` |

A plugin with none of what a surface asks for is shown as code there.

## The module

A WASI preview 1 command: mdsh runs its `_start` once per fence, in a
fresh instance, writes one JSON request on its stdin, and reads one
JSON response from its stdout. In Go, the
[pluginabi](../../pluginabi) module has the request and response, the
types, the file names and the limits, with no other dependencies:

```sh
go get github.com/gdey/markdownshell/pluginabi
```

```go
// GOOS=wasip1 GOARCH=wasm go build -o render.wasm .
package main

import (
	"os"

	abi "github.com/gdey/markdownshell/pluginabi"
)

func main() {
	req, err := abi.ReadRequest(os.Stdin)
	if err != nil {
		os.Stderr.WriteString(err.Error())
		os.Exit(1)
	}
	// req.Want lists the types to answer with, best first; req.Body is
	// the fence, req.Attrs its attributes, req.Look.Width the width in
	// pixels or columns, 0 if unknown.
	abi.WriteResponse(os.Stdout, abi.Response{Type: abi.Text, Data: req.Body})
}
```

In another language, the request is
`{"v", "lang", "id", "name", "body", "attrs", "want", "look": {"width"}, "settings"}`
and the response `{"type", "data", "dark", "note", "events", "copies"}`:
`type` is one of `want`, `data` is text or, for `image/png`, base64,
and `dark` is the same drawing for a dark look.

A response may also carry `events`, the plugin's own audit events
(`[{"name": "drew", "fields": {"nodes": 12}}]`: a lowercase name, and
flat strings, numbers and booleans, at most 20 a fence, none named
as in `pluginabi.ReservedFields`), and `copies`,
texts the drawing offers to copy (shown from a later phase).

[examples/plugins/bars](../../examples/plugins/bars) is a small
plugin to start from: it draws `label value` lines as a bar chart.
mdsh's own test plugin, [plugin/testdata/echo](../../plugin/testdata/echo),
returns every type and misbehaves on cue; it is a fuller example.

## Settings

A plugin can declare settings the user sets once, for every document,
in Settings › Plugins or with `mdsh plugin set NAME KEY=VALUE`: a
choice of palette, how many bars to show. A document can't set one;
for something a fence chooses, read its attributes.

```toml
[[settings]]
name = "sort"                    # lowercase letters, digits, _ and -
kind = "choice"                  # bool, int, string or choice
label = "Order bars"             # what Settings shows; the name if none
help = "how the bars are ordered" # shown under it
choices = ["as written", "largest first", "smallest first"]
default = "as written"           # missing: false, 0 (or min), "" or the first choice

[[settings]]
name = "top"
kind = "int"
label = "Show at most"
min = 0                          # min and max are for an int only
max = 100
default = 0
```

Every render gets every setting the manifest declares, as the user set
it or its default, in `req.Settings`, typed by its kind: a bool as a
JSON boolean, an int as a number, a string or choice as a string. In
Go, read one with `req.SettingBool`, `req.SettingInt` or
`req.SettingString`; a player gets the same in `init.settings`. A
change draws every fence of the plugin again. Up to 32 settings; a
string is at most 1 KiB. A setting is never a permission: what the
plugin may do is what the user allowed, as below.

## What it can't do

- Read or write files: there are none. Reach the network, or read the
  environment or arguments: there are none of those either.
- Tell the time: the clock is fixed. Random numbers are real.
- Take more than 10 seconds or 256 MiB, write more than 8 MiB, or be
  handed a fence over 1 MiB.
- Run JavaScript, write the clipboard or change its block, unless the
  user allows each: see "A player" below.
- See `secret` blocks, other blocks, output or variables.

Exiting with a status other than 0, crashing, running out of time or
memory, or answering with something that isn't JSON or isn't one of
`want` is a fault: the fence shows as code with a one-line note, the
last line of stderr if it exited, and the next fence is drawn as
usual. Since each fence is a fresh instance, nothing carries over.

HTML is cleaned as a document's own is: no scripts, styles, event
handlers, `id`, `class` or `style`. SVG and PNG are shown as images, so
a script in an SVG never runs.

## A player

A plugin can ship a script that runs in mdsh-gui and `--serve`, for a
drawing that moves or answers clicks: `player.js`, and `player.css` if
it wants one, beside `render.wasm`. Ask for it in `plugin.toml`, with
what else the player wants:

```toml
[needs]
javascript = true   # run player.js
clipboard = true    # copy without a button of mdsh's in between
attrs = [{ name = "highlight", kind = "string", help = "the bar marked" }]
```

Each is off until the user allows it, in Settings › Plugins or with
`mdsh plugin allow NAME javascript clipboard attrs`. Until then, and
everywhere without a browser (`--html`, `--pdf`, `mdsh -i`, the
printout), the fence shows what `render.wasm` answers, as before.

The player runs in a frame of its own with an opaque origin, under a
policy that runs only `player.js`, by its hash, and loads nothing: no
network, no fonts or images but `data:` and `blob:`, no access to the
window or its storage. Styles are free: `player.css`, `style=`, or
`<style>` elements a library writes.

Write it in TypeScript if you like:
[pluginabi/player.d.ts](../../pluginabi/player.d.ts) has the types of
every message below. Compile it to `player.js` with your own build
(`tsc`, `esbuild`); mdsh runs only the `player.js` you ship, the one
whose hash it recorded when the plugin was installed, never source it
compiles itself. The `cast` plugin's player is written so: see
[plugins/cast](../../plugins/cast).

It talks to mdsh by `postMessage`, each message an object with
`mdsh: 1`:

| The player sends | mdsh does |
| --- | --- |
| `{type: "ready"}`, first | Answers with `init` |
| `{type: "height", px}` | Sizes the frame, up to 2000px |
| `{type: "copy", text}` | With `clipboard` allowed, copies it; otherwise shows a Copy button beside the frame for the user to press |
| `{type: "set-attrs", attrs: {name: value}}` | With `attrs` allowed, writes those the manifest declares on the player's block, as one edit the user can undo; `""` takes one out |
| `{type: "event", name, fields}` | Logs `plugin.event`, as a render's own events are |
| `{type: "announce", text}` | Says it to a screen reader |

| mdsh sends | Meaning |
| --- | --- |
| `{type: "init", init, look}` | `init` is `{type, data, dark, copies, id, body, attrs}`: what `render.wasm` answered (`data` is text, or base64 for a PNG), and the block's id, body and attributes. `look` is `{dark, font, code, size, colors}`; see below |
| `{type: "look", dark, font, code, size, colors}` | The window's theme or font changed |

Anything else is dropped, and each of copy, set-attrs, event and
announce is limited to 30 a minute. A block's attributes changing
draws it again, so a new frame starts with the new `init`.

Two more asks, `menu {x, y, items}` (a right-click menu, answered
with `menu-pick {id}`) and `focus` (the focus back after a redraw),
are in `player.d.ts` and asked for as `menu = true` and `focus = true`
under `[needs]`. For now only a plugin mdsh comes with is given them,
even when allowed; an installed plugin's are dropped. See design.md,
"Menus and focus".

### Drawing in the window's look

A player should look like the rest of the window, in light and dark
and in any theme. mdsh puts the window's look on the frame's root as
CSS variables before `player.js` hears `init`, and again on each
`look`, so `player.css` can draw with them and needs no script for it:

```css
body { color: var(--mdsh-fg); font: var(--mdsh-size) var(--mdsh-font); }
.value { color: var(--mdsh-muted); font-family: var(--mdsh-font-code); }
.bar:hover { background: var(--mdsh-hover); }
```

| Variable | What it is |
| --- | --- |
| `--mdsh-font`, `--mdsh-font-code`, `--mdsh-size` | The window's text face, its code face, and its text size in px |
| `--mdsh-bg`, `--mdsh-fg`, `--mdsh-muted`, `--mdsh-border` | Background, text, quieter text, lines |
| `--mdsh-code-bg`, `--mdsh-hover`, `--mdsh-selection` | A code block's background, a hovered row, selected text |
| `--mdsh-accent`, `--mdsh-accent-fg`, `--mdsh-link` | The accent (focus, primary buttons), text on it, links |
| `--mdsh-ok`, `--mdsh-bad`, `--mdsh-bad-fg`, `--mdsh-warn-bg`, `--mdsh-warn-border` | Success, failure, text on failure, a warning's background and border |
| `--mdsh-syn-keyword`, `-string`, `-number`, `-comment`, `-variable`, `-function`, `-type`, `-punct`, `-heading`, `-link`, `-meta` | The syntax colours |
| `--mdsh-term-bg`, `--mdsh-term-fg` | A terminal's background and text, where the look sets them (the cast player falls back, as mdsh's own terminals do, to `#d4d4d4` text on `#1e1e1e`) |
| `--mdsh-ansi-0` … `--mdsh-ansi-15` | The terminal's 16 colours |

The root also has `data-scheme="light"` or `"dark"` and the matching
`color-scheme`, for anything the variables don't cover. Leave the
body's background transparent, so the block's own shows through. The
same values come in the message's `look` (`colors` by the names above
without `--mdsh-`), for a player that draws on a canvas.

The `bars` example has a player: hover a bar for its value, click one
to mark it (`highlight=`) and copy it. Its bars are the theme's
terminal colours.

## A control

A plugin can draw fences people fill in rather than read, as a
textbox or a choice: a slider, a set of toggles, a date. mdsh keeps
the value, the fence's body, binds `var=` to it and writes it back;
the plugin's player draws the control and hands back what is typed or
picked. Declare each such language in `plugin.toml`, and ask for
`control`:

```toml
langs = ["slider"]

[needs]
javascript = true
control = true     # fill in values that blocks run with

[[control]]
lang = "slider"
value = "body"     # or "checked": the labels of checked task list items
grow = false       # true: the window sizes it in lines (lines=N or fit) and draws a grip
```

Its player gets `init.control`: the `value`, a checked control's
`options`, `readonly` while a block runs, and `edit`, false until the
user allows `control`, when it should draw read only. Send
`{type: "set-value", value}` when the user changes it (a checked
control may send `{type: "set-checks", checked}` instead, one boolean
for each option, in order, which tells apart options with the same
label); mdsh answers
`value` when it changes from outside, such as a copy of the same
`var=` or Undo. Forward the shortcuts you don't use with `{type:
"key", key, code, mods}`, since keys pressed in the frame never reach
the window. `examples/plugins/slider` is one, and
[controls.md](controls.md) is the design.

A plugin that draws only controls may leave `outputs` empty: it draws
nothing outside the window, where its fences print as code, and it
needs no `render.wasm`. The bundled `plugins/controls`, which draws
`textbox` and `choice`, is one; mdsh draws it in the page rather than
a frame, since it carries it.

## Running blocks

A plugin can **run** a language's blocks rather than draw its fences,
as an interpreter does: what one block sets, the next one reads, and
what a block prints is written into the file as its output.
[plugins/octave](../../plugins/octave) is a whole one, about 300
lines around goctave. Declare
each such language under `[[run]]`, speak `abi = 2`, and ask for
`run`:

```toml
abi = 2
langs = ["tally"]
outputs = []       # it draws nothing on open

[needs]
run = true         # run code blocks

[[run]]
lang = "tally"
out = ["markdown", "text", "image", "file"]   # the out= kinds it takes, the first the default
workspace = true   # every block shares one workspace, so env=, share= and wd= are refused
stream = true      # it writes output while a block runs
```

Its module is `run.wasm`, a WASI command whose `_start` **loops**: it
reads a `RunRequest` a line from stdin and answers each, until stdin
closes. With pluginabi:

```go
rr := abi.NewRunReader(os.Stdin)
w := abi.NewRunWriter(os.Stdout)
for {
	req, err := rr.Next()
	if err != nil || req.Op == abi.OpClose {
		return
	}
	w.Stdout("printed as it runs\n")       // stream = true: any number of these
	w.Done(abi.RunResponse{Stdout: "the block's whole output\n", Status: 0,
		Vars: map[string]string{"n": "5"}})  // the names in req.Vars, as text
}
```

The response is authoritative: its `stdout`, `stderr` and `figures`
replace what streamed. With `out=markdown` the Markdown is written
back as an `out=markdown` shell block's is; link a figure as
`![alt](fig:1)` and mdsh saves it under `<doc>.assets` and points the
link there. The plugin never sees the document's path, and writes no
files.

mdsh starts one process per language per session, on the first
block, and keeps it until the session ends; Stop, the Processes tab's
Kill, a crash or a bad answer end it, and the next block starts a new
workspace. The plugin should stop a block at `req.Timeout`
milliseconds and answer `timed_out`, keeping its workspace; mdsh kills
the process five seconds after it. The sandbox is a render's with a
monotonic clock that moves, a wall clock that doesn't, 1 GiB of
memory and `GOMEMLIMIT=900MiB` its only environment variable. A
block's `env` holds what it may read: the environment `env.share`
lets through, the `MDSH_` names, and each input's `MDSH_VAR_`, with
a `secret` input's value left empty unless the plugin is signed by
mdsh or comes with it.

Nothing runs until the user allows `run`, in Settings › Plugins (Run
code blocks) or with `mdsh plugin allow NAME run`; until then its
blocks fail, saying so, and are never shown as code as if they had
run. Every block run is logged as `plugin.run`, with the names of the
variables read but never their values; a workspace dropped as
`plugin.workspace`. `plugin/testdata/tally` is a small one, and
[octave.md](octave.md) is the design.

## Installing it

```sh
mdsh plugin install ./my-plugin    # or a .zip, a .tar.gz, or an https URL to one
mdsh plugin enable dot
mdsh -n doc.md
```

Installing records the SHA-256 of every file. Changing a file after
that, a rebuilt `render.wasm` say, stops the plugin loading until
`mdsh plugin approve dot`, or install it again.

## Signing

A plugin from mdsh carries `plugin.sig` beside `plugin.toml`: an
Ed25519 signature over its name, its version and each other file's
SHA-256, made with a key mdsh carries in `plugin/keys`. mdsh checks it
at install and at approve. A plugin whose signature checks is given
what a plugin mdsh comes with is; one whose signature doesn't is
refused; one signed by a key mdsh doesn't carry is installed as any
other. Your own plugins needn't be signed, and most won't be: an
unsigned plugin shows nothing about it.

```sh
mdsh plugin sign --new-key ~/mdsh-plugin.key --id 2026-12   # once: a key pair
mdsh plugin sign ./my-plugin --key ~/mdsh-plugin.key       # writes my-plugin/plugin.sig
```

Sign last: changing any file after signing, `README.md` included,
makes the signature not match. See
[signing.md](signing.md) for mdsh's keys and
[octave.md](octave.md#signing) for the design.

## What it looks like

The `bars` example, in `mdsh --html`, `mdsh -i`, `mdsh`'s printout and
`mdsh --pdf`:

![A bars fence drawn as an SVG bar chart with labels in an HTML report](bars-html.png)

![The same fence in mdsh -i, as bars in half blocks](bars-tui.png)

![The same fence in mdsh's printout, as colored block characters with labels](bars-printout.png)

![The same fence in a PDF, as a PNG](bars-pdf.png)
