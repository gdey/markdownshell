package svg

import (
	"math"
	"strconv"
	"strings"

	"github.com/gdey/goctave/plot"
)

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

// textOpt describes how a text element is drawn; (x, y) passed to text is
// the anchor point on the baseline.
type textOpt struct {
	size   float64
	anchor string // start | middle | end
	bold   bool
	rotate float64 // degrees counter-clockwise
	fill   plot.Color
	class  string
	interp string
}

// runsXML renders styled runs as the content of a <text> element. styled
// reports whether <tspan> elements were needed.
func runsXML(runs []run, size float64) (xml string, styled bool) {
	for _, r := range runs {
		if r.shift != 0 || r.off != 0 || r.bold || r.italic {
			styled = true
		}
	}
	var b strings.Builder
	if !styled {
		for _, r := range runs {
			b.WriteString(escape(r.s))
		}
		return b.String(), false
	}
	cur := 0.0
	for _, r := range runs {
		target := r.off * size
		b.WriteString("<tspan")
		if d := target - cur; math.Abs(d) > 1e-9 {
			b.WriteString(` dy="` + num(d) + `"`)
		}
		cur = target
		if r.shift != 0 {
			b.WriteString(` font-size="` + num(size*r.scale()) + `"`)
		}
		if r.bold {
			b.WriteString(` font-weight="bold"`)
		}
		if r.italic {
			b.WriteString(` font-style="italic"`)
		}
		b.WriteString(">" + escape(r.s) + "</tspan>")
	}
	return b.String(), true
}

func (c *canvas) text(x, y float64, s string, o textOpt) {
	if s == "" {
		return
	}
	if o.anchor == "" {
		o.anchor = "start"
	}
	lines := strings.Split(clipText(s), "\n")
	theta := -o.rotate * math.Pi / 180
	for i, line := range lines {
		d := float64(i) * o.size * 1.2
		lx, ly := x-d*math.Sin(theta), y+d*math.Cos(theta)
		body, styled := runsXML(markup(line, o.interp), o.size)
		if body == "" {
			continue
		}
		c.WriteString("<text")
		if o.class != "" {
			c.WriteString(` class="` + o.class + `"`)
		}
		c.f(` x="%s" y="%s" text-anchor="%s" font-size="%s"%s`, num(lx), num(ly), o.anchor, num(o.size), paintAttr("fill", o.fill))
		if o.bold {
			c.WriteString(` font-weight="bold"`)
		}
		if o.rotate != 0 {
			c.f(` transform="rotate(%s %s %s)"`, num(-o.rotate), num(lx), num(ly))
		}
		if styled || strings.HasPrefix(line, " ") || strings.HasSuffix(line, " ") || strings.Contains(line, "  ") {
			c.WriteString(` xml:space="preserve"`)
		}
		c.WriteString(">" + body + "</text>\n")
	}
}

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
	c.f(`<g class="axes" id="%s">`+"\n", l.id)
	// The clip rectangle is slightly larger than the plot box so a line
	// running along the box edge keeps its full width.
	c.f(`<defs><clipPath id="%s-clip"><rect x="%s" y="%s" width="%s" height="%s"/></clipPath></defs>`+"\n",
		l.id, num(p.x-0.75), num(p.y-0.75), num(p.w+1.5), num(p.h+1.5))
	c.clip = ` clip-path="url(#` + l.id + `-clip)"`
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
			c.f(`<rect class="axes-background" x="%s" y="%s" width="%s" height="%s"%s/>`+"\n",
				num(p.x), num(p.y), num(p.w), num(p.h), paintAttr("fill", bg))
		}
		c.grid(l)
	}
	c.WriteString(`<g class="plot-area">` + "\n")
	for i, o := range ax.Objects {
		if o == nil || o.Meta().Hidden {
			continue
		}
		if _, isText := o.(*plot.Text); isText {
			continue
		}
		c.object(l, i, o)
	}
	c.WriteString("</g>\n")
	if !ax.Hidden {
		c.frame(l)
	}
	for i, o := range ax.Objects {
		if t, ok := o.(*plot.Text); ok && !t.Hidden {
			c.textObject(l, i, t)
		}
	}
	c.labels(l)
	if l.cbar {
		c.colorbar(l)
	}
	if len(l.items) > 0 {
		c.legend(l)
	}
	c.WriteString("</g>\n")
}

