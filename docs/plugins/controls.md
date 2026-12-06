# Controls as plugins

Status: agreed (j, Dec 6); phases 1, 2 and 3 built. j's decisions are
at the end.

A **control** is a fence someone fills in rather than runs: today
`textbox` and `choice`. It binds a variable that blocks run with
(`var=`), and what is typed or picked is written back into its body.
This doc adds controls as a second class of plugin, next to render
plugins (see [design.md](design.md)), and moves `textbox` and `choice`
into a bundled plugin, as `cast` moved.

## What a control does today

| Concern | Where | Notes |
|---|---|---|
| Is it an input? | `doc.Block.IsInput`, `IsTextbox`, `IsChoice` | By language; an include is never one |
| Its value | `doc.Block.Value`: a textbox's body less its last newline; a choice's checked task-list labels, one per line | Read by `run` for `$MDSH_VAR_name`, conditions and placeholders, and by the operator API |
| Binding | `Block.Var`, `Document.InputFor`, `VarTaken` | The first input with a `var=` binds it; later ones are copies if `controlDiff` finds them the same control, else warned about and ignored |
| Copies | `Document.Mirrors`, `MatchMirrors` | One edit sets every copy |
| Write-back | `Document.SetText`, `SetChoice`, `setBodies` | One undoable edit; the fence grows if a line would close it |
| Session only | `nosave`, `secret`: `SetValue`, `SetChecks`, `SessionValue` | The file keeps its body; `mdsh ctl set` may fill a nosave input |
| Drawing | `web/src/app.ts` `drawTextbox`, `drawChoice`, `inputCell`; `web/src/textbox.ts` (grip, `lines=fit`) | mdsh-gui and `--serve` only. Everywhere else, the TUI and the CLI included, it prints as code |
| Editing | `notebook.SetTextbox`, `SetChoice` via `ui.App` | Refused while a block runs |
| Checking | `doc/attrspec.go` (`lines`, `mode`, `placeholder`, `var`), `lsp/check.go`, `lsp/complete.go` | By language name |
| Elsewhere | outline marks (`dom.ts`), `deps.ts` (never runs), `heads.ts`, undo labels | By language name or by `Cell.textbox` / `Cell.choice` |

Two things stand out. Only the window draws a control; every other
surface shows the fence as code. And everything except the drawing is
about the **value**, which `run` needs whether or not a window is open.

## The split

**mdsh keeps the value. The plugin draws it.**

Everything a run depends on stays native: which fences are inputs,
how a body becomes a value, `var=` binding and copies, `nosave` and
`secret`, write-back, undo, `ctl set`, the operator API. A plugin
supplies the control the window draws, and a picture of it for the
surfaces that print. The picture is optional; without one a control
prints as code, as today.

That keeps the rule from "One plugin per language": a document
cannot ask for a plugin, and what a file runs never depends on what
is installed. See "A control no plugin draws" for the one place it
could.

### How a body becomes a value

A plugin doesn't compute values in wasm. It names one of two rules in
its manifest, and mdsh applies it in Go:

| `value =` | The value | Used by |
|---|---|---|
| `"body"` | The body less its last newline | `textbox`; a slider (`42`), a date (`2026-12-06`), a colour |
| `"checked"` | The labels of checked task-list items, one per line | `choice`; any pick-from-a-list control |

So `run`, conditions, the LSP and the operator API read a value with no
plugin call, and a control's value is the same in every surface. A
rule that needs code (a value computed from the body) is left out on
purpose: it would put a wasm call in every condition. If one is ever
wanted, it is an `abi = 2` question.

### The manifest

```toml
name = "controls"
abi = 1
langs = ["textbox", "choice"]
outputs = ["text/plain"]          # a still picture for the PDF and the TUI; optional

[needs]
javascript = true
control = true                     # new: see "Grants"

[[control]]
lang = "textbox"
value = "body"
grow = true                        # takes lines= and the grip: see "Size"

[[control]]
lang = "choice"
value = "checked"

[[needs.attrs]]                    # the attributes it reads, for attrspec and the LSP
name = "lines"
kind = "number"
# ...
```

