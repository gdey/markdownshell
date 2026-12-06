---
title: Desktop app
description: mdsh in a window of its own, on macOS and Linux.
weight: 15
---

`mdsh-gui` opens markdown files in a desktop window and runs their blocks
as you pick them, like the [terminal UI]({{< relref "interactive" >}})
with a mouse. It uses the same engine as `mdsh`, so a document runs the
same way in both, and what it saves is what `mdsh -w` would write.

## Install

On macOS with Homebrew:

```sh
brew install --cask gdey/tap/mdsh
```

Otherwise, each [release](https://github.com/gdey/markdownshell/releases)
has the desktop app beside the command line archives:

| File | For |
| --- | --- |
| `mdsh-gui_VERSION_macos_universal.dmg` | macOS 13 or newer, Apple silicon and Intel. Open it and drag mdsh to Applications. |
| `mdsh-gui_VERSION_macos_universal.zip` | The same app, zipped. |
| `mdsh-gui_VERSION_linux_x86_64.AppImage` | Linux on x86-64. Make it executable and run it; it carries its own GTK and WebKit. |

The macOS app is signed with an Apple Developer ID and notarized, so
Gatekeeper opens it without asking, and the `mdsh` inside it runs from a
terminal too. Releases before 1.4 aren't: open one once, then choose
Open Anyway in System Settings › Privacy & Security.

On Linux:

```sh
chmod +x mdsh-gui_*_linux_x86_64.AppImage
./mdsh-gui_*_linux_x86_64.AppImage notes.md
```

### The command line tool

The app carries `mdsh`, the command line tool, at the same version, so
the one download gives both. Settings › Shell has a Command line tool
row that puts it on your `PATH`:

- **macOS.** Install links `/usr/local/bin/mdsh` to the `mdsh` inside
  the app, so it updates with the app and goes away with it. It asks for
  an administrator password when you can't write `/usr/local/bin`. The
  app menu has the same step, as Install Command Line Tool…. If the app
  moves, it points the link at its new place the next time it opens.
  The Homebrew cask links it for you, into Homebrew's `bin`, and so
  conflicts with the `mdsh` formula: install one or the other.
- **Linux.** Install copies `mdsh` out of the AppImage to
  `~/.local/bin/mdsh`, with a `.mdsh-from-appimage` file beside it that
  says the app put it there. When you run a newer AppImage, it copies
  the new `mdsh` over it. If `~/.local/bin` isn't on your `PATH`, the
  row shows the line to add to your shell's startup file. Without
  installing, the image runs `mdsh` itself when started with `--cli`
  first, or through a link to it named `mdsh`:

  ```sh
  ./mdsh-gui_*_linux_x86_64.AppImage --cli runbook.md
  ```

Install does nothing when another `mdsh` is already on your `PATH`,
such as the formula's or a `.deb`'s, and says where it is. Remove takes
away only the link or copy the app made.

### New mdsh Shell in Finder

On macOS, right-click a folder (or any file) in Finder and pick
**Services › New mdsh Shell**. The app makes `Untitled.md` in
that folder, or in the file's folder, and opens it. When that name is
taken it makes `Untitled 2.md`, and so on; it never replaces a file.
Its front matter sets `shell:` to your login shell when that is zsh or
bash, as New Session does, so its blocks run in the shell you use.
The item appears once mdsh has been opened once. If it doesn't, turn
it on under System Settings › Keyboard › Keyboard Shortcuts ›
Services › Files and Folders.

## Using it

```sh
mdsh-gui                  # the start screen, for the current folder
mdsh-gui ~/runbooks       # the start screen, for that folder
mdsh-gui notes.md staging # open a file; $1 is staging
```

For a tour with pictures, see [the desktop app]({{< relref "/app" >}}).
This page is the reference.

{{< shot name="hero" title="deploy.md" >}}A runbook waiting at a `confirm` block, with Run, Skip and Stop in its card.{{< /shot >}}

- **Start screen.** The markdown files under a folder, with pinned
  files, then recent ones, first, and each file's front matter
  `description` under its name. Type to filter, or `#tag` to show only
  files with that tag. The pin at the end of a row keeps a file at the
  top. A folder with a `.mdsh.yaml` (`title`, `description`, `icon`,
  `color`, `background`, `tags`) shows as a collection with a header of
  its own; the ⚙ beside a folder you can write to edits those keys in a
  form and saves the file. To list another folder, click one in the
  path under the filter box, a pinned or recent file's folder, or a
  subfolder's heading, or the folder button after the path to pick any
  folder.
- **Sessions.** New Session opens the day's file, such as
  `2026-11-02.md`, in the sessions folder (`~/.mdsh/sessions` unless
  Settings › Files names another), made from the session template the
  first time (with no template, it runs in your login shell, zsh or
  bash), with the History pane open. Last Session opens the file
  there changed last.
- **Tabs and windows.** Each file opens in a tab with shells of its own.
  Drag a tab to reorder it, onto another window to move it there, or
  away from the tab bar for a window of its own; a block running in it
  carries on. Drop a tab on another app, such as a terminal, to hand it
  the file's full path. Each file remembers its window size.
- **Running.** Every block has run and run-from-here buttons, every
  heading a play button for its section, and Run all runs the document.
  Run Current Block is cmd/ctrl+enter, Run Section cmd/ctrl+shift+enter,
  Run All cmd/ctrl+R and Stop cmd/ctrl+. . Output streams in under the
  block, with ANSI colors. A running block's card shows a spinner and a
  timer, `12.3s / 1m` with a bar that fills toward its `timeout=`, and
  keeps how long it took once it ends. Running blocks are listed in the
  toolbar, and a run returns focus to the block it started from. Run › Clear All
  Outputs (cmd/ctrl+alt+K, or the eraser in the toolbar) takes all
  output out of the document, as if nothing had run.
- **When it ran, and the runs before.** An output's title bar says how
  long ago the run that made it started, "6 mins ago", kept current,
  with the exact time in its tooltip. A block with `history=N` shows
  its earlier runs under its output: a line says how many there are and
  opens to each run's output under its time ("yesterday 16:21") and
  exit status, newest first. Each has a copy button and a trash, and
  Clear earlier runs, beside the output's trash, takes them all; undo
  puts them back. See
  [Earlier runs]({{< relref "writing-documents#earlier-runs" >}}).
- **Copying.** Each block's card has a copy button for its code (or
  press `c`), its output has one in its top right corner, and other
  fenced code shows one on hover. Output is copied as text, without
  its colors. Drag over the History pane's output to copy lines of it.
  Text a program marks for the clipboard (iTerm2's `CopyToClipboard`
  and `EndCopy`, or OSC 52) isn't written to your clipboard: it gets a
  copy button, after the underlined text, or one that says how long the
  hidden text is, and saved output keeps the buttons. A program in a
  `tty` block or the History pane that copies with OSC 52, as vim and
  tmux do, does set the clipboard, and the status line says which block
  copied how many lines. A link a program writes with OSC 8 shows as
  its text with its address after it, so the target can't hide.