func (c *canvas) grid(l *axesLayout) {
	ax, p := l.ax, l.plot
	var major, minor strings.Builder
	inside := func(v, lo, hi float64) bool { return v > lo+0.75 && v < hi-0.75 }
	xMinor := ax.XAxis.MinorGrid || (ax.XAxis.Grid && l.xv.Log)
	yMinor := ax.YAxis.MinorGrid || (ax.YAxis.Grid && l.yv.Log)
	if xMinor {
		for _, t := range l.xv.Minor {
			if x := l.px(t); inside(x, p.x, p.right()) {
				strokeLine(&minor, x, p.y, x, p.bottom())
			}
		}
	}
	if yMinor {
		for _, t := range l.yv.Minor {
			if y := l.py(t); inside(y, p.y, p.bottom()) {
				strokeLine(&minor, p.x, y, p.right(), y)
			}
		}
	}
	if ax.XAxis.Grid {
		for _, t := range l.xv.Ticks {
			if x := l.px(t.Value); inside(x, p.x, p.right()) {
				strokeLine(&major, x, p.y, x, p.bottom())
			}
		}
	}
	if ax.YAxis.Grid {
		for _, t := range l.yv.Ticks {
			if y := l.py(t.Value); inside(y, p.y, p.bottom()) {
				strokeLine(&major, p.x, y, p.right(), y)
			}
		}
	}
	if major.Len() == 0 && minor.Len() == 0 {
		return
	}
	c.WriteString(`<g class="grid" fill="none" shape-rendering="crispEdges">` + "\n")
	if minor.Len() > 0 {
		c.f(`<path class="grid-minor" d="%s"%s stroke-width="1"/>`+"\n", minor.String(), paintAttr("stroke", c.th.minorGrid))
	}
	if major.Len() > 0 {
		c.f(`<path class="grid-major" d="%s"%s stroke-width="1"/>`+"\n", major.String(), paintAttr("stroke", c.th.grid))
	}
	c.WriteString("</g>\n")
}