A `[[control]]` lang must be in `langs`. `textbox` and `choice` leave
`Reserved` for a plugin that declares them as controls, and only
then. A render plugin still can't take them. `sh`, `zsh`, `http`,
`octave`, `tape` and `output` stay reserved for both classes, since a
control in place of code that runs would hide what runs.

### Where doc learns which languages are controls

`doc` doesn't know about plugins, and shouldn't. `doc.Parse` gains a
table of control languages and their rules, passed in through a new
`doc.ParseWith(src, Controls)` (`Parse` keeps its signature and uses
the default; it has 16 callers). The default table is
`textbox: body, choice: checked`. That keeps every document's meaning
as it is today, with or without the bundled plugin. `plugin.Store`
adds the languages its enabled control plugins declare.

`IsInput` becomes "its language is in the table". `IsTextbox` and
`IsChoice` stay as names for the two built-in rules, and every
`Lang == "textbox"` test in `lsp`, `web`, `run` and `notebook` reads
the table instead. That refactor is phase 1 and changes no behaviour.

### A control no plugin draws

A fence in a language that isn't in the table is plain code, as
today, `var=` or not. So `slider {var=n}` binds `$MDSH_VAR_n` on a
machine with the slider plugin and not on one without. That is the
one place a run could differ by what's installed.

Rule: **fail closed.** A block that reads such a variable, in its
code or in an attribute (a condition, a placeholder), fails without
running: "`$MDSH_VAR_n` comes from a `slider` fence, and nothing here
draws `slider`: install a plugin for it". Its `on_error` decides what a
whole run does next. A `var=` on a block that runs means nothing, as
today, and doesn't count. `textbox` and `choice` never hit this,
since they are in the default table. (Built in phase 1:
`doc.Document.UnboundIn`, checked in `run.Session.run`.)

## The window

A control is drawn in the plugin's sandboxed frame, as a player is,
inside the same card `inputCell` draws today. A plugin mdsh carries
is drawn in the page itself instead, with no frame (decision 5): its
code is mdsh's, built into the window, so a frame would cost without
protecting anything. The card keeps what is
mdsh's: the id over the control, the *session only* badge, the
problem line when `var=` binds nothing, and the outline mark.

### The bridge

| From the host | Meaning |
|---|---|
| `init {init, look}` | As for a player, plus `init.control = {value, nosave, readonly}`, and for a `grow` control `lines`, `line` and `height` (see "Size"). For `checked` controls the options come pre-parsed as `init.control.options: [{label, checked}]`, so a plugin doesn't parse task lists |
| `value {value, options?}` | The value changed from outside: a copy was edited, Undo, `ctl set`, the source pane |
| `readonly {on}` | A block started or stopped running. Edits are refused while one runs, as today |
| `size {height, lines}` | A `grow` control's frame changed height: the grip was dragged or reset, or the look's line height changed. The frame's own `resize` event fires too |

| From the player | Meaning | Host does |
|---|---|---|
| `set-value {value}` | The user typed or picked | With `control` allowed. A `body` control: `SetText`. A `checked` control: `value` is labels, one per line, and each label must be an option. One undoable edit, every copy, `write` event; for `nosave`, `SetValue` and no edit. Refused while a block runs, and the player hears `value` with the old value |
| `set-checks {checked}` | The user picked, in a `checked` control | As `set-value`, but by position: one boolean for each option, in order, so two options with the same label are told apart, as the window's own choice could. The count must be the options' (`SetControlChecks`) |
| `key {key, code, mods}` | A shortcut the frame doesn't use | The window runs its own shortcut for it (save, run, find, undo, next block). Only keys with a modifier, and Escape; plain typing is never forwarded |

`set-value` is limited to 1 MiB, the same as a request line to `ctl`.
`set-attrs`, `copy`, `announce`, `event`, `menu` and `focus` mean
what they mean for players. So does `height`, except on a `grow`
control, where "Size" says what it does.

### Size

