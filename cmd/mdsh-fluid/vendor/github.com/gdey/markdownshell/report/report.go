// Package report turns a run into a file to share: the printed markdown,
// a standalone HTML page or a PDF. The CLI's --pdf and --html and the
// GUI's Report dialog both use it, so they make the same reports.
package report

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/pdf"
	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/render"
	"github.com/gdey/markdownshell/run"
)

// Format is a kind of report.
type Format string

const (
	// Markdown is what mdsh prints: placeholders as values, mdsh:if
	// sections decided, and no #! line. It is what mdsh -n -o saves.
	Markdown Format = "markdown"
	// HTML is a standalone page, with local images inside it.
	HTML Format = "html"
	// PDF is what mdsh --pdf writes.
	PDF Format = "pdf"
)

// Formats lists every format, in the order a menu shows them.
var Formats = []Format{PDF, HTML, Markdown}

// Ext is the format's usual file extension, with its dot.
func (f Format) Ext() string {
	switch f {
	case HTML:
		return ".html"
	case PDF:
		return ".pdf"
	}
	return ".md"
}

// FormatOf names the format a file's extension asks for.
func FormatOf(path string) (Format, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return Markdown, true
	case ".html", ".htm":
		return HTML, true
	case ".pdf":
		return PDF, true
	}
	return "", false
}

// Options control what a report shows.
type Options struct {
	Format Format
	// HideCode leaves out runnable blocks, as --hide-code does.
	HideCode bool
	// HideOutput leaves out output, as --hide-output does.
	HideOutput bool
	// Env is the caller's environment, for {{$VAR}} placeholders and
	// conditions; see render.Options.
	Env []string
	// Dir is where relative image links are read from, for HTML and
	// PDF. Empty means the working directory.
	Dir string
	// AllowOutside reads images from anywhere, as mdsh --allow-outside
	// does. Otherwise a local image must be inside Dir's root: see
	// package docroot.
	AllowOutside bool
	// Title is the report's title. Empty means none for a PDF and
	// "mdsh report" for an HTML page.
	Title string
	// ShowSecrets prints blocks marked secret as they are. Otherwise
	// their code and output are "(secret)": a report is made to be read
	// by others (see render.Options.MaskSecrets).
	ShowSecrets bool
	// History prints each block's earlier runs, kept by history=N, under
	// its output, as --history does (see render.Options.History).
	History bool
	// InSource reports whether a result is already in the document's
	// source, as for an mdsh-gui document a run was written into; see
	// render.Options.InSource. Nil means none is.
	InSource func(r *run.Result) bool
	// File is the document's file name, for links to files in its
	// assets folder, <file>.assets, as out=file writes. Empty means
	// mdsh.md.
	File string
	// Out is where the report is written, for those links: they are
	// relative to its folder. Empty means beside the document.
	Out string
	// Plugins draws the fences a plugin renders, in an HTML or PDF
	// report, as pictures, HTML, markdown or text. Nil draws none: they
	// are shown as code.
	Plugins *plugin.Host

	// drawn are the plugins' drawings an HTML report's markdown names.
	drawn drawings
}

// assets is the document's assets folder, as a link from the report.
func (o Options) assets() string {
	name := "mdsh.md"
	if o.File != "" {
		name = filepath.Base(o.File)
	}
	dir := name + ".assets"
	if o.File == "" || o.Out == "" || o.Out == "-" {
		return dir
	}
	from, err1 := filepath.Abs(filepath.Dir(o.Out))
	to, err2 := filepath.Abs(filepath.Join(filepath.Dir(o.File), dir))
	if err1 != nil || err2 != nil {
		return dir
	}
	if rel, err := filepath.Rel(from, to); err == nil {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(to)
}

// Render makes a report of d with results, matched to its blocks as
// render.Markdown matches them. Blocks without a result show the output
// saved in the file, so run.Includes(d, ...) as results reports the file
// as it was last saved, running nothing.
func Render(d *doc.Document, results []*run.Result, opts Options) ([]byte, error) {
	ro := render.Options{HideCode: opts.HideCode, HideOutput: opts.HideOutput, Env: opts.Env, MaskSecrets: !opts.ShowSecrets, History: opts.History, InSource: opts.InSource}
	switch opts.Format {
	case HTML:
		opts.drawn = newDrawings()
		ro.Draw = opts.Plugins.Draw(context.Background(), d, plugin.WantHTML, plugin.Look{Width: pageWidth}, opts.drawn.markdown)
	case PDF:
		ro.Draw = opts.Plugins.Draw(context.Background(), d, plugin.WantPDF, plugin.Look{}, plugin.PDFMarkdown(d))
	}
	md := render.Markdown(d, results, ro)
	switch opts.Format {
	case Markdown, "":
		return md, nil
	case HTML:
		return page(md, opts)
	case PDF:
		out, err := pdf.Render(md, pdf.Options{Dir: opts.Dir, Title: opts.Title, AllowOutside: opts.AllowOutside})
		if err != nil {
			return nil, fmt.Errorf("pdf: %w", err)
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown report format %q", opts.Format)
}

// Title is a report title for file: its name without the extension.
func Title(file string) string {
	if file == "" {
		return ""
	}
	return strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
}

// stripFrontMatter drops YAML front matter at the start of md, as
// pdf.Render does.
func stripFrontMatter(md []byte) []byte {
	if !bytes.HasPrefix(md, []byte("---\n")) && !bytes.HasPrefix(md, []byte("---\r\n")) {
		return md
	}
	pos := bytes.IndexByte(md, '\n') + 1
	for pos < len(md) {
		end := bytes.IndexByte(md[pos:], '\n')
		if end < 0 {
			end = len(md) - pos
		} else {
			end++
		}
		line := strings.TrimRight(string(md[pos:pos+end]), "\r\n")
		pos += end
		if line == "---" || line == "..." {
			return md[pos:]
		}
	}
	return md
}

// drawings are the pictures and HTML plugins drew for an HTML report.
// Each stands in the markdown as an empty fence whose language holds a
// nonce made for the report, which a document can't know and so can't
// write, and whose info names the drawing; the page draws it in the
// fence's place.
type drawings struct {
	lang string
	r    map[string]*plugin.Rendering
}

func newDrawings() drawings {
	b := make([]byte, 12)
	rand.Read(b)
	return drawings{lang: "mdsh-drawn-" + hex.EncodeToString(b), r: map[string]*plugin.Rendering{}}
}

func (dr drawings) markdown(_ *doc.Block, r *plugin.Rendering) string {
	switch r.Type {
	case plugin.Markdown:
		return string(r.Data)
	case plugin.Text:
		return plugin.TextFence(r)
	}
	key := fmt.Sprint(len(dr.r))
	dr.r[key] = r
	return "```" + dr.lang + " " + key + "\n```\n"
}
