package goctave

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gdey/goctave/value"
)

// FigureFormat selects the file format RunBlock renders figures in.
type FigureFormat int

// The figure formats.
const (
	// FigureSVG renders figures as SVG documents (image/svg+xml).
	FigureSVG FigureFormat = iota
	// FigurePNG renders figures as PNG images (image/png).
	FigurePNG
)

// String returns the file extension of the format: "svg" or "png".
func (f FigureFormat) String() string {
	if f == FigurePNG {
		return "png"
	}
	return "svg"
}

// FileWriter stores the figure files of RunBlock. name is
// BlockOptions.FigureDir joined with the file name. A notebook host
// implements it to control where assets go (and to track which files a
// block owns, so that it can delete the ones a re-run no longer produces).
type FileWriter interface {
	WriteFile(name string, data []byte) error
}

// OSFileWriter is the FileWriter RunBlock uses when BlockOptions.Writer is
// nil: it creates missing directories and writes the file to the host file
// system. A file that already has exactly the wanted content is left
// untouched, so re-running a notebook does not change modification times.
type OSFileWriter struct{}

// WriteFile implements FileWriter.
func (OSFileWriter) WriteFile(name string, data []byte) error {
	if old, err := os.ReadFile(name); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o644)
}

// DefaultFigureNamePattern is the default of
// BlockOptions.FigureNamePattern.
const DefaultFigureNamePattern = "<name>-fig<N>.<ext>"

// BlockOptions configures RunBlock.
type BlockOptions struct {
	// Name identifies the block (a block id, or the document name). It is
	// the source name in error traces and the <name> part of figure file
	// names.
	Name string
	// FirstLine is the line number, in the enclosing document, of the
	// first line of the block's source. With it every line reported for
	// the block (events, displayed values, errors, stack frames of
	// functions the block defines) is a line of the document. 0 and 1 mean
	// no offset.
	FirstLine int
	// Timeout replaces Limits.Timeout for this block when positive (a
	// block attribute such as timeout=2m).
	Timeout time.Duration
	// FigureFormat is the format figures are rendered in.
	FigureFormat FigureFormat
	// FigureDir is the directory figure files are written to, through
	// Writer. When it is empty nothing is written: the rendered figures
	// are only returned in BlockResult.Figures.
	FigureDir string
	// FigureNamePattern is the file name of a figure; <name> stands for
	// the sanitised block name, <N> for the figure number and <ext> for
	// the format's extension. Default: DefaultFigureNamePattern.
	FigureNamePattern string
	// Writer stores the figure files; nil means OSFileWriter.
	Writer FileWriter
	// Theme selects the colours of the rendered figures.
	Theme Theme
	// Markdown asks for BlockResult.Markdown.
	Markdown bool
	// CloseFigures closes all figures after the block, so that the next
	// block starts with a fresh figure 1 (the Jupyter convention). By
	// default figures stay open, as in an Octave session: a later block
	// can add to them with hold on.
	CloseFigures bool
}

// SavedFigure is one figure a block produced, rendered.
type SavedFigure struct {
	// Number is the figure number.
	Number int
	// Path is the name the file was written under (FigureDir joined with
	// the file name), or "" when FigureDir was empty.
	Path string
	// MIME is "image/svg+xml" or "image/png".
	MIME string
	// Data is the rendered document.
	Data []byte
	// Alt is a text alternative: "Figure 1", or "Figure 1: <title>" when
	// the figure has a title.
	Alt string
	// Line is the line of the last statement that changed the figure.
	Line int
}

// BlockResult is what RunBlock produced.
type BlockResult struct {
	// Text is the exact text to store as the block's output: everything
	// the block printed, warnings included, followed, when the block
	// failed, by the error as Octave prints it ("error: ..." and the
	// "error: called from" trace). It ends with a newline unless it is
	// empty. It contains nothing that depends on the time or the machine.
	Text string
	// Markdown is the output as Markdown (only with
	// BlockOptions.Markdown): each automatically displayed matrix, cell
	// array, struct or containers.Map is a table (see MarkdownTable), each
	// displayed scalar or string a `name = value` code span, and
	// everything else the block printed is kept, in order, in fenced text
	// blocks.
	Markdown string
	// Figures holds the final state of every figure the block created or
	// changed, in order of first change, rendered.
	Figures []SavedFigure
	// Err is the error that stopped the block (a script error, a limit, a
	// timeout, an interrupt), or nil.
	Err *Error
	// Duration is the wall-clock time of the block, rendering included.
	// It is the only field that differs between identical runs.
	Duration time.Duration
	// Result is the underlying evaluation result: events with line
	// numbers, displayed values, figure snapshots, Quit.
	Result *Result
}

