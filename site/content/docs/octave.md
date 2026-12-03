---
title: Octave
description: octave blocks, Octave code mdsh runs itself in one workspace per document, with tables and plots written back.
weight: 24
---

An `octave` block holds [GNU Octave](https://octave.org) code. mdsh
runs it itself, in [goctave](https://github.com/gdey/goctave), a pure-Go
interpreter built into mdsh, so Octave doesn't need to be installed
and the block runs the same on every machine.

````markdown
```octave {#setup}
rate = 0.07;
years = 0:10;
value = 100 * (1 + rate) .^ years;
```

```octave {#show out=text}
printf("after %d years: %.2f\n", years(end), value(end));
```

```output {for=show exit=0}
after 10 years: 196.72
```
````

## One workspace

Every `octave` block in a document runs in the same workspace, in
turn, the way `sh` blocks share a shell: the variables and functions
one block sets are there for the next. The workspace starts with the
first `octave` block that runs and lasts until the document is closed.
Stopping a block that won't stop (Kill) drops it, and the next
`octave` block starts with an empty one.

Random numbers start from the same seed in every new workspace, so
running the whole document again prints the same numbers.

## Output

An octave block's output is Markdown, so a notebook reads well on
GitHub and in mdsh-gui: a displayed matrix, cell array, struct or
`containers.Map` becomes a table, a displayed number or string a
`name = value` code span, what the block printed stays in fenced text,
and each figure the block drew is saved as
`<doc>.assets/<block-id>-fig<N>.png` and linked under the block.

````markdown
```octave {#table}
growth = [years(1:4); value(1:4)]'
plot(years, value); title('100 at 7% a year');
```
````

In `mdsh -i`, each plot is previewed under the block in colored half
blocks, which any terminal with 24-bit color shows, and `v` shows the
first one full size in terminals that speak the kitty, iTerm2 or sixel
image protocols.

`out=text` keeps only what the block printed, in Octave's format, in an
output fence, and saves no figures. `out=image` makes the first figure
the block drew its output, as PNG, or SVG when the path ends in `.svg`
(`out=image:plots/growth.svg`). Paths, `res://` and `embed=inline` work
as for any `out=image`. A block that draws nothing fails; one that
draws more than one says on stderr which it showed.

Figures stay open from block to block, as in an Octave session, so a
later block can `hold on` and add to one; that block then shows it
again.

## Errors

An error stops the block: Octave's message goes on stderr, ending with
the line of the document it happened on, and the exit status is 1, so
`on_error`, `depends=` and `{{#show/?}}` work as for a `sh` block that
failed. `exit(n)` ends the block with status `n`.

````markdown
```output {for=oops stream=stderr}
error: 'count' undefined
error: called from
    oops at line 82 column 1
```
````

## Variables

`getenv('NAME')` reads the same variables a `sh` block would get: what
the front matter's `env.share` passes, `MDSH_FILE`, `MDSH_BLOCK` and
the other `MDSH_` variables, and the `MDSH_VAR_` ones inputs bind.
Anything else reads as an empty string.

Prose and conditions read a variable an octave block left in the
workspace, as they read a shell's: `{{#calc/env(total)}}`. A string
reads as it is, and a number or matrix as `num2str` writes it.

Placeholders in the code itself aren't filled in, as in a `sh` block:
a value pasted into code could change what the code does. Read it with
`getenv` instead.

## Limits

The interpreter can't read or write files, run programs, read the
environment or use the network. Each block is bounded: it stops after
30 seconds unless `timeout=` gives it longer, and fails if it holds
more than 256 MiB of values or prints more than 4 MiB.

`depends=`, `confirm`, `run=`, `skip`, `timeout=`, `on_error=`,
`nosave`, `show-output=`, `history=`, `collapse-output` and `out=file`
work as on a `sh` block. `env=`, `share=`, `wd=`, `tty`, `background`
and `out=screenshot` are errors, since there is no shell or terminal.

goctave covers a growing part of the language: scripts, functions,
control flow, cells, structs, function handles, `try`/`catch` and
several hundred built-in functions, with 2-D plots. Anything it
doesn't have fails with a clear error. See its
[status and limitations](https://github.com/gdey/goctave#status-and-limitations).