// frame draws the axis lines, ticks and tick labels.
func (c *canvas) frame(l *axesLayout) {
	ax, p, fs := l.ax, l.plot, l.fs
	fg := c.th.fg
	// x axis
	c.WriteString(`<g class="axis x-axis">` + "\n")
	var ticks strings.Builder
	for _, t := range l.xv.Ticks {
		x := l.px(t.Value)
		if math.IsNaN(x) {
			continue
		}
		strokeLine(&ticks, x, p.bottom(), x, p.bottom()-tickLen)
		if ax.Box {
			strokeLine(&ticks, x, p.y, x, p.y+tickLen)
		}
	}
	for _, t := range l.xv.Minor {
		x := l.px(t)
		if math.IsNaN(x) {
			continue
		}
		strokeLine(&ticks, x, p.bottom(), x, p.bottom()-minorTickLen)
		if ax.Box {
			strokeLine(&ticks, x, p.y, x, p.y+minorTickLen)
		}
	}
	if ticks.Len() > 0 {
		c.f(`<path class="ticks" d="%s" fill="none"%s stroke-width="1"/>`+"\n", ticks.String(), paintAttr("stroke", fg))
	}
	for _, t := range l.xv.Ticks {
		if x := l.px(t.Value); !math.IsNaN(x) {
			c.text(x, p.bottom()+5+fs*0.85, t.Label, textOpt{size: fs, anchor: "middle", fill: fg, class: "tick-label"})
		}
	}
	if l.xv.Exponent != 0 {
		c.text(p.right(), p.bottom()+5+fs*0.85+fs*1.25, exponentLabel(l.xv.Exponent), textOpt{size: fs, anchor: "end", fill: fg, class: "tick-exponent"})
	}
	c.WriteString("</g>\n")
	// y axis
	c.WriteString(`<g class="axis y-axis">` + "\n")
	ticks.Reset()
	for _, t := range l.yv.Ticks {
		y := l.py(t.Value)
		if math.IsNaN(y) {
			continue
		}
		strokeLine(&ticks, p.x, y, p.x+tickLen, y)
		if ax.Box {
			strokeLine(&ticks, p.right(), y, p.right()-tickLen, y)
		}
	}
	for _, t := range l.yv.Minor {
		y := l.py(t)
		if math.IsNaN(y) {
			continue
		}
		strokeLine(&ticks, p.x, y, p.x+minorTickLen, y)
		if ax.Box {
			strokeLine(&ticks, p.right(), y, p.right()-minorTickLen, y)
		}
	}
	if ticks.Len() > 0 {
		c.f(`<path class="ticks" d="%s" fill="none"%s stroke-width="1"/>`+"\n", ticks.String(), paintAttr("stroke", fg))
	}
	for _, t := range l.yv.Ticks {
		if y := l.py(t.Value); !math.IsNaN(y) {
			c.text(p.x-6, y+fs*0.35, t.Label, textOpt{size: fs, anchor: "end", fill: fg, class: "tick-label"})
		}
	}
	if l.yv.Exponent != 0 {
		c.text(p.x, p.y-5, exponentLabel(l.yv.Exponent), textOpt{size: fs, anchor: "start", fill: fg, class: "tick-exponent"})
	}
	c.WriteString("</g>\n")
	if ax.Box {
		c.f(`<rect class="axes-box" x="%s" y="%s" width="%s" height="%s" fill="none"%s stroke-width="1" shape-rendering="crispEdges"/>`+"\n",
			num(p.x), num(p.y), num(p.w), num(p.h), paintAttr("stroke", fg))
	} else {
		c.f(`<path class="axes-box" d="M%s %sL%s %sL%s %s" fill="none"%s stroke-width="1" shape-rendering="crispEdges"/>`+"\n",
			num(p.x), num(p.y), num(p.x), num(p.bottom()), num(p.right()), num(p.bottom()), paintAttr("stroke", fg))
	}
}

// labels draws the title and the axis labels.
func (c *canvas) labels(l *axesLayout) {
	ax, p, fs := l.ax, l.plot, l.fs
	if t := &ax.Title; t.Text != "" {
		size := titleSize(t, fs, 1.1)
		n := lineCount(t.Text)
		y := p.y - 7 - (n-1)*size*1.2
		if l.titleRaised(p.w) {
			y -= fs * 1.15
		}
		c.text(p.x+p.w/2, y, t.Text, textOpt{size: size, anchor: "middle", bold: t.FontWeight != "normal",
			fill: c.labelColor(t), class: "title", interp: t.Interpreter})
	}
	if ax.Hidden {
		return
	}
	if t := &ax.XAxis.Label; t.Text != "" {
		size := titleSize(t, fs, 1.0)
		y := p.bottom() + 6 + fs + 4 + size*0.95
		c.text(p.x+p.w/2, y, t.Text, textOpt{size: size, anchor: "middle", bold: t.FontWeight == "bold",
			fill: c.labelColor(t), class: "xlabel", interp: t.Interpreter})
	}
	if t := &ax.YAxis.Label; t.Text != "" {
		size := titleSize(t, fs, 1.0)
		n := lineCount(t.Text)
		x := p.x - 7 - l.yTickWidth() - 6 - size*0.3 - (n-1)*size*1.2
		if !l.manual {
			// Start at the outer edge of the label area, so the labels
			// of aligned subplots line up.
			x = p.x - l.labelLeft + size*0.9
		}
		c.text(x, p.y+p.h/2, t.Text, textOpt{size: size, anchor: "middle", rotate: 90, bold: t.FontWeight == "bold",
			fill: c.labelColor(t), class: "ylabel", interp: t.Interpreter})
	}
}