j (Dec 6): a control says it can grow, and is told when it does; and
`lines=` belongs to the frame, not to each plugin. Today the textbox
has both, in `web/src/textbox.ts`; this makes them the window's, for
every control that declares `grow = true`.

**`lines=` is the window's.** On a `grow` control, `lines=N` makes the
frame N lines tall, and `lines=fit` makes it as tall as the player
says with `height`, growing and shrinking with what is in it. A line
is a textbox's line height (`init.control.line`, in px; 1.5 times the
text size), and N lines are N of those plus a textbox's padding and
border (14px), so a control is as tall as a textbox with the same
`lines=` and follows the look as text does. With no `lines=`, it is one line. The window does
the sum, so N lines is the same height whichever plugin draws it.
`attrspec` has `lines` for every `grow` control, which the LSP checks
and completes; a control without `grow` takes no `lines=`, and the LSP
says so. (Not built yet: the LSP runs apart from the window and knows
only `textbox` and `choice`.) What `lines=` means for the content is the control's own:
the textbox also caps its text at N lines, as today, and a list or a
log might scroll inside its N lines. The player gets it as
`init.control.lines`, a number, or `"fit"`.

**The grip is the window's.** Under every `grow` control the window
draws the grip the textbox has today: drag it down to make the frame
taller, up and down keys a line at a time, double-click to go back. It
never makes the frame shorter than `lines=` or than a `fit` player
asked for. The height it was dragged to is kept by file and block id,
in lines, until the window closes, and never written to the file,
since `lines=` there is shared by every copy and everyone who opens
it. A frame drawn again (its attributes changed, or the document was
reopened in the same window) gets it as `init.control.height`, in
lines, 0 for none.

**Being told.** After a drag, a reset, or a look whose line height
differs, the window posts `size {height, lines}`: the frame's height
in px and in lines. The frame is a page of its own, so its `resize`
event fires as well; `size` adds why (a drag the player may want to
fill, such as more rows of a log) and the height in lines. A `fit`
player that grows by sending `height` hears no `size` for it: it asked.

**`height` on a `grow` control** is heard only with `lines=fit`, and
then is the least the frame is: the grip can make it taller. With
`lines=N` the window sizes the frame and drops `height`, so a player
can't make a control taller than the document says.

Only controls get this for now. A player that draws a picture, such
as cast, sizes itself with `height`, as today. `lines=` on any plugin
frame would fit there too, but nothing has asked for it yet.

### The frame survives its own edits

Today an edit to a textbox redraws the cells around it but keeps the
textarea, its focus and its selection. A frame is keyed by its body
(`fenceKey`), so a naive edit would replace the frame on every
keystroke. Instead a control's frame is keyed by plugin, language and
block id, and a change to its value is posted to it as `value`, never
redrawn. It is redrawn only when its attributes or the plugin change,
and then `focus` brings the focus back, as for cast.

### Keys

A frame is a separate document, so the window doesn't see keys
pressed in it. A textbox you can't press Cmd+S in is broken. The
player forwards shortcuts with `key`, and the bundled player does
this for every key that has a modifier and that it doesn't use itself.
The cast player's frame swallows shortcuts the same way today, so it
gets the same fix.

### Cost

One frame per control. A runbook with 20 inputs has 20 frames. Each
is a small page with no network, but it's still a document and a
script. Measured in phase 2, in Chromium, warm: 50 sliders in frames
draw in about 356 ms, are ready in about 507 ms (about 2 s cold) and
take about 31 MB of page heap; 50 of the window's own textboxes took
about 196 ms and 10 MB. That is fine for an installed plugin's few
controls, but too much for textbox and choice, which every runbook
uses, so a bundled plugin's controls are drawn in the page (decision
5). Drawn so in phase 3, 50 textboxes take about 195 ms and 10 MB, as
before.

## Other surfaces

`--html`, `--pdf`, the site, the TUI and the CLI keep printing a
control as code, unless the plugin answers `text/plain`, `text/html`
or a picture for it. Then they show that, for example `env: prod` for
a choice. The value rule doesn't change by surface. `mdsh -i` gains
nothing here; filling in a control in the TUI is its own feature.

