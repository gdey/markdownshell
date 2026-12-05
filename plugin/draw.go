package plugin

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/render"
	"github.com/gdey/markdownshell/termsafe"
)

// Draw returns a render.Options.Draw that draws d's fences with h as
// the first of want the plugin produces, and md, which turns a
// rendering into the markdown printed in the fence's place, or "" to
// print the code. A fault prints the code with the fault under it. A
// nil h returns nil, which draws nothing.
func (h *Host) Draw(ctx context.Context, d *doc.Document, want []string, look Look, md func(b *doc.Block, r *Rendering) string) func(*doc.Block) render.Drawn {
	if h == nil {
		return nil
	}
	return func(b *doc.Block) render.Drawn {
		if !h.Draws(b.Lang) {
			return render.Drawn{}
		}
		r, err := h.Render(ctx, d, b, want, look)
		var f *Fault
		switch {
		case errors.As(err, &f):
			return render.Drawn{Note: f.Error()}
		case err != nil:
			return render.Drawn{}
		}
		out := md(b, r)
		if out == "" {
			return render.Drawn{}
		}
		if r.Note != "" {
			out = strings.TrimRight(out, "\n") + "\n\n*" + render.EscapeMarkdown(r.Plugin+": "+r.Note) + "*\n"
		}
		return render.Drawn{Markdown: out}
	}
}

// TextFence is a text rendering as a fence of plain text.
func TextFence(r *Rendering) string { return render.Fence("text", "", string(r.Data)) }

// TerminalMarkdown is the markdown mdsh's printout shows for a
// rendering of WantTerminal or WantPlain: ANSI and text in a fence. The
// printer keeps only the color escapes (termsafe.Styled) when it prints
// to a terminal; text is shown as the code is, with control characters
// as ^X, when terminal is set.
func TerminalMarkdown(terminal bool) func(*doc.Block, *Rendering) string {
	return func(_ *doc.Block, r *Rendering) string {
		switch r.Type {
		case ANSI:
			return render.Fence("text", "", termsafe.SGROnly(string(r.Data)))
		case Text:
			if terminal {
				return render.Fence("text", "", termsafe.Visible(string(r.Data)))
			}
			return TextFence(r)
		}
		return ""
	}
}

// PDFMarkdown is the markdown mdsh --pdf lays out for a rendering of
// WantPDF: a PNG as an image inside the markdown, text in a fence.
func PDFMarkdown(d *doc.Document) func(*doc.Block, *Rendering) string {
	return func(b *doc.Block, r *Rendering) string {
		switch r.Type {
		case PNG:
			return "![" + render.EscapeMarkdown(d.Label(b)) + "](data:image/png;base64," + base64.StdEncoding.EncodeToString(r.Data) + ")\n"
		case Text:
			return TextFence(r)
		}
		return ""
	}
}
