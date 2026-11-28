# Program status in the terminal (OSC 7501)

Design. Steps 1 (mdsh and `mdsh -i` reporting their own state), 2 (mdsh
keeping the records of the programs blocks run) and 3 (`mdsh -i` showing
them and forwarding them) are built; steps 4 and 5 are not yet.

## The ask

Mitchell Hashimoto's [Program Status Protocol][post] (OSC 7501, spec
revision 0.4, 2026-10-10) lets a program tell its terminal what it is
doing: idle, working (with a percentage), done, blocked on the user (for
permission, a question or a credential) or failed, each with a one-line
message. The terminal shows that where it likes: a tab, a notification,
an inbox of running programs. Can mdsh use it in the History pane and in
tty shells?

[post]: https://mitchellh.com/writing/program-status-osc7501

## The protocol, in short

A report is `ESC ] 7501 ; key=value:key=value ESC \`. The terminal keeps
one *record* per `id`, a `/`-separated path; no id is the root, the
program itself. Each report replaces its record whole.

| key | values |
| --- | --- |
| `state` (required) | `idle`, `working`, `done`, `blocked`, `error`, `clear` |
| `kind` (with blocked) | `permission`, `question`, `auth` |
| `progress` (working, blocked) | 0 to 100; absent is indeterminate |
| `app` | a stable name, 32 bytes of `[A-Za-z0-9_.+-]`; children inherit it |
| `title`, `msg` | base64 UTF-8, one line, no control characters |

`working` and `blocked` are dropped by the terminal when the process
exits or the shell prints its next prompt (OSC 133 A); `done` and `error`
stay until replaced or cleared, so a program that finishes should report
one of them just before it exits. Feature detection is `OSC 7501 ; ?`,
answered by a terminal that speaks it. A whole sequence is at most 4096
bytes, a message 2048 decoded, a title 192; a terminal keeps at least 64
records. Everything in a report is untrusted input: a terminal refuses a
report whose decoded text has a control character and never reads
meaning into `msg`.

## Where mdsh sits

mdsh is on both sides of a pseudo-terminal:

- As a **program**, `mdsh doc.md` and `mdsh -i` run inside the user's
  terminal and can report their own state.
- As a **terminal**, the History pane (the interactive shell's pty, whose
  stream `env/marks.go` already scans for OSC 133), foreground `tty`
  blocks and background `tty` blocks (`env/tty_unix.go` forwards their
  pty to an `env.Terminal` and a recorder) can take reports from the
  programs blocks run. The GUI draws these with xterm.js and the TUI with
  vt10x; both ignore an OSC they don't know, so a report is lost today
  rather than garbled.
- Scripted blocks run on pipes, where a well-behaved program emits no
  OSC. `mdsh ctl status` is how such a block reports.

## Step 1: mdsh reports its own state (built)

Package `termstatus` builds the sequences (`Report.Sequence`) and keeps a
program's root record (`Tracker`), writing a report only when it changes.
A nil tracker does nothing, so callers with no terminal keep the same
calls.

| mdsh | report |
| --- | --- |
| a block starts | `working`, `progress` = blocks done over blocks that would run (none with `--only` or in `mdsh -i`), `msg` the block's label |
| `mdsh ctl status` | `working`, the block's own `--step/--of` as progress when given, `msg` "label: text" |
| a `confirm=` block, step mode, a `depends=` question, env.source approval | `blocked:kind=permission`, "Run deploy?" |
| `mdsh ctl ask`, `mdsh ctl confirm` | `blocked:kind=question`, or `auth` when the answer is secret; `msg` the question |
| the question answered | the last `working` report again (or `idle` before any) |
| run ended, nothing failed | `done`, "3 blocks ran" |
| a block failed, or the run stopped with an error | `error`, "deploy failed, exit 7" |
| interrupted (ctrl+c) | `idle`: the user is here |
| `mdsh -i` gets a key after done or error | `idle`: the result was seen |
| `mdsh -i` quits | `clear` |

The CLI writes to `/dev/tty`, as its questions do, so a run whose stdout
is piped or written to the file (`-w`) still reports; with no terminal
nothing is written. `mdsh -i` writes to its stdout, under bubbletea, as
the clipboard's OSC 52 already does; one tracker is shared by every tab.
`mdsh --serve` and mdsh-gui are not terminal programs, so they don't
report; mdsh-gui shows the states in its cards, tabs and window title
instead (step 4).

The same tracker drives two older signals for terminals without 7501
(`termstatus/progress.go`): the ConEmu progress bar, OSC 9;4, where
`ProgressTerminal` says the terminal shows it (Ghostty, Windows
Terminal, VS Code, ConEmu; never under tmux, and never elsewhere, as
iTerm2, WezTerm and kitty take OSC 9 as a notification), and in
`mdsh -i` the window title, OSC 0, naming the tab in front with the
state as a prefix. Working maps to the bar's normal or indeterminate
state, blocked to paused, error to error, the rest hides it; it is
re-sent every 10 seconds while live, since Ghostty drops a silent bar
after 15. The title is pushed on the terminal's stack before the first
change and popped at exit; the CLI hides its bar at exit (`Exit`), as
9;4 has no notion of a finished program.

Code: `termstatus/`, `cmd/mdsh/status.go` (`trackStatus` wraps the
`run.Options` hooks), `tui/status.go`.

## Step 2: a scanner and record store in `env` (built)

`termstatus.Parse` reads a report's body as the spec says a terminal
should (pairs on `:`, malformed pairs skipped, unknown keys ignored, a
bad state or id, bad base64, an overlong or control-character message
throwing the report away whole); `termstatus.Store` keeps one terminal's
records, with `Apply` (replace, or `clear` a subtree), `ProcessEnded`
(drop working, blocked and idle; keep done and error), app inheritance
and the 256-record cap; `termstatus.Scanner` finds the reports in a byte
stream on its way to a writer, however they are split across writes,
passing every byte through unchanged, and sees the `?` query.

In `env`, `Terminal` gains `Status func([]termstatus.Report)`: the pty
paths of a tty block (`RunTerminal`) and a background tty block
(`BackgroundTerminal`) put a scanner in front of the terminal's writer
(`env/status.go`, `statusTee`), call `Status` with the records at each
change, answer the query on the pty master, and call `Status(nil)` once
the block has ended and its terminal goes. The History shell's stream
goes through a scanner before the mark scanner; its records come as a
`Watch` event, `Kind: "status"`, with `Records`, and a command's end
drops its working and blocked ones, as a terminal does at the next
prompt. Records are per terminal, so one block can't set another's.

Not here: `RunTTY`, a tty block on the CLI's own terminal, passes the
program's reports to that terminal unchanged, where a root report
replaces mdsh's own until mdsh reports again; step 3 may rewrite them
under the block's id. A scripted block's stray report on a pipe is shown
as text by `termsafe.Styled`; step 5 takes it out and counts it as the
block's status.

## Step 3: `mdsh -i` shows block status and forwards it (built)

![A background tty block's card in mdsh -i, its header reading "running in the background… 2s · terraform waiting: permission Apply 14 resources?"](../changelog/program-status-tui.png)

The card header's running badge gains what the block's program reports,
after a dot: "terraform working 20% Planning 14 resources", "terraform
waiting: permission Apply 14 resources?", "✗ failed …", "✓ done …", the
app first when the program names one, in the running colour, red for
error, green for done (`tui/status.go`, `statusWords`). The root record
stands for the program; with none, the first. The Processes panel (`P`)
says the same after the block's command, and the History bar after the
shell's jobs, for a command typed at the prompt.

`mdsh -i` sends each pane's records up to the terminal it runs in as
children of its own record: `id=<block label>` (made a valid segment
with `termstatus.Name`), or `<label>/<the program's id>`, keeping the
program's `app`, so an inbox there reads "mdsh › terraform: blocked";
records that go, and the block's end, clear them (`Tracker.Child`,
`ClearChild`). A command typed in the History pane goes under its
History block, or `history` before it has one. The spec doesn't cover
nested consumers; its hierarchical ids fit, and a terminal that shows
only root records still sees mdsh's own state.

