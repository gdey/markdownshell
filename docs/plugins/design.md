# WASM plugins that render fences

Status: design, Dec 5, 2026, against main after v1.8.0 (#388), with
j's answers to the first round of questions (Dec 5). **Phase 0 is
built** (the `plugin` package, `mdsh plugin`, and drawing in the
printout, `-i`, `--html` and `--pdf`); see "Phase 0 as built" at the
end. [writing.md](writing.md) is the guide for plugin authors. **For the release after v1.8**, in phases; the first phase is
small enough to land alone.

mdsh draws a growing number of fence languages itself: `sh`, `http`
and `octave` run; `d2`, `svg` and `cast` draw as pictures; `textbox`
and `choice` are controls; everything else is highlighted code. Each
new one is a change to the binary, and some bring a large dependency
with them (`d2` brings its layout engine, a JavaScript interpreter for
dagre, and fonts). A plugin lets a fence language be added, or taken
out of the binary, without a release: a WebAssembly module that mdsh
hands a fence to and gets a picture, a piece of HTML or some text
back.

This is the design of record for plugins. It covers the first version,
**render-only** plugins, fully, and sketches where plugins that *run* a
fence, as `octave` does, would fit later, so that nothing in v1 closes
that door.

## What j decided (Dec 5)

| Question | Answer |
| --- | --- |
| Render only, or run too? | **Render only in v1.** Running (the `octave` class) is wanted eventually, not in v1. |
| Runtime | **wazero**: pure Go, no cgo. |
| What a plugin returns | **One content type per render**, chosen from the types the plugin declares it supports. |
| JavaScript | **Allowed, off by default, approved per plugin.** A plugin says whether it needs it; without approval its script is stripped. It must be able to hand mdsh text for the clipboard, so a player like `cast`'s can be a plugin. |
| Writing to the block | A plugin that needs to write attributes on its block declares it. |
| Who turns a plugin on | **The user, in a Settings tab.** A plugin declares the languages it renders. **One plugin per language**: a plugin may render several, no language has two. |
| Permissions | **Per plugin, in Settings**, not per document. |
| Audit | New events, and **plugins can emit events of their own**. |
| What moves out | **`d2`**, later `octave`; and new languages. |
| Render in `mdsh`'s printout? | **On by default**, a setting that can be turned off (open question 2, answered Dec 5). |
| Plugin authors' language | **Go** (`GOOS=wasip1 GOARCH=wasm`) is what the docs and the example plugin use; anything that targets WASI works. |
| Light and dark | **The plugin renders both** in one response; mdsh never renders twice. |
| Windows | `%APPDATA%\mdsh\plugins` through `os.UserConfigDir`, as `trust` does; nothing else is platform specific. |
| A list of plugins | **Later, not v1.** The site keeps a list in a set format, added to by us; a setting lets the user add other sites' lists. |
| Bundle `d2`? | ~~Yes~~ **No, `d2` stays native; Mermaid is bundled instead** (Dec 5, after building it: see "`d2` stays native"). The Mermaid plugin ships inside mdsh and mdsh-gui, enabled by default, replaceable. |
| Where plugins run | **A child process per render** (Dec 5), killed on timeout, listed apart from the shells in the Processes tab. |

## Where fences stand today

A fence is one of five things, decided by its language and attributes
(`doc.Block`, with `run.Runnable`, `doc.Block.IsHTTP`, `IsOctave`,
`IsInput`, `IsInclude`, `IsTape` and `notebook`'s `diagrams`):

| Class | Languages | What mdsh does | Where |
| --- | --- | --- | --- |
| **Runs, output written back** | `sh`, `zsh`, `http`, `octave` | A shell, mdsh's own HTTP client, or an embedded Octave workspace; `out=` picks text, markdown, image, file or recording | `run` |
| **Controls** | `textbox`, `choice` | Drawn as a control; binds a variable | `doc/input.go`, `run` |
| **Drawn on open** | `d2`, `svg`, `cast` | Laid out as a picture, light and dark; `cast` played by the bundled `cast` plugin's player (it was the window's own until phase 3), a still frame in a PDF or a terminal | `notebook/diagrams.go`, `render.castFrame`, `plugins/cast` |
| **Structural** | any, with `include=`; `tape` | Lines from another file; a tty block's recording | `doc/include.go`, `tape` |
| **Code** | the rest | Highlighted with chroma | `web`, `tui`, `report`, `pdf` |

The **drawn on open** class is what a render plugin is. Two facts about
it shape the design:

- **Nothing runs.** `SECURITY.md` counts anything a file can do without
  a block running, opening it in `mdsh -i`, mdsh-gui, `-n`, `--html` or
  `--pdf`, as the strictest kind of bug. A render plugin draws on open,
  so it gets **no capabilities at all**: no files, no network, no
  environment, no clock that moves.
- **`d2` draws only in the notebook today.** `drawD2` is called from
  `notebook/diagrams.go` alone; `report/html.go` and `pdf/pdf.go` embed
  an SVG a block already holds but do not lay out a `d2` fence. Moving
  `d2` into a plugin that every surface calls fixes that for free.

### The six surfaces

A rendered fence is drawn in six places, with different abilities:

| Surface | Can show | Entry point |
| --- | --- | --- |
| mdsh-gui | HTML, SVG, PNG, markdown, and JavaScript (before phase 3 only its own: the cast player) | `notebook` cells, `web` |
| `mdsh --serve` | The same, in a browser; `--serve=stdio` hands the HTML to an editor plugin | `serve` |
| `mdsh --html`, the site | HTML, SVG, PNG, markdown; no JavaScript | `report`, `site` |
| `mdsh --pdf` | SVG, PNG, text | `pdf` |
| `mdsh -i` | Text, ANSI, images as half blocks or kitty/iTerm2/sixel | `tui`, `termimg` |
| `mdsh` | Text, ANSI | `cmd/mdsh`, `render` |

A plugin should not know about any of this. It declares the content
types it can produce; each surface asks for the ones it can show, in
its order of preference, and mdsh falls back to highlighted code when
the plugin has none of them, exactly as a `d2` fence shows its code
when d2 can't draw it.

## Package layout

| Package | Job | Touched |
| --- | --- | --- |
| `plugin` | **New.** The manifest, the plugin directory, the trust store of hashes and grants, the wazero host, the render ABI, limits, the cache, the audit events | New |
| `render` | The CLI's printout | Yes: ask plugins for `text/plain` or `text/x-ansi` |
| `notebook` | `diagrams` becomes the general case: a fence with a renderer is a `diagram` node drawn by it; `d2`, `svg` and `cast` go through the same path | Yes |
| `report`, `pdf`, `site` | Ask plugins for SVG, PNG, HTML or markdown | Yes |
| `tui` | Ask for ANSI, text or an image | Yes |
| `rawhtml` | Cleans a plugin's HTML as it cleans the document's; gains the sandboxed frame for a player | Yes |
| `settings`, `web`, `ui` | Settings › Plugins; the frame and its bridge; copy and set-attrs calls | Yes |
| `trust` | Unchanged; `plugin` keeps its own store the same way | No |
| `audit`, `notebook.EventLog` | New event names; nothing structural | Yes |
| `doc` | `attrspec` learns a plugin's declared attributes | Yes |
| `cmd/mdsh` | `mdsh plugin install`, `list`, `remove`, `info` | Yes |
| `cmd/mdsh-gui` | Only through `ui`; vendors the root as now | No |

`plugin` imports wazero and nothing imports wazero but `plugin`. wazero
is vendored in its own commit before the commit that uses it, per the
project's rule. It is pure Go, so the signed macOS build, the Windows
build and the GUI's vendored copy of the root module are untouched.

## The plugin on disk

A plugin is a directory:

```
~/.config/mdsh/plugins/d2/          (os.UserConfigDir()/mdsh/plugins/<name>)
  plugin.toml                       the manifest
  render.wasm                       the module
  player.js                         optional: the JavaScript, if it needs any
  player.css                        optional
  README.md                         required, shown in Settings and by mdsh plugin readme
```

`mdsh plugin install <path|url>` takes a directory, a `.zip` or a
`.tar.gz` of one, or a URL to either, unpacks it into its own new
directory, reads the manifest, records the SHA-256 of every file, and
prints what it declares. Nothing is enabled by install: the Settings
tab (or `mdsh plugin enable`) does that. A document can never install,
fetch or name a plugin; it only writes a fence with a language.

### The manifest

TOML, since the repo already uses it for the site and vendors
`BurntSushi/toml`:

```toml
name = "d2"
version = "0.7.2"
summary = "Draws d2 diagrams"
homepage = "https://github.com/gdey/mdsh-plugin-d2"
abi = 1

langs = ["d2"]

# What render can return, best first. mdsh picks the first one the
# surface can show.
outputs = ["image/svg+xml", "text/plain"]

# Everything here is off until the user turns it on in Settings.
[needs]
javascript = false
clipboard = false

[[needs.attrs]]     # what attrspec shows and checks; none, by default
name = "frame"
kind = "int"
help = "The frame the player opens on"

[[settings]]        # what the user sets once, for every document; see "Settings"
name = "theme"
kind = "choice"     # bool, int, string or choice
choices = ["neutral", "earth"]
default = "neutral"
```

In Go, in `plugin`:

```go
// Manifest is a plugin's plugin.toml.
type Manifest struct {
	Name     string   `toml:"name"`
	Version  string   `toml:"version"`
	Summary  string   `toml:"summary"`
	Homepage string   `toml:"homepage"`
	ABI      int      `toml:"abi"`
	Langs    []string `toml:"langs"`
	Outputs  []string `toml:"outputs"`
	Needs    Needs    `toml:"needs"`
	Settings []Setting `toml:"settings"`
}

// Needs are the capabilities a plugin asks for. Each is granted by
// the user in Settings, per plugin, never by a document.
type Needs struct {
	JavaScript bool       `toml:"javascript"`
	Clipboard  bool       `toml:"clipboard"`
	Attrs      []AttrSpec `toml:"attrs"`
}
```

`name` is `[a-z][a-z0-9-]*`, unique among installed plugins, and is the
directory's name. `abi` is the render protocol version below; a plugin
with an `abi` mdsh does not speak is listed in Settings as "needs a
newer mdsh" and never loaded.

### The trust store

`~/.config/mdsh/plugins.json`, kept as `trust` keeps `sources.json`:
read on each lookup so that an answer in one front end holds in the
others, one entry per plugin:

```go
type Grant struct {
	Name    string            `json:"name"`
	Hashes  map[string]string `json:"hashes"`  // file -> sha256, as installed
	Enabled bool              `json:"enabled"`
	Langs   []string          `json:"langs"`   // the subset it renders here
	Allow   []string          `json:"allow"`   // "javascript", "clipboard", "attrs"
	At      time.Time         `json:"at"`
	// The user's settings, as text; one not here is its default.
	Settings map[string]string `json:"settings,omitempty"`
}
```

A plugin whose files no longer match `Hashes` is **not loaded**: Settings
shows "changed on disk" with a Re-approve button, which re-records the
hashes and clears `Allow`. So an update, however it got there, has to be
seen and approved before it draws anything or runs any script again.
This is the same shape as `trust`'s answer being asked again when a
document's `env.source` list changes.

## Rendering

### The module

**Target: WASI preview 1, command mode.** The module exports `_start`;
mdsh instantiates it once per render, in a child process of its own
(below), writes one JSON request to its stdin, reads one JSON response from its stdout and keeps its stderr as
the note shown under the code when something goes wrong. Each render
is a fresh instance with fresh memory, so nothing leaks between fences
or documents and there is no state to reason about.

Why not reactor mode (`//go:wasmexport`, `-buildmode=c-shared`, Go
1.24 and later) or the component model: a persistent instance saves
the instantiation, which with wazero's compilation cache is a few
milliseconds, and it is exactly what a *run* plugin with a workspace
(`octave`) will want. v1 keeps the simpler shape and the ABI is
versioned so v2 can add an exported `render` next to `_start`. The
component model needs tooling no Go plugin author has today.

Plugins are written in anything that targets `wasm32-wasi`. Go with
`GOOS=wasip1 GOARCH=wasm` is the expected path and is what the bundled
Mermaid plugin uses; TinyGo and Rust work the same. The Go blog's
[WASI support in Go](https://go.dev/blog/wasi) and
[Extensible Wasm applications with Go](https://go.dev/blog/wasmexport)
cover both modes.

### The request and the response

Request, one JSON object on stdin (`"v": 1` is the `abi`):

```go
// Request is what a plugin reads on stdin.
type Request struct {
	V     int               `json:"v"`
	Lang  string            `json:"lang"`
	ID    string            `json:"id"`    // the block's id
	Name  string            `json:"name"`  // doc.Document.Label: the id, or "line N"
	Body  string            `json:"body"`
	Attrs map[string]string `json:"attrs"` // as written, less id
	// Want are the types the surface can show, best first, filtered
	// to the manifest's Outputs. The plugin returns one of them.
	Want []string `json:"want"`
	Look Look     `json:"look"`
	// Settings are the user's, every one the manifest declares,
	// typed by kind; see "Settings".
	Settings map[string]any `json:"settings,omitempty"`
}

// Look is what the surface draws with, so a picture can match it.
type Look struct {
	Width int    `json:"width"`  // pixels or columns, 0 if unknown
	Font  string `json:"font,omitempty"`
}
```

Response, one JSON object on stdout:

```go
// Response is what a plugin writes on stdout.
type Response struct {
	Type string `json:"type"` // one of Request.Want
	// Data is the rendering: the text for text types, base64 for
	// image/png and anything binary.
	Data string `json:"data"`
	// Dark is the same rendering for the dark look, so one render
	// serves both, as d2's does today. A plugin whose Type is a
	// picture or HTML always returns it; mdsh never renders a fence
	// twice for the two looks. Text types leave it empty.
	Dark string `json:"dark,omitempty"`
	// Note is shown under the code: a warning, or why Data is poor.
	Note string `json:"note,omitempty"`
	// Events are the plugin's own audit events; see "Audit and events".
	Events []Event `json:"events,omitempty"`
	// Copies are texts the rendering offers to copy, drawn as copy
	// buttons by the host, as copyable does for output.
	Copies []string `json:"copies,omitempty"`
}
```

An exit status other than 0, a trap, a timeout, an unreadable response
or a `Type` not in `Want` is a **fault**: the fence shows as highlighted
code with a one-line note (`d2: timed out after 10s`), the fault is an
audit event, and the plugin keeps being used for the next fence. The
app never goes down with a plugin.

Blocks marked `secret` are never handed to a plugin: they draw as
masked code, as now.

### What each surface asks for, and what it does with the answer

| Surface | `Want`, in order | mdsh then |
| --- | --- | --- |
| mdsh-gui, `--serve`, `--html`, site | `text/html`, `image/svg+xml`, `image/png`, `text/markdown`, `text/plain` | HTML through `rawhtml`'s allowlist, every time, no exceptions; SVG and PNG as `<img>` data URIs so a script in an SVG never runs and it loads nothing (as `diagrams` does); markdown through goldmark with the document's extensions |
| `--pdf` | `image/png`, `text/plain` | As an image or text in the page (the PDF writer can't draw SVG) |
| `mdsh -i` | `image/png`, `text/x-ansi`, `text/plain` | PNG through `termimg` (half blocks or the terminal's protocol); ANSI as it is, with `termsafe`'s filtering |
| `mdsh` | `text/x-ansi`, `text/plain` | Printed in place of the code. On by default; `--render-plugins=false` turns it off for one run, and Settings › Plugins › "Render in printouts" (kept in `plugins.json`, which the CLI reads) turns it off for good, for a printout that is piped or saved |

`text/html` is only in `Want` when the surface sanitizes it. A plugin
that wants to show a player returns HTML with no script of its own;
the script is `player.js`, handled below.

Results are cached by `(plugin hashes, lang, body, attrs, want, look)`
as `d2Cache` is today, so a redraw costs nothing; the cache is per
process and bounded.

### Limits

Rendering runs on open, on every fence a document holds, with input
the document controls. So:

| Limit | Default | On the way over |
| --- | --- | --- |
| Time per render | 10s (as `d2Timeout`) | The child process is killed; a fault |
| Memory per instance | 256 MiB (`wazero` `WithMemoryLimitPages`) | A trap; a fault |
| Request body | 1 MiB of fence | Not rendered; a note |
| Response | 8 MiB | Truncated and a fault (as the cast cap does) |
| Renders in flight | One per plugin at a time, like `d2Mu` | Queued |
| Stderr | 64 KiB kept | The rest dropped |

What the module can reach: stdin, stdout, stderr, and `args` and
`environ` that are empty. **No filesystem** (no preopens), **no
network**, **no real clock** (`clock_time_get` returns a fixed time,
monotonic time counts render time only), **random** from the host, since
nothing a renderer needs is denied by a stuck clock and a plugin that
could tell the time could be made to leak it through a picture. These
are wazero's defaults with `WASI` mounted on an empty filesystem; the
work is in what is *not* added.

Compiled modules are cached in `os.UserCacheDir()/mdsh/wazero`, keyed
by wazero on the module's hash, so the second open of any document is
fast.

### A child process per render

Each render runs in a child process: mdsh starts its own executable
with only `MDSH_PLUGIN_CHILD=1` in its environment (plus `SystemRoot`,
`TEMP` and `TMP` on Windows), and the `plugin` package's `init` takes
the process over before `main` runs. The parent writes a JSON line
(cache directory, limits), the module's bytes and the request to the
child's stdin; the child compiles from the shared cache, runs the
module once and writes one JSON result (stdout, stderr, exit code,
whether the output went over) to its stdout. The parent caps what it
reads and kills the child when the time limit passes. The limit counts
from a line the child writes once the module is compiled and about to
run, to the answer, so the child's start-up (an exec that macOS may
check first, the compile cache) and its exit (a race-detector build
sleeps a second there) aren't the plugin's time; a child gets a minute
to get ready, and another to exit.

Why (j, Dec 5): the time limit used to be wazero's
`WithCloseOnContextDone`, which makes the compiled code check for
cancellation in every loop and call. Measured on the `d2` plugin
(below) it made a render about 3.3 times slower (19s against 5.5 to
6s for the same 30-edge graph). Killing a process costs nothing until
it is needed, so every plugin gets that speed back. It also means a
plugin that wedges the runtime, or a wazero bug, takes down a child
and not the editor. The child's start-up and cache read cost a few
milliseconds per render, which the result cache hides on redraw.

Plugin processes are listed in the Processes tab under their own
"plugins" heading (pid, plugin, language, block, seconds), apart from
the shells, each with a Kill button; a killed render is a `killed`
fault. Each open file's host only sees and kills its own. Bug reports
list them too.

## JavaScript

Some renderings need to move: `cast`'s player plays a recording, scrubs
and steps frames, and lets text on its screen be selected. j wants
that possible for a plugin. The cast player today imports the Wails
runtime, writes the clipboard and calls `App.SetCastFrame`; a plugin's
script gets none of that directly.

**A plugin's script runs in a sandboxed frame.** When the plugin has
`needs.javascript` and the user allowed it, the GUI and `--serve` draw
the fence as:

```html
<iframe class="plugin-player" sandbox="allow-scripts"
        src="/plugin-player/cast/<hash>" data-plugin="cast"
        data-init="…base64 JSON…"></iframe>
```

`sandbox="allow-scripts"` without `allow-same-origin` gives the frame
an opaque origin: it cannot read the window's DOM, cookies or storage,
cannot reach `/wails/runtime.js` or the app's bindings, and cannot
navigate the window. The app serves the frame's page
(`ui.App.servePlayer`) only for a plugin that is on, asks for
JavaScript and was allowed it, at the hash of its player as it is now,
with `player.js` and `player.css` inline and a policy, as a header and
a meta tag: `default-src 'none'; script-src 'sha256-…' 'sha256-…';
style-src 'unsafe-inline'; img-src data: blob:; media-src data: blob:;
font-src data:; base-uri 'none'; form-action 'none'; sandbox
allow-scripts`. So the frame loads nothing from anywhere and runs only
mdsh's look script and the `player.js` whose hash the store recorded.
Styles were pinned by hash at first; the cast player showed that a
library such as xterm.js writes `<style>` elements as it draws, so
styles are inline-allowed, as in the window. With nothing to load and
no way out but the bridge, a style can only change how the frame
looks. It is a URL rather than `srcdoc` because a
`srcdoc` frame inherits the window's policy, which allows no inline
script but the window's own; the window's `frame-src 'self'` lets the
URL in.

`player.js` gets the rendering by `postMessage`, never from the page:
it sends `ready` and the window answers with `init {init, look}`, where
`init` is `{type, data, dark, copies, id, body, attrs}`, so a player
whose script runs before the frame's load event still gets it.
The bridge is small and is the whole of what a script can do:

| From the host | Meaning |
| --- | --- |
| `init {init, look}` | The render response and the block (`init`), and the look; for `cast`, the recording is the block's body |
| `look {dark, font, code, size, colors}` | The look changed |

| From the player | Meaning | Host does |
| --- | --- | --- |
| `ready` | The script has run | Posts `init` |
| `height {px}` | The frame's content height | Sizes the frame; capped |
| `copy {text}` or `copy {gif: base64}` | Put this on the clipboard | With `clipboard` allowed: `ui.Host` copies it, as the cast player's buttons do. Without it: the host draws a copy button beside the frame offering the text, as `copyable` does for output, so **mdsh never writes the clipboard on a plugin's say-so alone** |
| `set-attrs {frame: "12"}` | Write these attributes on my block | With `attrs` allowed and each name in the manifest's `attrs.spec`: one undoable edit through the same path as `SetCastFrame`, with its `write` event. Otherwise refused and an event says so |
| `event {name, fields}` | An audit event of my own | See "Audit and events" |
| `announce {text}` | Say this to a screen reader | `dom.announce`, rate limited |

Nothing else is honored; unknown messages are dropped and counted. The
player cannot run blocks, open files, read other cards, or know which
document it is in beyond its own block's id and attributes.

A plugin with `needs.javascript` whose user did **not** allow it draws
its non-script output instead (a still frame, for `cast`), with a
"Needs JavaScript: allow it in Settings › Plugins" note the first time.
Surfaces without a browser (`--html`, `--pdf`, the TUI, the CLI) never
see `player.js`; they take the plugin's next output type.

**The clipboard, then, is two capabilities apart from the script.**
`javascript` lets the player run; `clipboard` lets it write the
clipboard without a button in between. j's requirement, that the script
can hand mdsh something for the clipboard, is met at either level; the
difference is whether a click inside the frame or a button outside it
does the copying.

## One plugin per language

Settings › Plugins lists installed plugins with their declared
languages. Each language in the list is a checkbox; checking it for
one plugin unchecks it for any other and says so ("`d2` was rendered
by `d2-legacy`"). The store keeps `Grant.Langs` per plugin; `plugin`
exposes one lookup:

```go
// For returns the enabled plugin that renders lang, or nil.
func (s *Store) For(lang string) *Plugin
```

Built-in renderers are in the same table as plugins once they move
out, so `d2` reads "d2 plugin 0.7.2" and not a special case. Until a
built-in moves, a plugin that declares its language wins over the
built-in when enabled for it, and the Settings row says which one is
drawing.

A document cannot ask for a plugin. A fence whose language no enabled
plugin renders is highlighted code, as today. There is no front matter
key for plugins, on purpose: the file says what to run, never what to
load.

## Security model

`SECURITY.md`'s line is that a document may do nothing beyond running
its blocks. Plugins add two parties, the plugin author and the document
that drives the plugin, and a third surface, the script.

**The document drives the plugin with arbitrary input.** Every fence is
untrusted input to the module. The module runs in wazero with no WASI
filesystem, network, environment or moving clock, under memory, time
and output limits, one at a time. A plugin that is itself fine can
still be driven into a hang or a crash by a crafted fence; that is a
fault, shown and logged, and the document's other fences keep
rendering. The module cannot reach the control socket, the session's
shells, other documents, or the machine.

**The plugin author may be malicious.** What such a plugin can do is
bounded by the ABI: produce a rendering. Its HTML goes through
`rawhtml`'s allowlist (no scripts, no handlers, no `id`, `class` or
`style`, no `javascript:` or `file:` links, images only from data URIs
and `http(s)`), SVG and PNG are drawn as images, markdown is the
document's own markdown. A malicious rendering is a wrong or ugly
picture. Its script is caged in a frame with an opaque origin and a
no-network CSP; the frame's whole reach is the bridge table above, and
the two things in it that touch the world, the clipboard and the
block's attributes, are separate grants with safe defaults (a copy
button; refusal). The plugin sees one fence per render and cannot
correlate them, since each render is a fresh instance with a stuck
clock.

**Install is the user's act, per plugin, hash pinned.** Only
`mdsh plugin install` or the Settings tab installs; the file comes from
where the user pointed. Enabling, choosing languages and each grant are
separate clicks in Settings, written to the store, and each is an
audit event. A plugin whose files change is not loaded until
re-approved, and re-approval clears its grants. The plugin directory
and store are 0700 and 0600; another user on the machine cannot add a
plugin, and a process running as the user can, as it can edit any
setting (the same stance as `docs/mcp/design.md` takes).

**Secrets.** `secret` blocks are never passed to a plugin. A render
plugin sees fence bodies, which the document shows anyway, and nothing
of the session: no environment, no `ctl` variables, no output of other
blocks.

**What this does not protect against.** A wazero bug that escapes the
sandbox, or a browser bug that escapes the frame; both are the same
class of risk as the browser the GUI runs in, and the answer is to keep
them updated. A plugin that renders a picture designed to mislead the
reader (a fake "all tests passed"); mdsh cannot tell, and neither could
it for a `sh` block that prints one.

The release that ships phase 2 gets a security review entry in
`docs/security`, as every surface change does.

## Audit and events

Plugins write to the same log as everything else: `run.Options.Audit`
in the CLI and `notebook.EventLog` in the GUI, so they show in the
Events tab, in `mdsh --audit`'s JSON Lines and over `mdsh_audit` once
that lands. New events:

| Event | Fields | When |
| --- | --- | --- |
| `plugin.install`, `plugin.remove` | `plugin`, `version`, `hashes` | `mdsh plugin install`/`remove`, or Settings |
| `plugin.grant`, `plugin.revoke` | `plugin`, `what` (`enabled`, `lang:d2`, `javascript`, `clipboard`, `attrs`), `by` (`settings`, `changed`) | Settings; `by: changed` when a hash mismatch cleared grants |
| `plugin.setting` | `plugin`, `setting`, `value` (none when put back to its default), `by` | Settings or `mdsh plugin set`/`reset` |
| `plugin.load` | `plugin`, `version`, `hashes`, `langs`, `ms` | First use in a session |
| `plugin.render` | `plugin`, `block`, `lang`, `type`, `ms`, `bytes` | A render that was **not** served from the cache. Cache hits are not logged, so a redraw does not flood the Events tab; the first draw of each fence is |
| `plugin.fault` | `plugin`, `block`, `reason` (`trap`, `timeout`, `memory`, `output`, `exit`, `bad-response`), `note` | Any failure |
| `plugin.refused` | `plugin`, `block`, `what` (`clipboard`, `set-attrs`, `message`) | A script asked for something not granted |
| `plugin.event` | `plugin`, `block`, `name`, plus the plugin's fields | The plugin's own events |

**A plugin's own events** come two ways: `Response.Events` from a
render, and the `event` message from a player. Each is written as
`plugin.event` with `name` set to `<plugin>.<name>`, fields limited to
a flat object of strings and numbers under 4 KiB, at most 20 events
per render and 10 per second per player; past that they are dropped
and one `plugin.refused` with `what: event-rate` says so. The plugin's
events are the plugin's claims: the Events tab shows them with the
plugin's name, and they never carry `actor` or `by`, which stay the
session's.

`plugin.render` is the one that could be loud: a document with a
hundred `d2` fences logs a hundred renders on first open. That is what
the log is for (which plugin drew what, how long it took), and the
cache keeps it to once per fence per process.

## `d2` stays native

The plan was for `d2` to be the first real plugin and the proof that a
built-in can leave. We built it (Dec 5) and it can't leave at an
acceptable speed, so j decided `d2` stays native and Mermaid is the
first bundled plugin instead. What we found:

- **It builds, after a patch.** d2 v0.7.2 runs its dagre layout in
  JavaScript through goja. `lib/jsrunner/goja.go` carries
  `//go:build !js && !wasm` and `js.go` carries `js && wasm`, so a
  `GOOS=wasip1 GOARCH=wasm` build has neither engine and fails. Changing
  the first to `!js || !wasm` builds it; that would need to go upstream.
- **It is big.** The wasm is about 42 MB. wazero's first compile takes
  18 to 22 seconds and leaves about 128 MB in the compile cache; later
  opens read the cache.
- **It is slow.** A 5-node graph took 5.5s under mdsh. A 30-edge graph
  took 19s with `WithCloseOnContextDone`, 5.5 to 6s without it, and
  0.4s with the native build. Most of the time is goja interpreting
  dagre inside wasm, an interpreter inside a sandbox.
- **Tuning doesn't close the gap.** `GOGC` settings bought about 10%;
  turning the collector off runs out of memory; `GOWASM` features made
  no measurable difference.

So `d2` keeps its native renderer and the root module keeps `d2`,
`goja` and `goquery`. Two things could reopen this: d2 gaining a pure
Go layout (the `autog` engine is one, not yet the default and not yet
as good as dagre) or upstream taking the build-tag fix along with a
much faster JS path. The finding that came out of it, that
`WithCloseOnContextDone` cost a factor of three, is why plugins now run
in a child process.

**Mermaid is bundled instead** (j, Dec 5). Its source lives in this
repo under `plugins/mermaid`, built from
[go-mermaid](https://github.com/zkrebbekx/go-mermaid) (pure Go, MIT). It declares
`outputs = ["image/svg+xml", "text/plain"]`, returns light and dark
SVGs in one response, and `text/plain` is the source for the TUI and
CLI. The wasm is embedded in `mdsh` and mdsh-gui and installed into the
plugin directory on first run, enabled for `mermaid`, so a `mermaid`
fence draws without a step. A bundled plugin is still a plugin: it
sits in the same table, with the same limits and the same hash-pinned
entry in the store, and the user can turn it off or replace it with a
newer one. An mdsh upgrade that carries a newer bundled plugin
re-records its hashes itself, since the user approved the upgrade; one
the user installed over it is left alone. CI rebuilds the wasm and
checks it matches the committed file.

`cast` is the second: its player is the acceptance test for the
JavaScript frame (`xterm.js` inside `player.js`, `set-attrs` for
`frame=`, `copy` for text and the GIF, `text/plain` as the still frame
for the PDF and the terminal). It stays built in until phase 3 proves
the frame can do everything the current player does.

`octave` is **not** a render plugin and does not move in v1. A run
plugin needs: a persistent instance per document (reactor mode), the
block's `out=` kinds written back through `run`, Stop, a place in the
`depends=` chain, `block.start`/`block.end` events, and real
capabilities (files under the document's folder, named hosts, named
variables) with per-plugin grants in the same Settings tab. Everything
in this doc is laid so that adds a second class next to the first:
`abi = 2`, a `[run]` table in the manifest, and `Needs` growing
`Files`, `Hosts` and `Env`. Its design is [octave.md](octave.md).

## What else could move out

An inventory (Dec 6) of the languages mdsh still handles itself,
simplest to move first, with what each would need from the plugin
ABI. `d2` (above), `sh`, `zsh` and `http` stay native and are left
out: they are the shell and its client, and a picture in their place
would hide what runs. `cast` has already moved (see "cast as a
plugin"); what's left of it is the still frame Go draws when no
player may run, which stays.

| Language | Where it lives now | Fits the ABI as it is? | What moving it needs | Verdict |
|---|---|---|---|---|
| `svg` | `notebook/diagrams.go`, about 40 lines: the body as an `<img>`, sized by `svgWidth` | Yes: a render plugin answering `image/svg+xml` with its body, `text/plain` for the terminal | Nothing new. A bundled module of a megabyte or two in place of 40 lines; a PNG for `--pdf` would need a rasterizer in wasm | **First, and the only easy one.** It would also draw in `--html` and the site, which show the source today |
| `output` | Written by `run` and `render` (`for=`, `stream=`, `exit=`, `history`, spill files, `nosave`); shown by `report`, `pdf` and the window | No. It isn't drawn from its body: its meaning is the block it belongs to | Only how it looks could move, as a "drawer" for one `out=` kind, never the fence itself | **Stays.** Revisit as a hook for new `out=` kinds once run plugins exist |
| `textbox`, `choice` | `doc/input.go` and `doc/attrspec.go` (parsing, values, write-back), `run` (binding `var=`), `notebook/interact.go`, the window (`web/src/textbox.ts`, since gone, `heads.ts`, `editor.ts`, `deps.ts`), `lsp`; touched in some 30 files | No. A control binds a variable that blocks run with, writes its value back to the file (or not, with `nosave`/`secret`), takes part in `depends=` and the outline, and is checked and completed by the LSP | A third class, **controls**: the player reports a value, mdsh validates and binds it. A secret reaches only a bundled plugin | **Moved.** [controls.md](controls.md): mdsh keeps the value, a control plugin draws it, and the two are drawn by the bundled `controls` plugin, in the page |
| `tape` | `tape/tape.go` (VHS subset), `doc/doc.go` (`for=`, checks), `run` types it into a tty block | No. It isn't drawn; `run` reads it as keystrokes | A run-side hook ("input source for a tty block"), not a render | **Stays.** It is part of running a block, like `include=` |
| `octave` | `run/octave.go`, `doc/octave.go`, an embedded interpreter | No: it runs | The run class laid out under "`d2` stays native": `abi = 2`, a `[run]` table, reactor mode, `out=` written back, Stop, `depends=`, and grants for files, hosts and variables | **The first run plugin**, as planned. The largest step: a design doc of its own before any code |

So only `svg` moves under the ABI we have. The rest are not drawings,
and each needs a new class of plugin (controls, run-side input, run).
Controls come first (j, Dec 6), then octave. If moving `svg` isn't worth a
bundled module on its own, drawing `svg` fences in `report` natively
gets the `--html` half without it.

## Phases

**Phase 0: the `plugin` package and the CLI.** The manifest, the
directory, the store, the wazero host with the limits, the render ABI,
the cache, the audit events; `mdsh plugin install|list|remove|info|
enable|disable`; `--html` and `--pdf` ask plugins for pictures,
`mdsh -i` for ANSI and PNG, `mdsh` for ANSI, with `--render-plugins=false` to turn it off. A test
plugin in `testdata`, built from Go, exercises faults, limits and each
output type. wazero vendored in its own commit first. Ships on its
own: nothing changes for anyone with no plugins installed.

**Phase 1: the GUI and `--serve`.** `notebook`'s `diagrams` becomes
the renderer path; Settings › Plugins (install, enable, languages,
grants, re-approve), with screenshots in the PR and the changelog; the
Events tab shows the new events; `--serve` draws the same HTML.

**Phase 2: child processes and Mermaid.** Renders move to a child
process killed on timeout, and plugin processes show in the Processes
tab; `d2` stays native (findings above); a Mermaid plugin in
`plugins/mermaid`, bundled and enabled for `mermaid`; a security review
entry.

**Phase 3: JavaScript.** The frame, its CSP, the bridge, `clipboard`
and `attrs` grants, `attrspec` for declared attributes; `cast` rebuilt
as a plugin and swapped in once it matches the built-in player.

**Later:** run plugins, with `octave` as the first: see
[octave.md](octave.md).

## Later: a list of plugins

Not in v1 (j, Dec 5). Install takes a path or a URL. Once there are
plugins to list, the site serves one at a fixed URL, in a set format:
a JSON file of entries with `name`, `version`, `summary`, `langs`,
`needs`, `url` and the archive's SHA-256, maintained in this repo and
added to by us. Settings › Plugins gains a Browse list fed from it,
and a setting for other sites' lists, each a URL to a file in the same
format, so a team can keep its own. Install from a list is the same
install as from a URL: the archive's hash is checked against the
list's, and everything after that (enable, languages, grants) is the
user's, as above. The list is a doc and a JSON file, not code, until
the Browse list is built.

## Phase 0 as built

Where the build differs from, or settles, what is above:

- `--pdf` asks for `image/png` and `text/plain` only: fpdf can't draw
  SVG.
- A plugin may not declare a language mdsh runs or reads itself (`sh`,
  `zsh`, `http`, `octave`, `textbox`, `choice`, `tape`, `output`), and
  includes are never handed to one, besides `secret` blocks: a picture
  in place of code that runs would hide what runs.
- `mdsh plugin approve NAME` is the CLI's Re-approve, until Settings
  has one. `mdsh plugin --audit FILE` appends the install, grant,
  revoke and remove events, since those happen outside any run.
- The printout asks for `text/x-ansi` only when it is styled; piped or
  `--color=never`, it asks for `text/plain`. ANSI keeps only its color
  escapes, as saved output does.
- `mdsh -i` draws in the background and shows the code until the
  drawing is ready; with `NO_COLOR` it doesn't ask for PNG.
- A fault is cached like a drawing, so a fence that times out costs 10
  seconds once per process, not once per redraw.
- The clocks are wazero's fakes: wall time is fixed (in 2022, wazero's
  choice) and monotonic time advances only as the module reads it.
- A store that doesn't parse is an error, not started over as
  `trust`'s is: starting over would lose which plugins were approved.
- The render cache holds 512 entries per process.

## Phase 1 as built

- The notebook draws a fence in the background, as `mdsh -i` does: a
  layout waits 750ms for it, then shows the code with "Drawing with
  NAME…" and lays out again, by a `drawn` event, when the plugin
  answers. Drawings are kept per plugin, version, language, info
  string and body, so typing elsewhere doesn't draw them again.
- The notebook asks for SVG, PNG, HTML, markdown, ANSI and text. HTML
  goes through `rawhtml.Clean`, as the document's own does; markdown
  is laid out with no images and no fences drawn by plugins. Light and
  dark answers are both kept, and the window shows the one that
  matches.
- `plugin.Host.WithLog` shares one host's compiled modules among every
  open file while each logs to its own Events.
- `plugin.Manager` and `plugin.List` are what `mdsh plugin` and
  Settings › Plugins both use, so the two install, grant, approve and
  log alike; Settings' events have `by: settings` and go to every open
  file's Events, since a change there changes what each draws.
- Settings › Plugins has no grants to show yet: no need is granted in
  this version, so a plugin's declared needs are listed as asked for,
  and Approve as It Is Now is the re-approve.
- `--serve` draws through the same notebook, so it needs nothing of its
  own. Its page has no Console, so the Events tab is the desktop app's.

![The same notebook in dark, with the plugin's dark drawing](phase1-dark.png)

## pluginabi

The protocol's types and constants live in
[pluginabi](../../pluginabi), a module of its own with no
dependencies, so a plugin imports them without mdsh's dependency list;
`plugin` aliases its types and takes its limits from it. Only what a
plugin needs is there: the request, response, look and event; the
output types; `plugin.toml` and `render.wasm`; the limits and the
event name pattern; and the reserved event fields, which a test in
`plugin` checks against `audit`'s. The audit event names mdsh logs
(`plugin.load` and on) stay in `plugin`: a plugin never logs them.
`mdsh` requires it by version, not a `replace`, so `go install
github.com/gdey/markdownshell/cmd/mdsh@latest` still works; a change
to it lands in its own commit first and is then required by that
commit's pseudo-version, or by a `pluginabi/vX.Y.Z` tag.

## Phase 2 as built: Mermaid

- The plugin is [plugins/mermaid](../../plugins/mermaid), a module of
  its own built on go-mermaid. It answers SVG (light and dark, on a
  transparent background), PNG (at twice size, light and dark, for
  `--pdf` and `mdsh -i`), or the fence's source, highlighted with the
  terminal's 16 colors for `text/x-ansi` or plain, checked, so a diagram
  that doesn't parse is a fault everywhere, not only where it's drawn.
- [plugin/bundled](../../plugin/bundled) embeds it: `plugin.toml`,
  `render.wasm.gz` (about 2.7 MB; 9 MB unpacked, most of it
  go-mermaid's PNG path and fonts) and `LICENSES`, written by `go
  generate` there. The build pins the Go release in the plugin's
  `go.mod` and strips paths and build IDs; CI regenerates and diffs it.
- `plugin.InstallBundled` puts it in place. The store keeps, per
  bundled plugin, the build last looked at and the hashes mdsh
  installed: the same build does nothing; a new one replaces the files
  only when the grant's hashes are still mdsh's, keeping on, languages
  and grants; a removed one stays removed. The first install turns it
  on only for languages no other plugin draws. Its events say `by:
  bundled`.
- `mdsh` and mdsh-gui turn `plugin.AutoBundle` on in `main`, so the
  first `plugin.Default` (and `mdsh plugin`) installs it; the tests,
  which never go through `main`, leave the user's config alone.

## Phase 3 as built: the player

- `plugin.Player` reads and checks `player.js` and `player.css`
  against the store's hashes, and gives the frame's page, its policy
  and its path, `/plugin-player/<name>/<hash>`; `ui.App.servePlayer`
  serves it, for `mdsh-gui` and `--serve` alike, 404 for anything
  else. The notebook draws the frame in place of the picture when
  there is a player to run, and a note ("can play this when you allow
  its JavaScript") when the plugin asks and wasn't allowed.
- The three needs are `Grant.Allow`, set by `Manager.Allow` from
  Settings › Plugins (a checkbox each) or `mdsh plugin allow|deny`,
  each a `plugin.grant` or `plugin.revoke` with `what` the need.
  Approving changed files clears them, as before.
- `web/src/player.ts` is the window's side of the bridge. It finds a
  message's frame by its window, takes only `mdsh: 1` messages from
  an opaque origin, and limits copy, set-attrs, event and announce to
  30 a minute each. A copy offered without `clipboard` is a Copy
  button beside the frame, kept for 30 seconds across the frame being
  drawn again. `set-attrs` goes through the window's `edit`, so it is
  marked unsaved and undone like any edit; Go checks each name against
  the manifest and the grant again, and logs `plugin.refused` for one
  it may not write.
- An attribute written draws the block again, so the frame restarts
  with the new `init`; there is no `attrs` message.
- The look is the theme, not only light or dark: the window sends its
  fonts and its colours (the base ones, the syntax colours and the 16
  terminal colours, read from its own CSS variables), and a script of
  mdsh's, which runs in the frame before `player.js` and is allowed by
  its own hash, sets them on the frame's root as `--mdsh-*` variables.
  So a player matches any theme from `player.css` alone, and the
  variables are the supported set; writing.md lists them. A player is
  told, not trusted, to use them: nothing stops it drawing its own
  colours, but the example and the guide don't.
- The `bars` example has a player, the test of all of it.
- A README is required, decided after the player: install refuses a
  plugin without a non-empty `README.md`, which is hashed like the
  other files and carried by the bundled plugins. `mdsh plugin readme`
  prints it as text. Settings › Plugins draws it (j, Dec 5): GitHub
  markdown, its HTML cleaned by `rawhtml` as a document's, fences as
  plain code (no plugin draws them). An image shows only if it names a
  file of the plugin's own, inside its folder, approved with the rest,
  a picture by its extension, at most 2 MiB (8 MiB in all); it is
  inlined as a `data:` URL, so the README loads nothing. Any other
  image shows as its alt text. A link isn't followed: clicking one
  shows the full address under the README with Open in Browser and
  Cancel, and only an `http(s)` address opens. A plugin installed before this keeps
  loading, with no README to show.

## cast as a plugin

j chose (Dec 5) to replace the built-in player outright rather than
keep both: the `cast` plugin is bundled and plays every recording, a
cast fence, a tty block's output and a linked `.cast` file, and the
window's own player is gone.

- **Bundled, with its needs allowed.** A bundled plugin's needs come
  allowed on its first install (each a `plugin.grant` by `bundled`);
  an installed one's never do. The user can take any back in Settings
  or with `mdsh plugin deny`. Turned off, or without JavaScript, a
  recording is a still frame: `frame=N` or the last, drawn by
  `render.wasm` for a fence and by `App.CastStill` (termrec, in Go)
  for a tty block's output or a link.
- **`render.wasm`** draws stills with mdsh's own `termrec`, so a
  frame is the same screen in the player, a PDF and the printout. Its
  terminal emulator, vt10x, builds only for named systems; the plugin
  carries a copy with `wasip1` added to two build lines
  (`plugins/cast/vt10x`, replaced in its `go.mod`).
- **The player** is `plugins/cast/player.ts`, TypeScript against
  `pluginabi/player.d.ts`, built with the window's frame finding
  (`web/src/castframes.ts`, split out of the old player) and xterm.js
  into one `player.js` by `go generate` in `cmd/mdsh-gui`, and
  `player.css` from xterm's stylesheet and its own. CI checks both are
  generated from the tree, as it does the window's bundle.
- **Recordings outside a fence.** Go still links a tty block's output
  and a `.cast` link as an image; the window (`web/src/cast.ts`) swaps
  it for a frame of the plugin's player that it makes itself
  (`playerFrame`), with `init.body` the recording, and hooks that take
  `set-attrs frame` to `SetCastFrame` on the tty block or fence, as
  before. `App.CastPlayer` says which player, if any, recordings play
  in: that of the plugin drawing `cast`.
- **Asks only a bundled player gets.** Two things the old player did
  aren't in the bridge: copying the recording as an animated GIF
  (`copy-gif`, which the window does with `App.CopyCastGIF`, since
  only Go writes an image to the clipboard), and, on a tty block's
  output, swapping the recording in the file for a frame's text or a
  GIF (`replace {as, frame}`, `App.ReplaceCast`). The window takes
  them only from a frame marked `data-bundled`, a player mdsh carries
  whose files are as mdsh installed them, and offers them in
  `init.actions`. j (Dec 5): built in only for now; some may later be
  offered to installed plugins, always behind a grant of their own.
- **Styles.** The frame's policy pinned `player.css` by hash; xterm.js
  writes `<style>` elements as it draws, so styles are now
  inline-allowed (see "JavaScript").
- **The right-click menu and the focus** came back as two asks of the
  bridge of their own: see "Menus and focus".
- **What it lost.** A fence's player waits for `render.wasm`'s first answer, as
  every plugin's does: the first, while the module compiles, takes a
  few seconds; after that it is cached.

## Menus and focus

j asked (Dec 5) for the cast player's right-click menu and its taking
the focus back to return, as asks a player makes of the window, each
behind an allowance of its own and only for a plugin mdsh carries to
begin with.

- **Needs.** `menu` and `focus` in `[needs]`, shown in Settings ›
  Plugins as "Add to the right-click menu" and "Take the focus back
  when drawn again", granted and revoked like the others. A bundled
  plugin's come allowed. A plugin the user installed may declare and
  be allowed them, and Settings says they're only for plugins mdsh
  comes with; `Player.Menu` and `Player.Focus` are set only when the
  player is bundled (`plugin.BundledOnly`), so the frame never gets
  `data-menu` or `data-focus` and the window drops the asks.
- **A bundled build's new needs.** `Bundled.Asked` keeps what the
  build mdsh installed asked for. A later build's new asks come
  allowed, as on a first install, and what the user took back stays
  taken back. A record from before `Asked` counts as having asked for
  javascript, clipboard and attrs.
- **`menu {x, y, items}`.** The player sends it from its own
  `contextmenu` event: items are `{id, label, disabled?}` or
  `{separator: true}`. The window places it over the frame and calls
  `App.OpenPluginMenu` with a token naming the frame. In mdsh-gui
  that's a native menu, the app's "plugin" context menu rebuilt per
  call (labels cut to 80 characters, control characters out, at most
  20 items). A pick is emitted as `plugin-menu {token, id}` and posted
  to the frame as `menu-pick {id}`; the player acts on ids it gave.
  Where the host has no menus (`--serve`, or Wails' server mode), the
  window draws the menu in the page: arrow keys, Enter, Escape. At
  most 30 a minute, as the other asks.
- **`focus`.** The window gives the frame the focus only when the
  frame is the same fence (plugin, language, body) drawn again in
  place of a frame that had the focus, that frame is gone, and nothing
  in the page has had the focus since. So a player can take back the
  focus a redraw took from it, as when stepping writes `frame=`, but
  never take it from anything else. Inside the frame the player gives
  it to its own control (the cast player, to its terminal).

## Settings

j asked (Dec 5) for typed settings a plugin declares and the user sets
in Settings, per user only: a document can't set one, and there is no
per-document or per-folder layer.

- **Declared** in `plugin.toml` as `[[settings]]`: `name`
  (`[a-z][a-z0-9_-]*`), `kind` (`bool`, `int`, `string` or `choice`),
  `label` and `help` for Settings, `default`, `choices` for a choice
  and `min`/`max` for an int. A default of the wrong type, out of
  range or not among the choices fails the manifest, as does a choice
  listed twice, `min` on anything but an int, or more than 32
  settings. Missing, the default is false, 0 (or `min`), "" or the
  first choice. A string is at most 1 KiB.
- **Kept** in the grant, `Grant.Settings`, as text by name, only
  those the user set. They are the user's choices, not grants: they
  outlast installing the plugin again and approving it as changed. One
  the plugin no longer declares is ignored, and one it can no longer
  be (its choices changed) is its default until set again.
- **Handed** to every render as `Request.Settings`, every declared
  setting typed by kind (a JSON boolean, number or string), with
  `SettingBool`, `SettingInt` and `SettingString` in `pluginabi`, and
  to the player as `init.settings`. They are part of the render
  cache's key, so a change draws again; Settings has every open file
  draw again, as turning a language on does.
- **Set** in Settings › Plugins, under the plugin, with a control by
  kind (a checkbox, a number box with its bounds, a text box saved on
  Enter or leaving it, a menu), and Default beside one the user set;
  or with `mdsh plugin set NAME KEY=VALUE...` and `mdsh plugin reset
  NAME KEY...`. `mdsh plugin info` lists them. A plugin changed on
  disk can't be set until approved. Each change is a `plugin.setting`
  event.
- **Not a need.** A setting changes what a plugin draws, never what
  it may do: it is not a grant, asks nothing and is not shown in the
  install's "asks for". The bars example has two, `sort` and `top`.
