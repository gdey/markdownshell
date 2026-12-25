package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gdey/goctave"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/env"
)

// octave holds a session's Octave workspace: one interpreter that every
// octave block of the document runs in, in turn, so that what one block
// sets the next one reads, as a shell's variables are. It starts with
// the first octave block. mu guards it, since Kill comes from another
// goroutine while a block runs.
type octave struct {
	mu     sync.Mutex
	in     *goctave.Interpreter
	busy   bool
	cancel context.CancelFunc
}

// start is the workspace's interpreter, started if there is none, for a
// block to run in, with the context to run it under, which kill
// cancels. Call done when the block ends.
func (o *octave) start(ctx context.Context) (*goctave.Interpreter, context.Context) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.in == nil {
		o.in = goctave.New()
	}
	o.busy = true
	ctx, o.cancel = context.WithCancel(ctx)
	return o.in, ctx
}

func (o *octave) done() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.busy = false
	if o.cancel != nil {
		o.cancel()
		o.cancel = nil
	}
}

// kill stops the octave block that is running, if one is, and drops the
// workspace, so the next octave block starts a new one, as the next
// shell block does after Kill. It reports whether a block was running.
func (o *octave) kill() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.busy || o.in == nil {
		return false
	}
	// Interrupt stops an evaluation under way, but does nothing before
	// the interpreter has begun one, which a Kill just after the block
	// started can catch; cancelling the block's context covers that
	// gap, as the interpreter won't start under a cancelled one.
	o.cancel()
	o.in.Interrupt()
	o.in = nil
	return true
}

// runOctave runs octave block b in in and puts what it did in r. The
// error that stopped it, with Octave's trace, goes on stderr, with status
// 1. By default, and with out=markdown, the output is Markdown: displayed
// matrices, cell arrays and structs as tables, the rest as fenced text,
// and a link to each figure the block drew, saved as
// <doc>.assets/<block id>-fig<N>.png. With out=text it is what the block
// printed, and figures aren't saved; with out=image the block's first
// figure is its image.
//
// getenv in the block reads environ, the variables a shell block would
// see; vars are the block's variables placeholders read, which r.Vars
// gets as the block left them.
func runOctave(ctx context.Context, d *doc.Document, b *doc.Block, r *Result, opts Options, in *goctave.Interpreter, environ []string, vars []string, emit func(Event)) {
	r.Ran = true
	setGetenv(in, octaveEnviron(d, b, opts, environ))
	defer func() {
		if len(vars) > 0 {
			r.Vars = octaveVars(ctx, in, vars)
		}
	}()
	kind, rel := outKind(b)
	bo := goctave.BlockOptions{
		Name:      b.ID,
		FirstLine: bodyLine(d, b),
		Markdown:  kind == "markdown",
	}
	if t, ok := b.Attrs["timeout"]; ok {
		dur, err := time.ParseDuration(t)
		if err != nil {
			r.Err = fmt.Errorf("timeout: %w", err)
			return
		}
		bo.Timeout = dur
	}
	// PNG, which terminals, PDFs and every viewer can show, unless an
	// image's path asks for SVG.
	bo.FigureFormat = goctave.FigurePNG
	if kind == "image" && strings.EqualFold(filepath.Ext(rel), ".svg") {
		bo.FigureFormat = goctave.FigureSVG
	}
	br, err := in.RunBlock(ctx, b.Body, bo)
	out, octErr := splitOctave(br)
	errs := withBlockFrame(octErr, b, br)
	if br.Err != nil {
		r.Status = 1
		if _, ok := b.Attrs["timeout"]; ok && errors.Is(br.Err, context.DeadlineExceeded) && ctx.Err() == nil {
			r.TimedOut = true
			r.Err = fmt.Errorf("timed out after %s", b.Attrs["timeout"])
		}
	}
	if br.Result != nil && br.Result.Quit {
		r.Status = br.Result.ExitStatus
	}
	if err != nil {
		r.Err = errors.Join(r.Err, err)
	}

	switch kind {
	case "image":
		if len(br.Figures) == 0 {
			if r.Err == nil && br.Err == nil {
				r.Err = errors.New("out=image: the block drew no figure")
			}
			break
		}
		f := br.Figures[0]
		ext := ".svg"
		if f.MIME == "image/png" {
			ext = ".png"
		}
		rel, rerr := resolveRes(rel, opts)
		if rerr == nil {
			r.Image, rerr = saveAsset(b, rel, f.Data, f.MIME, ext, opts)
		}
		if r.Err == nil {
			r.Err = rerr
		}
		if len(br.Figures) > 1 {
			errs = fmt.Sprintf("out=image shows figure %d of the %d the block drew: out=markdown shows them all\n", f.Number, len(br.Figures)) + errs
		}
	case "markdown":
		var md strings.Builder
		// The error goes on stderr, as for any block, so it is taken out
		// of the text it ends.
		text, ok := withoutError(br.Markdown, octErr)
		if !ok {
			errs = ""
		}
		md.WriteString(text)
		for _, f := range br.Figures {
			link, ferr := saveAsset(b, figureAsset(b, f, opts), f.Data, f.MIME, filepath.Ext(figureAsset(b, f, opts)), opts)
			if ferr != nil {
				if r.Err == nil {
					r.Err = ferr
				}
				continue
			}
			if md.Len() > 0 && !strings.HasSuffix(md.String(), "\n\n") {
				if !strings.HasSuffix(md.String(), "\n") {
					md.WriteByte('\n')
				}
				md.WriteByte('\n')
			}
			fmt.Fprintf(&md, "![%s](%s)\n", mdAlt(f.Alt), link)
		}
		out = md.String()
	}

	r.Stdout = []byte(out)
	if out != "" {
		emit(Event{Kind: Stdout, Block: b, Data: r.Stdout})
	}
	if errs != "" {
		r.Stderr = []byte(errs)
		emit(Event{Kind: Stderr, Block: b, Data: r.Stderr})
	}
	if b.SpillsOutput() {
		if err := spill(d, b, r, opts); err != nil && r.Err == nil {
			r.Err = err
		}
	}
}