The pane keeps the records (`pane.status`, from `env.Terminal.Status`)
and wakes the model with a `statusMsg`; the live shell's "status" events
come through `onLive`.

## Step 4: mdsh-gui shows block status (built)

![Two background tty blocks in mdsh-gui: build's chip reads "docker working 42% building" with a progress bar, deploy's "terraform waiting: permission Apply?" in amber, and the tab carries a ? mark](../changelog/program-status-gui.png)

A status chip on the card head, after the badges and before the exit
status: a spinner and a progress bar with the percentage for working,
amber with the kind and message for blocked, red for error, green with a
check for done. It is on the card of a `tty` block in the pane and of a
background `tty` block in its own card, where a blocked card is the one
that needs you. The same words show in the History pane's foot for a
command typed there, and after the process in the Console's Processes
tab. A `?` marks the tab and prefixes the window title while a program
waits for someone, the way `•` marks unsaved output, so the dock and the
tab bar say a file needs you.

The notebook keeps each terminal's records (`notebook/status.go`,
`terminal.recs`) and sends them as `status` events with a
`ProgramStatus` (state, kind, progress and the words) as JSON, or `""`
once the records are gone; a `Cell` carries the same as `program`, so a
page drawn afresh shows it; `env.Proc` gains `Status`; `notebook.Waiting`
and `ui.Tab.Waiting` mark the tab and the title, redrawn only when that
flips. `termstatus.Summary` and `Root` are the words and the root record,
shared with the TUI. mdsh-gui is not a terminal program, so it forwards
nothing.

Code: `notebook/status.go`, `notebook/terminal.go`, `notebook/live.go`,
`ui/tab.go`, `ui/window.go`, `web/src/app.ts` (`onProgramStatus`),
`web/src/history.ts` (`programChip`), `web/src/procs.ts`,
`web/src/window.ts`.

