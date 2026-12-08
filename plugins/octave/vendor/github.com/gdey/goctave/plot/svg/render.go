// Package svg renders plot figures as self-contained SVG 1.1 documents using
// only the standard library.
//
// The output has no external references (fonts, scripts, stylesheets); text
// uses a generic sans-serif font stack. Elements are grouped and classed so
// a host application can style them or attach interactions:
//
//	<svg class="goctave-figure">
//	  <rect class="figure-background"/>
//	  <g class="axes" id="fig1-ax1">
//	    <rect class="axes-background"/>
//	    <g class="grid">...</g>
//	    <g class="plot-area" clip-path="url(#fig1-ax1-clip)">
//	      <g class="series line" data-index="0" data-name="sin">...</g>
//	    </g>
//	    <g class="axis x-axis">...</g> <g class="axis y-axis">...</g>
//	    <text class="title">, <text class="xlabel">, <text class="ylabel">
//	    <g class="colorbar">, <g class="legend">
//	  </g>
//	</svg>
package svg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/gdey/goctave/internal/clockctx"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/gdey/goctave/plot"
)

// Theme selects the colours of everything that is not a series.
type Theme int

// Themes.
const (
	// ThemeLight draws dark axes and text on a white background.
	ThemeLight Theme = iota
	// ThemeDark draws light axes and text on a dark background; series
	// colours that would be illegible on it (black, dark blue) are
	// lightened.
	ThemeDark
)

// Options control rendering. The zero value renders the figure at its own
// size with the light theme.
type Options struct {
	// Width and Height override the figure size in pixels when positive.
	// The layout is recomputed for the new size; text keeps its size.
	Width, Height float64
	// FontFamily is the CSS font-family of all text; the default is a
	// generic sans-serif stack.
	FontFamily string
	// Theme selects the light or dark colours.
	Theme Theme
	// Transparent omits the figure background.
	Transparent bool
	// IDPrefix prefixes all element ids, so several figures can be
	// inlined in one HTML page; the default is "fig<number>".
	IDPrefix string
	// OmitTitles leaves out the <title> elements added for accessibility
	// (figure title, series names).
	OmitTitles bool
	// DecimateThreshold is the number of points above which a line is
	// reduced to its per-pixel-column extremes; 0 selects the default
	// (4000) and a negative value disables decimation. Above the
	// threshold, stems are likewise merged per pixel column, markers of a
	// uniform series are drawn once per pixel, and area outlines are
	// decimated like lines.
	DecimateThreshold int
	// MaxBytes bounds the size of the document. When the output would
	// grow beyond it, rendering stops and Render returns a *SizeError
	// (errors.Is(err, ErrTooLarge)); a truncated document may already
	// have been written to the writer. 0 means unlimited.
	MaxBytes int64
}

// MaxTextLen is the length in bytes to which every text of a figure
// (titles, labels, legend entries, text objects, tick labels) is cut
// before it is laid out and drawn; a longer text ends in an ellipsis. It
// keeps the cost of a text independent of what a script puts in it.
const MaxTextLen = 4096

// ErrTooLarge is matched (errors.Is) by the error Render returns when the
// document exceeds Options.MaxBytes.
var ErrTooLarge = errors.New("svg: output exceeds the size limit")

// SizeError is the error of a rendering stopped by Options.MaxBytes.
type SizeError struct {
	// Limit is the value of Options.MaxBytes.
	Limit int64
}

func (e *SizeError) Error() string {
	return "svg: output exceeds the size limit of " + strconv.FormatInt(e.Limit, 10) + " bytes"
}

// Is reports whether target is ErrTooLarge.
func (e *SizeError) Is(target error) bool { return target == ErrTooLarge }

// DefaultFontFamily is the font stack used when Options.FontFamily is
// empty.
const DefaultFontFamily = "Helvetica, Arial, 'Liberation Sans', 'DejaVu Sans', sans-serif"

// ptPx converts typographic points to pixels. Octave figures are laid out
// for 72 points per inch on a screen of roughly 90 pixels per inch.
const ptPx = 1.25

