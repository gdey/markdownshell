# mdsh design spec

## Overview and goals

mdsh turns a markdown file into a runnable script: labeled code blocks run in order, and their output lands back in the markdown. Think of a Jupyter notebook whose file format is plain markdown.

Everything is written in Go, as one core library with three front ends built on it:

| Piece | What it does | When |
| --- | --- | --- |
| Library | Parse, run, render. All logic lives here. | v1 |
| CLI | `mdsh run file.md`: execute mode | v1 |
| TUI | Interactive mode: run blocks as you go | v2 |
| GUI | Desktop or web front end on the same library | Later |

**v1 goals**

- A markdown file with `sh` blocks runs end to end from the command line.
- Blocks can share a session or run in their own sub-env, set per block.
- Output can be printed as markdown or written back into the file.

**Not in v1:** the GUI, running languages other than `sh`.

## Document format

Per-block options sit in the fence's info string (Pandoc-style attributes), document-wide options sit under an `mdsh:` key in YAML front matter, and output goes in an `output` fence right below its block.

````markdown
---
title: Build notes
mdsh:
  shell: /bin/sh
  on_error: continue
  step: false
  interpolate: true
  show_stderr: false
  fold_output: 25
  terminal:
    cols: 100
    rows: 30
  env:
    share: [GOPATH]
---

```sh {#setup}
export GREETING=hello
```

```sh {#build env=build share=GREETING}
echo "$GREETING from a sub-env"
```

```output {for=build exit=0}
hello from a sub-env
```
````

**Rules**

- **Label:** `#name` gives a block an id. Ids must be unique. Saving the file (`-w`, or a save in the TUI or GUI, but not `-o`) writes `#block-<uuidv7>` into each runnable block that has none, and moves what named its old id along: its saved output, output copies, tapes, placeholders and conditions, and its files in `<doc>.assets/`. Until then an unlabeled block is `block-N` by position. Messages name a block whose id mdsh made up by its line.
- **What runs:** every block whose language mdsh knows: `sh` and `zsh`, run in a shell, `http`, a request mdsh makes itself (see HTTP blocks), and `octave`, Octave code mdsh runs itself (see Octave blocks). Other languages are left alone. `skip` turns a block off.
- **Front matter:** standard YAML front matter at the top of the file. mdsh reads only the `mdsh:` key, so `title`, tags and other tools' keys live alongside it. A shebang line may come before the opening `---`. Block attributes override it.
- **Output block:** language `output`, carrying `for=<id>` and the exit code. A block in a list item or block quote gets its output inside the same container. stderr gets its own `output {for=<id> stream=stderr}` fence when shown (see Stderr). On a re-run mdsh replaces the old output, so the file stays stable. If output contains backticks, mdsh uses a longer fence. An `output` fence that isn't right after its block is a copy that mdsh refills (see Output copies). Each output a run writes carries `at=`, when the run started, in UTC to the second (`at=2026-11-13T19:08:00Z`): on the stdout fence, or on the stderr fence when there is no stdout part, and as `at="…"` on a region's opening line (`<!-- mdsh:output for="id" at="…" -->`). It changes only when the block runs again; an output without it, as an older mdsh wrote, is read as before.
- **Unknown attributes** are kept untouched, so files stay friendly to other tools.

Block attributes in v1:

| Attribute | Meaning | Default |
| --- | --- | --- |
| `#id` | Block name | `block-<uuidv7>`, written on save |
| `skip` | Don't run | off |
| `run=COND` | Run only if COND holds; `run=once` only while the block has no output | run |
| `show=COND` | Print the code only if COND holds | shown |
| `show-output=COND` | Print the output only if COND holds | shown |
| `show-stderr[=COND]` | Show stderr | front matter `show_stderr`, else only when the block fails |
| `collapse[=COND]` | In mdsh-gui, open with the code folded to one line if COND holds | expanded |
| `collapse-output[=COND]` | In mdsh-gui, open with the output folded to one line if COND holds | folded when longer than front matter `fold_output` (25 lines; 0 never) |
| `history[=N]` | Keep the outputs of the N most recent earlier runs under the current one, newest first (see Output history); bare uses the front matter's `history:`, else 10 | off |
| `nosave` | Saving keeps what the file holds: the block's output, or a textbox's text or a choice's picks, lives in the session only. On an `output` fence, keeps that fence | off |
| `links` | Make web addresses (`http:`, `https:` and `mailto:` only) in the block's output clickable: links in mdsh-gui, OSC 8 hyperlinks in `mdsh -i`. Commands typed in History get it | off |
| `secret` | The block's code and output hold a secret: mdsh-gui masks them, in the rendered view and in the source pane, until you show them with the card's eye button, and `mdsh -i` until you press `x` on the block. Copying still works. Reports print its code and output as `(secret)` unless `--show-secrets` is given. It implies `nosave`, so the output isn't saved to the file. A block whose code names a variable set with `mdsh ctl set --secret` has its output masked without it | off |
| `env=<name>` | Run in a named sub-env; `a/b` stacks `b` on `a` | top-level env |
| `share=A,B` | Exported vars a new sub-env gets from its parent, besides PATH, HOME, USER and the rest of the base set; empty for just the base set | front matter `env.share`, else all |
| `wd=<dir>` | Run in this directory, relative to the document's folder (`~/` is home); once the block ends, failed or stopped too, the shell goes back to where it was, `OLDPWD` included. A directory that isn't there fails the block before it runs. A `background` block's `cd` is its own anyway | the shell's directory |
| `on_error=stop` | Stop the run if this block fails (`continue` overrides front matter) | front matter `on_error` |
| `depends=A,B` | Blocks to run first, in order; each that hasn't run this session is asked about | none |
| `always` | As a dependency, run again each time a block that depends on it runs, even if it already ran this session | off |
| `confirm[="question"]` | Ask before running: run the block or stop the run | off |
| `timeout=30s` | Interrupt the block after this long, as ctrl+c would, and stop the run; the shell and what blocks set there stay. A block that won't stop is killed with its shell 5s later on the command line; mdsh-gui and `mdsh -i` ask first. A `background` block is killed alone | none |
| `background` | Start the block and go on to the next; its output is kept apart, and the run waits for it at the end | off |
| `tty` | Run on the terminal, for commands that need one (`docker run -it`); the session is saved as an asciinema cast, which mdsh-gui plays | off |
| `frame=N` | With `tty`, the frame of the GIF that still views (PDF, and later the TUI and GUI) show, counting from 1 | the last |
| `out=text\|markdown\|image[:path]\|screenshot[:path]\|file[:path]` | How output is inserted | `text` |
| `raw` | On an `http` block, save the response body as it came instead of pretty-printing JSON | off |
| `embed=inline` | With `out=image` or `out=screenshot`, write a data URI instead of a file | off |

**Output kinds (`out=`).** `text` fences the output. `markdown` inserts it raw, between `<!-- mdsh:output for="id" -->` and `<!-- /mdsh:output -->` so a re-run can replace it. `image` expects stdout to be image bytes (PNG, JPEG, GIF, SVG) and fails otherwise. `screenshot` draws stdout as a terminal-style image (ANSI escapes dropped), as SVG by default or PNG when the path ends in `.png`; PNGs use the bundled Go Mono font so they look the same everywhere. For both, mdsh saves the image to `<doc>.assets/<block-id>.<ext>`, and inserts a markdown image link between the same markers. `out=image:plots/sales.png` picks the path, relative to the document; `out=image:res://sales.png` is `<doc>.assets/sales.png`, as for includes. The path must stay inside the document's root, as for includes, and a symlink at it is replaced, not written through. Files beside the doc are the default because GitHub doesn't render `data:` image URIs; `embed=inline` writes a data URI anyway for viewers that do. Showing images inline in terminals that support it (kitty, iTerm2, sixel) is planned, not built. `file` writes stdout to `<doc>.assets/<block-id>.log`, or the path `out=file:path` names under the same rules, and the output fence is an include of it: `output {for=id exit=N [exited] [truncated] at=… <include file=res://id.log …}`. mdsh writes `for=`, `exit=`, `exited`, `truncated`, `at=` and `<include file=` on every run and keeps the fence's window attributes (`from=`, `to=`, `match=`, `before=`, `lines=`, `until=`, `number_on`), checked as an include's are; with none, the body is the file's first `fold_output` lines (all of it for `fold_output: 0`). Copies refill the same way, each keeping its own window attributes. The file is written whenever the block ran, failed or not, and only when its bytes changed; output past 16 MB is cut at the last whole line and the fence marked `truncated`. stderr stays in its own fence. A `nosave` block writes no file: the window shows from memory. `secret`, `tty` and `http` blocks can't have `out=file`, a parse error. When a block with `out=file` ends, every include block whose `file=` is that block's file is read again, wherever it is. `history=N` renames earlier runs' logs as it does images and points their fences at them; naming an unnamed block renames its default log and rewrites `res://<old>.` in its output fence and copies.

**Output copies.** The output right after a block is its output: mdsh replaces it on every run, reads `exit=` from it, and adds one there if it is missing. An `output {for=id}` fence anywhere else, or an `<!-- mdsh:output for="id" -->` region (for `out=markdown`, image and recording output), is a copy: like a `{{$VAR}}` placeholder, mdsh refills it with block `id`'s output on every run, so a summary near the end of a document can repeat what an earlier block found. A copy with `stream=stderr` gets the stderr fence instead, shown by the block's usual rules. The output right after a block holds at most one stdout part and one stderr fence; a second one is a copy too. A copy is rewritten whole, keeping its own place, list item or block quote, and mdsh writes the kind of output the block has now (a fence or a region) whatever kind the copy was. When the block doesn't run (skipped, `run=` false, `--only`, an earlier stop, `--no-run`) the copy keeps what it holds. When the block has nothing to show for that part (no stdout, or stderr hidden), write-back stores an empty copy so a later run can fill it, and printing leaves it out. Copies are output: `--hide-output` and the block's `show-output=` hide them when printing. A copy whose `for=` names no block is left as it is and mdsh warns about it. While mdsh prints as it runs, a copy above its block is printed before the block runs, so it shows what it held; `-w`, `-o` and `--pdf` are always up to date.

