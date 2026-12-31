package png

import (
	"image"
	"math"
	"strconv"
	"strings"

	"github.com/gdey/goctave/plot"
)

// Decoration geometry in logical pixels, the same as in the SVG renderer.
const (
	tickLen      = 4.5
	minorTickLen = 2.5
	legendPad    = 7.0
	legendPadY   = 4.0
	legendSwatch = 26.0
	legendGap    = 6.0
	legendRow    = 1.4
	cbGap        = 10.0
	cbWidth      = 13.0
)

func (c *canvas) labelColor(l *plot.Label) plot.Color {
	col, _ := l.Color.Or(c.th.fg)
	if l.Color.Mode == plot.PaintNone {
		return c.th.fg
	}
	return c.series(col)
}

func exponentLabel(e int) string { return "×10^{" + strconv.Itoa(e) + "}" }

// axes draws one axes with everything in it.
func (c *canvas) axes(l *axesLayout) {
	ax := l.ax
	p := l.plot
	// The clip rectangle is slightly larger than the plot box so a line
	// running along the box edge keeps its full width.
	c.clip = c.p.devRect(p.x-0.75, p.y-0.75, p.right()+0.75, p.bottom()+0.75, 0)
	all := c.p.img.Bounds()
	if !ax.Hidden {
		bg, show := c.th.plotBg, true
		if !ax.Color.IsAuto() {
			if col, ok := ax.Color.Or(bg); !ok {
				show = false
			} else if !c.th.dark {
				bg = col
			}
		}
		if show && !(c.opts.Transparent && ax.Color.IsAuto()) {
			c.p.fillDev(image.Rect(c.p.edge(p.x), c.p.edge(p.y), c.p.edge(p.right()), c.p.edge(p.bottom())), all, bg, 1)
		}
		c.grid(l)
	}
	for _, o := range ax.Objects {
		if c.p.pollNow() {
			return
		}
		if o == nil || o.Meta().Hidden {
			continue
		}
		if _, isText := o.(*plot.Text); isText {
			continue
		}
		c.object(l, o)
	}
	if !ax.Hidden {
		c.frame(l)
	}
	for _, o := range ax.Objects {
		if c.p.pollNow() {
			return
		}
		if t, ok := o.(*plot.Text); ok && !t.Hidden {
			c.textObject(l, t)
		}
	}
	c.labels(l)
	if l.cbar {
		c.colorbar(l)
	}
	if len(l.items) > 0 {
		c.legend(l)
	}
}

func (c *canvas) grid(l *axesLayout) {
	ax, p := l.ax, l.plot
	all := c.p.img.Bounds()
	inside := func(v, lo, hi float64) bool { return v > lo+0.75 && v < hi-0.75 }
	xMinor := ax.XAxis.MinorGrid || (ax.XAxis.Grid && l.xv.Log)
	yMinor := ax.YAxis.MinorGrid || (ax.YAxis.Grid && l.yv.Log)
	if xMinor {
		for _, t := range l.xv.Minor {
			if x := l.px(t); inside(x, p.x, p.right()) {
				c.p.vline(x, p.y, p.bottom(), 1, c.th.minorGrid, all)
			}
		}
	}
	if yMinor {
		for _, t := range l.yv.Minor {
			if y := l.py(t); inside(y, p.y, p.bottom()) {
				c.p.hline(p.x, p.right(), y, 1, c.th.minorGrid, all)
			}
		}
	}
	if ax.XAxis.Grid {
		for _, t := range l.xv.Ticks {
			if x := l.px(t.Value); inside(x, p.x, p.right()) {
				c.p.vline(x, p.y, p.bottom(), 1, c.th.grid, all)
			}
		}
	}
	if ax.YAxis.Grid {
		for _, t := range l.yv.Ticks {
			if y := l.py(t.Value); inside(y, p.y, p.bottom()) {
				c.p.hline(p.x, p.right(), y, 1, c.th.grid, all)
			}
		}
	}
}

