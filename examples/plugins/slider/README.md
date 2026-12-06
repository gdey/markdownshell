# slider

An example mdsh control plugin. In mdsh-gui and `mdsh --serve` it
draws two kinds of fence that you fill in rather than run:

````markdown
```slider {#count min=1 max=10 var=count}
3
```

```chips {#regions var=regions lines=fit}
- [x] us
- [ ] eu
- [x] ap
```
````

A `slider` fence is a slider with a number box beside it; its body is
the number. A `chips` fence is a row of toggles, one per task list
item; its value is the checked ones, one per line. Either binds
`$MDSH_VAR_<name>` with `var=`, as a textbox or a choice does, so a
block can read `$MDSH_VAR_count` or run only when `{{$MDSH_VAR_count}}>5`.
mdsh keeps the value, not the plugin: it is the fence's body, written
back to the file when you change it.

## What it asks for

- **javascript**, to draw the slider and the toggles.
- **control**, to fill in their values. Without it they are drawn but
  read only, and you change them in the source.

It draws them as text everywhere else, such as `count: 3 (1 to 10)`.
Build `render.wasm` with
`GOOS=wasip1 GOARCH=wasm go build -o render.wasm .` and install the
folder with `mdsh plugin install`.
