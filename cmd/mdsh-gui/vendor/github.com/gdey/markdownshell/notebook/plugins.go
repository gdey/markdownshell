package notebook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"html"
	"strings"
	"sync"
	"time"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/rawhtml"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/util"
)

// drawWait is how long a layout waits for a plugin to draw a fence it
// hasn't drawn before. Past it the fence shows as code, saying it is
// being drawn, and the window lays the file out again once it is.
var drawWait = 750 * time.Millisecond

// drawing is a plugin's render of a fence, running or done.
type drawing struct {
	done chan struct{}
	r    *plugin.Rendering
	err  error
	// late is set when a layout stopped waiting for it, so the window
	// is told when it is done.
	late bool
}

// pluginDraws are the renders in flight or done, by fence, so a layout
// while one runs waits on it rather than starting another.
type pluginDraws struct {
	mu sync.Mutex
	m  map[[sha256.Size]byte]*drawing
}

// plugins is the notebook's plugin host, logging to its Events.
func (n *Notebook) plugins() *plugin.Host {
	n.pluginOnce.Do(func() {
		if n.opts.Events != nil {
			n.pluginHost = n.opts.Plugins.WithLog(n.opts.Events)
		} else {
			n.pluginHost = n.opts.Plugins
		}
	})
	return n.pluginHost
}

// drawsWithPlugin reports whether an enabled plugin draws lang.
func (n *Notebook) drawsWithPlugin(lang string) bool {
	return n.opts.Plugins.Draws(lang)
}

// fenceBlock is the document's block for the fence d, or one made from
// the fence when the document has none such, as in a piece of prose
// that isn't the document's.
func (n *Notebook) fenceBlock(d *diagram) *doc.Block {
	body := strings.TrimRight(string(d.body), "\n")
	for _, b := range n.d.Blocks {
		if b.Lang == d.lang && strings.TrimSpace(b.Info) == strings.TrimSpace(d.info) && strings.TrimRight(b.Body, "\n") == body {
			return b
		}
	}
	lang, attrs := doc.ParseInfo(d.info)
	return &doc.Block{ID: attrs["#"], Lang: lang, Attrs: attrs, Body: body + "\n", Info: d.info}
}

// drawPlugin writes the fence d as its plugin draws it: the picture,
// cleaned HTML, markdown or text, with the fence after it so the window
// can switch to the code. A fence the plugin failed on, or that isn't
// drawn yet, is the code with a note.
func (n *Notebook) drawPlugin(w util.BufWriter, d *diagram) {
	b := n.fenceBlock(d)
	g, _ := n.opts.Plugins.Store().For(d.lang)
	r, err := n.pluginDrawing(b, g)
	var f *plugin.Fault
	switch {
	case errors.Is(err, errDrawing):
		d.note = "Drawing with " + g.Name + "…"
	case errors.As(err, &f):
		d.note = f.Error()
	case err == nil && r.Note != "":
		d.note = r.Plugin + ": " + r.Note
	}
	_, _ = w.WriteString(`<figure class="diagram" data-lang="` + html.EscapeString(d.lang) + `" data-plugin="` + html.EscapeString(g.Name) + `">`)
	if err != nil || r == nil {
		return
	}
	_, _ = w.WriteString(`<div class="diagram-image">`)
	two := func(light, dark []byte, write func(class string, data []byte)) {
		if dark != nil && !bytes.Equal(dark, light) {
			write("light", light)
			write("dark", dark)
			return
		}
		write("", light)
	}
	switch r.Type {
	case plugin.SVG, plugin.PNG:
		two(r.Data, r.Dark, func(class string, data []byte) {
			cl := ""
			if class != "" {
				cl = ` class="` + class + `"`
			}
			width := ""
			if r.Type == plugin.SVG {
				width = svgWidth(data)
			}
			_, _ = w.WriteString(`<img` + cl + ` alt="` + html.EscapeString(d.lang) + ` drawn by ` + html.EscapeString(r.Plugin) + `"` + width + ` src="data:` + r.Type + ";base64," + base64.StdEncoding.EncodeToString(data) + `">`)
		})
	case plugin.HTML:
		two(r.Data, r.Dark, func(class string, data []byte) {
			_, _ = w.WriteString(`<div class="plugin-html ` + class + `">`)
			_, _ = w.Write(rawhtml.Clean(data))
			_, _ = w.WriteString(`</div>`)
		})
	case plugin.Markdown:
		var out bytes.Buffer
		if err := pluginMarkdown.Convert(r.Data, &out); err == nil {
			_, _ = w.WriteString(`<div class="plugin-html">`)
			_, _ = w.Write(out.Bytes())
			_, _ = w.WriteString(`</div>`)
		}
	case plugin.Text:
		_, _ = w.WriteString(`<pre class="plugin-text"><code>`)
		_, _ = w.Write(util.EscapeHTML(r.Data))
		_, _ = w.WriteString(`</code></pre>`)
	}
	_, _ = w.WriteString("</div>\n")
}

// pluginMarkdown draws a plugin's markdown: the document's markdown,
// with its HTML cleaned, but no images loaded and no fences drawn by
// plugins again.
var pluginMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithRendererOptions(rawhtml.Option(rawhtml.Options{})))

// KindDrawn is the Event a plugin's late drawing sends: lay the file
// out again.
const KindDrawn = "drawn"

// errDrawing is a fence whose plugin is still drawing it.
var errDrawing = errors.New("drawing")

// pluginDrawing is b's rendering, waiting drawWait for one not done
// yet, then errDrawing; the window is told to lay the file out again
// when it is done.
func (n *Notebook) pluginDrawing(b *doc.Block, g plugin.Grant) (*plugin.Rendering, error) {
	// The grant's time changes when it is installed or approved again.
	key := sha256.Sum256([]byte(g.Name + "\x00" + g.At.String() + "\x00" + b.Lang + "\x00" + b.Info + "\x00" + b.Body))
	n.draws.mu.Lock()
	if n.draws.m == nil {
		n.draws.m = map[[sha256.Size]byte]*drawing{}
	}
	dr, ok := n.draws.m[key]
	if !ok {
		if len(n.draws.m) > 512 {
			clear(n.draws.m)
		}
		dr = &drawing{done: make(chan struct{})}
		n.draws.m[key] = dr
		h, d := n.plugins(), n.d
		go func() {
			dr.r, dr.err = h.Render(context.Background(), d, b, plugin.WantHTML, plugin.Look{})
			close(dr.done)
			n.draws.mu.Lock()
			late := dr.late
			n.draws.mu.Unlock()
			if late {
				n.emit(Event{Kind: KindDrawn, Block: -1})
			}
		}()
	}
	n.draws.mu.Unlock()
	select {
	case <-dr.done:
		return dr.r, dr.err
	case <-time.After(drawWait):
		n.draws.mu.Lock()
		defer n.draws.mu.Unlock()
		select {
		case <-dr.done:
			return dr.r, dr.err
		default:
		}
		dr.late = true
		return nil, errDrawing
	}
}

// PluginProcesses lists the fences being drawn for this file, each in
// a plugin's own process.
func (n *Notebook) PluginProcesses() []plugin.Running { return n.plugins().Running() }

// KillPlugin kills the drawing of this file's in process pid, which
// then shows as code, and reports whether there was one.
func (n *Notebook) KillPlugin(pid int) bool { return n.plugins().Kill(pid) }
