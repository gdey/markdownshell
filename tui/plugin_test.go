package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/gdey/markdownshell/plugin"
)

func TestDrawing(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for x := range 4 {
		for y := range 4 {
			img.Set(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	for name, c := range map[string]struct {
		r          *plugin.Rendering
		err        error
		md, note   string
		notInDrawn string
	}{
		"text":    {r: &plugin.Rendering{Plugin: "p", Type: plugin.Text, Data: []byte("a\x1b]52;c;aGk=\x07b\n")}, md: "```text\na^[]52;c;aGk=^Gb\n```\n"},
		"ansi":    {r: &plugin.Rendering{Plugin: "p", Type: plugin.ANSI, Data: []byte("\x1b[31mred\x1b[0m\x1b]52;c;aGk=\x07")}, md: "\x1b[31mred", notInDrawn: "\x1b]52"},
		"png":     {r: &plugin.Rendering{Plugin: "p", Type: plugin.PNG, Data: b.Bytes()}, md: "▀"},
		"note":    {r: &plugin.Rendering{Plugin: "p", Type: plugin.Text, Data: []byte("x"), Note: "careful"}, md: "*p: careful*"},
		"fault":   {err: &plugin.Fault{Plugin: "p", Reason: plugin.TimedOut, Note: "timed out after 10s"}, note: "p: timed out after 10s"},
		"none":    {err: plugin.ErrNone},
		"bad png": {r: &plugin.Rendering{Plugin: "p", Type: plugin.PNG, Data: []byte("nope")}, note: "p: "},
	} {
		d := drawing(c.r, c.err, 20, true)
		if c.md == "" && d.Markdown != "" || !strings.Contains(d.Markdown, c.md) || c.notInDrawn != "" && strings.Contains(d.Markdown, c.notInDrawn) {
			t.Errorf("%s: markdown %q", name, d.Markdown)
		}
		if c.note == "" && d.Note != "" || !strings.HasPrefix(d.Note, c.note) {
			t.Errorf("%s: note %q", name, d.Note)
		}
	}
}
