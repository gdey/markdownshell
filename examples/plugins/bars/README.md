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

```sh
GOOS=wasip1 GOARCH=wasm go build -o render.wasm .
mdsh plugin install .
mdsh plugin enable bars
```

See [docs/plugins/writing.md](../../../docs/plugins/writing.md).