## Grants

A new need, **`control`**: "Fill in values that blocks run with". It
is shown with the others at install and in Settings, and logged as a
`plugin.grant` like them. A plugin that declares `[[control]]` without
it is a render plugin for those languages at most. Its `set-value` is
refused and logged.

**`secret`** controls are drawn by a bundled plugin only. A secret
typed into an installed plugin's frame could leave through `event` or
`set-attrs`, which mdsh logs and writes. An installed plugin's control
marked `secret` is drawn as code, masked as a `secret` block's
code is. That is the `BundledOnly` rule the menu and focus use.

The plugin never sees another input's value, `$MDSH_VAR_*`, or the
environment. It sees its own block, as a player does.

## Moving textbox and choice

A bundled plugin, `plugins/controls`, with both languages. It ships
with its needs allowed, as cast does. It replaces `drawTextbox`,
`drawChoice` and `textbox.ts` once it matches them:

- **textbox:** `lines=N` caps the lines, both when typing and when
  pasting. `lines=fit` grows with the text, sending `height`. The
  frame's height and the grip are the window's (see "Size").
  `placeholder=`. Spellcheck when it has more than one line. A pause before
  writing, and a write on blur.
- **choice:** dropdown with placeholder, radio group, multi checkboxes.
- Both: an accessible name from the id, the problem line read by
  screen readers (`aria-describedby` can't cross a frame, so the
  player gets the problem text in `init` and uses it itself), and the
  look's fonts and colours.

Turned off, or without JavaScript, the two print as code in the window
too, and are edited in the source pane, as in the TUI. Their values
and `var=` still work, since those are native. That is the same deal
cast has: the bundled plugin is how mdsh draws them, and the user can
turn it off or replace it.

## Phases

1. **The table.** `doc.ParseWith` and its table, `Block.Rule`,
   `IsInput` and `Value` by rule, copies of a control mdsh doesn't
   know compared by all their attributes, the LSP reading the table,
   and the fail closed rule. Every current input test passes
   untouched. The window keeps its `textbox` and `choice` cells until
   phase 2, when a third kind can first be drawn. (Built.)
