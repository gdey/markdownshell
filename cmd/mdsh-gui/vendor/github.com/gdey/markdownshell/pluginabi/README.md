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