// RunBlock runs one code block of a notebook-style document in the
// interpreter's workspace and returns its output in the forms a notebook
// host stores: text for an output fence, optionally Markdown, and the
// figures as SVG or PNG files.
//
// A failing block is a normal outcome: the script's error is reported in
// BlockResult.Err and in BlockResult.Text, not in the returned error. The
// returned error is for host-side failures only: the interpreter is nil or
// busy, a figure could not be rendered (ErrFigureTooLarge, PNG support
// missing, rendering timed out) or written. The BlockResult is never nil
// and is valid also then; figures that failed are missing from Figures.
//
// Output, figure numbering and figure bytes are deterministic: the same
// blocks run in the same order in a fresh interpreter give byte-identical
// results (see WithSeed for random numbers).
func (ip *Interpreter) RunBlock(ctx context.Context, src string, opts BlockOptions) (*BlockResult, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	var rs *runState
	res := ip.eval(ctx, opts.Name, src, evalOpts{firstLine: opts.FirstLine, timeout: opts.Timeout, capture: true, rs: &rs})
	br := &BlockResult{Err: res.Err, Result: res}
	done := func(err error) (*BlockResult, error) {
		br.Duration = time.Since(start)
		return br, err
	}

	all := res.Output
	if rs != nil {
		all = rs.all.String() // with warnings, also under WithStderr
	}
	errText := ""
	if res.Err != nil {
		errText = errorText(res.Err)
	}
	br.Text = all
	if errText != "" {
		if br.Text != "" && !strings.HasSuffix(br.Text, "\n") {
			br.Text += "\n"
		}
		br.Text += errText
	}
	if br.Text != "" && !strings.HasSuffix(br.Text, "\n") {
		br.Text += "\n"
	}
	if res.Err != nil && res.Err.Kind == InternalError &&
		(errors.Is(res.Err, ErrNotInitialized) || (rs == nil && len(res.Diagnostics) == 0)) {
		// Not initialised or busy: nothing ran.
		return done(res.Err)
	}
	if opts.Markdown {
		var spans [][2]int
		if rs != nil {
			spans = rs.spans
		}
		br.Markdown = blockMarkdown(all, res.Values, spans, errText)
	}

	// Figures.
	var errs []error
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = ip.cfg.limits.Timeout
	}
	rctx, cancel := ctx, context.CancelFunc(func() {})
	if timeout > 0 {
		rctx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()
	writer := opts.Writer
	if writer == nil {
		writer = OSFileWriter{}
	}
	for _, fig := range res.Figures {
		sf := SavedFigure{Number: fig.Number, Line: fig.Line, Alt: "Figure " + strconv.Itoa(fig.Number)}
		if t := strings.TrimSpace(fig.Title()); t != "" {
			sf.Alt += ": " + strings.Join(strings.Fields(t), " ")
		}
		var err error
		sf.Data, sf.MIME, err = fig.Encode(rctx, opts.FigureFormat, opts.Theme)
		if err != nil {
			errs = append(errs, fmt.Errorf("figure %d: %w", fig.Number, err))
			continue
		}
		if opts.FigureDir != "" {
			sf.Path = filepath.Join(opts.FigureDir, figureFileName(opts.FigureNamePattern, opts.Name, fig.Number, opts.FigureFormat))
			if err := writer.WriteFile(sf.Path, sf.Data); err != nil {
				errs = append(errs, fmt.Errorf("figure %d: %w", fig.Number, err))
				continue
			}
		}
		br.Figures = append(br.Figures, sf)
	}
	if opts.CloseFigures {
		ip.in.Plots().CloseAll()
		ip.in.Plots().MarkClean()
	}
	return done(errors.Join(errs...))
}

