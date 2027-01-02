// Package render turns a document and its run results back into markdown.
package render

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/termrec"
	"github.com/gdey/markdownshell/termsafe"
)

// Masked stands for a secret block's code and output when
// Options.MaskSecrets is set.
const Masked = "(secret)"

// Options control what Markdown prints.
type Options struct {
	// HideCode leaves out runnable blocks. Other code blocks are part of
	// the prose and stay.
	HideCode bool
	// HideOutput leaves out output, old and new.
	HideOutput bool
	// WriteBack renders for saving to the file: the #! line stays,
	// placeholders keep their {{...}} form with the new value inside, and
	// nothing is left out by show=, show-output= or mdsh:if sections.
	// Otherwise the #! line and section markers are dropped, placeholders
	// print as values, and conditions decide what shows.
	WriteBack bool
	// Env is the caller's environment, for {{$VAR}}: only $MDSH_EXPOSE's
	// names and mdsh's own MDSH_ variables are read (see run.CallerVars);
	// other caller placeholders print as written. Nil means unknown:
	// placeholders keep their stored values and conditions read empty.
	// Write-back never stores a caller value.
	Env []string
	// Terminal renders for showing on a terminal: control characters in
	// code blocks are shown as ^[ and the like (see termsafe.Visible),
	// so the code on the screen is the code that runs.
	Terminal bool
	// MaskSecrets prints a block marked secret with "(secret)" in place
	// of its code and its output, run or saved, for a report someone
	// else may read: secret keeps the output out of the file, and a
	// report shouldn't carry it out either.
	MaskSecrets bool
	// PlainIncludes leaves a number_on include's lines unnumbered, for a
	// caller that draws the numbers in a gutter of its own, as mdsh-gui
	// does. Otherwise printing puts each line's number in front of it.
	PlainIncludes bool
	// InSource, if set, reports whether r's output is already in the
	// document's source, written there by an earlier write-back of the
	// same run, as mdsh-gui does as each run ends. Write-back then
	// replaces that output instead of pushing it down as an earlier run
	// of a block with history=.
	InSource func(r *run.Result) bool
	// History prints each block's earlier runs, kept by history=N, under
	// its output, newest first, each under a line saying how far back
	// it is, when it ran and its exit status. Otherwise printing shows
	// the current output only. Write-back always keeps them.
	History bool
	// Draw, if set, draws a fence a plugin renders, in place of its
	// code, when printing (not for write-back). See Drawn.
	Draw func(b *doc.Block) Drawn
}

// Drawn is what Options.Draw made of a fence: Markdown to print in its
// place, or, when that is empty, the code as usual with Note, if any,
// under it, saying why it wasn't drawn. The caller makes Markdown safe
// for where it is printed; Note is printed as text.
type Drawn struct {
	Markdown string
	Note     string
}

// Markdown renders d with results spliced in after their blocks. Blocks
// without a result, or that didn't run, keep the output already in the
// file. results may be nil, and is matched to blocks by position.
func Markdown(d *doc.Document, results []*run.Result, opts Options) []byte {
	return bytes.Join(Pieces(d, results, opts), nil)
}

