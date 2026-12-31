// Command octave is the mdsh plugin that runs octave fences with
// goctave (https://github.com/gdey/goctave, MIT), a pure-Go Octave
// interpreter. It is a run plugin: built with GOOS=wasip1 GOARCH=wasm
// into run.wasm, it reads blocks from mdsh one at a time and runs them
// all in one workspace, so what one block sets the next one reads, for
// as long as the document's session lasts.
//
// mdsh doesn't bundle it: a tag octave-vX.Y.Z builds, signs and
// releases it (.github/workflows/plugin-octave.yml), and users install
// it with mdsh plugin install. See docs/plugins/octave.md.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/gdey/goctave"
	abi "github.com/gdey/markdownshell/pluginabi"
)

func main() {
	rr := abi.NewRunReader(os.Stdin)
	w := abi.NewRunWriter(os.Stdout)
	ws := &workspace{w: w}
	for {
		req, err := rr.Next()
		if err != nil || req.Op == abi.OpClose {
			return
		}
		switch req.Op {
		case abi.OpRun:
			w.Done(ws.run(req))
		case abi.OpVars:
			w.Done(abi.RunResponse{Vars: ws.vars(req.Vars)})
		default:
			w.Done(abi.RunResponse{Stderr: fmt.Sprintf("octave: no op %q\n", req.Op), Status: 1})
		}
	}
}

// workspace is the document's Octave workspace: one interpreter, made
// by the first block, that every block runs in.
type workspace struct {
	in  *goctave.Interpreter
	w   *abi.RunWriter
	out *stream
	// env is what getenv reads: the running block's environment.
	env map[string]string
}

// interp is the workspace's interpreter, made on the first block with
// that block's settings.
func (ws *workspace) interp(req abi.RunRequest) *goctave.Interpreter {
	if ws.in != nil {
		return ws.in
	}
	ws.out = &stream{w: ws.w}
	opts := []goctave.Option{goctave.WithStdout(ws.out)}
	if _, ok := req.Settings["seed"]; ok {
		opts = append(opts, goctave.WithSeed(int64(req.SettingInt("seed"))))
	}
	ws.in = goctave.New(opts...)
	ws.in.RegisterFunc("getenv", func(name string) string { return ws.env[name] })
	return ws.in
}

// run runs block req in the workspace. Its output is Octave's text, or
// with out=markdown the Markdown goctave makes of it, with a link,
// ![alt](fig:N), to each figure the block drew; the error that stopped
// it, with its trace, is on stderr with status 1.
func (ws *workspace) run(req abi.RunRequest) abi.RunResponse {
	in := ws.interp(req)
	ws.env = req.Env
	ws.out.reset()
	ctx := context.Background()
	bo := goctave.BlockOptions{
		Name:         req.ID,
		FirstLine:    req.Line,
		Markdown:     req.Out == abi.OutMarkdown,
		Timeout:      time.Duration(req.Timeout) * time.Millisecond,
		FigureFormat: goctave.FigurePNG,
	}
	if req.Figures == abi.FigureSVG {
		bo.FigureFormat = goctave.FigureSVG
	}
	br, err := in.RunBlock(ctx, req.Body, bo)
	ws.out.flush()
	var resp abi.RunResponse
	out, octErr := splitOctave(br)
	errs := withBlockFrame(octErr, req.ID, br)
	if br != nil && br.Err != nil {
		resp.Status = 1
		resp.TimedOut = errors.Is(br.Err, context.DeadlineExceeded)
	}
	if br != nil && br.Result != nil && br.Result.Quit {
		resp.Status = br.Result.ExitStatus
	}
	if err != nil && (br == nil || !errors.Is(err, br.Err)) {
		// A figure that didn't render, or an interpreter that couldn't
		// start the block.
		errs += "error: " + err.Error() + "\n"
		resp.Status = max(resp.Status, 1)
	}
	if br != nil && (req.Out == abi.OutMarkdown || req.Out == abi.OutImage) {
		for _, f := range br.Figures {
			resp.Figures = append(resp.Figures, abi.Figure{Number: f.Number, MIME: f.MIME, Alt: f.Alt, Data: base64.StdEncoding.EncodeToString(f.Data)})
		}
	}
	if req.Out == abi.OutMarkdown && br != nil {
		// The error goes on stderr, as for any block, so it is taken out
		// of the text it ends.
		text, ok := withoutError(br.Markdown, octErr)
		if !ok {
			errs = ""
		}
		var md strings.Builder
		md.WriteString(text)
		for _, f := range resp.Figures {
			if md.Len() > 0 && !strings.HasSuffix(md.String(), "\n\n") {
				if !strings.HasSuffix(md.String(), "\n") {
					md.WriteByte('\n')
				}
				md.WriteByte('\n')
			}
			fmt.Fprintf(&md, "![%s](fig:%d)\n", mdAlt(f.Alt), f.Number)
		}
		out = md.String()
	}
	resp.Stdout, resp.Stderr = out, errs
	if len(req.Vars) > 0 {
		resp.Vars = ws.vars(req.Vars)
	}
	return resp
}