// Encode renders the figure in the given format and theme and returns the
// document and its MIME type ("image/svg+xml" or "image/png"). It honours
// the context and the size limit recorded in the figure
// (Limits.MaxSVGBytes, applied to PNG data as well): ErrFigureTooLarge.
// FigurePNG fails when the PNG renderer is not part of the build.
func (f *Figure) Encode(ctx context.Context, format FigureFormat, theme Theme) (data []byte, mime string, err error) {
	if f == nil || f.model == nil {
		return nil, "", errors.New("goctave: nil figure")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if format == FigurePNG {
		if pngRender == nil {
			return nil, "image/png", errors.New("goctave: PNG rendering is not available in this build")
		}
		data, err = pngRender(ctx, f, theme, f.maxSVG)
		if err != nil {
			return nil, "image/png", err
		}
		return data, "image/png", nil
	}
	var buf bytes.Buffer
	if err := f.WriteSVGContext(ctx, &buf, SVGTheme(theme)); err != nil {
		return nil, "image/svg+xml", err
	}
	return buf.Bytes(), "image/svg+xml", nil
}

// pngRender renders a figure snapshot as PNG; it is set by the file that
// links the PNG renderer and nil when PNG is not available. maxBytes > 0
// bounds the encoded size (ErrFigureTooLarge).
var pngRender func(ctx context.Context, f *Figure, theme Theme, maxBytes int64) ([]byte, error)

// errorText is what Octave prints for an uncaught error, with the trace
// of the functions it happened in.
func errorText(e *Error) string {
	var sb strings.Builder
	sb.WriteString(e.Error())
	sb.WriteByte('\n')
	first := true
	for _, fr := range e.Stack {
		if fr.Name == "" {
			continue
		}
		if first {
			sb.WriteString("error: called from\n")
			first = false
		}
		fmt.Fprintf(&sb, "    %s at line %d column %d\n", fr.Name, fr.Line, fr.Column)
	}
	return sb.String()
}

// figureFileName expands the file name pattern of a figure. The block name
// is reduced to letters, digits, '.', '_' and '-' so that it cannot name a
// directory.
func figureFileName(pattern, name string, number int, format FigureFormat) string {
	if pattern == "" {
		pattern = DefaultFigureNamePattern
	}
	out := strings.NewReplacer(
		"<name>", safeFileName(name),
		"<N>", strconv.Itoa(number),
		"<ext>", format.String(),
	).Replace(pattern)
	// The pattern is the host's, but keep the result a plain file name.
	out = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 {
			return '_'
		}
		return r
	}, out)
	if out == "" || out == "." || out == ".." {
		out = "figure-" + strconv.Itoa(number) + "." + format.String()
	}
	return out
}

func safeFileName(name string) string {
	var sb strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			sb.WriteRune(r)
		case r == '.' && sb.Len() > 0:
			sb.WriteRune(r)
		default:
			sb.WriteByte('_')
		}
	}
	if sb.Len() == 0 {
		return "block"
	}
	return sb.String()
}

// ----- Markdown -----

// blockMarkdown renders the output of a block: all is the printed text,
// spans[i] the byte range of values[i]'s display inside it.
func blockMarkdown(all string, values []DisplayedValue, spans [][2]int, errText string) string {
	var parts []string
	plain := func(s string) {
		if p := mdTextBlock(s); p != "" {
			parts = append(parts, p)
		}
	}
	pos := 0
	for i, dv := range values {
		if i >= len(spans) {
			break
		}
		a, b := spans[i][0], spans[i][1]
		if a < pos || b < a || b > len(all) {
			continue
		}
		plain(all[pos:a])
		parts = append(parts, mdValue(dv, all[a:b]))
		pos = b
	}
	rest := all[pos:]
	if errText != "" {
		if rest != "" && !strings.HasSuffix(rest, "\n") {
			rest += "\n"
		}
		rest += errText
	}
	plain(rest)
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "\n")
}

// mdTextBlock puts printed text into a fenced block (blank lines around it
// are dropped); it returns "" for text that is blank.
func mdTextBlock(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	body := strings.Join(lines, "\n")
	fence := strings.Repeat("`", max(3, longestRun(body, '`')+1))
	return fence + "text\n" + body + "\n" + fence + "\n"
}

func longestRun(s string, c byte) int {
	best, cur := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			cur++
			best = max(best, cur)
		} else {
			cur = 0
		}
	}
	return best
}

// mdCode returns s as an inline code span.
func mdCode(s string) string {
	ticks := strings.Repeat("`", longestRun(s, '`')+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") || len(ticks) > 1 {
		return ticks + " " + s + " " + ticks
	}
	return ticks + s + ticks
}

// mdValue renders one displayed value; text is what Octave printed.
func mdValue(dv DisplayedValue, text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.ContainsAny(trimmed, "\r\n") && len(trimmed) <= 240 {
		if trimmed == "" {
			return ""
		}
		return mdCode(trimmed) + "\n"
	}
	if isTabular(dv.Value) {
		if table, err := MarkdownTable(dv.Value); err == nil {
			return mdCode(dv.Name) + " =\n\n" + table
		}
	}
	return mdTextBlock(text)
}

// isTabular reports whether RunBlock shows v as a table.
func isTabular(v Value) bool {
	switch x := v.(type) {
	case *value.Array:
		return len(x.Dims()) == 2 && x.Numel() > 0
	case *value.Cell:
		return len(x.Dims()) == 2 && x.Numel() > 0
	case *value.Struct:
		return x.NumFields() > 0 && x.Numel() > 0
	case *value.Map:
		return x.Count() > 0
	}
	return false
}
