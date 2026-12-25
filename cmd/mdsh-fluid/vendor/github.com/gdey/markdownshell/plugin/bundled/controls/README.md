# controls

Draws `textbox` fences as boxes to type in and `choice` fences as a
dropdown, radio buttons or checkboxes, in mdsh-gui and `mdsh --serve`.
mdsh keeps their values: a textbox's is its body, a choice's the labels
of its checked options. Blocks read those values with `var=`.

mdsh carries this plugin and draws it in the window itself, not in a
frame. It asks for:

- **javascript**, to draw the controls.
- **control**, to write what you type or pick into the fence's body.

Turn it off in Settings › Plugins and the two print as code, which you
edit in the source pane. Their values and `var=` work the same either
way.

`textbox` takes `lines=N` (the most lines, and how tall the box is),
`lines=fit` (as tall as its text) and `placeholder=`. A grip under it
makes it taller for the session. `choice` takes `mode=dropdown`,
`mode=radio` or `mode=multi`, and `placeholder=` for a dropdown.
