package png

// This file mirrors the layout computation of plot/svg (render.go), which
// is not exported; the only intended difference is that text is measured
// with real font metrics instead of estimated character widths. Keep the
// two in sync until the shared code moves to a renderer-neutral package.

import (
	"math"
	"strings"

	"github.com/gdey/goctave/plot"
)

// axesLayout is the resolved geometry of one axes.
type axesLayout struct {
	ax     *plot.Axes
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

func (c *canvas) maxTickWidth(v plot.AxisView, fs float64) float64 {
	w := 0.0
	for _, t := range v.Ticks {
		if tw := c.fonts.labelWidth(t.Label, "tex", fs, false); tw > w {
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

func lineCount(s string) float64 { return float64(strings.Count(s, "\n") + 1) }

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
	for _, ax := range c.fig.Axes {
		if ax == nil {
			continue
		}
		l := &axesLayout{ax: ax}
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
			w = math.Max(w, c.fonts.labelWidth(it.Label, "tex", l.legFS, false))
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
		l.cbW = cbGap + cbWidth + 6 + c.maxTickWidth(l.cbView, fs) + 2
		if ax.Colorbar.Label != "" {
			l.cbW += fs * 1.5
		}
	}
	l.yTickW = c.maxTickWidth(l.yv, fs)
	xTickW := c.maxTickWidth(l.xv, fs)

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
		if c.titleRaised(l, estW) {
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
		w := c.fonts.labelWidth(t.Label, "tex", l.fs, false)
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