// Pieces renders d like Markdown, cut at its blocks so a run can print
// the document as it goes. For block i, piece 3i is the prose before it,
// 3i+1 the block and 3i+2 its output; the last piece is the prose after
// the last block. results may hold nil for blocks that haven't finished.
func Pieces(d *doc.Document, results []*run.Result, opts Options) [][]byte {
	bufs := make([]bytes.Buffer, 3*len(d.Blocks)+1)
	buf := &bufs[0]
	src := d.Src
	lookup := run.NewLookup(d, results, opts.Env)
	var caller map[string]string
	if opts.Env != nil {
		caller = run.CallerVars(d, opts.Env)
	}

	// cuts are the parts of the source that printing leaves out.
	var cuts []doc.Span
	if !opts.WriteBack {
		if d.Shebang != "" {
			cuts = append(cuts, doc.Span{Start: 0, End: lineEnd(src, 0)})
		}
		for _, s := range d.Sections {
			if s.Cond.Eval(run.LookupAt(lookup, d, results, s.If.Start)) {
				cuts = append(cuts, s.If, s.End)
			} else {
				cuts = append(cuts, doc.Span{Start: s.If.Start, End: s.End.End})
			}
		}
		for _, f := range d.Folds {
			cuts = append(cuts, f.Span)
		}
	}
	prose := func(from, to int) {
		for _, k := range keep(from, to, cuts) {
			writeProse(buf, d, k.Start, k.End, results, lookup, caller, opts)
		}
	}
	// Display conditions are checked after the block, so {{$?}} is its
	// own status.
	after := func(b *doc.Block) doc.Lookup { return run.LookupAt(lookup, d, results, b.Output.End) }
	shown := func(b *doc.Block, attr string) bool {
		c, ok := b.Cond(attr)
		return opts.WriteBack || !ok || c.Eval(after(b))
	}

	pos := 0
	for i, b := range d.Blocks {
		buf = &bufs[3*i]
		prose(pos, b.Span.Start)
		pos = b.Output.End
		buf = &bufs[3*i+1]
		if inCut(b.Span.Start, cuts) {
			continue
		}

		var r *run.Result
		if i < len(results) {
			r = results[i]
		}
		if b.IsInclude() {
			// Includes are part of the prose, so the hide flags leave
			// them alone.
			if !shown(b, "show") {
				pos = skipBlankLine(src, pos)
				continue
			}
			writeInclude(buf, src, b, r, opts.WriteBack || opts.PlainIncludes)
			buf = &bufs[3*i+2]
			switch {
			case opts.HideOutput:
			case r != nil && r.Err != nil:
				buf.WriteString(strings.TrimRight(b.Prefix, " ") + "\n")
				buf.WriteString(indent(Output(r, true), b.Prefix))
			case r == nil || !r.Ran:
				buf.Write(src[b.Span.End:b.Output.End])
			}
			continue
		}

		if opts.WriteBack && b.OutputNoSave() {
			// The run's output lives in the session: the file keeps
			// what it holds, as for a block that didn't run.
			r = nil
		}
		showCode := !(opts.HideCode && run.Runnable(b)) && shown(b, "show")
		showOutput := !opts.HideOutput && shown(b, "show-output")
		secret := opts.MaskSecrets && !opts.WriteBack && b.Attrs.Has("secret")
		if showCode && secret {
			buf.Write(src[b.Span.Start:lineEnd(src, b.Span.Start)])
			buf.WriteString(b.Prefix + Masked + "\n")
			buf.Write(src[b.BodySpan.End:b.Span.End])
		} else if showCode {
			code := src[b.Span.Start:b.Span.End]
			if opts.Terminal && !opts.WriteBack {
				code = []byte(termsafe.Visible(string(castFrame(src, b, code))))
			}
			var drawn Drawn
			if opts.Draw != nil && !opts.WriteBack {
				drawn = opts.Draw(b)
			}
			switch {
			case drawn.Markdown != "":
				buf.WriteString(indent(withNewline(drawn.Markdown), b.Prefix))
			case drawn.Note != "":
				buf.Write(code)
				if !bytes.HasSuffix(code, []byte("\n")) {
					buf.WriteByte('\n')
				}
				buf.WriteString(strings.TrimRight(b.Prefix, " ") + "\n")
				buf.WriteString(indent("*"+EscapeMarkdown(drawn.Note)+"*\n", b.Prefix))
			default:
				buf.Write(code)
			}
		}
		buf = &bufs[3*i+2]
		if !showOutput {
			if !showCode {
				pos = skipBlankLine(src, pos)
			}
			continue
		}
		if secret {
			// Run or saved, the output is the secret: say there was
			// some, and nothing of it.
			if r != nil && r.Ran && Output(r, showStderr(d, b, r, after(b))) != "" || (r == nil || !r.Ran) && b.HasOutput() {
				if showCode && !bytes.HasSuffix(src[b.Span.Start:b.Span.End], []byte("\n")) {
					buf.WriteByte('\n')
				}
				if showCode {
					buf.WriteString(strings.TrimRight(b.Prefix, " ") + "\n")
				}
				buf.WriteString(indent(Fence("output", "for="+attrValue(b.ID), Masked+"\n"), b.Prefix))
			} else if !showCode {
				pos = skipBlankLine(src, pos)
			}
			continue
		}
		// Printing shows the current output; write-back keeps the
		// earlier runs under it too.
		saved := b.Output
		if !opts.WriteBack {
			saved = b.CurrentOutput()
		}
		if r == nil || !r.Ran {
			if cap := b.HistoryCap(d.Options); opts.WriteBack && len(b.History) > 0 && historyTrimmed(b, cap) {
				// Saving holds the earlier runs to the cap, and numbers
				// them again.
				end := b.Span.End
				if n := len(b.CurrentParts); n > 0 {
					end = b.CurrentParts[n-1].End
				}
				buf.Write(src[b.Span.End:end])
				if earlier := earlierRuns(src, b, false, cap); earlier != "" {
					buf.WriteString(strings.TrimRight(b.Prefix, " ") + "\n")
					buf.WriteString(earlier)
				}
				continue
			}
			if showCode {
				buf.Write(src[b.Span.End:saved.End])
			} else if kept := dropGap(src[b.Span.End:saved.End], b.Prefix); b.Lead != "" && len(kept) > 0 {
				buf.WriteString(b.Lead)
				buf.Write(bytes.TrimPrefix(kept, []byte(b.Prefix)))
			} else {
				buf.Write(kept)
			}
			if opts.History && !opts.WriteBack {
				if earlier := printedEarlier(src, b, false, b.HistoryCap(d.Options)); earlier != "" {
					buf.WriteString(strings.TrimRight(b.Prefix, " ") + "\n")
					buf.WriteString(earlier)
				}
			}
			continue
		}
		out := output(r, showStderr(d, b, r, after(b)), !opts.WriteBack && !opts.PlainIncludes)
		var earlier string
		if cap := b.HistoryCap(d.Options); opts.WriteBack {
			// A run of a block with a history pushes the output the
			// file holds down as the run before, unless it is this
			// run's own, written there by an earlier write-back.
			push := cap > 0 && (opts.InSource == nil || !opts.InSource(r))
			earlier = earlierRuns(src, b, push, cap)
			if cap > 0 && out == "" {
				// Every run is kept, even one that showed nothing.
				out = emptyOutput(r)
			}
		} else if opts.History {
			// What the file holds is the run before this one, unless it
			// is this run's own.
			push := cap > 0 && (opts.InSource == nil || !opts.InSource(r))
			earlier = printedEarlier(src, b, push, cap)
		}
		if out == "" && earlier == "" {
			if !showCode {
				pos = skipBlankLine(src, pos)
			}
			continue
		}
		if showCode {
			if !bytes.HasSuffix(src[b.Span.Start:b.Span.End], []byte("\n")) {
				buf.WriteByte('\n')
			}
			if out != "" {
				buf.WriteString(strings.TrimRight(b.Prefix, " ") + "\n")
				buf.WriteString(indent(out, b.Prefix))
			}
		} else if out != "" && b.Lead != "" {
			// The output takes the hidden fence's place in its list item.
			buf.WriteString(b.Lead + strings.TrimPrefix(indent(out, b.Prefix), b.Prefix))
		} else if out != "" {
			buf.WriteString(indent(out, b.Prefix))
		}
		if earlier != "" {
			buf.WriteString(strings.TrimRight(b.Prefix, " ") + "\n")
			buf.WriteString(earlier)
		}
	}
	buf = &bufs[len(bufs)-1]
	prose(pos, len(src))
	out := make([][]byte, len(bufs))
	for i := range bufs {
		out[i] = bufs[i].Bytes()
	}
	return out
}