// vars reads the variables names from the workspace, as prose shows
// them: a string as it is, anything else as num2str makes it, and ""
// for one that isn't set or that num2str can't make text of.
func (ws *workspace) vars(names []string) map[string]string {
	out := map[string]string{}
	for _, name := range names {
		out[name] = ""
	}
	if ws.in == nil {
		return out
	}
	ctx := context.Background()
	for _, name := range names {
		v, ok := ws.in.Get(name)
		if !ok {
			continue
		}
		if goctave.ClassOf(v) == "char" {
			out[name], _ = goctave.ToString(v)
			continue
		}
		res, err := ws.in.Call(ctx, "num2str", 1, v)
		if err != nil || len(res) == 0 {
			continue
		}
		out[name], _ = goctave.ToString(res[0])
	}
	return out
}

// streamMax is how much of a block's output streams. The response
// carries all of it, and both count toward mdsh's limit
// (abi.MaxRunOutput), so past this a block's text shows when it ends.
const streamMax = 1 << 20

// streamChunk is the most text one stream line carries: well under
// abi.MaxStreamLine, even with every byte escaped as JSON.
const streamChunk = 8 << 10

// stream sends what a block prints to mdsh as it prints, a line at a
// time where it can, so mdsh shows it while the block runs.
type stream struct {
	w    *abi.RunWriter
	buf  []byte
	sent int
}

func (s *stream) reset() { s.buf, s.sent = s.buf[:0], 0 }

func (s *stream) Write(p []byte) (int, error) {
	if s.sent >= streamMax {
		return len(p), nil
	}
	s.buf = append(s.buf, p...)
	// Send whole lines, so a value printed in pieces arrives whole; a
	// long line without one goes once it fills a chunk.
	if i := strings.LastIndexByte(string(s.buf), '\n'); i >= 0 {
		s.send(i + 1)
	} else if len(s.buf) >= streamChunk {
		s.send(len(s.buf))
	}
	return len(p), nil
}

// send sends the first n bytes of the buffer.
func (s *stream) send(n int) {
	for n > 0 && s.sent < streamMax {
		k := min(n, streamChunk, streamMax-s.sent)
		// Not inside a UTF-8 sequence, which JSON would mangle.
		for k < n && k > 0 && s.buf[k]&0xC0 == 0x80 {
			k--
		}
		if k == 0 {
			k = min(n, streamChunk)
		}
		s.w.Stdout(string(s.buf[:k]))
		s.sent += k
		s.buf = s.buf[k:]
		n -= k
	}
	if s.sent >= streamMax {
		s.buf = s.buf[:0]
	}
}

// flush sends what is left once a block ends.
func (s *stream) flush() { s.send(len(s.buf)) }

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

// withBlockFrame ends error text errs with the frame of block id, as
// Octave ends a script's trace with the script, so that the error names
// the document's line even when it wasn't in a function.
func withBlockFrame(errs, id string, br *goctave.BlockResult) string {
	if errs == "" || br == nil || br.Err == nil || br.Err.Line <= 0 {
		return errs
	}
	if !strings.Contains(errs, "error: called from\n") {
		errs += "error: called from\n"
	}
	return errs + fmt.Sprintf("    %s at line %d column %d\n", id, br.Err.Line, max(br.Err.Column, 1))
}

// mdAlt makes s safe as an image's alt text: one line, no brackets.
func mdAlt(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("[", "(", "]", ")", "\\", "/").Replace(s)
}