**Output history (`history=N`).** `history=N` on a block keeps the outputs of its N most recent earlier runs under its current output, newest first; bare `history` keeps the front matter's `history:` (`mdsh: history: N`), else 10, and `history=0` or no attribute keeps none. Each earlier run is an output fence or region marked `history=K`, K counting back from 1, with its stderr fence, if any, marked the same: ```` ```output {for=check exit=7 history=1 at=…} ```` or `<!-- mdsh:output for="check" history="1" at="…" -->`. They must come right under the block's output, in order; one anywhere else, or out of order, is a parse error. They are part of the block's output, so moving, deleting and renaming the block carry them along, and Clear output removes them with the current output. Printing (`mdsh notes.md`, mdsh-gui's cards, `mdsh -i`) shows the current output only; write-back keeps the earlier runs. `--history` prints them too, as do `--html` and `--pdf` with it, and the Earlier runs switch in mdsh-gui's and `mdsh -i`'s Report forms: each under the current output, newest first, under an italic line, `*Run 1 back, 2026-11-13 19:08 UTC, exit 7*`, with no exit for markdown, an image or a recording that didn't fail. A run's earlier runs count the output it replaced as Run 1 back, as write-back would. Each run of the block pushes the output the file holds down as `history=1`, the others down one, and drops those past N; every run counts, even one with the same output, and one that shows nothing is kept as an empty fence with its `at=`. Saving also holds the earlier runs to N, and renumbers them, for a block that didn't run, so lowering N or dropping `history=` trims them. An image, screenshot or recording pushed down is renamed `<name>.<at>.<ext>` (`at` without its colons, `earlier` for output without `at=`), as `d.md.assets/check.2026-11-13T190800Z.svg`, just before the run writes the new one, and its link follows; the current output keeps its path. Only files mdsh writes for the block (its default asset, or its `out=` path, and a GIF's cast) are renamed, and the files of earlier runs a save drops are deleted. mdsh-gui writes each run into the document as it ends and pushes it once. mdsh-gui draws the earlier runs folded under the card's output, as a line saying how many there are; opened, each shows its time and exit status, with a button to copy it and one to delete it, which numbers the rest again. Clear earlier runs, beside the output's trash, takes them all and keeps the current output; both are edits Undo takes back, and saving deletes the files of the runs they took. Saving a block whose `history=` keeps fewer runs than it has warns in the console. `mdsh -i` shows a dim line under the output saying how many there are; `b` on the block shows each under a line with how far back it is, its exit status and its time, and `b` again hides them. Both write each run into the document as it ends, so several runs before a save each keep the one before, and `mdsh -i` says in its footer when saving drops earlier runs past a lowered `history=`. See [output-history/design.md](output-history/design.md).