- **Long output.** Output past 25 lines opens folded to its first
  line, once the block ends; `fold_output:` in the front matter sets
  the number, and unfolding by hand writes `collapse-output=false` so
  it stays open. An `out=file` block's output bar says how long its log
  is, "63 lines in test.log", and clicking that shows the whole log
  with the shown lines marked; a window that matched nothing is badged
  "no match", and a log cut at 16 MB "truncated". See
  [Long output in a file]({{< relref "writing-documents#long-output-in-a-file" >}}).
- **A terminal in the background.** A `background tty` block runs on a
  terminal of its own, in its card, while the blocks below it run, so
  an editor can stay open on a script the next block runs. It takes the
  keys as it starts, a click in its terminal gives them back to it, and
  Stop and the Processes tab reach it as any background block. Its
  card shows the recording once it ends.
- **Secrets.** A `secret` block's code and output are blurred, on its
  card and in the source pane, until you press the eye on its card, and
  masked again after a minute or when the window loses focus. A `nosave` card carries a *session only*
  badge: it runs, but its output isn't saved to the file.
- **Files outside the document's folder.** A document whose includes
  or `out=` files reach outside its folder, or hidden files in it, asks,
  as it opens, whether to let them, listing the files: Allow for this
  document, Keep it inside, or Ask me later. The answer is remembered
  for that document, and asked again if the list changes; only the
  files listed when you allowed it are let out. A banner says which way
  it was answered, with a button to change it, and the start screen
  tags an allowed file *outside*. This is the app's
  `mdsh --allow-outside`.
- **Front matter.** The Front matter tab at the top of the page (Edit ›
  Front Matter, cmd/ctrl+shift+M) opens a form for the title,
  description, tags, the `mdsh:` options and `env:`, with any other
  keys as YAML. Each change is one edit Undo takes back.
- **Questions.** A `confirm` block asks in its card, scrolled to the
  middle of the view. A block whose
  `depends=` names one that hasn't run asks to run it first. A `tty`
  block runs in a terminal in its card and is recorded; a `background`
  block runs on, with a dashed edge, while the next ones do.