// frame draws the axis lines, ticks and tick labels.
func (c *canvas) frame(l *axesLayout) {
	ax, p, fs := l.ax, l.plot, l.fs
	fg := c.th.fg
	all := c.p.img.Bounds()
	xtick := func(x, n float64) {
		c.p.vline(x, p.bottom()-n, p.bottom(), 1, fg, all)
		if ax.Box {
			c.p.vline(x, p.y, p.y+n, 1, fg, all)
		}
	}
	ytick := func(y, n float64) {
		c.p.hline(p.x, p.x+n, y, 1, fg, all)
		if ax.Box {
			c.p.hline(p.right()-n, p.right(), y, 1, fg, all)
		}
	}
	for _, t := range l.xv.Ticks {
		if x := l.px(t.Value); !math.IsNaN(x) {
			xtick(x, tickLen)
		}
	}
	for _, t := range l.xv.Minor {
		if x := l.px(t); !math.IsNaN(x) {
			xtick(x, minorTickLen)
		}
	}
	for _, t := range l.xv.Ticks {
		if x := l.px(t.Value); !math.IsNaN(x) {
			c.text(x, p.bottom()+5+fs*0.85, t.Label, textOpt{size: fs, anchor: "middle", fill: fg})
		}
	}
	if l.xv.Exponent != 0 {
		c.text(p.right(), p.bottom()+5+fs*0.85+fs*1.25, exponentLabel(l.xv.Exponent), textOpt{size: fs, anchor: "end", fill: fg})
	}
	for _, t := range l.yv.Ticks {
		if y := l.py(t.Value); !math.IsNaN(y) {
			ytick(y, tickLen)
		}
	}
	for _, t := range l.yv.Minor {
		if y := l.py(t); !math.IsNaN(y) {
			ytick(y, minorTickLen)
		}
	}
	for _, t := range l.yv.Ticks {
		if y := l.py(t.Value); !math.IsNaN(y) {
			c.text(p.x-6, y+fs*0.35, t.Label, textOpt{size: fs, anchor: "end", fill: fg})
		}
	}
	if l.yv.Exponent != 0 {
		c.text(p.x, p.y-5, exponentLabel(l.yv.Exponent), textOpt{size: fs, anchor: "start", fill: fg})
	}
	c.p.boxLines(p.x, p.y, p.right(), p.bottom(), 1, fg, [4]bool{ax.Box, ax.Box, true, true})
}

// labels draws the title and the axis labels.
func (c *canvas) labels(l *axesLayout) {
	ax, p, fs := l.ax, l.plot, l.fs
	if t := &ax.Title; t.Text != "" {
		size := titleSize(t, fs, 1.1)
		n := lineCount(t.Text)
		y := p.y - 7 - (n-1)*size*1.2
		if c.titleRaised(l, p.w) {
			y -= fs * 1.15
		}
		c.text(p.x+p.w/2, y, t.Text, textOpt{size: size, anchor: "middle", bold: t.FontWeight != "normal",
			fill: c.labelColor(t), interp: t.Interpreter})
	}
	if ax.Hidden {
		return
	}
	if t := &ax.XAxis.Label; t.Text != "" {
		size := titleSize(t, fs, 1.0)
		y := p.bottom() + 6 + fs + 4 + size*0.95
		c.text(p.x+p.w/2, y, t.Text, textOpt{size: size, anchor: "middle", bold: t.FontWeight == "bold",
			fill: c.labelColor(t), interp: t.Interpreter})
	}
	if t := &ax.YAxis.Label; t.Text != "" {
		size := titleSize(t, fs, 1.0)
		n := lineCount(t.Text)
		x := p.x - 7 - c.yTickWidth(l) - 6 - size*0.3 - (n-1)*size*1.2
		if !l.manual {
			// Start at the outer edge of the label area, so the labels
			// of aligned subplots line up.
			x = p.x - l.labelLeft + size*0.9
		}
		c.text(x, p.y+p.h/2, t.Text, textOpt{size: size, anchor: "middle", rotate: 90, bold: t.FontWeight == "bold",
			fill: c.labelColor(t), interp: t.Interpreter})
	}
}

// titleRaised reports whether the title must move up to clear the common
// exponent of the y axis, drawn at the top left of a plot box of width w.
func (c *canvas) titleRaised(l *axesLayout, w float64) bool {
	ax := l.ax
	if l.yv.Exponent == 0 || ax.Hidden || ax.Title.Text == "" {
		return false
	}
	tw := c.fonts.labelWidth(ax.Title.Text, ax.Title.Interpreter, titleSize(&ax.Title, l.fs, 1.1), ax.Title.FontWeight != "normal")
	ew := c.fonts.labelWidth(exponentLabel(l.yv.Exponent), "tex", l.fs, false)
	return w/2-tw/2 < ew+8
}

// yTickWidth is the width reserved for y tick labels.
func (c *canvas) yTickWidth(l *axesLayout) float64 {
	return math.Max(l.yTickW, c.maxTickWidth(l.yv, l.fs))
}

// gradient returns the colour at fraction f (0..1) of a colormap, linearly
// interpolated between its entries like an SVG gradient.
func gradient(cmap []plot.Color, f float64) plot.Color {
	n := len(cmap)
	if n == 0 {
		return plot.Color{}
	}
	if n == 1 || !(f > 0) {
		return cmap[0]
	}
	if f >= 1 {
		return cmap[n-1]
	}
	pos := f * float64(n-1)
	i := int(pos)
	if i >= n-1 {
		return cmap[n-1]
	}
	t := pos - float64(i)
	a, b := cmap[i], cmap[i+1]
	return plot.Color{R: a.R + (b.R-a.R)*t, G: a.G + (b.G-a.G)*t, B: a.B + (b.B-a.B)*t, A: 1}
}