// octaveEnviron is what getenv reads in octave block b: environ, the
// variables the document's top-level shell gets, and the MDSH_ ones a
// shell block gets (see prelude), the MDSH_VAR_ ones inputs bind among
// them.
func octaveEnviron(d *doc.Document, b *doc.Block, opts Options, environ []string) map[string]string {
	m := env.Vars(environ)
	dir := opts.Dir
	if dir == "" {
		dir, _ = os.Getwd()
	}
	m["MDSH_BLOCK"], m["MDSH_FILE"], m["MDSH_DIR"], m["MDSH_MODE"] = b.ID, opts.File, dir, mode(opts.Mode)
	for _, in := range d.Blocks {
		if name, value, ok := in.Var(); ok {
			m[name] = value
		}
	}
	return m
}

// setGetenv gives in a getenv that reads m: getenv('NAME') is NAME's
// value, or "" when it isn't set, as in Octave.
func setGetenv(in *goctave.Interpreter, m map[string]string) {
	in.RegisterFunc("getenv", func(name string) string { return m[name] })
}

// octaveVars reads the variables names from in, as placeholders show
// them: a string as it is, anything else as num2str makes it, and ""
// for one that isn't set or that num2str can't make text of.
func octaveVars(ctx context.Context, in *goctave.Interpreter, names []string) map[string]string {
	out := map[string]string{}
	for _, name := range names {
		v, ok := in.Get(name)
		if !ok {
			out[name] = ""
			continue
		}
		if goctave.ClassOf(v) == "char" {
			out[name], _ = goctave.ToString(v)
			continue
		}
		res, err := in.Call(ctx, "num2str", 1, v)
		if err != nil || len(res) == 0 {
			out[name] = ""
			continue
		}
		out[name], _ = goctave.ToString(res[0])
	}
	return out
}

// splitOctave splits a block's text into what it printed and the error
// that stopped it, with its trace, which RunBlock puts at the end.
func splitOctave(br *goctave.BlockResult) (out, errs string) {
	if br == nil {
		return "", ""
	}
	if br.Err == nil {
		return br.Text, ""
	}
	msg := br.Err.Error() + "\n"
	i := strings.LastIndex(br.Text, msg)
	if i < 0 || (i > 0 && br.Text[i-1] != '\n') {
		return "", br.Text
	}
	return br.Text[:i], br.Text[i:]
}

// withoutError takes error text errText out of the end of md, the
// Markdown RunBlock made, where it ends the last fenced text block, and
// drops that block if nothing else is in it. It reports false, with md
// as it was, when errText isn't there.
func withoutError(md, errText string) (string, bool) {
	if errText == "" {
		return md, true
	}
	e := strings.TrimRight(errText, "\n") + "\n"
	i := strings.LastIndex(md, e)
	if i < 0 || (i > 0 && md[i-1] != '\n') {
		return md, false
	}
	closing := md[i+len(e):]
	fence := strings.TrimSuffix(closing, "\n")
	if fence == "" || strings.Trim(fence, "`") != "" || !strings.HasSuffix(closing, "\n") {
		return md, false
	}
	before := md[:i]
	if open := fence + "text\n"; strings.HasSuffix(before, open) {
		rest := strings.TrimRight(strings.TrimSuffix(before, open), "\n")
		if rest != "" {
			rest += "\n"
		}
		return rest, true
	}
	return before + closing, true
}

// withBlockFrame ends error text errs with the frame of block b, as
// Octave ends a script's trace with the script, so that the error names
// the document's line even when it wasn't in a function.
func withBlockFrame(errs string, b *doc.Block, br *goctave.BlockResult) string {
	if errs == "" || br == nil || br.Err == nil || br.Err.Line <= 0 {
		return errs
	}
	if !strings.Contains(errs, "error: called from\n") {
		errs += "error: called from\n"
	}
	return errs + fmt.Sprintf("    %s at line %d column %d\n", b.ID, br.Err.Line, max(br.Err.Column, 1))
}

// figureAsset is where out=markdown saves figure f of block b:
// <doc>.assets/<block id>-fig<N>.png.
func figureAsset(b *doc.Block, f goctave.SavedFigure, opts Options) string {
	ext := ".svg"
	if f.MIME == "image/png" {
		ext = ".png"
	}
	return filepath.ToSlash(filepath.Join(assetsDir(opts), fmt.Sprintf("%s-fig%d%s", b.ID, f.Number, ext)))
}

// mdAlt makes s safe as an image's alt text: one line, no brackets.
func mdAlt(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("[", "(", "]", ")", "\\", "/").Replace(s)
}

// bodyLine is the line of the document b's body starts on, counting
// from 1, so Octave's errors name the document's lines.
func bodyLine(d *doc.Document, b *doc.Block) int {
	if b.BodySpan.Start <= 0 || b.BodySpan.Start > len(d.Src) {
		return 0
	}
	return bytes.Count(d.Src[:b.BodySpan.Start], []byte("\n")) + 1
}
