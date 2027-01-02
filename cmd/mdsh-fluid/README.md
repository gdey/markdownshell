# mdsh-fluid

A fork of [mdsh-gui](../mdsh-gui) drawn with
[FluidUI](https://v3.wails.io/experimental/fluidui/), the experimental
GPU-drawn toolkit that came with Wails 3.2, instead of a web view. It is
here to try FluidUI out, as [mdsh-swift](https://github.com/gdey/markdownshell/tree/mdsh-swift-main/cmd/mdsh-swift)
tries SwiftUI. It is not released or packaged.

```sh
mdsh-fluid [--run-all] [--view notebook|source] [file.md ... | folder]
```

It adds no logic of its own. The running, editing and saving are
mdsh-gui's own `notebook` package, called in process, so a block runs
exactly as it does in mdsh-gui. Only the drawing is new, all of it Go:
there is no HTML, CSS or JavaScript.

![hello.md after Run all](docs/notebook-light.png)

## What it has

- **Start screen:** the markdown files under the current folder, or the
  folder named, as `library.List` finds them for mdsh-gui, in a tree by
  folder with each file's block count and front matter description.
  Double-click or Enter opens one in a new tab. (FluidUI's tree view opens
  a row only on Enter, so the double click is mdsh-fluid's own.)
- **Tabs:** a drawn tab bar, with + for a new start screen and × to
  close. A tab shows ▶ while a block runs and • while output is unsaved.
- **Notebook view:** prose drawn by FluidUI's markdown view, and a card
  for each block with its name, language, attributes, highlighted code
  with line numbers, and its output. A chip says how it last ran: ok and
  how long, the exit status, timed out, stale, or running.
- **Outline:** a pane beside the cells, shown and hidden by the button at
  the left of the toolbar, with the headings and blocks as a tree, each
  block marked with how it last ran (ran, failed, stale, timed out,
  running, saved output or not run). A click scrolls to the heading or
  block; Enter, or the Run button under the tree, runs the block or the
  heading's section, as mdsh-gui's section play button does. The arrows
  fold the outline only, not the document.

  ![The outline beside deploy.md after Run all, with smoke marked failed](docs/outline-light.png)

- **Running:** Run on a card, Run from here (⏩), Run all, Stop, Restart
  and Clear outputs. Output streams into the card as the block writes it.
- **Questions:** a block marked `confirm`, a block another depends on,
  the front matter's `env.source` files and `mdsh ctl ask` / `confirm`
  ask in a dialog. Sources answers are remembered in the same file mdsh
  uses; files outside the document's folder are let out only if mdsh-gui
  allowed them.
- **Source view:** the whole file in a plain editor. Switching back,
  saving or running applies the edit, unless a run changed the file in
  the meantime, when it says so and keeps what you typed.
- Light and dark, following the system.

## What it doesn't have yet

Most of mdsh-gui. In rough order of what FluidUI makes hard:

- **The source editor is a plain text area.** FluidUI has no code editor:
  no CodeMirror, highlighting while typing, folding, completion, Vim keys
  or LSP. It does have a rich text editor, which doesn't fit markdown
  source.
- **No looks.** mdsh-gui's looks are CSS; FluidUI has its own skins and
  themes, so Teletype, Blueprint and the others would each be redrawn.
- **No plugins.** Plugin fences draw HTML in a frame. FluidUI has a
  system web view widget that could host them, but that is the web view
  this fork exists to leave out.
- **tty blocks** show their output as text with the escapes taken out,
  not on a terminal. FluidUI has a terminal widget, which is the next
  thing to wire up, for these and for the History pane.
- **Not yet ported:** History and Console panes, front matter
  form, Run Options, reports, dependency lines, drag to move blocks,
  folding the document from the outline, the outline's marks in color,
  image and HTTP outputs, earlier runs, folding, task checkboxes,
  inputs and controls, Settings, menus and shortcuts, recent and pinned
  files, MCP, the audit log.

## Building

It is its own module, like mdsh-gui, with its dependencies vendored. On
Linux it needs GTK 4 and WebKitGTK, as mdsh-gui does:

```sh
sudo apt-get install libgtk-4-dev libwebkitgtk-6.0-dev
cd cmd/mdsh-fluid && go build .
```

## Screenshots

A build that isn't `-tags production` draws its first window to a PNG and
exits when `WAILS_SHOT` names the file, with no screen needed beyond a
virtual one (`WAILS_SHOT_DARK=1` for dark):

```sh
WAILS_SHOT=shot.png WAILS_SHOT_WIDTH=1100 WAILS_SHOT_HEIGHT=760 \
  xvfb-run -a ./mdsh-fluid --run-all ../../examples/hello.md
```

`--run-all` runs the files named as they open, and `--view source` opens
them on their source, which is how the pictures in [docs](docs) were
made.
