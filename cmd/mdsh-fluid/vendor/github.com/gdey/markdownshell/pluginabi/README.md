# pluginabi

What an [mdsh](https://github.com/gdey/markdownshell) plugin and mdsh
agree on: the request a plugin reads on stdin, the response it writes
on stdout, the types it can answer with, its files and its limits. It
is a module of its own with no dependencies, so a plugin imports it
without the rest of mdsh, and it builds for `GOOS=wasip1 GOARCH=wasm`.

```sh
go get github.com/gdey/markdownshell/pluginabi
```

See [docs/plugins/writing.md](../docs/plugins/writing.md), and
[examples/plugins/bars](../examples/plugins/bars) for a plugin that
uses it.

A plugin that **runs** blocks, listed under `[[run]]` in its manifest,
speaks the run protocol, `Version2`, in `run.wasm`: its `_start` loops,
reading a `RunRequest` a line with `NewRunReader` and answering each
with `RunWriter`, streaming output as the block prints and ending with
a `RunResponse`, until stdin closes. See "Run plugins" in writing.md.