## Step 5: `mdsh ctl status` for scripted blocks (built)

`mdsh ctl status` had `--step N --of M TEXT`. It takes `--state`
(`working`, `blocked`, `done`, `error`) and, with `blocked`, `--kind`
(`permission`, `question`, `auth`), so a plain `sh` block on a pipe gets
the same chip as a tty block's program. `run.Progress` carries the
state, kind and percentage, and `Progress.Report()` is the record it
stands for; `Said()` tells a report with a state from plain progress.

- Plain progress (`mdsh ctl status TEXT`) is as before: the run's root
  record goes `working` with the block's step of its count, and the CLI
  prints the line. It shows in the card's chip too now.
- With `--state`, the report is the block's own record: `mdsh` and `mdsh
  -i` send it up as a child under the block's name (`Tracker.Child`), as
  step 3 does a tty block's program's, and clear it when the block ends
  (`Tracker.ClearChild` on Done). The card's chip, the Processes list,
  the GUI's tab mark and window title treat it as a program's report
  (`tui.Model.ctlRecs`, `notebook.ctlStatus`).
- A report written on a block's pipe (OSC 7501) is read the same way:
  `termstatus.Stripper` sits before the overstrike line buffer in
  `run.runBlock`, takes the sequences out of the output and reports
  them; the feature query gets no answer, a pipe being no terminal. A
  background block's output is kept whole by env until it ends, so its
  reports are only stripped (`termstatus.Strip`), and such a block
  should call `mdsh ctl status`.

Code: `ctl/ctl.go` (`StatusArgs`), `run/ctl.go`, `run/run.go`,
`run/background.go`, `cmd/mdsh/ctl.go`, `cmd/mdsh/status.go`,
`tui/status.go`, `notebook/notebook.go`, `termstatus/strip.go`.

## Step 6: ConEmu progress (OSC 9;4) drives the chip (built)

Build tools and package managers (cargo, winget, npm) send `OSC 9 ; 4 ;
state ; percent ST`, which Windows Terminal, Ghostty and VS Code show as
a progress bar, and few send 7501 yet. The scanner from step 2 reads it
as a report on the root record (`termstatus.ProgressReport`): 1 is
working with the percentage, 3 working with none, 4 (paused or
warning) working with the percentage, 2 error, 0 (hidden) idle, which
the program's end drops like any idle. Nothing else changes: the record
goes through the same store, the same chips in `mdsh -i` and mdsh-gui,
and `mdsh -i` forwards it as the block's child record. The sequence
passes through to the terminal unchanged, as everything does. A report
on a pipe is left alone, since programs send 9;4 only to a terminal.

Code: `termstatus/scanner.go`, `termstatus/parse.go`.

## Not now

- Markers for blocked moments in the cast player: casts keep the raw
  bytes, so the reports are there. Skip until asked.
- ~~OSC 9;4 (ConEmu progress)~~: built, see step 6.
- OS notifications on blocked in mdsh-gui, as a setting, after the
  chips exist. (`mdsh -i` already asks its terminal for one: see
  Notifications below.)

## Notifications from `mdsh -i` (built)

The same moments step 1 reports also ask the terminal for a desktop
notification, through package `termnotify`, since a terminal that shows
7501 is rare and a notification is not: OSC 99 on kitty, OSC 9 on iTerm2,
WezTerm and Ghostty, OSC 777 on foot, a bell elsewhere, wrapped in tmux
passthrough under tmux (where tmux is asked what the outer terminal is
and whether `allow-passthrough` is on; without it, a bell). It sends when
`statusAsking` reports a new blocked state, and when a run of 10 seconds
or more ends, either only once no key was pressed for 10 seconds.
`MDSH_NOTIFY` picks the sequence or turns it off. Step 3 should call the
same `notifyWaiting` when a block's own record turns blocked, so a
`terraform apply` waiting in a tty card notifies like a confirm does.

## Caveats

- Terminal support is Ghostty (via libghostty, PR #14560) and the
  author's Rex. Nothing from iTerm2, kitty, WezTerm, Terminal.app or
  Windows Terminal yet. A terminal that doesn't know the sequence ignores
  it, so reporting costs nothing elsewhere.
- Program support is proof-of-concept forks of Terraform, Claude Code,
  Codex and Homebrew, so steps 2 to 4 show little until programs in
  blocks emit. That is why step 1 and `ctl status` matter first.
- The spec is the author's revision 0.4 and still moving (0.4 removed
  terminfo). Parse tolerantly, as it says: unknown keys ignored, malformed
  pairs skipped.
- tmux drops an OSC it doesn't know. mdsh under tmux reaches the outer
  terminal only with `allow-passthrough on` and DCS wrapping, which mdsh
  doesn't do (nor for OSC 52). A program inside tmux inside a tty block
  has the same problem. Unsupported, and said so.
