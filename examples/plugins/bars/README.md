# bars: an example mdsh plugin

Draws a `bars` fence, one `label value` per line, as a bar chart:

````markdown
```bars
build 42
test 118
lint 9
```
````

As SVG with labels in `--html`, as a PNG in `--pdf` and `mdsh -i`, and
as colored blocks in `mdsh`'s printout.

In mdsh-gui and `--serve` it has a player, `player.js`: hover a bar for
its value, click one to mark it and copy it. It runs once you allow it:

```sh
mdsh plugin allow bars javascript      # and clipboard, attrs, if you like
```

With `attrs` allowed, the mark is written on the block as
`highlight=`; with `clipboard`, the copy needs no button.

It has two settings, for every `bars` fence: `sort` (as written,
largest first or smallest first) and `top`, how many bars to show
(0 for all). Set them in Settings › Plugins, or:

```sh
mdsh plugin set bars sort="largest first" top=5
```

```sh
GOOS=wasip1 GOARCH=wasm go build -o render.wasm .
mdsh plugin install .
mdsh plugin enable bars
```

See [docs/plugins/writing.md](../../../docs/plugins/writing.md).
