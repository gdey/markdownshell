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
  README.md     optional
```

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
`{"v", "lang", "id", "name", "body", "attrs", "want", "look": {"width"}}`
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

## What it can't do

- Read or write files: there are none. Reach the network, or read the
  environment or arguments: there are none of those either.
- Tell the time: the clock is fixed. Random numbers are real.
- Take more than 10 seconds or 256 MiB, write more than 8 MiB, or be
  handed a fence over 1 MiB.
- Run JavaScript, write the clipboard or change its block: those come
  later, each granted by the user.
- See `secret` blocks, other blocks, output or variables.

Exiting with a status other than 0, crashing, running out of time or
memory, or answering with something that isn't JSON or isn't one of
`want` is a fault: the fence shows as code with a one-line note, the
last line of stderr if it exited, and the next fence is drawn as
usual. Since each fence is a fresh instance, nothing carries over.

HTML is cleaned as a document's own is: no scripts, styles, event
handlers, `id`, `class` or `style`. SVG and PNG are shown as images, so
a script in an SVG never runs.

## Installing it

```sh
mdsh plugin install ./my-plugin    # or a .zip, a .tar.gz, or an https URL to one
mdsh plugin enable dot
mdsh -n doc.md
```

Installing records the SHA-256 of every file. Changing a file after
that, a rebuilt `render.wasm` say, stops the plugin loading until
`mdsh plugin approve dot`, or install it again.

## What it looks like

The `bars` example, in `mdsh --html`, `mdsh -i`, `mdsh`'s printout and
`mdsh --pdf`:

![A bars fence drawn as an SVG bar chart with labels in an HTML report](bars-html.png)

![The same fence in mdsh -i, as bars in half blocks](bars-tui.png)

![The same fence in mdsh's printout, as colored block characters with labels](bars-printout.png)

![The same fence in a PDF, as a PNG](bars-pdf.png)
