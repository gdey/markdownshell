# mermaid: the Mermaid plugin mdsh ships with

Draws a `mermaid` fence with
[go-mermaid](https://github.com/zkrebbekx/go-mermaid) (MIT), in pure Go:
flowcharts, sequence, class, state, ER, gantt, pie, mindmap, timeline
and the rest of its list.

````markdown
```mermaid
flowchart LR
  Write --> Run --> Share
```
````

As SVG, light and dark, in mdsh-gui, `--serve` and `--html`; as a PNG in
`--pdf` and `mdsh -i`; as the fence's source, syntax highlighted in the
terminal's own colors, in `mdsh`'s printout. A
diagram that doesn't parse shows its code with why.

mdsh and mdsh-gui carry it and install it the first time they look for
plugins, turned on for `mermaid` unless another plugin draws it
already. It is a plugin like any other: `mdsh plugin disable mermaid`
turns it off and `mdsh plugin remove mermaid` removes it for good. An
mdsh upgrade with a newer build installs that in its place, keeping
it on or off; one you installed over it, or approved as changed, is
left alone.

## Building

[plugin/bundled](../../plugin/bundled) holds the built module, gzipped,
with this `plugin.toml` and the licenses of what it is built from. After
changing anything here:

```sh
go mod vendor                    # here, after changing go.mod
go generate ./plugin/bundled     # in the root module
```

`go.mod` names an exact Go release, and the generator builds with it
(through `GOTOOLCHAIN`) with no paths or build ID, so CI rebuilds the
same bytes and checks them against what is committed.
