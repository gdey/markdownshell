#!/usr/bin/env mdsh
---
title: Long output in a file
mdsh:
  fold_output: 8
---
# Long output in a file

A build or a test run prints hundreds of lines, and a document that
keeps them all is one nobody reads. A block marked `out=file` sends its
output to a file beside the document instead, `<doc>.assets/<id>.log`
unless `out=file:path` says where, and its output fence becomes an
include of that file. So the log is kept, in full, and the document
shows only the part that matters.

With no window on the fence, the include shows the first `fold_output`
lines of the log: 25 by default, or what the front matter sets, 8 here.
The output below came from a run of this block; the whole log is in
[long-output.md.assets/checks.log](long-output.md.assets/checks.log).

```sh {#checks out=file}
for n in $(seq 1 40); do
  case $n in
    17) echo "--- FAIL: check_$n (0.02s)"; echo "    want 17, got 71" ;;
    *)  echo "ok   check_$n" ;;
  esac
done
echo "FAIL"
echo "40 checks, 1 failed"
```

```output {for=checks exit=0 at=2026-12-01T04:39:04Z <include file=res://checks.log}
ok   check_1
ok   check_2
ok   check_3
ok   check_4
ok   check_5
ok   check_6
ok   check_7
ok   check_8
```

The fence holds window attributes of its own, the same ones an include
block takes, and `mdsh -w` keeps them from one run to the next. So an
output copy can point at the first failure, wherever it lands, by what
the line holds:

## The first failure

`match=` starts the window at the first line matching a regexp,
`before=` adds a line above it, and `lines=` shows that many from the
match on. Line numbers count from where the window starts in the log.

```output {for=checks exit=0 at=2026-12-01T04:39:04Z <include file=res://checks.log match="^--- FAIL" before=1 lines=3 number_on}
ok   check_16
--- FAIL: check_17 (0.02s)
    want 17, got 71
ok   check_18
```

## The last lines

`match=` can be anything the log holds, such as the summary at the end.

```output {for=checks exit=0 at=2026-12-01T04:39:04Z <include file=res://checks.log match="^[0-9]+ checks"}
40 checks, 1 failed
```

In mdsh-gui the fence's bar says how long the log is, "43 lines in
checks.log", and opens the whole log with the shown lines marked. A
window that matches nothing is left empty, with a warning and a "no
match" badge, and the run goes on. Add `history=N` to the block to
keep the logs of its earlier runs too.

An output that isn't sent to a file but runs long still opens folded in
mdsh-gui, to its first line, when it is longer than `fold_output`
lines; unfolding it by hand writes `collapse-output=false` on the
block, so it stays open.

```sh {#plain}
seq 1 12
```

```output {for=plain exit=0 at=2026-12-01T04:39:04Z}
1
2
3
4
5
6
7
8
9
10
11
12
```

Run `mdsh long-output.md` to print this document with the windows
filled from the log, or `mdsh -w long-output.md` to run the checks
again and refresh them.