// titleRaised reports whether the title must move up to clear the common
// exponent of the y axis, drawn at the top left of a plot box of width w.
func (l *axesLayout) titleRaised(w float64) bool {
	ax := l.ax
	if l.yv.Exponent == 0 || ax.Hidden || ax.Title.Text == "" {
		return false
	}
	tw := labelWidth(ax.Title.Text, ax.Title.Interpreter, titleSize(&ax.Title, l.fs, 1.1)) * 1.05
	ew := labelWidth(exponentLabel(l.yv.Exponent), "tex", l.fs)
	return w/2-tw/2 < ew+8
}

// yTickWidth is the width reserved for y tick labels.
func (l *axesLayout) yTickWidth() float64 {
	return math.Max(l.yTickW, maxTickWidth(l.yv, l.fs))
}

func (c *canvas) colorbar(l *axesLayout) {
	p, fs := l.plot, l.fs
	x, y, h := p.right()+cbGap, p.y, p.h
	id := l.id + "-cmap"
	c.WriteString(`<g class="colorbar">` + "\n")
	c.f(`<defs><linearGradient id="%s" x1="0" y1="1" x2="0" y2="0">`, id)
	n := len(l.cmap)
	for i, col := range l.cmap {
		off := 0.0
		if n > 1 {
			off = float64(i) / float64(n-1) * 100
		}
		c.f(`<stop offset="%s%%" stop-color="%s"/>`, num(off), col.Hex())
	}
	c.WriteString("</linearGradient></defs>\n")
	c.f(`<rect x="%s" y="%s" width="%s" height="%s" fill="url(#%s)"%s stroke-width="1" shape-rendering="crispEdges"/>`+"\n",
		num(x), num(y), num(cbWidth), num(h), id, paintAttr("stroke", c.th.fg))
	var ticks strings.Builder
	maxW := 0.0
	for _, t := range l.cbView.Ticks {
		ty := y + (1-l.cbView.Frac(t.Value))*h
		strokeLine(&ticks, x+cbWidth-3, ty, x+cbWidth, ty)
		c.text(x+cbWidth+5, ty+fs*0.35, t.Label, textOpt{size: fs, fill: c.th.fg, class: "tick-label"})
		maxW = math.Max(maxW, labelWidth(t.Label, "tex", fs))
	}
	if ticks.Len() > 0 {
		c.f(`<path class="ticks" d="%s" fill="none"%s stroke-width="1"/>`+"\n", ticks.String(), paintAttr("stroke", c.th.fg))
	}
	if l.cbView.Exponent != 0 {
		c.text(x, y-5, exponentLabel(l.cbView.Exponent), textOpt{size: fs, fill: c.th.fg, class: "tick-exponent"})
	}
	if lab := l.ax.Colorbar.Label; lab != "" {
		c.text(x+cbWidth+5+maxW+fs*1.1, y+h/2, lab, textOpt{size: fs, anchor: "middle", rotate: 90, fill: c.th.fg, class: "colorbar-label"})
	}
	c.WriteString("</g>\n")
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
	c.f(`<g class="legend" data-location="%s">`+"\n", escape(strings.ToLower(l.ax.Legend.Location)))
	if l.ax.Legend.Box {
		c.f(`<rect class="legend-box" x="%s" y="%s" width="%s" height="%s"%s fill-opacity="0.92"%s stroke-width="1" shape-rendering="crispEdges"/>`+"\n",
			num(x), num(y), num(l.legW), num(l.legH), ` fill="`+c.th.legendBg.Hex()+`"`, paintAttr("stroke", c.th.fg))
	}
	row := fs * legendRow
	for i, it := range l.items {
		cy := y + legendPadY + (float64(i)+0.5)*row
		sx := x + legendPad
		c.f(`<g class="legend-entry" data-name="%s">`+"\n", escape(it.Label))
		c.swatch(l, it.Object, sx, cy, legendSwatch, fs)
		c.text(sx+legendSwatch+legendGap, cy+fs*0.35, it.Label, textOpt{size: fs, fill: c.th.fg, class: "legend-label"})
		c.WriteString("</g>\n")
	}
	c.WriteString("</g>\n")
}
