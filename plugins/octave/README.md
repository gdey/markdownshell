# octave: run Octave code in mdsh

Runs `octave` fences with [goctave](https://github.com/gdey/goctave)
(MIT), an Octave interpreter in pure Go, in mdsh's WebAssembly sandbox.
Every `octave` block of a document runs in one workspace, so what one
block sets the next one reads, until the document's session ends or you
press Stop.

````markdown
```octave {#growth}
years = 0:4;
value = 100 * 1.05 .^ years
plot(years, value); title('Growth');
```
````

By default a block's output is written back as Markdown: matrices,
cells and structs as tables, the rest as text, and each figure the
block drew as a PNG under the document's `.assets` folder, linked
below it. `out=text` writes what the block printed; `out=image:PATH`
saves its first figure as the block's picture (SVG when PATH ends in
`.svg`); `out=file` spills the output to a file, as for a shell block.
`getenv('NAME')` reads what a shell block would see: the environment
the front matter's `env.share` lets through, `MDSH_BLOCK`, `MDSH_FILE`,
`MDSH_DIR`, `MDSH_MODE` and every input's `MDSH_VAR_` name, and
`{{#id/env(x)}}` in prose reads a variable the block left.

## Why it asks to run blocks

Running code is what it is for, so it asks for **Run code blocks**:
mdsh hands it the body of each `octave` block, the environment above
and the values of the document's inputs, and writes back what it
answers. It can read no files, start no processes and reach no
network: goctave refuses them, and mdsh's sandbox gives it none. A
block is held to its `timeout=` (30 seconds by default), 256 MiB of
values and 4 MiB of output; past them it stops with Octave's error and
the workspace stays.

## Installing

```sh
mdsh plugin install https://github.com/gdey/markdownshell/releases/download/octave-v0.1.0/mdsh-plugin-octave-0.1.0.tar.gz
mdsh plugin enable octave
mdsh plugin allow octave run
```

or Settings › Plugins in mdsh-gui. Releases are signed with mdsh's
plugin key, so mdsh shows it as "Signed by mdsh" and hands it the
values of `secret` inputs, as it would a plugin it comes with.

## Settings

- **Random seed** (42): what `rand` and friends start from, so a
  document prints the same numbers every run. It applies from the next
  workspace: press Stop, or open the document again.

## Building

```sh
GOOS=wasip1 GOARCH=wasm go build -trimpath -ldflags=-buildid= -o run.wasm .
```

`go.mod` names the exact Go release, so a build from a tag gives the
same bytes on any machine. A tag `octave-vX.Y.Z` on main, matching the
`version` in `plugin.toml`, builds, signs and releases it:
[.github/workflows/plugin-octave.yml](../../.github/workflows/plugin-octave.yml).
The run tests in mdsh (`run/octave_test.go`) run every octave test
against this plugin as well as mdsh's own interpreter.