- **Program status.** A program on a `tty` block's terminal that says
  what it is doing with the Program Status Protocol (OSC 7501) gets a
  chip in the card's head: a spinner and a progress bar while it works,
  amber while it waits for a permission, an answer or a sign-in, red
  for an error, green once done, each with the program's message, and
  ConEmu progress (OSC 9;4), as cargo and winget send, fills the bar
  too. A command typed in the History pane shows the same in the foot,
  the Console's Processes tab shows it after the process, and a `?`
  marks the tab and the window title while a program waits for you. A
  plain `sh` block says the same with
  [`mdsh ctl status --state`]({{< relref "control" >}}).
- **HTTP requests.** An [`http` block]({{< relref "http" >}})'s card
  shows the response's status beside its exit status, the body and the
  headers as two tabs, and each check with a tick or a cross. Its
  terminal button copies the request as a `curl` command, the chevron by
  the Body tab folds the body on its own, and Insert › http Request in
  the source view starts one.
- **Dependencies.** `depends=` is drawn as colored lines in the margin,
  from a block up to each block it names; select a block to bring its
  lines forward, and drag a line's end to change what it depends on. A
  name that is no block is warned about and underlined. Folded sections
  show a ring where a line enters them, and the lines can be hidden.
- **Editing in the notebook.** Undo and redo; move blocks with
  alt+arrows, by dragging a card, a fence, or a section in the outline;
  delete a block or clear its output. A move never puts a block above
  one it depends on. Task lists, textboxes and choices write back into
  the file. Folds you make are saved in the file.
- **Source view** (the `<>` button or cmd/ctrl+\\). The whole file in a
  markdown editor beside the rendered view, scrolling with it. It
  completes block attributes, explains them on hover, underlines
  mistakes and checks the prose's spelling, with Vim keys as a setting.
  An experimental Neovim pane can take its place.
- **History** (View › History, cmd/ctrl+shift+H). A terminal along the
  bottom, with your shell's prompt, completion and emacs line keys
  (ctrl+a, ctrl+w, ctrl+y, alt+b…). Commands are added to
  the file as `#history-N` blocks with their output, with `skip`, so
  Run all doesn't run them again, and `links`, so the web addresses they
  print are clickable; `#` lines become
  notes. A line such as ``# ```sh {#rollout}`` opens a block: the prompt
  becomes ```` ```sh> ````, the lines typed are kept rather than run,
  and a ```` ``` ```` line adds the block to the end of the file without
  running it (ctrl+c drops it). The record button, a dot, turns
  recording off: commands still run in the file's shell but aren't
  added to the file, until it is pressed again or the pane closes.
  Alt+enter runs a command and keeps it with the shell's directory,
  as `wd=`, so running its block again runs it there; shift+enter
  starts another line. Cmd/ctrl+shift+R turns recording off and on,
  cmd/ctrl+shift+F fills the tab, and cmd/ctrl+shift+E opens the env
  picker (View › History Pane). A history block deletes without asking, and becomes a plain
  block once moved. The separator over the input shows the shell's
  working directory, and the button with the two arrows has the pane
  fill the tab, up to the tab bar, until it is pressed again.
  With Settings › Shell › Interactive shell (experimental), the pane is
  a real terminal on the file's shell, which reads your own rc files:
  your prompt, key bindings and completion, and every key goes to the
  shell, so vim, ctrl+z, `fg`, `bg` and `jobs` work. Commands still
  become blocks as they run, and one that took the screen is kept as a
  recording. The bar under the pane lists the shell's jobs, and a
  stopped job's block has a badge. Playing a block while a command such
  as vim holds the shell stops it, runs the block in the same shell and
  brings the command back; alt-click (option-click on a Mac) the play
  button, or press cmd/ctrl+alt+enter, to run the block in a side shell
  and leave the command running. Blocks such as `fg` are a record of
  the session, not steps to repeat. The env menu on the bar moves the
  pane to another env the file names, such as `env=build`: its shell
  starts interactively, with what its `share=` passes and your rc file,
  and commands typed there become `env=build` blocks. An env whose
  blocks already ran in a scripted shell asks first, since it starts
  again. Each shell keeps its jobs and screen when the pane moves away.
- **Console** (View › Console, cmd/ctrl+shift+Y). Errors and notes from
  the app, with a count on the toolbar; a line about a place in a file
  jumps to it. A warning an edit fixed is struck out, and one with a
  plain fix, such as a `depends=` naming no block, has a Fix button.
  Its Events tab is the file's event log: shells starting and ending,
  and why, blocks running, the file changing on disk, `mdsh ctl` calls.
  Whatever cost the shells what blocks set in them stands out there and
  in the status line. The app never ends a shell without asking: Stop
  and `timeout=` interrupt the block, as ctrl+c would, and only Kill
  Shell, offered when a block won't stop, and Restart Shells, which
  asks first, start a shell afresh.
  Its Processes tab shows what runs under the file's shells, as a tree:
  the block running, background blocks (named by their block), and
  anything a block or History left running, such as `cmd &`, each with
  how long it has run and a Kill button that ends it and what it
  started. It reads them again every second while it shows, and Copy
  there copies the tree with each process's pid and how long it has run.
  A line that repeats the one before it is shown once, with a count
  such as ×7, and a call to the app that fails says which call it was
  and for which file. The pane's Bug Report button, and Help › Copy Bug
  Report, copy a markdown report for an issue or a chat with Claude: the
  version and build, the settings (less the recent, pinned and window
  lists), what the tab is doing, its processes, the console and the
  file's events, with paths under your home folder as `~`. It holds
  commands and what blocks printed, so read it before you share it.
