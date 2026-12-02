#!/usr/bin/env mdsh
---
title: Numbers with Octave
description: "octave blocks: Octave code mdsh runs itself, one workspace for the whole file, with tables and plots written back."
---
# Numbers with Octave

An `octave` block holds [GNU Octave](https://octave.org) code. mdsh
runs it itself, in [goctave](https://github.com/gdey/goctave), a
pure-Go interpreter built in, so nothing else needs to be installed.
Every `octave` block in the file runs in the same workspace, the way
`sh` blocks share a shell: what one block sets, the next one reads.

## Set up

A statement that ends in `;` prints nothing. This block only sets the
numbers the rest of the file works with. `getenv` reads the variables
a `sh` block would see, here the file's own name.

```octave {#setup}
rate = 0.07;
years = 0:10;
value = 100 * (1 + rate) .^ years;
file = getenv('MDSH_FILE');
```

## Print

Without the `;`, Octave shows the value, and `printf` and `disp` print
as they do in Octave. An octave block's output is Markdown: a
displayed value is a table or a `name = value` span, and printed text
stays in a fence. `out=text` keeps the plain text instead.

```octave {#show}
half_again = find(value >= 150, 1) - 1
printf("after %d years: %.2f\n", years(end), value(end));
```

<!-- mdsh:output for="show" at="2026-12-02T19:44:07Z" -->
`half_again = 6`

```text
after 10 years: 196.72
```
<!-- /mdsh:output -->

```octave {#plain out=text}
half_again
```

```output {for=plain exit=0 at=2026-12-02T19:44:07Z}
half_again = 6
```

Prose reads what a block left in the workspace: after
{{#show/env(half_again):"6"}} years, 100 has grown by half.

## Tables and plots

A displayed matrix becomes a table, and every figure the block draws is
saved beside the file as a PNG and linked under the block. `mdsh -i`
previews it there, and `v` shows it full size.

```octave {#table}
growth = [years(1:4); value(1:4)]'
plot(years, value); title('100 at 7% a year'); xlabel('years');
```

<!-- mdsh:output for="table" at="2026-12-02T19:44:07Z" -->
`growth` =

| 1 | 2 |
|--:|--:|
| 0 | 100.0000 |
| 1 | 107.0000 |
| 2 | 114.4900 |
| 3 | 122.5043 |

![Figure 1: 100 at 7% a year](octave.md.assets/table-fig1.png)
<!-- /mdsh:output -->

`out=image` makes the block's first figure its output, as an `sh`
block's image is; a path ending in `.svg` saves it as SVG.

```octave {#bars out=image:res://bars.svg}
figure(2); bar(years, value - 100); title('Interest earned');
```

<!-- mdsh:output for="bars" at="2026-12-02T19:44:07Z" -->
![bars](octave.md.assets/bars.svg)
<!-- /mdsh:output -->

## Errors

An error fails the block with Octave's message on stderr, naming the
line of this file it happened on.

```octave {#oops}
total = sum(value);
average = total / count
```

```output {for=oops stream=stderr at=2026-12-02T19:44:07Z}
error: 'count' undefined
error: called from
    oops at line 100 column 1
```
