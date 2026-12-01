---
title: The desktop app
description: mdsh-gui, a notebook for markdown files whose kernel is your shell. macOS and Linux.
layout: landing
lede: "`mdsh-gui` opens a markdown file as a notebook. Press play on a block and its output lands under it, in the file. It is free, it runs on macOS and Linux, and it never needs a server."
---

<p class="cta"><a class="button" href="../install/">Install it</a> <a class="button ghost" href="../examples/">Take the tour</a></p>

{{< shot name="hero" title="deploy.md · waiting for you" >}}The deploy runbook from the examples, stopped before the step that ships.{{< /shot >}}

## Start where your files are

The start screen lists the markdown files under a folder, with each
file's description under its name. Type to filter, or `#tag` for a tag.
Pin the files you come back to. A folder with a `.mdsh.yaml` shows as a
**collection**, with its own title, icon and color; the ⚙ beside it
edits those in a form. **New Session** opens a file named for the day
with the History pane ready, and **Last Session** opens the latest one.

{{< shot name="start" title="Start" >}}Pinned and recent files, then the examples folder as a collection.{{< /shot >}}

## Source and notebook, side by side

Every file opens in a tab with shells of its own. The rendered notebook
is on the right, the markdown source on the left, and they scroll
together. The source view completes block attributes, explains them on
hover, underlines mistakes, and checks the spelling of the prose; Vim
keys are a setting, and a Neovim pane is an experimental one.

In the notebook, drag a block, a fence or a whole section from the
outline to move it, fold what you aren't reading, delete a block or
clear its output, and undo any of it. Every block, its output and any
fence in the prose has a copy button. Tabs drag between windows, and a
block running in one carries on; drop a tab on a terminal to paste the
file's path.

{{< shot name="split" title="deploy.md · source and rendered" >}}The source beside the rendered view.{{< /shot >}}

## Run a block, a section, or all of it

Each block has a play button, each heading runs its section, and Run
all runs the file. Output streams in under the block, with its colors,
and a timer counts up beside it, against its `timeout=` if it has one.
A `confirm` block asks in its card, with Run, Skip and Stop. A block's
`depends=` runs what it needs first and is drawn as colored lines in
the margin, which you can drag to change. Run › Clear All Outputs
starts over, as if nothing had run. A `background` block that outlives
its run keeps a Stop on its card, and the Console's Processes tab shows
everything still running under the file's shells, as a tree, each with
how long it has run and a Kill.

{{< shot name="depends" title="guardrails.md" >}}The selected block's dependencies, drawn in the margin.{{< /shot >}}

## Keep the runs before

Each output says on its title bar how long ago the run that made it
started, and keeps counting. Mark a block `history=N` and the file
keeps its N runs before that one too, under the current output: a line
says how many, and opens to each run's output with its time and exit
status. Copy one, delete one, or clear them all; Create Report's
Earlier runs switch prints them. See
[Earlier runs]({{< relref "docs/writing-documents#earlier-runs" >}}).

{{< shot src="earlier-runs.png" paper="earlier-runs-paper.png" phosphor="earlier-runs-phosphor.png" title="health.md" >}}A block with `history=3`: today's output, then three earlier runs, one of them a failure from yesterday.{{< /shot >}}

## Talk to web services

An `http` block makes one request, written the way it goes over the
wire, and checks the response in Hurl's words. Its card shows the
status, the body and the headers in tabs, with a tick or a cross by
each check, and the body folds on its own. Captured values, such as a
token, reach the prose and the next request, and credentials are saved
masked. See [HTTP requests]({{< relref "docs/http" >}}).

{{< shot src="http-gui.png" paper="http-gui-paper.png" phosphor="http-gui-phosphor.png" title="api.md" >}}An http block whose check failed, with the body it got and the value the check wanted.{{< /shot >}}

## Keep secrets out of the file

Mark a block `secret` and its code and output are blurred until you
press the eye on its card, then masked again after a minute or when the
window loses focus. Copying still works. Mark a block, a textbox or a
choice `nosave` and it works as usual, but what it holds stays in the
session: saving leaves the file as it was, and the card says *session
only*.

{{< shot src="secrets-light.png" dark="secrets-dark.png" paper="secrets-paper.png" phosphor="secrets-phosphor.png" title="rotate.md · running" >}}A `secret` key, a `nosave` pod list, and a rollout timing itself against its one-minute timeout.{{< /shot >}}

## Work in the History pane