- **Outline** (cmd/ctrl+shift+O). Headings, blocks and controls, with a
  play button on the selected block.
- **Pictures.** Images, screenshots and recordings show in the block.
  `d2` fences draw diagrams, `svg` fences pictures, and `cast` fences
  (asciinema recordings) play in the `cast` plugin's player, which mdsh
  carries, as do `tty` blocks' recordings: play, pause, step a frame,
  select text and copy it, or copy the recording as a GIF. With the
  plugin off, or its JavaScript not allowed (Settings › Plugins), a
  recording shows a still frame. An image from another site, or a file
  outside the document's folder or hidden in it, isn't loaded by itself:
  a note with a Load image button stands in for it, and clicking it
  fetches or reads that image (PNG, JPEG, GIF, WebP, BMP or an icon, up
  to 20 MB) and remembers that this document may show it. Other images
  still wait for their own click, and opening a document never reaches
  the network for an image nobody loaded.
- **Reports.** Save writes the output into the file, and File › Create
  Report… makes a PDF, HTML or markdown report, and shows the `mdsh`
  command that makes the same one. Its Earlier runs switch adds the
  earlier runs of blocks with `history=N`, as `--history` does.
- **Cheat sheet and changelog.** Help › Cheat Sheet opens the
  [cheat sheet]({{< relref "cheatsheet" >}}) in a read-only tab, and
  Help › Changelog the changelog of the build you're running, with its
  screenshots. Settings › About links to both.

{{< shot name="outline" title="deploy.md · outline" >}}The outline beside the notebook.{{< /shot >}}

## Settings

Settings (mdsh › Settings… on macOS, Edit › Preferences… elsewhere) has
seven tabs:

| Tab | Holds |
| --- | --- |
| General | the view a file opens in, the start folder |
| Look | {{< looks >}}; light, dark or the system's; text size, fonts (any installed), line spacing, accent, the History pane's colors, and each look's own textures, such as the Teletype paper's sprockets, rules and shadows |
| Editing | autosave after each run, Vim keys, spell checking, how long a secret stays shown, the Neovim pane (experimental) |
| Shell | a shell for every file, the file the History shell reads, the env History starts in (a sub-env of its own, such as `history`, or the top level when empty), a switch that runs a command typed in History again in its `#history-N` block, keeping earlier runs, rather than adding another, a switch that gives blocks your shell's aliases and functions and turns on tab completion, the interactive shell (experimental) and starting it as a login shell, Install for the command line tool, and serving notebooks to a browser or another program (experimental: File › Serve in Browser, `--serve=stdio`) |
| Files | the templates folder for New File…, the sessions folder and template, and the file types a link opens in their app (any other linked file is shown in the file manager) |
| Plugins | installing a plugin from a folder, a `.zip`, a `.tar.gz` or an https URL; for each, the languages it draws (one plugin per language), its settings (each with Default to put it back), Approve as It Is Now once its files change on disk, and Remove; and whether `mdsh`'s printout draws with plugins too. See [Plugins]({{< relref "cli#plugins" >}}) |
| About | the build, the paths it uses and the tools on your `PATH`, with Copy, and links to the cheat sheet and the changelog; Help › Copy Bug Report has the fuller report |

{{< shot src="settings-look-paper.png" title="Settings" >}}Settings › Look, in the Teletype look.{{< /shot >}}

## Keys and screen readers

Keys follow `mdsh -i` where they can: `j`/`k` select a block, enter runs
it, `a` runs from it and `e` edits it. Every button, pane and tab has a
name for a screen reader and can be reached from the keyboard.

## Build it

The app is its own Go module, in `cmd/mdsh-gui`, built with
[Wails v3](https://wails.io/). On Linux it needs GTK 4 and WebKitGTK 6.0
(`libgtk-4-dev` and `libwebkitgtk-6.0-dev` on Debian and Ubuntu):

```sh
cd cmd/mdsh-gui
go build .
```

`build/darwin/app.sh` and `build/linux/appimage.sh` make the release
packages.