type theme struct {
	bg, plotBg, fg, grid, minorGrid, legendBg plot.Color
	dark                                      bool
}

func themeFor(t Theme) theme {
	if t == ThemeDark {
		return theme{
			bg: hex(0x1b1d23), plotBg: hex(0x20232a), fg: hex(0xd6d9e0),
			grid: hex(0x3b404c), minorGrid: hex(0x2c3039), legendBg: hex(0x20232a), dark: true,
		}
	}
	return theme{
		bg: plot.White, plotBg: plot.White, fg: hex(0x262626),
		grid: hex(0xdcdcdc), minorGrid: hex(0xececec), legendBg: plot.White,
	}
}

func hex(v int) plot.Color {
	return plot.RGB(float64(v>>16&0xff)/255, float64(v>>8&0xff)/255, float64(v&0xff)/255)
}

// num formats a pixel coordinate with at most two decimals.
func num(v float64) string {
	if math.IsNaN(v) {
		return "0"
	}
	if v > 1e7 {
		v = 1e7
	} else if v < -1e7 {
		v = -1e7
	}
	s := strconv.FormatFloat(v, 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimSuffix(s, ".")
	if s == "-0" || s == "" {
		return "0"
	}
	return s
}

type box struct{ x, y, w, h float64 }

func (b box) right() float64  { return b.x + b.w }
func (b box) bottom() float64 { return b.y + b.h }

// canvas writes the document. Output is collected in a small buffer that
// is flushed to the destination as it fills, so the memory used does not
// grow with the size of the document; the flush is also where the size
// limit and the context are checked. After the first failure (err != nil)
// everything written is discarded and the drawing loops stop early.
type canvas struct {
	buf    bytes.Buffer
	out    io.Writer
	ctx    context.Context
	n      int64 // bytes handed to out so far
	err    error
	opts   Options
	th     theme
	fig    *plot.Figure
	w, h   float64
	prefix string
	// clip is the clip-path attribute of the axes being drawn.
	clip string
}

// flushAt is the buffer size that triggers a flush.
const flushAt = 32 << 10

func (c *canvas) f(format string, args ...any) {
	if c.err != nil {
		return
	}
	fmt.Fprintf(&c.buf, format, args...)
	if c.buf.Len() >= flushAt {
		c.flush()
	}
}

// WriteString appends s to the document.
func (c *canvas) WriteString(s string) (int, error) {
	if c.err != nil {
		return len(s), nil
	}
	c.buf.WriteString(s)
	if c.buf.Len() >= flushAt {
		c.flush()
	}
	return len(s), nil
}

// WriteByte appends b to the document.
func (c *canvas) WriteByte(b byte) error {
	if c.err != nil {
		return nil
	}
	c.buf.WriteByte(b)
	if c.buf.Len() >= flushAt {
		c.flush()
	}
	return nil
}

// flush hands the buffered output to the destination, enforcing the size
// limit and the context.
func (c *canvas) flush() {
	defer c.buf.Reset()
	if c.err != nil {
		return
	}
	if err := c.ctx.Err(); err != nil {
		c.err = err
		return
	}
	if c.opts.MaxBytes > 0 && c.n+int64(c.buf.Len()) > c.opts.MaxBytes {
		c.err = &SizeError{Limit: c.opts.MaxBytes}
		return
	}
	k, err := c.out.Write(c.buf.Bytes())
	c.n += int64(k)
	if err != nil {
		c.err = err
	}
}

// stopped reports whether rendering has failed or was cancelled; the
// per-point loops call it now and then to stop early.
func (c *canvas) stopped() bool {
	if c.err == nil {
		if err := c.ctx.Err(); err != nil {
			c.err = err
		}
	}
	return c.err != nil
}

// pathSink receives SVG path data.
type pathSink interface {
	WriteString(s string) (int, error)
	WriteByte(b byte) error
}

// dpath streams the data of one <path> element to the canvas: the opening
// text is written with the first piece of data, so an element without
// data is not written at all.
type dpath struct {
	c    *canvas
	open string
	n    int
}

// path starts a <path> element; open is its text up to and including the
// opening quote of the d attribute.
func (c *canvas) path(open string) *dpath { return &dpath{c: c, open: open} }

func (d *dpath) WriteString(s string) (int, error) {
	if d.n == 0 && len(s) > 0 {
		d.c.WriteString(d.open)
	}
	d.n += len(s)
	return d.c.WriteString(s)
}

func (d *dpath) WriteByte(b byte) error {
	if d.n == 0 {
		d.c.WriteString(d.open)
	}
	d.n++
	return d.c.WriteByte(b)
}

// end closes the element (attrs follow the d attribute) and reports
// whether anything was written.
func (d *dpath) end(attrs string) bool {
	if d.n == 0 {
		return false
	}
	d.c.WriteString(`"` + attrs + "/>\n")
	return true
}

// series adapts a series colour to the theme.
func (c *canvas) series(col plot.Color) plot.Color {
	if !c.th.dark || col.Luminance() >= 0.12 {
		return col
	}
	if math.Max(col.R, math.Max(col.G, col.B)) < 0.3 {
		return c.th.fg
	}
	const k = 0.5
	return plot.Color{R: col.R + (1-col.R)*k, G: col.G + (1-col.G)*k, B: col.B + (1-col.B)*k, A: col.A}
}

// paintAttr returns ` name="#rrggbb"` plus an opacity attribute when the
// colour is translucent.
func paintAttr(name string, col plot.Color) string {
	s := " " + name + `="` + col.Hex() + `"`
	if col.A < 1 && col.A >= 0 {
		s += " " + name + `-opacity="` + num(col.A) + `"`
	}
	return s
}

// Render writes fig as an SVG document to w. It is RenderContext with a
// background context.
func Render(w io.Writer, fig *plot.Figure, opts Options) error {
	return RenderContext(context.Background(), w, fig, opts)
}

// RenderContext writes fig as an SVG document to w. Rendering stops with
// ctx.Err() soon after ctx is done, and with a *SizeError when the
// document would exceed opts.MaxBytes. The document is written in pieces
// while it is produced, so after an error w may hold a truncated document.
// Memory use is bounded by the figure data and a small buffer, not by the
// size of the output.
func RenderContext(ctx context.Context, w io.Writer, fig *plot.Figure, opts Options) error {
	if fig == nil {
		return errors.New("svg: nil figure")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = clockctx.With(ctx) // honour the deadline even where timers starve (wasm)
	if err := ctx.Err(); err != nil {
		return err
	}
	c := &canvas{opts: opts, th: themeFor(opts.Theme), fig: fig, out: w, ctx: ctx}
	c.w, c.h = fig.Width, fig.Height
	if !(c.w >= 1) || math.IsInf(c.w, 0) {
		c.w = plot.DefaultWidth
	}
	if !(c.h >= 1) || math.IsInf(c.h, 0) {
		c.h = plot.DefaultHeight
	}
	switch {
	case opts.Width > 0 && opts.Height > 0:
		c.w, c.h = opts.Width, opts.Height
	case opts.Width > 0:
		c.w, c.h = opts.Width, c.h*opts.Width/c.w
	case opts.Height > 0:
		c.w, c.h = c.w*opts.Height/c.h, opts.Height
	}
	if c.opts.FontFamily == "" {
		c.opts.FontFamily = DefaultFontFamily
	}
	if c.opts.DecimateThreshold == 0 {
		c.opts.DecimateThreshold = 4000
	}
	c.prefix = sanitizeID(opts.IDPrefix)
	if c.prefix == "" {
		c.prefix = "fig" + strconv.Itoa(fig.Number)
	}
	c.document()
	c.flush()
	return c.err
}

// RenderString renders fig and returns the document as a string.
func RenderString(fig *plot.Figure, opts Options) (string, error) {
	return RenderStringContext(context.Background(), fig, opts)
}

// RenderStringContext is RenderContext returning the document as a
// string ("" on error).
func RenderStringContext(ctx context.Context, fig *plot.Figure, opts Options) (string, error) {
	var b bytes.Buffer
	if err := RenderContext(ctx, &b, fig, opts); err != nil {
		return "", err
	}
	return b.String(), nil
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if isLetter(r) || (r >= '0' && r <= '9' && b.Len() > 0) || ((r == '-' || r == '_') && b.Len() > 0) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (c *canvas) document() {
	fig := c.fig
	title := "Figure " + strconv.Itoa(fig.Number)
	if fig.Name != "" {
		title += ": " + fig.Name
	}
	c.f(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" version="1.1" width="%s" height="%s" viewBox="0 0 %s %s" class="goctave-figure" id="%s" font-family="%s" role="img" aria-label="%s">`+"\n",
		num(c.w), num(c.h), num(c.w), num(c.h), c.prefix, escape(c.opts.FontFamily), escape(title))
	if !c.opts.OmitTitles {
		c.f("<title>%s</title>\n", escape(title))
	}
	if !c.opts.Transparent {
		bg := c.th.bg
		if col, ok := fig.Color.Or(bg); ok && !fig.Color.IsAuto() && !c.th.dark {
			bg = col
		}
		c.f(`<rect class="figure-background" width="%s" height="%s"%s/>`+"\n", num(c.w), num(c.h), paintAttr("fill", bg))
	}
	for _, l := range c.layout() {
		if c.stopped() {
			return
		}
		c.axes(l)
	}
	c.WriteString("</svg>\n")
}

// axesLayout is the resolved geometry of one axes.
type axesLayout struct {
	ax     *plot.Axes
	id     string
	manual bool
	outer  box
	plot   box
	xv, yv plot.AxisView
	fs     float64 // base font size in px

	mL, mR, mT, mB float64 // margins around the plot box
	// space taken by decorations directly outside the plot box
	dTop, dBottom, dLeft, dRight float64

	items      []plot.LegendItem
	legW, legH float64
	legFS      float64

	cbar   bool
	cbView plot.AxisView
	cbW    float64 // total width reserved for the colorbar
	cmap   []plot.Color
	clim   [2]float64

	yTickW float64
	// labelLeft is the distance from the plot box to the outer edge of the
	// y label area; legWest the space of a legend placed further out.
	labelLeft, legWest float64
}

func (l *axesLayout) px(x float64) float64 { return l.plot.x + l.xv.Frac(x)*l.plot.w }
func (l *axesLayout) py(y float64) float64 { return l.plot.y + (1-l.yv.Frac(y))*l.plot.h }

func tickHints(w, h float64) (int, int) {
	return clampInt(int(w/40), 2, plot.DefaultMaxTicks), clampInt(int(h/26), 2, plot.DefaultMaxTicks)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxTickWidth(v plot.AxisView, fs float64) float64 {
	w := 0.0
	for _, t := range v.Ticks {
		if tw := labelWidth(t.Label, "tex", fs); tw > w {
			w = tw
		}
	}
	return w
}

func titleSize(l *plot.Label, fs float64, scale float64) float64 {
	if l.FontSize > 0 {
		return l.FontSize * ptPx
	}
	return fs * scale
}

func lineCount(s string) float64 { return float64(strings.Count(clipText(s), "\n") + 1) }

func outsideLegend(loc string) (side string) {
	loc = strings.ToLower(loc)
	if !strings.HasSuffix(loc, "outside") {
		return ""
	}
	switch base := strings.TrimSuffix(loc, "outside"); base {
	case "north", "south", "west":
		return base
	case "northwest", "southwest":
		return "west"
	}
	return "east"
}

// layout resolves the geometry of all axes of the figure.
func (c *canvas) layout() []*axesLayout {
	var out []*axesLayout
	for i, ax := range c.fig.Axes {
		if ax == nil {
			continue
		}
		l := &axesLayout{ax: ax, id: c.prefix + "-ax" + strconv.Itoa(i+1)}
		l.fs = ax.FontSize * ptPx
		if !(l.fs > 0) || l.fs > 200 {
			l.fs = 10 * ptPx
		}
		l.manual = ax.PositionMode == plot.Manual
		op := ax.OuterPosition
		if !(op.W > 0) || !(op.H > 0) {
			op = plot.Rect{X: 0, Y: 0, W: 1, H: 1}
		}
		l.outer = box{op.X * c.w, (1 - op.Y - op.H) * c.h, op.W * c.w, op.H * c.h}
		c.measure(l)
		out = append(out, l)
	}
	// Align the plot boxes of axes that share an outer edge (subplots in
	// the same column or row) by giving them the same margin.
	for _, a := range out {
		for _, b := range out {
			if a == b || a.manual || b.manual {
				continue
			}
			if near(a.outer.x, b.outer.x) {
				a.mL = math.Max(a.mL, b.mL)
			}
			if near(a.outer.right(), b.outer.right()) {
				a.mR = math.Max(a.mR, b.mR)
			}
			if near(a.outer.y, b.outer.y) {
				a.mT = math.Max(a.mT, b.mT)
			}
			if near(a.outer.bottom(), b.outer.bottom()) {
				a.mB = math.Max(a.mB, b.mB)
			}
		}
	}
	for _, l := range out {
		c.place(l)
	}
	return out
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.5 }

// measure computes the legend size, colorbar and margins of an axes.
func (c *canvas) measure(l *axesLayout) {
	ax := l.ax
	fs := l.fs
	// legend
	l.items = ax.LegendItems()
	l.legFS = fs
	if ax.Legend.FontSize > 0 {
		l.legFS = ax.Legend.FontSize * ptPx
	}
	if len(l.items) > 0 {
		w := 0.0
		for _, it := range l.items {
			w = math.Max(w, labelWidth(it.Label, "tex", l.legFS))
		}
		l.legW = legendPad + legendSwatch + legendGap + w + legendPad
		l.legH = 2*legendPadY + float64(len(l.items))*l.legFS*legendRow
	}
	// colorbar
	l.cmap = c.fig.ColormapFor(ax)
	l.clim = ax.CLimits()
	l.cbar = ax.Colorbar.Visible
	estW, estH := l.outer.w-90, l.outer.h-70
	if l.manual {
		estW, estH = ax.Position.W*c.w, ax.Position.H*c.h
	}
	hx, hy := tickHints(estW, estH)
	l.xv, l.yv = ax.Views(hx, hy)
	if l.cbar {
		l.cbView = plot.LinearView(l.clim[0], l.clim[1], hy)
		l.cbW = cbGap + cbWidth + 6 + maxTickWidth(l.cbView, fs) + 2
		if ax.Colorbar.Label != "" {
			l.cbW += fs * 1.5
		}
	}
	l.yTickW = maxTickWidth(l.yv, fs)
	xTickW := maxTickWidth(l.xv, fs)

	if ax.Hidden {
		l.dLeft, l.dBottom = 0, 0
	} else {
		l.dLeft = 7 + l.yTickW
		if ax.YAxis.Label.Text != "" {
			l.dLeft += 6 + titleSize(&ax.YAxis.Label, fs, 1.0)*1.25*lineCount(ax.YAxis.Label.Text)
		}
		l.dBottom = 6 + fs
		if ax.XAxis.Label.Text != "" {
			l.dBottom += 4 + titleSize(&ax.XAxis.Label, fs, 1.0)*1.25*lineCount(ax.XAxis.Label.Text)
		} else if l.xv.Exponent != 0 {
			l.dBottom += fs * 1.2
		}
	}
	l.dTop = 0
	if ax.Title.Text != "" {
		l.dTop += 4 + titleSize(&ax.Title, fs, 1.1)*1.25*lineCount(ax.Title.Text)
		if l.titleRaised(estW) {
			l.dTop += fs * 1.15
		}
	} else if l.yv.Exponent != 0 && !ax.Hidden {
		l.dTop += fs * 1.15
	}
	l.dRight = l.cbW

	l.mL = 8 + l.dLeft
	l.mB = 8 + l.dBottom
	l.mT = math.Max(8+l.dTop, fs*0.6+4)
	l.mR = 10 + l.dRight
	if !ax.Hidden && !l.cbar {
		l.mR = math.Max(l.mR, 6+xTickW/2)
	}
	switch outsideLegend(ax.Legend.Location) {
	case "":
	case "east":
		l.mR += l.legW + 10
	case "west":
		l.mL += l.legW + 10
		l.legWest = l.legW + 10
	case "north":
		l.mT += l.legH + 8
	case "south":
		l.mB += l.legH + 8
	}
	if len(l.items) == 0 {
		l.legW, l.legH = 0, 0
	}
}

// place fixes the plot box and final views of an axes.
func (c *canvas) place(l *axesLayout) {
	ax := l.ax
	if l.manual {
		p := ax.Position
		l.plot = box{p.X * c.w, (1 - p.Y - p.H) * c.h, p.W * c.w, p.H * c.h}
	} else {
		l.plot = box{l.outer.x + l.mL, l.outer.y + l.mT, l.outer.w - l.mL - l.mR, l.outer.h - l.mT - l.mB}
	}
	l.labelLeft = l.mL - 8 - l.legWest
	if l.plot.w < 10 {
		l.plot.w = 10
	}
	if l.plot.h < 10 {
		l.plot.h = 10
	}
	hx, hy := tickHints(l.plot.w, l.plot.h)
	xl, yl := ax.Limits()
	linear := ax.XAxis.Scale == plot.Linear && ax.YAxis.Scale == plot.Linear
	if ax.Equal && linear {
		ux, uy := (xl[1]-xl[0])/l.plot.w, (yl[1]-yl[0])/l.plot.h
		xAuto := ax.XAxis.LimMode == plot.Auto && !ax.Tight
		yAuto := ax.YAxis.LimMode == plot.Auto && !ax.Tight
		switch {
		case ux < uy && xAuto:
			mid, half := (xl[0]+xl[1])/2, uy*l.plot.w/2
			xl = [2]float64{mid - half, mid + half}
		case uy < ux && yAuto:
			mid, half := (yl[0]+yl[1])/2, ux*l.plot.h/2
			yl = [2]float64{mid - half, mid + half}
		case ux < uy:
			nw := (xl[1] - xl[0]) / uy
			l.plot.x += (l.plot.w - nw) / 2
			l.plot.w = nw
		case uy < ux:
			nh := (yl[1] - yl[0]) / ux
			l.plot.y += (l.plot.h - nh) / 2
			l.plot.h = nh
		}
		hx, hy = tickHints(l.plot.w, l.plot.h)
	}
	if ax.Square {
		side := math.Min(l.plot.w, l.plot.h)
		l.plot.x += (l.plot.w - side) / 2
		l.plot.y += (l.plot.h - side) / 2
		l.plot.w, l.plot.h = side, side
		hx, hy = tickHints(side, side)
	}
	l.yv = ax.YAxis.View(yl[0], yl[1], hy)
	// Reduce the number of x ticks until their labels do not collide.
	for ; ; hx-- {
		l.xv = ax.XAxis.View(xl[0], xl[1], hx)
		if hx <= 2 || ax.XAxis.TickMode == plot.Manual || !c.xLabelsCollide(l) {
			break
		}
	}
	if l.cbar {
		l.cbView = plot.LinearView(l.clim[0], l.clim[1], hy)
	}
}

func (c *canvas) xLabelsCollide(l *axesLayout) bool {
	prevRight := math.Inf(-1)
	type span struct{ a, b float64 }
	var spans []span
	for _, t := range l.xv.Ticks {
		x := l.px(t.Value)
		w := labelWidth(t.Label, "tex", l.fs)
		spans = append(spans, span{x - w/2, x + w/2})
	}
	if l.xv.Reversed {
		for i, j := 0, len(spans)-1; i < j; i, j = i+1, j-1 {
			spans[i], spans[j] = spans[j], spans[i]
		}
	}
	for _, s := range spans {
		if s.a < prevRight+l.fs*0.5 {
			return true
		}
		prevRight = s.b
	}
	return false
}