**Conditions.** A condition is `{{$VAR}}` (mdsh's environment, if exposed; see Placeholders), `{{#block/env(VAR)}}` (a block's variable, from this run or a value stored in a placeholder), `{{#block/?}}` (a block's exit status), `{{$?}}` (the exit status of the last block before this point that ran), `{{#block/ran?}}` or `{{$ran?}}` (`true` if the block, or the last runnable block before this point, ran; `false` if it was skipped), true unless empty, `0`, `false`, `no` or `off`. `!` negates it, `==value` and `!=value` compare it as a string, and `true`/`false` are constants. `once`, allowed only in `run=` (anywhere else it is a parse error), holds while the block has no output: none saved after it in the file (an empty output counts as output) and no run of it earlier in the same session (`mdsh -i`, mdsh-gui). A skipped `once` block keeps its saved output, and running it by hand ignores `once` like any `run=`. Conditions drive `run=`, `show=`, `show-output=` and `show-stderr=`, and sections: everything between `<!-- mdsh:if COND -->` and `<!-- mdsh:end -->` lines (prose, blocks and output) is printed only when COND holds. Sections nest; the marker lines are never printed. A `<!-- mdsh:collapse -->` line, or `<!-- mdsh:collapse COND -->`, makes mdsh-gui open with the heading section it is in folded, from the heading above it down to the next heading of the same or a higher level; it is never printed either. `collapse=`, `collapse-output=` and `mdsh:collapse` only set how mdsh-gui first draws the file. Folding by hand there writes a bare `collapse` or `collapse-output`, or an `mdsh:collapse` line right under the heading, and unfolding takes them out; a fold set by a condition is left as it is. A block without `collapse-output=` whose output shows more lines than the front matter's `fold_output:` (25 when unset; `0` turns it off) opens with its output folded; unfolding it by hand writes `collapse-output=false` and folding it again takes that out, so it stays open only once someone opens it. Only `run=` changes what runs; the others change what is printed, and write-back keeps everything. In `run=`, `{{$?}}` is the previous block's status; in the display attributes, which are checked after the block runs, it is the block's own. `{{$ran?}}` follows the same rule. `err?` is another name for `?`; a status is true when non-zero, so `{{$err?}}` reads as "it failed". Block facts end in `?` so they never clash with shell variables. A block mdsh couldn't run (an mdsh error) has status 1. Use cases: a runbook whose diagnostics show with `DEBUG=1`, a cleanup that runs only after a failure, output shown only when a block fails, install steps shown only for the detected OS, output with secrets hidden unless asked for.

**Session-only values (`nosave`).** A runnable block, textbox, choice or `output` fence marked `nosave` keeps its value out of the file. The session uses the live value: a `nosave` block runs and shows its output, conditions, placeholders and `ctl get` see its variables, and typing in a `nosave` textbox or picking in a `nosave` choice changes `$MDSH_VAR_name` for every block that runs afterwards. Write-back (`-w`, `-o`, `mdsh -i` and mdsh-gui saving) leaves the fence as the file has it: the output after a `nosave` block, every `output {for=id}` copy of it and every `{{#id/...}}` placeholder keep what they hold, as for a block that didn't run; a textbox's body and a choice's `[x]` marks stay as written, and a `{{$MDSH_VAR_name}}` placeholder of a `nosave` input is stored bare. `nosave` on an `output` fence keeps that one fence, whether it is the output right after its block or a copy, while the block's other output is written as usual. The file's body is a `nosave` input's value until something changes it, so it can hold a default. In mdsh-gui, typing in a `nosave` input doesn't mark the file changed and isn't an undo step, and a `nosave` card carries a *session only* badge. Clear output still clears a `nosave` block's stored output, since that edits the file. A `nosave` block never gains saved output, so `run=once` on it means once per session. `mdsh ctl set` may set the variable a `nosave` input binds, which the input then shows; on any other input it is refused as before. Copies of an input must agree on `nosave`, or the later one isn't a copy.

**Includes.** A block with the bare attribute `<include` holds lines from another file: `file=` (required, relative to the document's directory, or `res://name` for `name` in the document's assets folder, `<doc>.assets/name`; a `res://` path must stay inside that folder), `from=` and `to=` (line numbers counted from 1, inclusive; `from` defaults to the start, `0` meaning the same, and `to` to the end of the file) and `number_on` (show each line's number in the file). The window can be picked by content instead: `match="re"` starts at the first line matching a Go (RE2) regexp, matched against the line without its line end; `symbol=Name` is the definition of `Name`. In Go (the fence's language, or a `.go` file under a plain fence) it is found with `go/parser`: a function, a method as `T.Method` or `(*T).Method`, a type, a const or a var; with its doc comment unless `comment=false`; in a grouped declaration, the spec's own lines and its comment. Other languages, and Go that doesn't parse (with a warning), are read with the Chroma lexer for the fence's language, else for the file's name: the start is the first token equal to `Name` that the lexer marks as a function or class name, that follows a definition keyword (`class`, `const`, `def`, `enum`, `fn`, `func`, `function`, `interface`, `let`, `module`, `struct`, `sub`, `trait`, `type`, `union`, `var`), that is a YAML key, or that is a shell `name() {`; the end is the line of the brace closing the first `{` after it at bracket depth 0, the line of a `;` before any `{`, or for Python, YAML, CoffeeScript, Nim and Haskell (and when no `{` starts on the head's line or the next) the last line indented deeper than the start, plus a closing `end`, `}`, `fi`, `done` or `esac` as indented as the start. Comment lines right above the start (`comment=false` drops them) and decorator or attribute lines are kept. `A.b` is `b` inside a definition of `A`, Rust's `impl A` included. The first in file order wins when several share the name, with a warning. No lexer for the file is a no-match warning. `before=N` adds N lines above the start, clipped at the top; `lines=N` shows N lines from the start; `until="re"` ends at the first line at or after the start matching `re`, else the end of the file. `match=` and `symbol=` exclude each other and `from=`/`to=`; `lines=` excludes `until=` and `to=`; `nth=` is reserved. A `match=` or `symbol=` that finds nothing is not an error: the body is empty and mdsh warns. Numbering starts at the window's first line. The fence's language is the language. mdsh reads the file on every run, again when the run reaches the block (so it sees what blocks above it wrote), and writes the lines into the block's body, printed and on write-back, using a longer fence if the lines would close it; the body is mdsh's, so hand edits are replaced. `number_on` is a display hint: printed markdown prefixes the numbers, write-back stores the plain lines, and the TUI or GUI may number them their own way. An include block never runs, whatever its language, and has no name: `#id` and the step attributes (`env=`, `share=`, `run=`, `confirm`, `timeout=`, `background`, `tty`, `out=`, `on_error=`, `show-output=`, `show-stderr=`) are parse errors on it, placeholders can't name it, and it doesn't count toward `block-N`. Includes are content, not steps, so `--only`, a stop or the hide flags don't affect them. `skip` keeps the stored lines and `show=` hides the block; a missing file or a range past the end is an mdsh error, shown below the block. The file must be a regular file of at most 16 MB inside the document's root: the document's own folder, or a folder under it, whether or not it is in a repository. A hidden file or folder (a name starting with a dot, such as `.env`, `.ssh` or `.git`, at any depth below the root) counts as outside, since those hold keys, tokens and settings, and hooks that run later. Symlinks are resolved first, so one can't point out. `--allow-outside` lifts the root, for documents you trust; mdsh-gui asks once per document, listing the files outside the root, remembers the answer until that list changes, and lets out only the files listed. The same root holds `out=` files and the images HTML and PDF reports read; casts wider than 1000 or taller than 500, or with more than 100,000 writes, are refused.

**Terminal blocks (`tty`).** A block marked `tty` runs on a terminal, in its env's shell like any other block, so programs that need one (`docker run -it`, `ssh`, `sudo`, an editor, a REPL) work. Each shell of a document with `tty` blocks gets a pseudo-terminal of its own as its controlling terminal (it starts in a session of its own); a `tty` block's stdin, stdout and stderr are that terminal, and mdsh sits between it and the real one, like `script(1)`: mdsh's terminal goes raw, keys pass through, window size changes are passed on, and ctrl+c reaches the running command through the pseudo-terminal rather than mdsh. Ctrl+c ends the command, and the rest of the block goes on. Afterwards mdsh restores both terminals' settings. Everything the block shows is recorded with its timing and saved as an asciinema cast (asciicast v2, one JSON line per write), which is the block's output: it is saved like `out=screenshot`, to `<doc>.assets/<block-id>.cast` (`out=recording:path` picks another path; `embed=inline` makes it a `data:application/x-asciicast` URI), and linked between output markers as an image. mdsh-gui plays it in the block's card, with play and pause, a scrubber, and a step to the previous or next frame; text on its screen can be selected and copied, and its copy button puts an animated GIF of the recording on the clipboard (on macOS; elsewhere the screen's text). A frame is what the screen shows after a run of writes less than 100ms apart; a write that changes nothing on screen makes no frame. For viewers that can't play a cast, such as GitHub, a path ending in `.gif` asks for an animated GIF instead, played from the cast through a terminal emulator: the same frames, idle stretches capped at 2s, the last frame held 3s before it loops, and rows the session never reached left off. The cast is still saved, beside the GIF with a `.cast` extension (with `embed=inline`, at `<doc>.assets/<block-id>.cast`). An HTML report puts a GIF made from the cast in the page, so it plays without a script. A session that shows nothing saves nothing. Still views can't animate, so the PDF shows the last frame, or frame `N` (counting from 1) with `frame=N`, written into the link as `#frame=N`; a frame past the end is the last. mdsh-gui's player opens at that frame, and writes `frame=N` to the block where you leave its head (taking it out at the last frame), so the file opens there again; `mdsh -i` previews the last frame. The block's exit status and variables count as usual. Without a tape (below), with no terminal (cron, CI, a pipe with no controlling terminal), or when mdsh is in the background, the block fails with an mdsh error. `--yes` doesn't change this: it answers mdsh's questions, not the block's own prompts. A block without `tty` that opens `/dev/tty` itself gets the shell's pseudo-terminal, which nobody is typing at, so it should be marked `tty`. A program on the block's terminal in mdsh-gui or `mdsh -i` can report what it is doing with OSC 7501 (see Terminal status); mdsh keeps its records as a terminal would, answers the feature query, and drops the working and blocked ones when the block ends. `mdsh -i` shows the report after the card's running badge ("terraform waiting: permission Apply?"), in the Processes panel and, for a command typed in History, on the pane's bar, and sends it up to its own terminal as a record under the block's name.

**Background blocks (`background`).** A block marked `background` starts in its env's shell the way `block &` would, and the run goes straight on to the next block. It runs in a subshell, so it sees the shell's variables, functions and working directory, but what it sets (variables, `cd`, `exec` redirections) stays its own, and placeholders can't read its variables. Its stdin is `/dev/null`. Its stdout and stderr go to files of their own, not the shell's output, so nothing it prints lands in another block's output; mdsh shows them under the block once it ends, by the usual rules. Its process ID is in the shell variable `MDSH_BG_<id>` (the id with anything but letters, digits and `_` turned into `_`), so a later block in the same env can `wait "$MDSH_BG_reader"` for it and get its exit status. mdsh checks for background blocks that have ended before each block it runs, and before a block's `run=` is checked, so `{{#id/?}}` is its exit status once it has ended (and 0 while it runs). `timeout=` counts from the block's start and kills just that block and the processes it started, not the shell, and the run goes on; the block's status is -1 and it fails with "timed out". After the last block (or a stop), mdsh waits for background blocks still running: until their `timeout=`, or for 5 seconds if they have none, and then kills them, keeping the output they had written. A background block that fails doesn't stop the run, even with `on_error: stop`, since later blocks have already run. A background block marked `tty` runs on a pseudo-terminal of its own, which mdsh-gui, `mdsh -i` and `mdsh --serve` draw in its card while other blocks run, with keys typed there going to it; on the command line, with nobody at a terminal, it fails with an mdsh error, and a tape for it is a parse error. Since a program such as an editor or `ssh` needs that terminal to be its controlling terminal, the block can't be a subshell of the shell, which is in the shell's session: it runs in a new shell of the same kind (`shell:`), in a session of its own, that first takes on the shell's state. Exported variables reach it through its environment; the other variables, the positional parameters, the working directory and the options `set -a`, `-f`, `-C`, `-x`, `-u` and `-e` are written out by the shell and read back (the file holding them is removed once read), and in bash and zsh so are functions, aliases and `shopt`/`setopt` options, without the shells' own special and read-only variables, `COLUMNS` and `LINES`. `TERM` is `xterm-256color`. It isn't the shell's child, so `wait "$MDSH_BG_<id>"` can't wait for it, though `kill` can reach it. It isn't waited for at the end of a run, since someone is at it: it runs until it ends, is stopped, its `timeout=` passes or the session closes. When it ends, its session is recorded like a `tty` block's, and Processes lists it under its env's shell. A syntax error is reported like any block's and nothing starts. A plain `&` job in a block still works, but it writes to the shell's output, so what it prints after its block ends shows up under whichever block is running then, or is lost between blocks. While mdsh prints as it runs (`confirm` or step mode), a background block that ends after later blocks were printed has its output printed then, under its name. [examples/fifo](../examples/fifo) uses background blocks to hand data between blocks through named pipes.

**Textboxes.** A `textbox` fence holds text typed in an interactive view rather than code: ```` ```textbox {#host lines=1 placeholder="Which host?"} ````. The body is the text. `lines=N` is the most lines it holds (1 or less is one line, the default), `lines=fit` holds any number in a box as tall as the text, growing and shrinking as it is typed, and `placeholder=` is shown while it is empty, in interactive views only. mdsh-gui draws it as a box to type in and writes what is typed into the body, with a longer fence if a line would close it; a grip under the box makes it taller, for as long as the window is open (the file keeps its `lines=`); everywhere else it prints like any code block. A textbox never runs and counts toward `block-N` like any block. `show=` hides it; the step attributes mean nothing on it.

**Choices.** A `choice` fence lists options as task list items, and the checked ones are chosen: ```` ```choice {#env mode=radio var=env} ```` with `- [ ] staging` and `- [x] prod` as its body. `mode=dropdown` (the default) picks one from a dropdown, `mode=radio` one of a group of radio buttons, and `mode=multi` any number of checkboxes; `placeholder=` is what a dropdown shows while nothing is chosen. mdsh-gui draws the control and writes the picks back as `[x]` and `[ ]`, leaving other lines of the body alone; everywhere else it prints like any code block. Like a textbox, it never runs and counts toward `block-N`.

**Input variables (`var=`).** A textbox or choice with `var=name` binds `$MDSH_VAR_name` (the name is letters, digits and `_`): a textbox's text without its last newline, or a choice's checked labels, one per line. Every block sees it exported, and conditions and placeholders read it as `{{$MDSH_VAR_name}}` from the document as it is now, so `run={{$MDSH_VAR_env}}==prod` runs a block only when prod is picked. Inputs without `var=` are for display only. Only one input binds a name: the first. A later input with the same `var=` is a copy of it when it is the same control (the same kind, `lines=` or `mode=`, `placeholder=` and option labels, in order), differing at most in what is typed or checked: copies show one value, so the same control can appear in several places, and typing in one or picking in one changes every copy. When the file opens with copies that disagree, mdsh warns about each and mdsh-gui sets it to the first's value, a change Undo takes back; mdsh itself just uses the first's. Any other input with that `var=` isn't a copy: mdsh warns about it, saying how it differs, and ignores its `var=` (mdsh-gui marks it, and it shows with `!` in the outline).

**Tapes.** A `tape {for=id}` fence types the input for the `tty` block `id`, in the input commands of a [VHS](https://github.com/charmbracelet/vhs) tape, so the block runs with nobody at the keyboard: in CI, under `-w`, or to regenerate its recording. `<include file=demo.tape` on the fence reads the tape from a file instead, as for any include, so an existing VHS tape works. A tape has no name and doesn't count toward `block-N`; it must name a `tty` block, and a block has at most one; anything else is a parse error. It prints like any code block, so readers see what was typed, and `show=` hides it. mdsh plays it while the block runs on an 80x24 terminal, whatever the real terminal is, so the recording comes out the same anywhere; if there is a terminal, the session is shown on it too, but keys typed there are not passed on. Commands: `Type "text"` (or `'text'`, `` `text` ``), the keys `Enter`, `Space`, `Tab`, `Backspace`, `Delete`, `Insert`, `Escape`, `Up`, `Down`, `Left`, `Right`, `Home`, `End`, `PageUp`, `PageDown` with an optional count (`Backspace 3`), `Ctrl+X`, `Alt+X`, `Ctrl+Alt+X`, `Shift+Tab`, `Sleep 500ms` (a bare number is seconds), `Wait /regex/` (until the last line, trailing spaces dropped, matches; `Wait+Screen` checks the whole screen; `Wait@5s` sets the timeout; with no regex, the wait pattern), and `Set TypingSpeed`, `Set WaitTimeout`, `Set WaitPattern`. `@speed` after a key or `Type` sets its typing speed for that line. Placeholders in a double-quoted `Type` string, `{{$VAR}}` from mdsh's environment and `{{#block/env(VAR)}}` from an earlier block (exported or not), are filled in as the tape starts, so a password or token is typed without being stored in the document; the recording holds only what the screen shows, so a prompt that turns echo off keeps the value out of it too. A placeholder whose block didn't run is an error. Strings in single quotes or backticks are typed as they are, so `Type '{{$HOME}}'` types the braces. This is mdsh's addition: VHS types every `Type` string as it is. Defaults are VHS's: 50ms per key, a 15s wait timeout and the pattern `>$`. `#` comments and blank lines are skipped, and so are the commands that shape VHS's own recording (`Output`, `Require`, `Hide`, `Show`, `Screenshot`, `Copy`, `Paste`, `Source`, `Env`, and `Set` of anything else, such as `Set Width`, which VHS measures in pixels). An unknown command is an error. Keys go to the block as soon as it starts, before the program in it may be ready, so a tape usually starts with a `Wait` or `Sleep`. If a `Wait` times out, or the block is still running 10s after the tape ends (most likely waiting for input), mdsh kills the block's shell and reports it; what was recorded so far is still saved.

**HTTP blocks.** An `http` fence holds one HTTP request, written the way it goes over the wire, and checks on what comes back, in [Hurl](https://hurl.dev)'s words, so a block can be pasted into a `.hurl` file (design: `docs/http/design.md`). The first line is `METHOD URL`; the lines right after it are headers (`Name: value`); after a blank line comes the body, up to an `HTTP` line or a section. `[QueryStringParams]` (`name: value` lines) adds parameters to the URL, `[FormParams]` sends a form body instead of a body, and `[Options]` takes `insecure: true` (skip certificate checks, like `curl -k`), `follow: true` (follow redirects, which aren't followed otherwise) and `timeout: 10s`. `@file` as the whole body sends a file, relative to the document and inside its root, as for includes. A body that is valid JSON is sent with `Content-Type: application/json` unless a header says otherwise; multipart, XML and GraphQL bodies aren't supported. `HTTP 201` checks the status (`HTTP *` checks nothing). Each `[Asserts]` line is `QUERY [count] [not] PREDICATE [VALUE]`: the queries are `status`, `header NAME`, `jsonpath PATH`, `body`, `regex PATTERN` (its first group, else the whole match) and `duration` (milliseconds), and `count` makes a collection its length; the predicates are `==`, `!=`, `<`, `<=`, `>`, `>=`, `contains`, `startsWith`, `endsWith`, `matches`, `exists`, `isEmpty`, `isNumber`, `isString`, `isBoolean` and `isCollection`. A query's argument and a value may be quoted or bare: `jsonpath $.user == j` and `jsonpath "$.user" == "j"` are the same; a value is read as a JSON literal when it is one. JSONPath covers `$`, `.name`, `['name']`, `[n]` (negative from the end), `.*`, `[*]` and `..name`. Each `[Captures]` line, `name: QUERY`, sets a variable of the block, read as `{{#block/env(name)}}` by prose, conditions and later `http` blocks (no shell sees it); `name: secret QUERY` (or Hurl's `redact` after the query) marks it secret: write-back stores a placeholder for it bare, and its value is masked as `(secret)` wherever the saved response holds it. Placeholders in the URL, headers, parameters, body and check values, `{{$VAR}}` (exposed, as for tapes), `{{$MDSH_VAR_name}}` and `{{#block/env(VAR)}}`, are filled in as the request is made and never stored; one that fills a URL or header with a line break is an error. mdsh makes the request itself with Go's `net/http`, through the system's proxy and certificates, with a 30s timeout unless `timeout=` or `[Options]` says otherwise. The output is the response: the status line, the headers sorted by name, a blank line and the body (JSON pretty-printed unless `raw`; a body that isn't text is described, not shown; past 8 MB it is cut). The values of `Set-Cookie`, `Authorization`, `Proxy-Authorization`, `WWW-Authenticate` and `X-API-Key` are saved as `(secret)`, and front matter `mdsh.http.secret_headers: [X-Session-Id]` adds names to that list (it can't take any off); checks and captures see the real values. The exit status is 0 when every check passes and every capture finds something, else 1, with one line per failure on stderr, such as `assert jsonpath $.user == "j": got "guest"`, so it shows as a failed `sh` block's does. A request that gets no response is an mdsh error. `depends=`, `confirm`, `run=`, `skip`, `timeout=`, `on_error=`, `nosave`, `secret`, `show-output=`, `links` and `collapse-output` work as on a `sh` block; `env=`, `share=`, `tty`, `background` and `out=` are parse errors. `{{#login/json($.token)}}`, `{{#login/header(Content-Type)}}` and `{{#login/status}}` read the last response of http block `login` in prose and conditions (`run={{#login/status}}==201`), as `env(VAR)` reads a shell, and write-back stores the last value in them the same way, except that one reading a masked header or a secret capture's path is stored bare. A JSON value that isn't a string reads as JSON; a header with more than one value reads as its first. They are parse errors on a block that isn't an http block. A request that doesn't read (an unknown method, section or predicate) is a warning when the file opens and the block's error when it runs.

**Octave blocks.** An `octave` fence holds [GNU Octave](https://octave.org) code, which mdsh runs itself with [goctave](https://github.com/gdey/goctave), a pure-Go interpreter built in, so no Octave needs to be installed. Every `octave` block of a document runs in one workspace, in turn, so the variables and functions one block sets are there for the next, as a shell's are; it starts with the first `octave` block a session runs and lasts as long as the session, and a kill (as for a block that won't stop) drops it, so the next `octave` block starts a new one. An octave block's output is Markdown unless `out=` says otherwise: each displayed matrix, cell array, struct or `containers.Map` is a table, each displayed scalar or string `` `name = value` ``, what the block printed stays in fenced `text` blocks, and each figure the block drew or changed is saved as `<doc>.assets/<block-id>-fig<N>.png` and linked under it, all in an output region. `out=text` is what the block printed, in Octave's format, in an output fence, and saves no figures. `out=image` saves the first figure as the block's image, PNG unless the path ends in `.svg`, under the same rules as any `out=image` (path, `res://`, `embed=inline`); a block that draws nothing fails, and one that draws more than one says on stderr which it showed. Figures are PNG so that `mdsh -i` can preview them (as half blocks under the block, and full size with `v` through kitty, iTerm2 or sixel) and PDFs can draw them; `mdsh -i` previews every image a Markdown output links to. Figures stay open from block to block, as in an Octave session, so a later block can `hold on` and add to one, which it then shows again. An error stops the block: its message, with Octave's `error: called from` trace and a last frame naming the block and the document's line, goes on stderr (and out of the Markdown), and the exit status is 1; `exit(n)` ends the block with status `n`. `getenv('NAME')` reads the variables a `sh` block at the top level would get: the front matter's `env.share` and the base set, `MDSH_BLOCK`, `MDSH_FILE`, `MDSH_DIR`, `MDSH_MODE` and the `MDSH_VAR_` ones inputs bind; anything else reads as `""`. Prose and conditions read a variable the block left in the workspace as `{{#calc/env(x)}}`, as for a shell: a string as it is, anything else as `num2str` makes it. Placeholders in the code itself aren't filled in, as in a `sh` block: a value spliced into code could change what it does. The interpreter can't read or write files, run programs or use the network, and each block is bounded: 30 seconds unless `timeout=` says otherwise, 256 MiB of values and 4 MiB of output; past a bound the block fails with an error. Random numbers start from a fixed seed, so a run of the whole document from a new session prints the same each time. `depends=`, `confirm`, `run=`, `skip`, `timeout=`, `on_error=`, `nosave`, `show-output=`, `history=`, `collapse-output` and `out=file` work as on a `sh` block; `env=`, `share=`, `wd=`, `tty`, `background` and `out=screenshot` are parse errors.

**Stderr.** stderr is captured separately and shown in an `output {for=id stream=stderr}` fence only when the block fails, unless `show-stderr=` or front matter `show_stderr:` says otherwise. mdsh's own errors (timeouts, image errors) are always shown.

**Placeholders.** `{{#setup/env(NAME)}}` in the prose stands for the value `NAME` had right after block `setup` ran, exported or not (unset reads as empty). `{{$NAME}}` stands for `NAME` in mdsh's own environment if the person running mdsh exposed it, with `--expose NAME` or by listing it in `$MDSH_EXPOSE` (comma-separated), and the front matter's `env.share`, if any, passes it to blocks; mdsh's own `MDSH_` variables need neither. An unexposed `{{$NAME}}` prints as written and reads as unset; this holds for conditions and tapes too. The list comes from the person, never the document, since a document someone sent could name `GITHUB_TOKEN` in its front matter as easily as in a placeholder. `{{#setup/?}}`, `{{$?}}`, `err?` and `ran?` stand for exit statuses and whether a block ran, as in conditions. mdsh reads each referenced variable from the block's shell once the block finishes. Printed output replaces the placeholder with the value. Write-back (`-w`) keeps the placeholder and stores the value inside it, `{{#setup/env(NAME):"world"}}`, with `"`, `\` and newlines escaped. Values from mdsh's environment are never stored: write-back (`-w`, `-o`, `mdsh -i` and mdsh-gui saving) keeps `{{$NAME}}` bare and drops a value an older mdsh stored. A block that didn't run (skipped, `--only`, an earlier stop) leaves the stored value in place. Placeholders inside fenced or inline code are left alone, and one naming an unknown block is an error. `interpolate: false` under `mdsh:` turns them off.

## Environment model

Each env is one long-lived shell process. Blocks without `env=` all run in the top-level env, so variables, functions and the working directory carry over like lines of one script. A named sub-env is a separate shell stacked on its parent, and only shared vars cross the boundary.

- **Top-level env:** started once per run with the caller's environment, filtered by the front matter's `env.share` list: the base set below and the names the list gives. Without `env.share` it gets just the base set. `share: [...]` brings in everything; `mdsh -i` and mdsh-gui show a banner over such a file ("This file brings in all your environment variables").
- **Base set:** a `share` list (front matter or `share=`) always passes `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `TERM`, `COLORTERM`, `LANG`, `LANGUAGE`, `LC_*`, `TZ`, `TMPDIR` and, on macOS, `__CF_USER_TEXT_ENCODING`, unless it drops one by name (`-PATH`). They tell tools who the user is, where their files are and how to talk to the terminal; none holds a secret, and a block could learn each another way (`id`, `~`, `getpwuid`). Variables that grant access, such as `SSH_AUTH_SOCK`, `DBUS_SESSION_BUS_ADDRESS`, `XDG_RUNTIME_DIR`, `DISPLAY` and tokens, are not in it. A document loaded from a URL (`http`, `https`, `ftp`, `sftp`) gets no base set: its shells see only what it names, and nothing when it names nothing.
- **Sub-env:** `env=build` creates it on first use and reuses it after, so two `env=build` blocks share state. `env=build/test` stacks `test` on `build`. `share=` is read only when the env is created.
- **Down (parent to child):** at creation, the child gets the parent's *exported* vars that pass `share`. `share=...` (or `share=*`) passes all, `-NAME` removes a name (`share=...,-TOKEN`); `share=` (empty) passes only the base set.
- **Up (child to parent):** nothing in v1. Vars only flow down.
- **Never shared:** unexported shell vars, functions, aliases, and the working directory. Every env starts in the document's directory.

**How a block runs in a shell.** mdsh checks the block's syntax with `sh -n` in a separate process (a syntax error in a sourced script would end the shell). It then writes the block to a temp file and sources it with stdin from `/dev/null`, followed by a line that prints a random marker and `$?` on stdout and a marker on stderr. Output up to the markers belongs to the block; the number after the stdout marker is its exit code. stdout and stderr are captured separately.

**Interactive shell (experimental).** With Settings › Shell › Interactive shell in mdsh-gui, or `mdsh -i --interactive-shell`, the top-level env's shell runs interactively (`zsh -i`, `bash -i`, `sh -i`; with Start it as a login shell, `--login-shell`, as a login shell) on a pseudo-terminal of its own, reading the user's own rc files. Small integration hooks, loaded after the rc file, mark each prompt, each command's start and its end with OSC 133 sequences tagged `mdsh`, and write the shell's state (status, working directory, exported variables, jobs) to a fifo at each prompt. A block runs by typing it at that prompt as one line, its status read from the end mark; stdout and stderr are one stream, as on a terminal. The History pane is a terminal on that shell: the shell draws its own prompt and completion and gets every key, so full-screen programs, ctrl+z, `fg`, `bg` and `jobs` work. A command typed there becomes a `#history-N skip links` block when it starts and gets what it showed when it ends: its text as output, or, for one that took the screen, a recording, with `tty` added; a `#` line becomes a note; with recording off it runs without being added. A command stopped by ctrl+z ends its block with `exit=148` (146 on macOS); the pane lists the shell's jobs, and the block that started each has a badge while it lasts. Running a block while a command typed in the pane holds the shell stops that command as ctrl+z would (`SIGTSTP` to its process group), runs the block in the same shell, and brings the command back with `fg`; a command that ignores `SIGTSTP` keeps the shell, and the block fails with "the shell is running a command, which didn't stop as ctrl+z stops it". Alt-click on a block's play button, or cmd/ctrl+alt+enter, runs it in a side shell instead: a scripted shell started from the History shell's exported variables and directory, which leaves the command running and keeps nothing the block sets. Restart Shells names the jobs it would end; the shell's pseudo-terminal closing sends them `SIGHUP`. History blocks of `fg`, `vim` or a stopped command are a record of a session, not steps to repeat: `skip` keeps them out of a whole-file run, and running one again runs it in a scripted shell, where `fg` with no stopped job fails as it would in a terminal. The pane can move to another env the file names (the env menu on its bar in mdsh-gui and `--serve`, `@` in `mdsh -i`; never by selecting a block): that env's shell then starts interactively, from its parent's exported variables filtered by its `share=`, with the rc file, and stays so until the shells restart. An env whose shell already runs scripted needs a new shell, so moving there asks first. A command typed there becomes a `#history-N env=NAME skip links` block. Each interactive shell keeps its jobs and its screen while the pane shows another; the bar lists the jobs of the shell shown, and the menu a count of stopped jobs for the others. Playing a block while a command holds its env's shell stops that command; a command holding another env's shell is left alone. The side shell starts from the block's own env when that env is interactive. See [job-control/design.md](job-control/design.md) and [history-sub-env/design.md](history-sub-env/design.md).

Every block sees `$MDSH_BLOCK`, `$MDSH_FILE`, `$MDSH_DIR`, `$MDSH_MODE`, the `$MDSH_VAR_` variables inputs bind with `var=`, and the script's arguments as `$1`, `$2`, and so on. `$MDSH_MODE` says how the block is being run: `running` from the command line (`mdsh doc.md`, `-w`, `-o`), `interactive` when someone picks blocks as they go (`mdsh -i` and mdsh-gui, including the GUI's run before a report) and `report` for `--pdf` and `--html` and for the GUI's reports. Conditions read it as `{{$MDSH_MODE}}` (whatever mdsh's own environment says), so `<!-- mdsh:if {{$MDSH_MODE}}!=report -->` leaves prose, blocks and output out of reports, and `show={{$MDSH_MODE}}!=report` just a block's code.

**On failure:** a block that calls `exit` ends its shell, so the run stops there. A block whose last command returns non-zero is marked failed and the run continues. `on_error: stop` in front matter, `on_error=stop` on a block, or `--stop-on-error` makes any failure stop the run. mdsh exits 1 if any block failed.

## Run modes

Two modes share one engine: execute mode runs the whole file and prints markdown, interactive mode runs blocks as you enter them and writes output under each one.

| Command | Prints | Changes the file |
| --- | --- | --- |
| `mdsh doc.md` (same as `mdsh run doc.md`) | Full markdown: prose, code, output | No |
| `mdsh --hide-code doc.md` | Prose and output only | No |
| `mdsh --hide-output doc.md` | Prose and code only | No |
| `mdsh --hide-code --hide-output doc.md` | Prose only; nothing runs | No |
| `mdsh --no-run doc.md` (or `-n`) | Prose, code and the output saved in the file; nothing runs. Combines with `--hide-code` and `--hide-output`; `-o out.md` saves the printout to `out.md` (plain markdown), `-w` is an error | No |
| `mdsh -w doc.md` | Progress on stderr | Yes: output rewritten |
| `mdsh -o out.md doc.md` | Progress on stderr | No; writes what `-w` would to `out.md` (new files get the input's mode; image links are relative to `out.md`) |
| `mdsh --pdf doc.pdf doc.md` | Nothing; what it would print is laid out as `doc.pdf` (`-` for stdout). Hide flags and `--only` apply | No; with `-w` or `-o` those files are written too |
| `mdsh --only build doc.md` | That block, plus earlier blocks in its env chain so its state exists | Per flags |
| `mdsh completion bash\|zsh` | A completion script: flags, `.md` files, block ids after `--only` | No |
| `mdsh -i doc.md` | TUI (v2, not built yet) | Yes, as blocks run |

- `confirm` blocks: before running one, mdsh shows its code on the terminal (`/dev/tty`, so piping output still works) and asks `[r]un / s[k]ip / [o]nly run blocks without saved output / [s]top`, using the attribute's value as the question if given. Control characters in the code (escape sequences, carriage returns, C1 controls and Unicode direction overrides; anything but newline and tab) are shown as `^[`, `^M` or `<U+XXXX>` instead of being sent to the terminal, with a warning, so the code on the screen is the code that runs. Printed documents and the TUI show code the same way; write-back keeps it as it is. When mdsh prints the document as it runs, the question still shows the code of a block the document leaves out (`show=`, an off `mdsh:if` section), and the TUI shows a block's code while it asks even when its Code switch is off. Skip leaves the block unrun with its old output and goes on. `o` skips the block and, for the rest of the run, every asked-about block that has saved output, without asking; other blocks are still asked about. Enter means stop. Stopping leaves the block and everything after it unrun, keeps their old output, and exits 0. `--step` or front matter `step: true` asks before every block that would run, as if each were marked `confirm`. With no terminal, the run stops at the block with an error unless `--yes` is passed. The TUI will ask the same question in its own UI.
- `depends=` blocks: before running a block whose `depends=` lists block ids (comma-separated, as `share=` lists names), mdsh first works out the whole chain: the listed blocks in order, each after the blocks its own `depends=` names, up to the top. One that has run in this session (`mdsh -i`, mdsh-gui; for a plain run, earlier in the run) and didn't fail is passed over, along with what it needs, unless it is marked `always` or is stale: an `always` block is asked about again each time a block that depends on it runs, though only once on the way to that one block when several of its dependencies share it. A block that ran is stale when a block its `depends=` names has run again since it started, has had its run forgotten (mdsh-gui's Clear output), or is stale itself; a dependency that never ran doesn't make it stale. mdsh-gui badges a stale card and `mdsh -i` shows `✓ stale`. A background block counts once it has started. A block two others need is listed once. Then mdsh walks the chain from the top down and, right before each block would run, asks `Run <dep> first? [r]un / s[k]ip / [s]top`: run runs it then, as if run by hand (its `confirm` doesn't apply, since the answer is the confirmation), before the next question; if a block that was passed over is stale once the chain has run, mdsh works the chain out again and goes on; skip goes on without it, and the blocks below it are still asked about; stop runs neither it, the rest of the chain nor the block, as stopping at a `confirm` does. If a dependency fails, the block doesn't run: mdsh-gui and the TUI say so, and a whole run goes on or stops as the dependency's `on_error` says, as if it had failed in place. A block run as a dependency isn't run again when a whole run reaches it. A dependency with nothing to run, whose body is only blank lines and `#` comments (a shebang counts as one), and that isn't marked `confirm`, is run without asking, with or without a terminal; the blocks it needs are still asked about as usual. Asking happens only if the block would run, and before the block's own `confirm`, which comes last, right before the block runs. With no terminal, the run stops there with an error unless `--yes` is passed, which runs dependencies without asking. A dependency that is switched off where it stands, marked `skip` or with a `run=` that is false (or `run=once` that has saved output), is asked about instead with `Run <dep> anyway? [r]un / s[k]ip, going on as if it ran / [s]top`, whenever there is a terminal, `--yes` or not, and in `mdsh -i` and mdsh-gui (`mdsh -i --yes` too); skip treats it as done without running it, so the block that needs it still runs. With no terminal it is skipped with a warning on stderr, and the audit log records a `block.skip` with the reason and `depended_on_by`. An id that names no block (or an include, a tape, or a textbox or choice, which never run) is a warning and is ignored, so the document still opens; a block that depends on itself and a cycle (`a` on `b`, `b` on `a`) are parse errors; a dependency in a language mdsh can't run is an error when it's reached.
- `--hide-code` hides runnable blocks only; other code blocks are part of the prose.
- `--color=auto|always|never` controls styling, default `auto`. Auto styles only when stdout is a terminal and `NO_COLOR` is unset; otherwise it prints plain markdown. `--no-color` is short for `--color=never`.
- Execute mode writes to stdout, so `mdsh doc.md > report.md` gives a rendered report.
- `-` reads the markdown from stdin: `cat doc.md | mdsh -`.

**Shebang.** `mdsh file.md` with no subcommand means `mdsh run file.md`, so `#!/usr/bin/env mdsh` works on both Linux and macOS without `env -S`. Arguments after the file name are passed to blocks as `$1`, `$2`, and so on. mdsh skips the shebang line when parsing, drops it from printed output, and keeps it when writing back with `-w`. Trade-off: GitHub shows a shebang line as text and won't treat the front matter below it as front matter.

**Interactive mode (TUI, v2).** You type or pick a block; it runs in its env; its output block appears right under it and is saved to the file. New blocks typed at the prompt are appended to the document as fenced `sh` blocks. Re-running a block replaces its output. A `background` block is tagged `background` and shows as running in the background, with a count in the status line, while other blocks run; its output comes in when it ends, and a run from a block (`a`) waits for it at the end as the CLI does. Quitting kills background blocks still running.

**Terminal status (OSC 7501).** `mdsh doc.md` and `mdsh -i` tell the terminal they run in what they are doing, with the [Program Status Protocol](https://www.superlogical.com/rex/docs/build/program-status): `working` as each block starts, with how far through the blocks the run is (and a block's own `mdsh ctl status --step N --of M` as its progress; a block's `mdsh ctl status --state`, or a report it writes on its pipe, goes up as a record under the block's name instead, cleared when the block ends), `blocked` while a `confirm=`, `depends=`, env.source or `mdsh ctl ask` question waits (`kind=permission`, `question`, or `auth` for a secret answer), `done` or `error` as the run ends, naming the block that failed, `idle` when interrupted or, in `mdsh -i`, at the first key after a result, and `clear` when `mdsh -i` quits. The CLI writes the reports to `/dev/tty`, as its questions go, so a piped or `-w` run still reports and a run with no terminal writes nothing. A terminal that doesn't know the sequence ignores it; Ghostty shows it. tmux drops it unless passthrough is on. `mdsh -i` also sets the window title (OSC 0) to the file in front, `[42%] deploy.md - mdsh` while working, `[running]` without progress, `[waiting]` while blocked, `[failed]`, `[done]` until the next key, pushing the terminal's title first (`CSI 22;0 t`) and popping it on quit (`CSI 23;0 t`). Where the terminal shows ConEmu progress, detected from `TERM_PROGRAM` (`ghostty`, `vscode`), `TERM=xterm-ghostty`, `WT_SESSION` or `ConEmuPID` and never under tmux, both commands send OSC 9;4 with the same state: normal with the percent, indeterminate without one, paused while blocked, error on failure, hidden when done or idle, sent again every 10 seconds while working (Ghostty drops a bar after 15), and hidden when the command exits. Other terminals don't get it, since iTerm2, WezTerm and kitty read OSC 9 as a notification. The other way, a program on a `tty` block's terminal or at the History pane's prompt that reports with the protocol, or with ConEmu progress (`OSC 9;4`), has its state shown on its card in `mdsh -i` and mdsh-gui and passed up under the block's name. See [program-status/design.md](program-status/design.md): the History pane and tty blocks taking reports from the programs blocks run, and showing them on cards.

**Desktop notifications.** `mdsh -i` asks its terminal for a notification when a `confirm=`, `depends=` or `mdsh ctl ask` question starts waiting, and when a run of 10 seconds or more ends (not when stopped with ctrl+c), both only once no key has been pressed for 10 seconds. The title is the file's name; the body is the question, "Finished in 1m 05s", or "<block> failed, exit N". The sequence is picked from the environment: OSC 99 (kitty: `KITTY_WINDOW_ID` or `TERM=xterm-kitty`, sent with `o=unfocused`), OSC 9 (iTerm2, WezTerm, Ghostty), OSC 777 `notify` (foot), else BEL. Under tmux (`TMUX` set), mdsh asks tmux for the client's `client_termname`, `client_termtype` and the pane's `allow-passthrough`, and wraps the sequence in `DCS tmux;` passthrough; with passthrough off it sends BEL, which tmux handles itself. `MDSH_NOTIFY=off|bell|osc9|osc99|osc777` overrides the choice.

## Block languages

v1 ships on `sh` plus a few markdown helpers.

**http** (1.6): one request per block, with Hurl's checks and captures. See HTTP blocks above.

**octave** (unreleased): Octave code run in a built-in interpreter, one workspace per document, with tables and plots in Markdown output. See Octave blocks above.

**sh in v1, with extensions**

- `out=markdown` puts a block's output into the document as raw markdown, so a script can print a table or a list that renders.
- Each shell starts with helper functions: `md_h1`, `md_h2`, `md_h3` (headings), `md_table [-F SEP] [-s N]` (tab-separated lines on stdin, or split on SEP as `awk -F` does; the first line after skipping N is the header) and `md_code LANG` (stdin as a fenced block). They are plain shell functions, so blocks stay valid `sh`.

## Control socket and audit log (partly built)

Built so far: the socket on macOS and Linux, `$MDSH_SOCK` and `$MDSH_TOKEN`, the protocol, `mdsh ctl set`, `unset`, `get`, `status`, `ask` and `confirm` (asked on `/dev/tty`, and in the running block's card in the TUI, mdsh-gui and `mdsh --serve`), and `--audit FILE` for CLI runs and `mdsh -i` with the `run`, `env.start`, `block`, `ctl`, `var`, `ask` and `write` events (and `session` for `mdsh -i`). Not built yet: `check` and `uncheck` (and so the `task` event), the named pipe on Windows (blocks there run without `$MDSH_SOCK`, so `mdsh ctl` exits 3), placeholders reading variables that `set` made, status on the TUI and GUI cards mdsh-gui keeps one per file, in memory, for the Events tab: the last 2,000 events, kept across reloads; it isn't written to a file yet.

A block can talk back to the run that started it with `mdsh ctl`: set variables for later blocks, tick tasks, ask the user a question, and report progress. Every run also writes an audit log of what happened, socket calls included, so a run that `ctl` changed can be reviewed afterwards.

**What ctl can't do.** It can't add, remove, edit or run blocks, and it can't change prose apart from task markers. This keeps the line drawn in [Runnable blocks in generated output](#runnable-blocks-in-generated-output-2026-10-31): you can still read the file and know what can run. A `ctl` call can change *whether* a written block runs, through a variable that a `run=` condition reads, and the audit log records that.

**The socket.** At the start of a run (`mdsh doc.md`, `-w`, `-o`, reports), or of a session (`mdsh -i`, mdsh-gui), mdsh creates a Unix socket in a new temp directory with mode 0700, and removes both at the end. On Windows it is a named pipe, `\\.\pipe\mdsh-<random>`, that only the current user can open. mdsh exports two variables in every block's prelude, whatever its env and whatever `env.share` or `share=` say:

- `$MDSH_SOCK` is the socket's path.
- `$MDSH_TOKEN` is a random token for this run of this block. mdsh uses it to tell which block made a call, including a call from a process the block started in the background. A token stops working when its block ends, or for a `background` block, when that block ends.

**Protocol.** Each call opens a connection, sends one line of JSON, reads one line of JSON back, and closes. `mdsh ctl` is the client that blocks are expected to use. The protocol is versioned so other clients can be written later.

```json
{"v":1,"token":"…","cmd":"set","args":{"name":"env","value":"prod"}}
{"v":1,"ok":true}
{"v":1,"ok":false,"error":"no task matches \"deploy\"","code":2}
```

mdsh handles calls one at a time, in the order they arrive, so calls from background blocks never interleave.

**Commands.**

| Command | Does | Prints |
| --- | --- | --- |
| `mdsh ctl set NAME VALUE` | Sets `$MDSH_VAR_NAME` for later blocks, conditions and placeholders. `-` as the value reads stdin. `--secret` marks it secret | Nothing |
| `mdsh ctl unset NAME` | Removes a variable that `set` made | Nothing |
| `mdsh ctl get NAME` | Reads `$MDSH_VAR_NAME` as it is now, including values set after this block started | The value |
| `mdsh ctl check TASK` / `uncheck TASK` | Ticks or unticks a task in prose or a table cell. `TASK` is a number (as `SetTask` counts them) or a label that must match exactly one task | Nothing |
| `mdsh ctl ask QUESTION` | Asks for text. `--choice a,b,c` limits the answers, `--default V` is used when nobody can answer, `--secret` hides the typing | The answer |
| `mdsh ctl confirm QUESTION` | Asks yes or no. `--default yes\|no` | Nothing; the exit code is the answer |
| `mdsh ctl status TEXT` | Shows progress. `--step N --of M` adds a count. `--state working\|blocked\|done\|error` says what the block is up to, shown as its status while it runs and passed to the terminal under its name; with `blocked`, `--kind permission\|question\|auth` says what it waits for | Nothing |

**Exit codes.** These are the same for every command, so a block can check them with `if` or `||`.

| Code | Means |
| --- | --- |
| 0 | Done, or `confirm` was answered yes |
| 1 | `confirm` was answered no |
| 2 | Refused: bad arguments, an unknown task, a token that has stopped working, or a name that an input binds |
| 3 | Not running under mdsh: `$MDSH_SOCK` is unset or nothing is listening on it |
| 4 | No answer: `ask` or `confirm` with nobody to answer and no `--default` |

`status` is the one exception to code 3. Outside mdsh it does nothing and exits 0, so a script that reports progress still runs on its own.

**Rules for variables.**

- `set` changes the variable for blocks that *start* afterwards, in every env. A block that is already running keeps the environment it started with. It can read the new value with `get`.
- `run=` and other conditions are checked just before their block runs, so they see every `set` made before that point.
- A name that a `textbox` or `choice` binds with `var=` belongs to that input. `set` on it is refused with code 2, since the input's text in the file would otherwise disagree with the variable.
- A `--secret` variable reaches blocks and conditions as usual. Placeholders print it as `***`, and write-back stores `***` in the file, never the value.

**Rules for tasks.** `check` follows the same write-back rules as a click in mdsh-gui. Under `-w`, `-i` and the GUI, the change is saved to the file. Under plain `mdsh doc.md`, it shows in what mdsh prints, and the file is not changed. In the GUI, edits you make by hand are still refused while a block runs; `ctl` edits are the exception, because they go through the session.

**Rules for questions.**

- **With someone to answer:** the GUI shows a dialog, the TUI a prompt, and the CLI asks on `/dev/tty`, as it does for `confirm` blocks.
- **Without:** this means `$MDSH_MODE` is `report`, or a CLI run with no terminal. `ask` and `confirm` take `--default`, and the log records that the default answered. With no default, the call exits 4, and mdsh shows "no answer: QUESTION" under the block as an mdsh error.
- `--yes` answers yes to `confirm` calls that have no default, the same way it does for `confirm` blocks.
- Time spent waiting for an answer counts toward the block's `timeout=`.
- **One list of pending questions.** Every question the session waits on, whether a `confirm` block, a `depends=` question or a `ctl` call, is a pending question with an id (`q1`, `q2`, … in the order asked), so something that answers questions later has one thing to answer. There can be more than one at a time: a `background` block can ask while the run asks about the next block. The `ask` event records the id.

**Status.** In the CLI, the status line goes to stderr; in the TUI and GUI, it shows on the block's card. It replaces the previous status from the same block, and it goes away when the block ends. It is never written to the file.

**Audit log.** `--audit FILE` writes one JSON object per line, in order, for the whole run. mdsh-gui and `mdsh -i` keep a log for each run in the session, and the GUI can save one. Every event has `v`, `seq` (counting from 1), `t` (RFC 3339 with milliseconds) and `event`, plus `block` and `env` when they apply. Events:

- `run.start`: the file, a SHA-256 of its bytes, `$MDSH_MODE`, the flags and arguments, the mdsh version. `run.end`: the exit code and whether the run stopped early.
- `env.start`: an env's shell starting, with its parent and the names `share` let through (names only, no values), and `again: true` when it replaces one that ended.
- `env.end`: an env's shell ending before the session does, so what blocks set there is gone, with the `reason`: `exit` (a block ended it, with its `exit` status), `timeout` (a block's `timeout=`), `stopped` (the run was stopped), `killed` (mdsh-gui's Kill Shell, or ctrl+c twice in `mdsh -i`) or `died` (it was found ended, not by a block's run). A stop or a timeout interrupts the block and keeps the shell, so neither logs `env.end` unless the block won't stop: then `mdsh` on the command line kills the shell 5s later, logged as `timeout` or `stopped`.
- `session.start` (with `lost` when blocks had run in the old shells), `session.end` (mdsh-gui, `mdsh -i`): the file's shells being readied or ended together, with the `file` and the `reason`: `open`, `restart` (Restart Shells, which asks first), `history pane` (the shells need a terminal; it asks first when blocks have run), `save as` and `tty block` (only before any block has run), `run options` and `front matter` (`mdsh -i` too), or `close`. With `mdsh -i --audit`, one log holds every file opened in the session, so each file's events follow its `session.start`; `run.start` names the file or folder given, if any, and `run.end` comes when `mdsh -i` quits.
- `restart.needed` (mdsh-gui): a change that needs new shells (a new `shell:`, `env.share` or `env.source` on reload, a new shell in Run Options, or the first `tty` block) waiting for Restart Shells instead of starting them.
- `args`, `outputs.clear`, `file.changed`, `file.reload` (mdsh-gui): new arguments set in the shells, Clear All Outputs, the file changing on disk, and reading it again. None of these ends a shell.
- `block.start`, `block.end` (with the exit code and the time taken; for an `http` block also the `method`, the `url` as written, placeholders unfilled, the response `status` and each check with `ok`, never headers or bodies), `block.skip` (with the reason: `skip`, `run=` and the value it saw, `once`, `--only`, a stop or a confirm answer; with `depended_on_by` for a dependency marked `skip` or `run=` that was passed over on the way to that block).
- `ctl`: every call, with the calling block, the command, its arguments, the result and the exit code. Refused calls are logged too.
- `var`: a variable changing, with the old and new values and what changed it (`ctl`, an input, a placeholder read).
- `task`: a task ticked or unticked, with its number, its label and what changed it.
- `ask`: the question, the answer, and who answered it (`user`, `default`, `yes-flag`, or `none` for code 4).
- `write`: mdsh changing the file: an output region, a task, an input, a placeholder value, or a History entry.

`--secret` values never appear in the log. Where a value would go, the log stores `{"secret":true,"hmac":"…"}`, an HMAC-SHA-256 keyed with a random key for each run. So you can tell whether two secret values in one run were the same, but a short secret can't be guessed from the log. Answers to `ask --secret` are treated the same way.

**Open questions, with the answers taken for now.**

- Should `check` also reach tasks in a block's `out=markdown` output, as clicks in mdsh-gui can? *For now, no:* `check` reaches tasks in the file only. Output is rewritten on the next run, so a tick there is lost, and a block can print its output ticked in the first place.
- Should `set` on a name an input binds update the input, instead of being refused? *For now, no:* it is refused with code 2, as above. Changing an input changes the file's prose, which `ctl` otherwise can't do.
- Does the audit log need its own viewer in mdsh-gui, or is a file enough? *A viewer:* the Console pane's Events tab shows the file's events in words, and Copy there copies them as JSON Lines, which read with `jq`.

**Built details.** The socket is `ctl.sock` in a directory made by `mkdtemp` with mode 0700; the socket itself is 0600. On Linux and macOS mdsh also checks the caller's user ID (`SO_PEERCRED`, `LOCAL_PEERCRED`) and refuses another user's call. A request line may be at most 1 MiB and must arrive within 10 seconds of connecting. `unset` on a name that `set` didn't make does nothing and exits 0. `get` on a name nothing set prints an empty line. The audit log is created with mode 0600. `block.end` has `exit`, `ms` (the time taken), and `exited` and `error` when they apply; `block.skip` for `run=` has `cond` (as written) and `saw`; a block whose `depends=` failed is skipped with reason `depends` and the block in `failed`. `env.start` has `shared: "all"` when no `share` applies. `write` is one event per save of the document, with `what: "document"`, for now. A `var` event comes just before the `ctl` event for the call that made it, and an `ask` event just before the `ctl` event for its question. `ask` has `id`, `kind` (`ask` or `confirm`), `question`, `by` and `answer` (`null` when `by` is `none`; for `confirm`, `yes` or `no`). Pressing enter takes the `--default` and counts as the user answering. `--yes` gives a `ctl confirm` with a `--default` that default, and does nothing to `ask`. A question whose block ends while it is up, as when its `timeout=` does, is withdrawn: nobody answered it. In the TUI, esc on `ask` gives no answer, and on `confirm` answers no; ctrl+c gives no answer and stops the run. mdsh-gui and `mdsh --serve` ask in the block's card the same way: Esc, or No Answer, gives no answer to an `ask`, Esc on a `confirm` is no, and Stop gives no answer and stops the run. `--choice` answers can't be empty, and a `--default` must be one of them. With a `--secret` ask, its `--default` is stored in the log as a secret too. "no answer: QUESTION" goes to stderr in the CLI, after the block's name, and to the status line in the TUI; `mdsh ctl` prints it on the block's stderr too.

## Go architecture

The runner reports events (started, stdout, stderr, done), and every front end (CLI, TUI, GUI) is a consumer of those events. The parser keeps the original bytes, so writing output back never reformats prose.

| Package | Job |
| --- | --- |
| `doc` | Split a file into shebang, front matter and fenced blocks, byte-exact; parse info-string attributes; attach existing output to its block |
| `env` | Start and drive shell processes; stack sub-envs; apply `share` |
| `run` | Walk the blocks, pick each block's env, emit events, save images |
| `render` | Turn a document plus results into markdown, honouring the hide flags |
| `collection` | Read and check a folder's `.mdsh.yaml` |
| `cmd/mdsh` | The CLI |
| `tui` | Interactive mode (v2) |

**Dependencies.** A hand-written fence scanner instead of a full markdown parser: fences are the only syntax mdsh acts on, and owning the scanner makes byte-exact round trips easy. Fences nested in list items and block quotes are recognised, and their output is written with the same prefix (`> ` or the item's indent) so it stays inside the container. Block quotes inside list items must start within three spaces of the line, tabs don't count as indentation, and lazy continuation lines end a nested fence. Standard library `flag` for the CLI, `gopkg.in/yaml.v3` for front matter, Glamour for terminal styling, Bubble Tea for the TUI.

## Decisions

Settled on 2026-10-27.

- **Which blocks run:** every block in a known language (`sh` in v1); opt out with `skip`.
- **Attribute syntax:** Pandoc-style `{#id key=value}`.
- **Options:** YAML front matter under an `mdsh:` key.
- **Output format:** an `output` fence under each block.
- **Sharing:** vars only flow down in v1.
- **On failure:** continue by default, configurable with `on_error`; an explicit `exit` always stops the run.
- **Shell:** `/bin/sh` by default, `zsh` when the document has any `zsh` block, `shell:` in front matter to change it. `sh` and `zsh` blocks run; every block in a document runs in the same shell.
- **Custom language:** dropped on 2026-10-29. Blocks are `sh` or `zsh`, with the markdown helpers.
- **Confirm:** a `confirm` block asks to run or stop; `--yes` skips the question.
- **Images:** `out=image` for image bytes, `out=screenshot` to draw text output as an image.
- **Conditions:** `run=`, `show=`, `show-output=`, `show-stderr=` and `mdsh:if` sections, driven by `{{$VAR}}`, `{{#block/env(VAR)}}` and the block facts `?` (alias `err?`) and `ran?`.
- **Stderr:** shown when the block fails, hidden otherwise; `show-stderr` overrides both ways.
- **Placeholders:** `{{#block/env(VAR)}}` in prose, on by default, `interpolate: false` to turn off.
- **Output copies:** an `output {for=id}` fence or region that isn't right after block `id` is refilled from it on every run, like a placeholder. Settled on 2026-10-29.
- **Includes:** a block marked `<include` with `file=`, `from=`, `to=` (1-based, inclusive) or `match=`/`symbol=` with `before=`, `lines=` and `until=`, and `number_on`; mdsh writes the lines into the block's body, and the fence's language is the language. Include blocks never run and have no name.
- **Control socket:** blocks talk back to the run with `mdsh ctl` over a socket in `$MDSH_SOCK`, limited to vars, tasks, questions and status; every run can write a JSON Lines audit log. Settled on 2026-10-31; the socket and `set`, `unset`, `get`, `status`, `ask` and `confirm` are built.

## Collections

Settled on 2026-11-01. A folder of runbooks can describe itself so the
GUI's start screen shows it as a collection, with an icon, a color, a background, a description
and tags, instead of a bare folder name.

**File.** `.mdsh.yaml` in the folder. YAML because front matter is
already YAML (`gopkg.in/yaml.v3`); the GUI's own `gui.json` is app state,
not something people write by hand. Hidden, so it doesn't clutter `ls` or
the folder in an editor, and it is never mistaken for a runbook.

```yaml
# .mdsh.yaml
title: Deploys            # shown instead of the folder name
description: Ship, roll back and check the prod stack.
icon: rocket.svg          # an image path, or one emoji: "🚀"
color: "#3b82f6"          # any CSS color: hex, rgb(), or a name
background: banner.png    # image behind the collection's header
tags: [ops, prod]
```

Every key is optional. Unknown keys are ignored, so later versions can
add some. A key of the wrong type is ignored on its own; a file that
doesn't parse, or isn't a mapping, is ignored as a whole and the folder
shows as a plain folder, with a ⚠ whose tooltip says why. A header's
tooltip lists the keys that were ignored. Tags are made lower case and
lose a leading `#`; `tags` may also be one string split on commas or
spaces.

**Paths.** `icon` and `background` are relative to the folder holding
`.mdsh.yaml`, with forward slashes, and must stay inside it (after
resolving symlinks); a path that leaves the folder, or an absolute path,
is ignored. That way a config can only show images that belong to the
collection, and the GUI serves just those files.

**Nesting.** Each folder's config describes that folder only: a
subfolder without its own `.mdsh.yaml` shows as a plain folder, not in
its parent's colors. Tags are the exception: a file's tags are its
folder's tags plus those of every collection above it, plus the
`tags:` in its own front matter (the key Jekyll, Hugo and Obsidian use).
So filtering on `ops` finds every runbook anywhere under a folder
tagged `ops`.

**Start screen.** Folders are still listed in path order. A collection's
heading becomes a header: icon, title, description and tag chips, the
color as an accent bar and tint, the background image behind it (dimmed
so the text stays readable in both themes). The filter box matches
titles, descriptions and tags; `#ops` matches only the tag. A tag bar
under the filter lists every tag in the listing with its file count;
clicking a chip, there or in a header, puts `#ops` in the filter. A file
whose tags aren't already shown by a collection header above it (one in
a plain subfolder, or with its own front matter `tags:`) lists them
after its name.

**CLI.** None in the first version; `mdsh ls [dir]` printing collections
and their files, with `--tag`, can follow if wanted.

**Code.** Parsing and tag inheritance live in a new top-level package,
`collection`, so a later `mdsh ls` can share it. The GUI's `library`
package attaches a `Collection` to each folder in the listing, and its
asset handler serves the icon and background files the current listing
names.

## Not pursued

Ideas we looked at and decided against, with the reasons, so they aren't
picked up again without a new argument.

### Runnable blocks in generated output (2026-10-31)

**The idea.** A block with `out=markdown` can print fenced `sh` or `zsh`
blocks. Today they land in its `<!-- mdsh:output -->` region and print as
plain code. The idea was to make them real blocks, with ids, a Run button
in the GUI and saved output, that never run on their own: only when picked
one at a time. The use case was prechecks a block could detect for the
env it runs in, such as one check per service it finds.

**Why not.**

- **You can't read the file and know what runs.** What a document can
  run would depend on what an earlier run printed. A runbook should be
  reviewable as written.
- **Ids stop being stable.** Generated ids can clash with written ones,
  and with each other. Placeholders and conditions that name a generated
  block can't be checked until its parent has run, so an unknown id would
  have to stop being an error everywhere, or the parent would have to
  declare the ids it makes.
- **Re-runs throw work away.** Re-running the parent rewrites its region,
  which drops the generated blocks, their saved output, and any edits.
- **Regions would have to nest.** Every region closes with the same
  `<!-- /mdsh:output -->` line, so saving a generated block's own
  `out=markdown` output means changing how regions are found, plus a
  depth limit for blocks that print blocks.
- **Every front end gets a new case.** The CLI, TUI, GUI, reports, the
  outline, the session's sync, and editing would all need rules for
  blocks that come and go. That is several PRs of complexity for one use
  case.
- **It's code written by code.** It would want its own confirm step
  anyway.

**Instead.** Write the prechecks as ordinary blocks and gate each one
with `run=` on an environment variable or a detected fact, as
[Optional prechecks](../README.md#optional-prechecks) shows. They stay
visible and reviewable, keep stable ids, and a full run includes them.
Generated output stays plain markdown: fences in it print as code.