// EscapeMarkdown escapes s, one line of text, so markdown prints it as
// it is: no emphasis, links, HTML or code in it take effect.
func EscapeMarkdown(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\`*_{}[]()<>#+-.!|~&", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// castFrame is code, block b's fence, with a cast fence's recording,
// which a terminal would show as JSON, swapped for the text of the frame
// its frame= names, or the last: what the screen showed. Any other
// block's code is returned as it is.
func castFrame(src []byte, b *doc.Block, code []byte) []byte {
	if b.Lang != "cast" || !termrec.IsCast([]byte(b.Body)) {
		return code
	}
	rec, err := termrec.ReadCast(strings.NewReader(b.Body))
	if err != nil {
		return code
	}
	n, _ := strconv.Atoi(b.Attrs["frame"])
	text, err := termrec.StillText(rec, n)
	if err != nil {
		return code
	}
	var out []byte
	out = append(out, src[b.Span.Start:b.BodySpan.Start]...)
	out = append(out, indent(withNewline(text), b.Prefix)...)
	return append(out, src[b.BodySpan.End:b.Span.End]...)
}

// showStderr decides whether a block's stderr is shown: its show-stderr=
// if set, else the front matter's show_stderr, else only if it failed.
func showStderr(d *doc.Document, b *doc.Block, r *run.Result, lookup doc.Lookup) bool {
	if c, ok := b.Cond("show-stderr"); ok {
		return c.Eval(lookup)
	}
	if d.Options.ShowStderr != nil {
		return *d.Options.ShowStderr
	}
	return r.Failed()
}

// keep returns the parts of [from, to) outside every cut.
func keep(from, to int, cuts []doc.Span) []doc.Span {
	out := []doc.Span{{Start: from, End: to}}
	for _, c := range cuts {
		var next []doc.Span
		for _, k := range out {
			if c.End <= k.Start || c.Start >= k.End {
				next = append(next, k)
				continue
			}
			if k.Start < c.Start {
				next = append(next, doc.Span{Start: k.Start, End: c.Start})
			}
			if c.End < k.End {
				next = append(next, doc.Span{Start: c.End, End: k.End})
			}
		}
		out = next
	}
	return out
}

func inCut(pos int, cuts []doc.Span) bool {
	for _, c := range cuts {
		if pos >= c.Start && pos < c.End {
			return true
		}
	}
	return false
}

func lineEnd(src []byte, pos int) int {
	if i := bytes.IndexByte(src[pos:], '\n'); i >= 0 {
		return pos + i + 1
	}
	return len(src)
}

// writeProse writes src[from:to], filling in the placeholders and output
// copies inside it. A placeholder takes its value from lookup, else keeps
// its stored value. {{$?}} is the status of the last block above it that
// ran.
func writeProse(buf *bytes.Buffer, d *doc.Document, from, to int, results []*run.Result, lookup doc.Lookup, caller map[string]string, opts Options) {
	p, c := 0, 0
	for {
		for p < len(d.Placeholders) && d.Placeholders[p].Span.Start < from {
			p++
		}
		for c < len(d.Copies) && d.Copies[c].Span.Start < from {
			c++
		}
		var ph *doc.Placeholder
		var cp *doc.Copy
		if p < len(d.Placeholders) && d.Placeholders[p].Span.End <= to {
			ph = d.Placeholders[p]
		}
		if c < len(d.Copies) && d.Copies[c].Span.End <= to && (ph == nil || d.Copies[c].Span.Start < ph.Span.Start) {
			cp, ph = d.Copies[c], nil
		}
		switch {
		case ph != nil:
			buf.Write(d.Src[from:ph.Span.Start])
			v, ok := run.LookupAt(lookup, d, results, ph.Span.Start)(ph.Ref)
			if !ok {
				v = ph.Value
			}
			switch {
			case ph.Caller() && opts.WriteBack:
				// The caller's environment is never stored in the
				// file, and a value stored by an older mdsh is dropped.
				buf.WriteString(ph.Ref.String())
			case opts.WriteBack && noSave(d, ph):
				// A nosave block's values, and a nosave input's, stay
				// as the file has them.
				buf.Write(d.Src[ph.Span.Start:ph.Span.End])
			case opts.WriteBack && secretCapture(d, ph):
				// An http block's secret capture or header is never stored.
				buf.WriteString(ph.Ref.String())
			case opts.WriteBack:
				buf.WriteString(ph.Source(v))
			case ph.Caller() && caller != nil && !hasKey(caller, ph.Var):
				// Not exposed (see run.CallerVars): shown as written,
				// so the reader can tell why it has no value.
				buf.WriteString(ph.Ref.String())
			default:
				buf.WriteString(v)
			}
			from = ph.Span.End
		case cp != nil:
			buf.Write(d.Src[from:cp.Span.Start])
			from = cp.Span.End
			if text, ok := copyText(d, cp, results, lookup, opts); ok {
				buf.WriteString(text)
			} else if from < to {
				from = min(skipBlankLine(d.Src, from), to)
			}
		default:
			buf.Write(d.Src[from:to])
			return
		}
	}
}

// copyText renders output copy c: the output its block wrote in this
// run, else what c holds now. ok is false when c isn't printed, because
// the output is hidden or empty.
func copyText(d *doc.Document, c *doc.Copy, results []*run.Result, lookup doc.Lookup, opts Options) (text string, ok bool) {
	if opts.HideOutput && !opts.WriteBack {
		return "", false
	}
	i := slices.IndexFunc(d.Blocks, func(b *doc.Block) bool { return b.ID == c.For })
	if i < 0 || d.Blocks[i].IsInclude() || d.Blocks[i].IsTape() {
		return string(d.Src[c.Span.Start:c.Span.End]), true
	}
	b := d.Blocks[i]
	if opts.WriteBack && (b.NoSave() || c.NoSave) {
		return string(d.Src[c.Span.Start:c.Span.End]), true
	}
	if cond, ok := b.Cond("show-output"); ok && !opts.WriteBack && !cond.Eval(run.LookupAt(lookup, d, results, b.Output.End)) {
		return "", false
	}
	if i >= len(results) || results[i] == nil || !results[i].Ran {
		return string(d.Src[c.Span.Start:c.Span.End]), true
	}
	r := results[i]
	main, stderr := outputParts(r, showStderr(d, b, r, run.LookupAt(lookup, d, results, b.Output.End)), false)
	out := main
	if r.Spill != nil {
		out = spillFence(r, c.Window, !opts.WriteBack && !opts.PlainIncludes)
	}
	if c.Stream == "stderr" {
		out = stderr
	}
	if out == "" {
		if !opts.WriteBack {
			return "", false
		}
		// Keep an empty copy, so the next run can fill it.
		switch {
		case c.Stream == "stderr":
			out = Fence("output", fmt.Sprintf("for=%s stream=stderr", attrValue(b.ID)), "")
		case run.OutKind(b) == "text":
			out = Fence("output", fmt.Sprintf("for=%s exit=%d", attrValue(b.ID), r.Status), "")
		default:
			out = doc.RegionStart(b.ID) + "\n" + doc.RegionEnd + "\n"
		}
	}
	out = indent(out, c.Prefix)
	if c.Lead != "" {
		out = c.Lead + strings.TrimPrefix(out, c.Prefix)
	}
	if end := d.Src[c.Span.Start:c.Span.End]; !bytes.HasSuffix(end, []byte("\n")) {
		out = strings.TrimSuffix(out, "\n")
	}
	return out, true
}

// secretCapture reports whether placeholder ph reads a secret from an
// http block: a capture marked secret, or a masked header.
func secretCapture(d *doc.Document, ph *doc.Placeholder) bool {
	if ph.BlockID == "" {
		return false
	}
	b := d.Block(ph.BlockID)
	return b != nil && b.SecretRef(ph.Ref, d.Options.HTTP.SecretHeaders)
}

// noSave reports whether placeholder ph reads a nosave block's variable
// or status, or the variable a nosave input binds.
func noSave(d *doc.Document, ph *doc.Placeholder) bool {
	var b *doc.Block
	if ph.BlockID != "" {
		b = d.Block(ph.BlockID)
	} else if !ph.Fact() {
		b = d.InputFor(ph.Var)
	}
	return b != nil && b.NoSave()
}

// dropGap drops the blank lines, which may hold only prefix, at the start
// of s.
func dropGap(s []byte, prefix string) []byte {
	p := []byte(strings.TrimRight(prefix, " "))
	for len(s) > 0 {
		end := lineEnd(s, 0)
		if len(bytes.TrimSpace(bytes.TrimPrefix(s[:end], p))) > 0 {
			break
		}
		s = s[end:]
	}
	return s
}

// skipBlankLine skips one blank line at pos, so a hidden block doesn't
// leave a double gap in the prose.
func skipBlankLine(src []byte, pos int) int {
	if bytes.HasPrefix(src[pos:], []byte("\r\n")) {
		return pos + 2
	}
	if bytes.HasPrefix(src[pos:], []byte("\n")) {
		return pos + 1
	}
	return pos
}

// Prose renders d with every runnable block and all output left out.
// results may hold the include blocks' lines, as from run.Includes.
func Prose(d *doc.Document, results []*run.Result, env []string) []byte {
	return Markdown(d, results, Options{HideCode: true, HideOutput: true, Env: env})
}

// Output renders one block's result as the markdown that follows it.
// stderr is included only when withStderr is set; mdsh's own errors
// always are. It returns "" when there is nothing to show.
func Output(r *run.Result, withStderr bool) string {
	return output(r, withStderr, false)
}

// output is Output, with an out=file window's lines numbered when its
// fence asks with number_on and numbered is set, as for printing.
func output(r *run.Result, withStderr, numbered bool) string {
	main, stderr := outputParts(r, withStderr, numbered)
	if main != "" && stderr != "" {
		return main + "\n" + stderr
	}
	return main + stderr
}

// outputParts renders r's output as Output does, in two parts: stdout
// (a fence, or a region for markdown and images) and the stderr fence.
func outputParts(r *run.Result, withStderr, numbered bool) (main, errFence string) {
	var b strings.Builder
	id := r.Block.ID
	stderr := ""
	if withStderr {
		stderr = string(r.Stderr)
	}
	if r.Err != nil {
		if stderr != "" && !strings.HasSuffix(stderr, "\n") {
			stderr += "\n"
		}
		stderr += "mdsh: " + r.Err.Error() + "\n"
	}

	// at= stamps the run's start on the entry's first part: the stdout
	// fence or region, else the stderr fence.
	at := At(r)
	open := doc.RegionStartAt(id, at)
	kind := run.OutKind(r.Block)
	if kind == "recording" && r.Image == "" && len(r.Stdout) > 0 {
		// A recording swapped for the text of a frame of it.
		kind = "text"
	}
	if kind == "file" && r.Spill == nil {
		// The block didn't get as far as writing its file.
		kind = "text"
	}
	switch kind {
	case "file":
		b.WriteString(spillFence(r, r.Block.OutWindow, numbered))
	case "markdown":
		if len(r.Stdout) > 0 {
			b.WriteString(open + "\n")
			b.WriteString(withNewline(string(r.Stdout)))
			b.WriteString(doc.RegionEnd + "\n")
		}
	case "image", "screenshot", "recording":
		if r.Image != "" {
			link := r.Image
			// frame= picks the frame a still view, such as a PDF, shows.
			if f := r.Block.Attrs["frame"]; f != "" && kind == "recording" {
				link += "#frame=" + f
			}
			// The alt text is the block's name, or what the output is
			// when mdsh made the name up.
			alt := id
			if !r.Block.Named() || doc.GeneratedID(id) {
				alt = kind
			}
			b.WriteString(open + "\n")
			fmt.Fprintf(&b, "![%s](%s)\n", alt, link)
			b.WriteString(doc.RegionEnd + "\n")
		}
	default:
		if len(r.Stdout) > 0 || r.Status != 0 || r.Exited {
			attrs := fmt.Sprintf("for=%s exit=%d", attrValue(id), r.Status)
			if r.Exited {
				attrs += " exited"
			}
			if at != "" {
				attrs += " at=" + at
			}
			b.WriteString(Fence("output", attrs, string(r.Stdout)))
		}
	}
	if stderr != "" {
		attrs := fmt.Sprintf("for=%s stream=stderr", attrValue(id))
		if at != "" && b.Len() == 0 {
			attrs += " at=" + at
		}
		errFence = Fence("output", attrs, stderr)
	}
	return b.String(), errFence
}

// At is r's start time as an output's at= writes it: UTC, RFC 3339 to
// the second. It is "" for a result with no start time.
func At(r *run.Result) string { return r.At() }

// writeInclude writes include block b with the lines r read as its body.
// Printing numbers the lines if b asks for it; with plain, as for
// write-back, they are written as they are. Without lines, b is written
// as it is in src.
func writeInclude(buf *bytes.Buffer, src []byte, b *doc.Block, r *run.Result, plain bool) {
	if r == nil || !r.Ran || r.Err != nil {
		buf.Write(src[b.Span.Start:b.Span.End])
		return
	}
	body := withNewline(string(r.Stdout))
	if inc, _ := b.Include(); inc.Numbered && !plain {
		body = NumberLines(body, max(r.FirstLine, 1))
	}
	open := string(src[b.Span.Start:lineEnd(src, b.Span.Start)])
	closing := string(src[b.BodySpan.End:b.Span.End])
	// A longer fence keeps the lines from closing it.
	if n := fenceLen(b.Fence[0], body); n > len(b.Fence) || closing == "" || !strings.HasSuffix(open, "\n") {
		head := b.Lead
		if head == "" {
			head = b.Prefix
		}
		f := strings.Repeat(b.Fence[:1], max(n, len(b.Fence)))
		open, closing = head+f+b.Info+"\n", b.Prefix+f+"\n"
	}
	buf.WriteString(open)
	buf.WriteString(indent(body, b.Prefix))
	buf.WriteString(closing)
}

// NumberLines starts each line of s with its number, counting from first.
func NumberLines(s string, first int) string {
	lines := strings.SplitAfter(strings.TrimSuffix(s, "\n"), "\n")
	w := len(strconv.Itoa(first + len(lines) - 1))
	var b strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&b, "%*d  %s", w, first+i, line)
	}
	return withNewline(b.String())
}

// fenceLen returns the length of a fence of c that no run of c in s can
// close: at least 3, and longer than the longest run.
func fenceLen(c byte, s string) int {
	n, run := 3, 0
	for i := 0; i < len(s); i++ {
		if s[i] != c {
			run = 0
			continue
		}
		if run++; run >= n {
			n = run + 1
		}
	}
	return n
}

// Fence wraps body in a backtick fence long enough that body can't close it.
func Fence(lang, attrs, body string) string {
	n := 3
	run := 0
	for i := 0; i < len(body); i++ {
		if body[i] == '`' {
			run++
			if run >= n {
				n = run + 1
			}
		} else {
			run = 0
		}
	}
	f := strings.Repeat("`", n)
	info := lang
	if attrs != "" {
		info += " {" + attrs + "}"
	}
	return f + info + "\n" + withNewline(body) + f + "\n"
}

