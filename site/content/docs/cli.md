---
title: Command line
description: Every way to run a document.
weight: 50
---

| Command | Prints | Changes the file |
| --- | --- | --- |
| `mdsh doc.md` | Prose, code and output | No |
| `mdsh --hide-code doc.md` | Prose and output | No |
| `mdsh --hide-output doc.md` | Prose and code | No |
| `mdsh --hide-code --hide-output doc.md` | Prose only; nothing runs | No |
| `mdsh --no-run doc.md` (or `-n`) | Prose, code and the output saved by `-w`; nothing runs | No |
| `mdsh -n -o view.md doc.md` | Nothing; saves what `-n` prints to `view.md` | No |
| `mdsh -n --history doc.md` | As `-n`, with each block's earlier runs, kept by `history=N`, under its output, each under its time and exit status; `--html` and `--pdf` take it too | No |
| `mdsh -w doc.md` | Progress on stderr | Yes: output rewritten |
| `mdsh -o out.md doc.md` | Progress on stderr | No; writes what `-w` would to `out.md` |
| `mdsh --pdf doc.pdf doc.md` | Nothing; lays out what it would print as `doc.pdf` | No; with `-w` or `-o` it writes those too |
| `mdsh --html doc.html doc.md` | Nothing; writes what it would print as a standalone `doc.html` | No; with `-w` or `-o` it writes those too |
| `mdsh --only build doc.md` | That block, plus what it depends on | Per flags |
| `mdsh --show-secrets --pdf doc.pdf doc.md` | Puts `secret` blocks' code and output in a report; without it they read `(secret)` | Per flags |
| `mdsh --yes doc.md` | Runs `confirm` blocks without asking | Per flags |
| `mdsh --step doc.md` | Asks before every block: run, skip or stop | Per flags |
| `mdsh --stop-on-error doc.md` | Stops at the first block that fails, as if every block had `on_error=stop` | Per flags |
| `mdsh --expose DEBUG doc.md` | Lets `{{$DEBUG}}` read `DEBUG` from your environment; see [Conditions and placeholders]({{< relref "conditions#exposing-variables" >}}) | Per flags |
| `mdsh --audit run.jsonl doc.md` | Also writes a JSON Lines log of the run: each block started, ended or skipped and why, each variable changed; see [Talking back to mdsh]({{< relref "control#the-audit-log" >}}) | Per flags |
| `mdsh --source defs.zsh doc.md` | Sources `defs.zsh` into every shell before its first block; repeatable | Per flags |
| `mdsh --allow-outside doc.md` | Lets includes, `out=` files and report images reach outside the document's folder, or hidden files (`.env`, `.git`) in it; only for documents you trust | Per flags |
| `mdsh -i doc.md` | A full-screen UI: pick blocks and run them, see [Terminal UI]({{< relref "interactive" >}}); `--history-reuse` runs a command typed in History again in its `#history-N` block; `--interactive-shell` (experimental) runs History's shell interactively, so ctrl+z, `fg`, `bg` and `jobs` work | When you save (`w`), or after each block with `--autosave` |
| `mdsh -i` or `mdsh -i ~/notes` | A start screen to pick a file under this folder, or that one | As above |
| `mdsh ctl set NAME value` | From inside a block: sets a variable for the blocks after it (`unset`, `get` and `status` too); see [Talking back to mdsh]({{< relref "control" >}}) | No |
| `mdsh lsp` | A language server for block attributes, for your editor | No |
| `mdsh plugin install d2.zip` | Installs a plugin that draws fences mdsh doesn't, off until `mdsh plugin enable d2`; `list`, `info`, `set`, `disable`, `approve` and `remove` too. See below | No |
| `mdsh completion bash\|zsh` | A completion script | No |
| `mdsh --serve [doc.md]` | Nothing; serves the notebook to a web browser at 127.0.0.1:8080, in an mdsh built with `-tags serve`; see [Browser]({{< relref "browser" >}}) | When you save in the page |
| `mdsh --version` | The version | No |