func (c *canvas) colorbar(l *axesLayout) {
	p, fs := l.plot, l.fs
	x, y, h := p.right()+cbGap, p.y, p.h
	all := c.p.img.Bounds()
	x0, x1 := c.p.edge(x), c.p.edge(x+cbWidth)
	y0, y1 := c.p.edge(y), c.p.edge(y+h)
	if len(l.cmap) > 0 && y1 > y0 {
		ya, yb := y0, y1
		if ya < all.Min.Y {
			ya = all.Min.Y
		}
		if yb > all.Max.Y {
			yb = all.Max.Y
		}
		for r := ya; r < yb; r++ {
			f := 1 - (float64(r-y0)+0.5)/float64(y1-y0)
			c.p.fillDev(image.Rect(x0, r, x1, r+1), all, gradient(l.cmap, f), 1)
		}
	}
	c.p.boxLines(x, y, x+cbWidth, y+h, 1, c.th.fg, [4]bool{true, true, true, true})
	maxW := 0.0
	for _, t := range l.cbView.Ticks {
		ty := y + (1-l.cbView.Frac(t.Value))*h
		if math.IsNaN(ty) {
			continue
		}
		c.p.hline(x+cbWidth-3, x+cbWidth, ty, 1, c.th.fg, all)
		c.text(x+cbWidth+5, ty+fs*0.35, t.Label, textOpt{size: fs, fill: c.th.fg})
		maxW = math.Max(maxW, c.fonts.labelWidth(t.Label, "tex", fs, false))
	}
	if l.cbView.Exponent != 0 {
		c.text(x, y-5, exponentLabel(l.cbView.Exponent), textOpt{size: fs, fill: c.th.fg})
	}
	if lab := l.ax.Colorbar.Label; lab != "" {
		c.text(x+cbWidth+5+maxW+fs*1.1, y+h/2, lab, textOpt{size: fs, anchor: "middle", rotate: 90, fill: c.th.fg})
	}
}

// legendOrigin returns the top-left corner of the legend box.
func (l *axesLayout) legendOrigin() (x, y float64) {
	p := l.plot
	const inset = 8.0
	loc := strings.ToLower(l.ax.Legend.Location)
	w, h := l.legW, l.legH
	if strings.HasSuffix(loc, "outside") {
		base := strings.TrimSuffix(loc, "outside")
		switch outsideLegend(loc) {
		case "north":
			return p.x + (p.w-w)/2, p.y - l.dTop - 6 - h
		case "south":
			return p.x + (p.w-w)/2, p.bottom() + l.dBottom + 6
		case "west":
			x = p.x - l.dLeft - 10 - w
		default:
			x = p.right() + l.dRight + 10
		}
		switch {
		case strings.HasPrefix(base, "north"):
			y = p.y
		case strings.HasPrefix(base, "south"):
			y = p.bottom() - h
		default:
			y = p.y + (p.h-h)/2
		}
		return x, y
	}
	switch {
	case strings.HasSuffix(loc, "west"):
		x = p.x + inset
	case strings.HasSuffix(loc, "east") || loc == "best" || loc == "":
		x = p.right() - inset - w
	default:
		x = p.x + (p.w-w)/2
	}
	switch {
	case strings.HasPrefix(loc, "south"):
		y = p.bottom() - inset - h
	case strings.HasPrefix(loc, "north") || loc == "best" || loc == "":
		y = p.y + inset
	default:
		y = p.y + (p.h-h)/2
	}
	return x, y
}

func (c *canvas) legend(l *axesLayout) {
	x, y := l.legendOrigin()
	fs := l.legFS
	all := c.p.img.Bounds()
	if l.ax.Legend.Box {
		c.p.fillDev(image.Rect(c.p.edge(x), c.p.edge(y), c.p.edge(x+l.legW), c.p.edge(y+l.legH)), all, c.th.legendBg, 0.92)
		c.p.boxLines(x, y, x+l.legW, y+l.legH, 1, c.th.fg, [4]bool{true, true, true, true})
	}
	row := fs * legendRow
	for i, it := range l.items {
		if c.p.pollNow() {
			return
		}
		cy := y + legendPadY + (float64(i)+0.5)*row
		sx := x + legendPad
		c.swatch(l, it.Object, sx, cy, legendSwatch, fs)
		c.text(sx+legendSwatch+legendGap, cy+fs*0.35, it.Label, textOpt{size: fs, fill: c.th.fg})
	}
}
