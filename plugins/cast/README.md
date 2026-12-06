# cast: the asciinema recording plugin mdsh ships with

Plays a `cast` fence, a tty block's recorded output and a linked
`.cast` file: an [asciinema](https://asciinema.org) recording
(asciicast v2).

In mdsh-gui and `--serve` its player plays the recording in a terminal
(xterm.js), with play, pause, a scrubber and frame by frame stepping.
Select text on the screen and copy it as in a terminal, copy the frame
shown as text, or the whole recording as an animated GIF. A region the
program offered to copy gets a copy button while it is on the screen.
Where you leave the player is written on the block as `frame=N`, so the
file opens there again. Everywhere else (`--html`, `--pdf`, `mdsh -i`,
`mdsh`'s printout) it draws one frame, `frame=N` or the last, as a
picture or as the screen's text.

What it asks for, and why:

- **javascript**, to run the player.
- **clipboard**, so the copy buttons copy straight away, as the player
  built into mdsh always did.
- **attrs** `frame`, to write where you left the player on the block.
- **menu**, for its right-click menu: Copy, Copy Frame as Text, Copy
  as GIF, and on a tty block's output the two replaces.
- **focus**, so the player keeps the focus as you step through frames:
  each step writes `frame=` and the block is drawn again.

mdsh carries it and installs it with all five allowed, since mdsh
made it; Settings › Plugins or `mdsh plugin deny cast NEED` takes any
back. Turned off, a recording shows its last frame, or `frame=N`, as a
still picture.

## Building

`render.wasm` draws the stills with mdsh's own `termrec`, so this
module builds against the mdsh module it sits in. `player.js` and
`player.css` are built from `player.ts` and `style.css`, with the
window's own frame finding (`web/src/castframes.ts`) and xterm.js, by
`go generate` in `cmd/mdsh-gui`. [plugin/bundled](../../plugin/bundled)
holds what mdsh carries; after changing anything here, run
`go generate ./plugin/bundled` in the root module.

`vt10x/` is [hinshun/vt10x](https://github.com/hinshun/vt10x) (MIT) at
the version mdsh uses, with `wasip1` added to the build lines of its
two pure-Go files for other systems, `vt_other.go` and
`ioctl_other.go`: upstream builds only for named systems, and none is
WebAssembly. `go.mod` replaces the module with it.