// indent starts each line of s with prefix, trimming the prefix's trailing
// spaces on blank lines.
func indent(s, prefix string) string {
	if prefix == "" {
		return s
	}
	var b strings.Builder
	for _, line := range strings.SplitAfter(s, "\n") {
		if line == "" {
			continue
		}
		if line == "\n" || line == "\r\n" {
			b.WriteString(strings.TrimRight(prefix, " "))
		} else {
			b.WriteString(prefix)
		}
		b.WriteString(line)
	}
	return b.String()
}

func withNewline(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

func attrValue(s string) string {
	if strings.ContainsAny(s, " \t\"{}") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}

func hasKey(m map[string]string, k string) bool {
	_, ok := m[k]
	return ok
}

// spillFence is the output fence of r, a block with out=file: an include
// of its file, with window, the fence's window attributes, and the lines
// they pick as its body, numbered with number_on when numbered is set.
func spillFence(r *run.Result, window doc.Attrs, numbered bool) string {
	attrs := fmt.Sprintf("for=%s exit=%d", attrValue(r.Block.ID), r.Status)
	if r.Exited {
		attrs += " exited"
	}
	if r.Spill.Truncated {
		attrs += " truncated"
	}
	if at := At(r); at != "" {
		attrs += " at=" + at
	}
	attrs += " " + doc.IncludeAttr + " file=" + attrValue(r.Spill.File)
	for _, k := range doc.WindowAttrs {
		if v, ok := window[k]; ok {
			attrs += " " + k
			if v != "" {
				attrs += "=" + attrValue(v)
			}
		}
	}
	w, inc, err := r.Spill.Window(r, window)
	body := string(w.Text)
	if err == nil && numbered && inc.Numbered && body != "" {
		body = NumberLines(withNewline(body), max(w.First, 1))
	}
	return Fence("output", attrs, body)
}