- `mdsh doc.md` is short for `mdsh run doc.md`, so `#!/usr/bin/env mdsh`
  works on Linux and macOS. Arguments after the file name reach blocks as
  `$1`, `$2` and so on.
- `-` reads from stdin: `cat doc.md | mdsh -`.
- Execute mode writes to stdout, so `mdsh doc.md > report.md` gives a
  rendered report.
- `--pdf` respects `--hide-code`, `--hide-output`, `--only` and the rest:
  the PDF shows what would be printed. `--pdf -` writes it to stdout. See
  [PDF output]({{< relref "pdf" >}}) for what goes on the page and an example.
- `--html` does the same as an HTML page, with local images inside it and
  the document's HTML drawn, cleaned of scripts and the like. It can't be used with `--pdf`.
- `--source FILE` is read once, when mdsh starts, so a pipe works:
  `mdsh --source <(alias -L; typeset -f) doc.md` gives blocks the aliases
  and functions of the shell you run it from. See
  [Environments]({{< relref "environments#aliases-and-functions" >}}).
- Output is styled when stdout is a terminal. `--color=never`, `--no-color`
  or `NO_COLOR` turn that off.
- On a terminal, `mdsh doc.md` tells it what it is doing: a progress bar
  on the tab in terminals that draw one (OSC 9;4), from a block's
  `mdsh ctl status --step N --of M`, and its state with the Program
  Status Protocol (OSC 7501), so Ghostty lists the run and the question
  it waits on. A `tty` block that retitles or recolours the terminal
  gets it put back. See [Terminal escape codes]({{< relref "terminal-codes" >}}).

## Plugins

A plugin draws fences in a language mdsh doesn't: a picture, a piece of
HTML, markdown or text in place of the code. It is a WebAssembly module
that runs with no files, no network, no environment and a clock that
doesn't move, for at most 10 seconds and 256 MiB a fence.

```sh
mdsh plugin install ./mdsh-plugin-d2.zip   # or a folder, a .tar.gz, or an https URL
mdsh plugin enable d2                      # draw every language it declares
mdsh plugin list
```

- Installing turns nothing on. `mdsh plugin enable NAME [LANG...]`
  chooses the languages it draws; a language is drawn by one plugin, so
  enabling one for it takes it from another.
- Each of a plugin's files is pinned by its SHA-256 when installed. A
  plugin whose files change is not loaded, and its fences show as code
  with a note, until `mdsh plugin approve NAME`.
- A plugin can have settings, such as a palette: `mdsh plugin info
  NAME` lists them, `mdsh plugin set NAME KEY=VALUE` sets one for every
  document and `mdsh plugin reset NAME KEY` puts it back.
- `mdsh doc.md` draws ANSI or text, `mdsh -i` a picture in half blocks,
  `--html` SVG, PNG or HTML (cleaned as the document's own HTML is),
  and `--pdf` PNG. `--render-plugins=false` shows the code for one run.
- A plugin that fails, crashes, runs out of time or memory, or answers
  with something mdsh can't read, shows the code with why under it.
- `secret` blocks, includes, and languages mdsh runs (`sh`, `zsh`,
  `http`, `octave`) or reads (`textbox`, `choice`, `tape`) are never
  handed to a plugin.
- With `--audit`, the log has `plugin.load`, `plugin.render` and
  `plugin.fault` events, and a plugin's own as `plugin.event`.
  `mdsh plugin --audit FILE ...` adds `plugin.install`, `plugin.grant`,
  `plugin.revoke`, `plugin.remove` and `plugin.setting` to FILE.

The desktop app and `--serve` draw the same fences, in light and dark,
as the notebook lays out: one that takes a while shows the code with a
note until it is drawn. Settings › Plugins in the desktop app installs,
turns languages on and off, approves and removes, as these commands
do; each change shows in every open file's Events.

Writing one: see [docs/plugins/writing.md](https://github.com/gdey/markdownshell/blob/main/docs/plugins/writing.md).
