package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/render"
	"github.com/gdey/markdownshell/termimg"
	"github.com/gdey/markdownshell/termsafe"
)

// drawnMsg is a fence a plugin drew: what to show for its key.
type drawnMsg struct {
	key string
	d   render.Drawn
}

// The largest drawing, in rows of half blocks.
const drawRows = 24

// pluginDrawing is render.Options.Draw for the document's prose: a fence
// a plugin draws shows as the drawing, a picture in half blocks or
// colored text, in place of its code. A fence is drawn in the
// background the first time it is seen, and shows as code until it is;
// one the plugin failed on shows as code with the failure under it.
func (m *Model) pluginDrawing(b *doc.Block) render.Drawn {
	h := m.opts.Plugins
	if !h.Draws(b.Lang) || !plugin.Handed(b) {
		return render.Drawn{}
	}
	cols := max(m.docWidth()-12, 10)
	sum := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s\x00%s\x00%s", cols, m.opts.Style, b.Info, b.Body))
	key := hex.EncodeToString(sum[:])
	if d, ok := m.drawn[key]; ok {
		return d
	}
	if !m.drawing[key] {
		m.drawing[key] = true
		d, want, dark := m.d, plugin.WantTUI, m.opts.Style != "light"
		if !m.opts.Images {
			want = []string{plugin.ANSI, plugin.Text}
		}
		go func() {
			r, err := h.Render(context.Background(), d, b, want, plugin.Look{Width: cols})
			m.send(drawnMsg{key: key, d: drawing(r, err, cols, dark)})
		}()
	}
	return render.Drawn{}
}

// drawing is a rendering as markdown for the TUI's prose, which keeps
// its color escapes: a fence holding the picture in half blocks or the
// text. A fault is a note under the code.
func drawing(r *plugin.Rendering, err error, cols int, dark bool) render.Drawn {
	var f *plugin.Fault
	switch {
	case errors.As(err, &f):
		return render.Drawn{Note: f.Error()}
	case err != nil:
		return render.Drawn{}
	}
	var s string
	switch r.Type {
	case plugin.PNG:
		data := r.Data
		if dark && r.Dark != nil {
			data = r.Dark
		}
		img, err := termimg.Decode(data)
		if err != nil {
			return render.Drawn{Note: r.Plugin + ": " + err.Error()}
		}
		s = termimg.HalfBlocks(img, cols, drawRows)
	case plugin.ANSI:
		s = termsafe.SGROnly(string(r.Data))
	case plugin.Text:
		s = termsafe.Visible(string(r.Data))
	default:
		return render.Drawn{}
	}
	md := render.Fence("text", "", strings.TrimRight(s, "\n"))
	if r.Note != "" {
		md += "\n*" + render.EscapeMarkdown(r.Plugin+": "+r.Note) + "*\n"
	}
	return render.Drawn{Markdown: md}
}