View › History opens a terminal along the bottom, with your shell's
prompt and completion. Each command you type is added to the file as a
block, with its output; a line starting with `#` becomes a note, and
``# ```sh`` starts a block that is added, unrun, when a line of
```` ``` ```` ends it. It is
how a document starts when you don't know yet what it will say. The
pane shows the shell's working directory, and a button beside its close
button has it fill the tab. The record button, a dot beside Stop, turns
recording off: commands still run in the file's shell, so a `cd`
carries over, but aren't added to the file. With Settings › Shell › Run
a repeated History command in its block on, typing a command again
reruns its block and keeps the output before as an earlier run.

{{< shot name="history" title="2026-11-02.md · History" >}}A session: the commands typed below became the blocks above.{{< /shot >}}

## A terminal you can live in

Turn on Settings › Shell › Interactive shell, which is experimental,
and the History pane is a real terminal on the file's shell: the shell
draws its own prompt, reads your rc file's key bindings and completion,
and every key goes to it, so vim, ctrl+z, `fg`, `bg` and `jobs` work as
in any terminal. What you type still goes into the file, a command that
took the screen as a recording. The bar under the pane lists the
shell's jobs, and its menu moves the pane to a sub-env the file names,
whose shell then runs interactively too. Playing a block while vim
holds the shell stops vim, runs the block in the same shell and brings
vim back; alt-click the play button to run it in a side shell instead.
A `background tty` block runs an editor in its own card, on a terminal
of its own, while the blocks below it run.

{{< shot src="live-history.png" title="demo.md · History" >}}The History pane as a terminal: a note, `echo` and `vim` typed at the shell's prompt, vim stopped with ctrl+z, its block marked stopped and the bar showing `%1 vim` stopped.{{< /shot >}}

{{< shot src="background-tty.png" title="edit.md" >}}A `background tty` block running nvim on `hello.sh` in its card while the block below runs the script.{{< /shot >}}

## Long logs stay out of the file

A block marked `out=file` sends its output to a log beside the document
and its output fence becomes an include of the log: the first 25 lines,
or the window you pick with `match=`, `before=` and `lines=`, which
every run keeps. The fence's bar says how long the log is, "63 lines in
test.log", and opens the whole log with the shown lines marked. A copy
of the output elsewhere keeps a window of its own, so a summary can
point at the first failure wherever it lands. Output that stays in the
file but runs past 25 lines opens folded to its first line, and
`fold_output:` in the front matter sets how many lines that is. See
[Long output in a file]({{< relref "docs/writing-documents#long-output-in-a-file" >}}).

{{< shot src="out-file.png" title="build.md" >}}A test block with `out=file`: its output fence shows the first 25 lines of the log, and a copy under "The first failure" shows the lines around the first `--- FAIL`.{{< /shot >}}

{{< shot src="fold-output.png" title="fold.md" >}}A block that printed 40 lines, its output folded to "1 … 39 more lines", over a block whose three lines show.{{< /shot >}}

## Copy what a program offers

A program that marks text for the clipboard, with iTerm2's
`CopyToClipboard` or OSC 52, doesn't write your clipboard from a
document: the text gets a copy button instead, after the underlined
text, or as a button that says how long the hidden text is. Saved
output keeps the buttons, and a recording shows them while the text is
on its screen. A link a program writes with OSC 8 shows as its text
with where it goes after it, so a link can't hide its target. Programs
in `tty` blocks and the History pane that copy with OSC 52, as vim and
tmux do, set the clipboard, and the status line says which block
copied what.

{{< shot src="copy-text.png" title="copy.md" >}}A block's output: the token underlined with a copy button after it, and an OSC 52 text as a button that reads "text to copy, 49 chars".{{< /shot >}}

## Forms, diagrams, pictures

`textbox` and `choice` blocks are drawn as a text field, radio buttons
and checkboxes; what you pick is saved in the file and reaches the
blocks as `$MDSH_VAR_` variables ([Inputs]({{< relref "docs/inputs" >}})). `d2` fences draw diagrams and `svg`
fences pictures. `out=markdown` output is drawn as markdown, images and
terminal recordings show in the block. An image from another site, or
from outside the document's folder, waits behind a Load image button,
and the document remembers the ones you load. HTML in the markdown, such
as `<details>` or `<kbd>`, is drawn, cleaned of scripts.

{{< shot name="inputs" title="inputs.md" >}}A form written in markdown.{{< /shot >}}

{{< shot name="diagram" title="architecture.md" >}}A `d2` diagram above a table made by a block.{{< /shot >}}

## Front matter, as a form

The Front matter tab at the top of the page opens a form for the file's
title, description and tags, its `mdsh:` options, and the variables and
files its shells get. Each change is written to the file as one edit,
and Undo takes it back.

{{< shot src="front-matter-light.png" dark="front-matter-dark.png" paper="front-matter-paper.png" phosphor="front-matter-phosphor.png" title="rotate.md · Front matter" >}}The form over the top of the page.{{< /shot >}}

## Reports with one click

File › Create Report… makes a PDF, a standalone HTML page or a markdown
copy, with or without code and output, from this tab's run, a fresh
run, or the saved file. It shows the `mdsh` command that makes the same
report, for CI.

{{< shot name="report" title="report.md · Create report" >}}The Create report dialog.{{< /shot >}}

## Make it yours

Settings has tabs for General, Look, Editing, Shell, Files and About.
**Look** picks {{< looks >}}, each in light and dark, and
tunes the text size, fonts, line spacing, accent color and the History
pane's colors. About shows the build, the paths it uses and the tools
on your `PATH`. Help › Copy Bug Report puts a markdown report on the
clipboard for an issue: the build, the settings, what the tab is doing,
its processes and the console, with your home folder shown as `~`.
Help › Changelog opens what changed in the build you're running, in a
tab of its own.

{{< shot src="settings-look-paper.png" title="Settings" >}}Settings › Look, in the Teletype look.{{< /shot >}}

{{< shot src="hero-autumn.png" dark="hero-autumn-dark.png" title="deploy.md · Autumn Leaves" >}}The deploy runbook in the Autumn Leaves look, new in 1.8: damp paper on a wet slate path, and the same path under a street lamp in the dark theme.{{< /shot >}}

Every button, pane and tab has a name for a screen reader and a key for
the keyboard; the app was checked with VoiceOver for 1.3. The full list
of menus, keys and settings is in the
[desktop app reference]({{< relref "docs/desktop" >}}).