2. **The bridge and an example.** `[[control]]`, the `control` need,
   `init.control`, `set-value`, `value`, `readonly`, `key`, frames
   keyed by block id, the secret rule, `grow` with `lines=`, the grip
   and `size` (textbox.ts's sizing moved to the frame), a cell kind `control` alongside
   `textbox` and `choice`. `examples/plugins/slider` (`value = "body"`,
   `min=`, `max=`, `step=`) as an installed plugin, to exercise the
   installed rules. Screenshots in the PR and the changelog. The
   frame-count measurement.
3. **textbox and choice move.** `plugins/controls`, bundled. The
   window's own drawing goes, once the list above matches. Screenshots
   side by side. (Built.)

## Phase 2 as built

- **The manifest.** `[[control]]` with `lang`, `value` and `grow`;
  `needs.control`, which a plugin with controls must ask, with
  `javascript`. A `[[control]]` must be one of `langs`, have a rule
  there is, and, for `textbox` or `choice`, the built-in's rule.
  `textbox` and `choice` leave `Reserved` only for a plugin that
  declares them controls. Settings shows the need as "Fill in values
  that blocks run with"; `mdsh plugin allow NAME control` grants it.
- **The table.** `plugin.Host.Controls` is every enabled plugin's
  controls for the languages it is on for, read from its verified
  manifest alone, whatever it is allowed: the value is the body, so a
  run means the same. mdsh-gui parses with it (`doc.ParseWith`), and a
  change in Settings › Plugins reads the open files again by the new
  one (`Notebook.SyncControls`).
- **The cell.** A control is a `ControlCell` (`HeadControl` in the
  heads), drawn by `web/src/control.ts` in the plugin's frame inside
  the card a textbox has: its name, the *session only* badge, the
  problem line. A control the plugin can't draw here, because it is
  off, its JavaScript isn't allowed, or it is marked `secret`, which
  no plugin is handed yet, is drawn as code. The bundled exception for
  `secret` waits for phase 3, which needs it.
- **The bridge.** `init.control` (`lang`, `value`, `options`, `nosave`,
  `readonly`, `edit`, `problem`, and `lines`, `line`, `height` for a
  grow control); `set-value` goes to `Notebook.SetControl`, which
  refuses a plugin that isn't the one drawing the block or wasn't
  allowed `control` (and logs `plugin.refused`), a label that isn't
  an option, and anything over 1 MiB; `value`, `readonly`, `size` and
  `key` as above. `pluginabi/player.d.ts` has the types.
- **Kept frames.** A control's card is kept while only its value
  changes, and its frame is told the new value; the frame that set
  it isn't told it back. A run's end draws the document again, frames
  included, so a frame does start again then; its grip height is kept.
- **The example.** `examples/plugins/slider` draws `slider` (a range
  and a number box, `min=`, `max=`, `step=`, rule `body`) and `chips`
  (toggles, rule `checked`, `grow`), and answers `text/plain` for
  everywhere else.

## Phase 3 as built

- **The plugin.** `plugins/controls` draws `textbox` (`value = "body"`,
  `grow`) and `choice` (`value = "checked"`), and asks for
  `javascript` and `control`, which come allowed, as cast's needs do.
  It has `outputs = []` and no `render.wasm`: a plugin that draws only
  controls may draw nothing elsewhere, where its fences print as code,
  as before. `plugin/bundled` builds it with no Go module.
- **In the page.** Its drawing is `plugins/controls/page.ts`, which the
  window bundles. `web/src/control.ts` draws a bundled plugin it knows
  this way, with the same messages a frame gets (`init.control` in,
  `set-value` and `height` out, `value`, `readonly` and `size` in),
  passed as calls instead of `postMessage`. Its `player.ts` wraps the
  same code for a frame, for a copy installed as any other plugin.
- **What it matches.** The old `drawTextbox`, `drawChoice` and
  `textbox.ts`: `lines=N` caps typed and pasted lines, `lines=fit`
  grows with the text, `placeholder=`, spellcheck past one line, a save
  after a pause and on blur, held while a block runs; the dropdown with
  its placeholder, radio buttons and checkboxes; the accessible name,
  and the problem line as its description. The grip is the window's,
  as for any grow control. They take the window's own styles.
- **Gone.** `notebook.TextboxCell` and `ChoiceCell`, their head kinds,
  `Notebook.SetTextbox` and `SetChoice`, `App.SetTextbox` and
  `SetChoice`, and the window's drawing of them: a textbox or a choice
  is a `ControlCell` and is set with `SetControl`, as any control is.
  Values, `var=`, copies, `nosave` and write-back are as they were.
- **Secret.** A `secret` textbox or choice is handed to the bundled
  plugin, as the window drew it before; an installed plugin's still
  isn't (`plugin.HandedControl`).
- **Turned off,** or with its JavaScript taken back, textbox and
  choice are code in the window too, edited in the source pane; their
  values still bind.
- **Picks by position.** A choice hands over its checks with
  `set-checks`, one boolean for each option, so two options with the
  same label are told apart, as the old drawing could. Any checked
  control may use it, or `set-value`'s labels.

## What j decided (Dec 6)

1. **textbox and choice move** to a bundled plugin (phase 3), as cast
   did, so the window has one way to draw a control.
2. **Installed plugins may be controls** from the start, behind the
   `control` grant; `secret` controls are drawn by bundled plugins
   only.
3. **Fail closed:** a block that reads a variable from a control
   nothing here draws doesn't run.
4. **Size** (later the same day): a control declares that it can
   grow, `lines=` is the frame's, and the control is told when it
   grows. See "Size".
5. **Bundled controls draw in the page** (later the same day): a
   control plugin mdsh carries is drawn directly in the window, and
   any other in a frame, so textbox and choice cost what they did. See
   "Cost".
