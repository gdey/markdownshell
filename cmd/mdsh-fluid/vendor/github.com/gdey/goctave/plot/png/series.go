package png

import (
	"image"
	"math"
	"strings"

	"github.com/gdey/goctave/plot"
)

// lineWidthPx converts a line width in points to pixels. A small constant
// is added so the default 0.5 pt line is a crisp one pixel wide.
func lineWidthPx(pt float64) float64 {
	if !(pt > 0) {
		return 0
	}
	w := pt*ptPx + 0.4
	if w > 4096 {
		w = 4096
	}
	return w
}

// project maps data to pixel coordinates; unusable points become NaN.
func (l *axesLayout) project(xs, ys []float64) (px, py []float64) {
	n := len(xs)
	if len(ys) < n {
		n = len(ys)
	}
	px, py = make([]float64, n), make([]float64, n)
	for i := 0; i < n; i++ {
		x, y := l.px(xs[i]), l.py(ys[i])
		if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
			x, y = math.NaN(), math.NaN()
		}
		px[i], py[i] = x, y
	}
	return px, py
}

// decimate reduces a run of points to the first, lowest, highest and last
// point of every device pixel column, which draws the same pixels.
func decimate(px, py []float64, scale float64) []pt {
	out := make([]pt, 0, 1024)
	flush := func(first, lo, hi, last int) {
		idx := [4]int{first, lo, hi, last}
		if idx[1] > idx[2] {
			idx[1], idx[2] = idx[2], idx[1]
		}
		prev := -1
		for _, k := range idx {
			if k != prev {
				out = append(out, pt{px[k], py[k]})
				prev = k
			}
		}
	}
	first, lo, hi := 0, 0, 0
	col := math.Floor(px[0] * scale)
	for i := 1; i < len(px); i++ {
		if cc := math.Floor(px[i] * scale); cc != col {
			flush(first, lo, hi, i-1)
			first, lo, hi, col = i, i, i, cc
			continue
		}
		if py[i] < py[lo] {
			lo = i
		}
		if py[i] > py[hi] {
			hi = i
		}
	}
	flush(first, lo, hi, len(px)-1)
	return out
}

// runs calls fn for every run of two or more consecutive valid points,
// decimated when longer than the threshold.
func (c *canvas) runs(px, py []float64, fn func(pts []pt)) {
	n := len(px)
	var buf []pt
	for i := 0; i < n; {
		if math.IsNaN(px[i]) {
			i++
			continue
		}
		j := i
		for j < n && !math.IsNaN(px[j]) {
			j++
		}
		if j-i >= 2 {
			if th := c.opts.DecimateThreshold; th >= 0 && j-i > th {
				fn(decimate(px[i:j], py[i:j], c.p.s))
			} else {
				buf = buf[:0]
				for k := i; k < j; k++ {
					buf = append(buf, pt{px[k], py[k]})
				}
				fn(buf)
			}
		}
		if c.p.pollNow() {
			return
		}
		i = j
	}
}

// resolveMarkerStyle resolves the fill and stroke of the markers of a line.
func (c *canvas) resolveMarkerStyle(lp *plot.LineProps, lineCol plot.Color) (st markerStyle, ok bool) {
	edge, hasEdge := lp.MarkerEdgeColor.Or(lineCol)
	face, hasFace := plot.Color{}, false
	if lp.MarkerFaceColor.Mode == plot.PaintSolid {
		face, hasFace = lp.MarkerFaceColor.Color, true
	}
	if lp.MarkerEdgeColor.Mode == plot.PaintSolid {
		edge = c.series(edge)
	}
	if hasFace {
		face = c.series(face)
	}
	w := math.Max(1, math.Min(lineWidthPx(lp.LineWidth), 2.5))
	switch {
	case markerStrokeOnly(lp.Marker):
		if !hasEdge {
			return st, false
		}
		return markerStyle{edge: edge, hasEdge: true, w: w}, true
	case lp.Marker == ".":
		if !hasEdge {
			return st, false
		}
		return markerStyle{face: edge, hasFace: true}, true
	}
	if !hasEdge && !hasFace {
		return st, false
	}
	return markerStyle{face: face, hasFace: hasFace, edge: edge, hasEdge: hasEdge, w: w}, true
}

// inside reports whether a marker centre lies in the plot box. Markers are
// not clipped: one centred on the box edge is drawn whole, one outside is
// omitted.
func (l *axesLayout) inside(x, y float64) bool {
	p := l.plot
	const e = 0.5
	return x >= p.x-e && x <= p.right()+e && y >= p.y-e && y <= p.bottom()+e
}

// lineColor resolves the colour of a line-like series.
func (c *canvas) lineColor(lp *plot.LineProps) (plot.Color, bool) {
	col, ok := lp.Color.Or(c.th.fg)
	if lp.Color.Mode == plot.PaintSolid {
		col = c.series(col)
	}
	return col, ok
}

// polyline draws the line and the markers of a line-like series through
// the projected points.
func (c *canvas) polyline(l *axesLayout, px, py []float64, lp *plot.LineProps) {
	col, hasCol := c.lineColor(lp)
	if w := lineWidthPx(lp.LineWidth); lp.HasLine() && hasCol && w > 0 {
		if c.p.begin(c.clip) {
			c.runs(px, py, func(pts []pt) { c.p.strokeStyled(pts, w, lp.LineStyle, false) })
			c.p.fill(col)
		}
	}
	c.markers(l, px, py, lp, col)
}

// markerRect is the device rectangle that markers of radius r centred in
// the plot box can touch.
func (c *canvas) markerRect(l *axesLayout, r, w float64) image.Rectangle {
	p := l.plot
	return c.p.devRect(p.x, p.y, p.right(), p.bottom(), r*1.3+w+2)
}

// drawMarkers draws one marker shape at every given point.
func (c *canvas) drawMarkers(rect image.Rectangle, m plot.Marker, r float64, st markerStyle, each func(yield func(x, y float64))) {
	if st.hasFace && c.p.begin(rect) {
		each(func(x, y float64) {
			if !c.p.poll() {
				c.p.markerFill(m, x, y, r)
			}
		})
		c.p.fill(st.face)
	}
	if st.hasEdge && st.w > 0 && c.p.begin(rect) {
		each(func(x, y float64) {
			if !c.p.poll() {
				c.p.markerStroke(m, x, y, r, st.w)
			}
		})
		c.p.fill(st.edge)
	}
}

func (c *canvas) markers(l *axesLayout, px, py []float64, lp *plot.LineProps, col plot.Color) {
	if !lp.HasMarker() {
		return
	}
	st, ok := c.resolveMarkerStyle(lp, col)
	if !ok {
		return
	}
	r := lp.MarkerSize * ptPx / 2
	if !(r > 0) {
		return
	}
	if r > 2048 {
		r = 2048
	}
	c.drawMarkers(c.markerRect(l, r, st.w), lp.Marker, r, st, func(yield func(x, y float64)) {
		for i := range px {
			if math.IsNaN(px[i]) || !l.inside(px[i], py[i]) {
				continue
			}
			yield(px[i], py[i])
		}
	})
}

// edgeColor resolves an edge paint whose automatic value is the theme
// foreground.
func (c *canvas) edgeColor(p plot.Paint) (plot.Color, bool) {
	col, ok := p.Or(c.th.fg)
	if p.Mode == plot.PaintSolid {
		col = c.series(col)
	}
	return col, ok
}

func (c *canvas) faceColor(p plot.Paint) (plot.Color, bool) {
	col, ok := p.Or(plot.RGB(0.5, 0.5, 0.5))
	return c.series(col), ok
}

// object draws one object inside the clipped plot area.
func (c *canvas) object(l *axesLayout, o plot.Object) {
	switch t := o.(type) {
	case *plot.Line:
		px, py := l.project(t.X, t.Y)
		c.polyline(l, px, py, &t.LineProps)
	case *plot.Stairs:
		xs, ys := plot.StairsPoints(t.X, t.Y)
		px, py := l.project(xs, ys)
		lp := t.LineProps
		lp.Marker = plot.NoMarker
		c.polyline(l, px, py, &lp)
		if t.HasMarker() {
			mx, my := l.project(t.X, t.Y)
			col, _ := c.lineColor(&t.LineProps)
			c.markers(l, mx, my, &t.LineProps, col)
		}
	case *plot.Stem:
		c.stem(l, t)
	case *plot.ErrorBar:
		c.errorBar(l, t)
	case *plot.Scatter:
		c.scatter(l, t)
	case *plot.Bar:
		c.bar(l, t)
	case *plot.Area:
		c.area(l, t)
	case *plot.Patch:
		c.patch(l, t)
	case *plot.RefLine:
		c.refLine(l, t)
	case *plot.Image:
		c.image(l, t)
	case *plot.Contour:
		c.contour(l, t)
	}
}

// axisSeg accumulates or directly draws an axis-aligned segment. Solid
// segments are snapped to the pixel grid so thin stems and error bars stay
// crisp; styled ones are stroked with anti-aliasing into the current shape.
type segBatch struct {
	c     *canvas
	col   plot.Color
	w     float64
	ls    plot.LineStyle
	begun bool
}

func (c *canvas) newSegBatch(col plot.Color, w float64, ls plot.LineStyle) *segBatch {
	return &segBatch{c: c, col: col, w: w, ls: ls}
}

func (b *segBatch) add(x0, y0, x1, y1 float64) {
	c := b.c
	if c.p.poll() || math.IsNaN(x0+y0+x1+y1) {
		return
	}
	solid := b.ls != plot.DashedLine && b.ls != plot.DottedLine && b.ls != plot.DashDotLine
	if solid && b.col.A >= 1 {
		switch {
		case x0 == x1:
			c.p.vline(x0, y0, y1, b.w, b.col, c.clip)
			return
		case y0 == y1:
			c.p.hline(x0, x1, y0, b.w, b.col, c.clip)
			return
		}
	}
	if !b.begun {
		if !c.p.begin(c.clip) {
			return
		}
		b.begun = true
	}
	c.p.strokeStyled([]pt{{x0, y0}, {x1, y1}}, b.w, b.ls, false)
}

func (b *segBatch) done() {
	if b.begun {
		b.c.p.fill(b.col)
		b.begun = false
	}
}

func (c *canvas) stem(l *axesLayout, t *plot.Stem) {
	px, py := l.project(t.X, t.Y)
	base := l.py(t.BaseValue)
	if math.IsNaN(base) {
		base = l.plot.bottom()
		if l.yv.Reversed {
			base = l.plot.y
		}
	}
	col, hasCol := c.lineColor(&t.LineProps)
	if t.ShowBaseLine {
		c.p.hline(l.plot.x, l.plot.right(), base, 1, c.th.fg, c.clip)
	}
	if w := lineWidthPx(t.LineWidth); t.HasLine() && hasCol && w > 0 {
		b := c.newSegBatch(col, w, t.LineStyle)
		for i := range px {
			if !math.IsNaN(px[i]) {
				b.add(px[i], base, px[i], py[i])
			}
		}
		b.done()
	}
	c.markers(l, px, py, &t.LineProps, col)
}

func (c *canvas) errorBar(l *axesLayout, t *plot.ErrorBar) {
	px, py := l.project(t.X, t.Y)
	col, hasCol := c.lineColor(&t.LineProps)
	if w := lineWidthPx(t.LineWidth); hasCol && w > 0 {
		capHalf := t.CapSize * ptPx / 2
		if capHalf > 4096 {
			capHalf = 4096
		}
		b := c.newSegBatch(col, w, plot.SolidLine)
		get := func(v []float64, i int) (float64, bool) {
			if i < len(v) && !math.IsNaN(v[i]) {
				return v[i], true
			}
			return 0, false
		}
		for i := range px {
			if math.IsNaN(px[i]) {
				continue
			}
			neg, okN := get(t.YNeg, i)
			pos, okP := get(t.YPos, i)
			if okN || okP {
				y0, y1 := l.py(t.Y[i]-neg), l.py(t.Y[i]+pos)
				if math.IsNaN(y0) {
					y0 = l.plot.bottom()
				}
				if !math.IsNaN(y1) {
					b.add(px[i], y0, px[i], y1)
					if capHalf > 0 {
						b.add(px[i]-capHalf, y0, px[i]+capHalf, y0)
						b.add(px[i]-capHalf, y1, px[i]+capHalf, y1)
					}
				}
			}
			neg, okN = get(t.XNeg, i)
			pos, okP = get(t.XPos, i)
			if okN || okP {
				x0, x1 := l.px(t.X[i]-neg), l.px(t.X[i]+pos)
				if math.IsNaN(x0) {
					x0 = l.plot.x
				}
				if !math.IsNaN(x1) {
					b.add(x0, py[i], x1, py[i])
					if capHalf > 0 {
						b.add(x0, py[i]-capHalf, x0, py[i]+capHalf)
						b.add(x1, py[i]-capHalf, x1, py[i]+capHalf)
					}
				}
			}
		}
		b.done()
	}
	c.polyline(l, px, py, &t.LineProps)
}

func (c *canvas) scatter(l *axesLayout, t *plot.Scatter) {
	px, py := l.project(t.X, t.Y)
	base, hasBase := t.Color.Or(c.th.fg)
	base = c.series(base)
	marker := t.Marker
	if marker == "" || marker == plot.NoMarker {
		marker = "o"
	}
	w := math.Max(1, lineWidthPx(t.LineWidth))
	style := func(col plot.Color) markerStyle {
		switch {
		case markerStrokeOnly(marker):
			return markerStyle{edge: col, hasEdge: true, w: w}
		case t.Filled || marker == ".":
			return markerStyle{face: col, hasFace: true}
		}
		return markerStyle{edge: col, hasEdge: true, w: w}
	}
	perPoint := len(t.Colors) > 0 || len(t.CData) > 0
	uniformSize := len(t.Sizes) <= 1
	radius := func(i int) float64 {
		r := math.Sqrt(t.SizeAt(i)) * ptPx / 2
		if r > 2048 {
			r = 2048
		}
		return r
	}
	if !perPoint && uniformSize {
		if !hasBase {
			return
		}
		r := radius(0)
		if !(r > 0) {
			return
		}
		c.drawMarkers(c.markerRect(l, r, w), marker, r, style(base), func(yield func(x, y float64)) {
			for i := range px {
				if !math.IsNaN(px[i]) && l.inside(px[i], py[i]) {
					yield(px[i], py[i])
				}
			}
		})
		return
	}
	for i := range px {
		if c.p.poll() {
			return
		}
		r := radius(i)
		if math.IsNaN(px[i]) || !l.inside(px[i], py[i]) || !(r > 0) {
			continue
		}
		col := base
		switch {
		case i < len(t.Colors):
			col = c.series(t.Colors[i])
		case len(t.Colors) == 0 && i < len(t.CData):
			mc, ok := plot.MapColor(l.cmap, t.CData[i], l.clim[0], l.clim[1])
			if !ok {
				continue
			}
			col = mc
		case !hasBase:
			continue
		}
		x, y := px[i], py[i]
		pad := r*1.3 + w + 2
		c.drawMarkers(c.p.devRect(x-pad, y-pad, x+pad, y+pad, 0), marker, r, style(col), func(yield func(x, y float64)) { yield(x, y) })
	}
}

// rectShape draws an axis-aligned rectangle snapped to the pixel grid, so
// neighbouring bars meet without seams.
func (c *canvas) rectShape(x0, y0, x1, y1 float64, face plot.Color, hasFace bool, alpha float64, edge plot.Color, hasEdge bool, lwPx float64, clip image.Rectangle) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	p := c.p
	if hasFace {
		p.fillDev(image.Rect(p.edge(x0), p.edge(y0), p.edge(x1), p.edge(y1)), clip, face, alpha)
	}
	if hasEdge && lwPx > 0 {
		xa, xb := p.snap(x0, lwPx)
		xc, xd := p.snap(x1, lwPx)
		ya, yb := p.snap(y0, lwPx)
		yc, yd := p.snap(y1, lwPx)
		if xc < xb || yc < yb { // too small for four separate sides
			p.fillDev(image.Rect(xa, ya, xd, yd), clip, edge, 1)
			return
		}
		p.fillDev(image.Rect(xa, ya, xd, yb), clip, edge, 1)
		p.fillDev(image.Rect(xa, yc, xd, yd), clip, edge, 1)
		p.fillDev(image.Rect(xa, yb, xb, yc), clip, edge, 1)
		p.fillDev(image.Rect(xc, yb, xd, yc), clip, edge, 1)
	}
}

func (c *canvas) bar(l *axesLayout, t *plot.Bar) {
	face, hasFace := c.faceColor(t.FaceColor)
	edge, hasEdge := c.edgeColor(t.EdgeColor)
	for _, r := range t.Rects() {
		if c.p.poll() {
			return
		}
		if math.IsNaN(r.Val0) || math.IsNaN(r.Val1) || math.IsNaN(r.Pos0) || r.Val0 == r.Val1 {
			continue
		}
		var x0, x1, y0, y1 float64
		if t.Horizontal {
			x0, x1, y0, y1 = l.px(r.Val0), l.px(r.Val1), l.py(r.Pos0), l.py(r.Pos1)
			if math.IsNaN(x0) { // base at or below zero on a log axis
				x0 = l.plot.x
			}
		} else {
			x0, x1, y0, y1 = l.px(r.Pos0), l.px(r.Pos1), l.py(r.Val0), l.py(r.Val1)
			if math.IsNaN(y0) {
				y0 = l.plot.bottom()
			}
		}
		if math.IsNaN(x0) || math.IsNaN(x1) || math.IsNaN(y0) || math.IsNaN(y1) {
			continue
		}
		c.rectShape(x0, y0, x1, y1, face, hasFace, face.A, edge, hasEdge, t.LineWidth*ptPx, c.clip)
	}
}

func (c *canvas) area(l *axesLayout, t *plot.Area) {
	tx, ty := l.project(t.X, t.Y)
	bx, by := l.project(t.X, t.Bottom)
	pts := make([]pt, 0, len(tx)+len(bx))
	for i := range tx {
		if !math.IsNaN(tx[i]) {
			pts = append(pts, pt{tx[i], ty[i]})
		}
	}
	for i := len(bx) - 1; i >= 0; i-- {
		if !math.IsNaN(bx[i]) {
			pts = append(pts, pt{bx[i], by[i]})
		}
	}
	face, hasFace := c.faceColor(t.FaceColor)
	edge, hasEdge := c.edgeColor(t.EdgeColor)
	c.polygon(pts, face, hasFace, t.FaceAlpha, edge, hasEdge, t.LineWidth*ptPx, plot.SolidLine)
}

// polygon fills and outlines a closed polygon inside the plot clip.
func (c *canvas) polygon(pts []pt, face plot.Color, hasFace bool, alpha float64, edge plot.Color, hasEdge bool, lwPx float64, ls plot.LineStyle) {
	if len(pts) == 0 {
		return
	}
	if hasFace && c.p.begin(c.clip) {
		c.p.poly(pts...)
		c.p.fillAlpha(face, alpha)
	}
	if hasEdge && lwPx > 0 && c.p.begin(c.clip) {
		if pat := dashes(ls, lwPx); pat != nil {
			closed := append(append(make([]pt, 0, len(pts)+1), pts...), pts[0])
			c.p.strokeDashed(closed, lwPx, pat)
		} else {
			c.p.stroke(pts, lwPx, true, joinRound, false)
		}
		c.p.fill(edge)
	}
}

func (c *canvas) patch(l *axesLayout, t *plot.Patch) {
	px, py := l.project(t.X, t.Y)
	pts := make([]pt, 0, len(px))
	for i := range px {
		if !math.IsNaN(px[i]) {
			pts = append(pts, pt{px[i], py[i]})
		}
	}
	face, hasFace := c.faceColor(t.FaceColor)
	edge, hasEdge := c.edgeColor(t.EdgeColor)
	if t.LineStyle == plot.NoLine {
		hasEdge = false
	}
	c.polygon(pts, face, hasFace, t.FaceAlpha, edge, hasEdge, t.LineWidth*ptPx, t.LineStyle)
}

func (c *canvas) refLine(l *axesLayout, t *plot.RefLine) {
	col, ok := c.lineColor(&t.LineProps)
	if !ok || !t.HasLine() {
		return
	}
	p := l.plot
	var x0, y0, x1, y1 float64
	if t.Vertical {
		x := l.px(t.Value)
		if math.IsNaN(x) {
			return
		}
		x0, y0, x1, y1 = x, p.y, x, p.bottom()
	} else {
		y := l.py(t.Value)
		if math.IsNaN(y) {
			return
		}
		x0, y0, x1, y1 = p.x, y, p.right(), y
	}
	b := c.newSegBatch(col, lineWidthPx(t.LineWidth), t.LineStyle)
	b.add(x0, y0, x1, y1)
	b.done()
	if t.Label != "" {
		if t.Vertical {
			c.text(x0+4, p.y+l.fs*1.1, t.Label, textOpt{size: l.fs, fill: col})
		} else {
			c.text(p.right()-4, y0-4, t.Label, textOpt{size: l.fs, anchor: "end", fill: col})
		}
	}
}

func (c *canvas) contour(l *axesLayout, t *plot.Contour) {
	levels := t.LevelValues()
	lo, hi, ok := t.Range()
	if !ok {
		return
	}
	if l.ax.CLimMode == plot.Manual {
		lo, hi = l.clim[0], l.clim[1]
	}
	w := lineWidthPx(t.LineWidth)
	if !(w > 0) {
		return
	}
	for _, lv := range levels {
		if c.p.pollNow() || !c.p.begin(c.clip) {
			return
		}
		var segs [][2]pt
		for _, s := range t.Segments(lv) {
			x0, y0, x1, y1 := l.px(s[0]), l.py(s[1]), l.px(s[2]), l.py(s[3])
			if math.IsNaN(x0) || math.IsNaN(y0) || math.IsNaN(x1) || math.IsNaN(y1) {
				continue
			}
			segs = append(segs, [2]pt{{x0, y0}, {x1, y1}})
		}
		for _, line := range chain(segs) {
			if c.p.poll() {
				return
			}
			closed := len(line) > 3 && line[0] == line[len(line)-1]
			if closed && dashes(t.LineStyle, w) == nil {
				c.p.stroke(line[:len(line)-1], w, true, joinRound, false)
			} else {
				c.p.strokeStyled(line, w, t.LineStyle, true)
			}
		}
		var col plot.Color
		if t.Color.Mode == plot.PaintSolid {
			col = c.series(t.Color.Color)
		} else if mc, ok := plot.MapColor(l.cmap, lv, lo, hi); ok {
			col = mc
		} else {
			col = c.th.fg
		}
		c.p.fill(col)
	}
}

func (c *canvas) textObject(l *axesLayout, t *plot.Text) {
	x, y := l.px(t.X), l.py(t.Y)
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		return
	}
	size := l.fs
	if t.FontSize > 0 {
		size = t.FontSize * ptPx
	}
	col, ok := t.Color.Or(c.th.fg)
	if !ok {
		return
	}
	if t.Color.Mode == plot.PaintSolid {
		col = c.series(col)
	}
	anchor := "start"
	switch strings.ToLower(t.HAlign) {
	case "center":
		anchor = "middle"
	case "right":
		anchor = "end"
	}
	// Shift the baseline for the vertical alignment, perpendicular to the
	// (possibly rotated) text direction.
	lines := lineCount(t.String)
	block := (lines - 1) * size * 1.2
	d := 0.0
	switch strings.ToLower(t.VAlign) {
	case "top":
		d = size * 0.8
	case "bottom":
		d = -size*0.22 - block
	case "baseline":
		d = -block
	default:
		d = size*0.35 - block/2
	}
	theta := -t.Rotation * math.Pi / 180
	x, y = x-d*math.Sin(theta), y+d*math.Cos(theta)
	c.text(x, y, t.String, textOpt{size: size, anchor: anchor, bold: strings.EqualFold(t.FontWeight, "bold"),
		rotate: t.Rotation, fill: col, interp: t.Interpreter})
}

// swatch draws the legend sample of an object in the box starting at x,
// centred vertically on cy, w pixels wide.
func (c *canvas) swatch(l *axesLayout, o plot.Object, x, cy, w, fs float64) {
	all := c.p.img.Bounds()
	line := func(lp *plot.LineProps) {
		col, hasCol := c.lineColor(lp)
		if lw := lineWidthPx(lp.LineWidth); lp.HasLine() && hasCol && lw > 0 {
			if c.p.begin(c.p.devRect(x, cy-lw, x+w, cy+lw, 2)) {
				c.p.strokeStyled([]pt{{x, cy}, {x + w, cy}}, lw, lp.LineStyle, false)
				c.p.fill(col)
			}
		}
		if lp.HasMarker() {
			if st, ok := c.resolveMarkerStyle(lp, col); ok {
				r := math.Min(lp.MarkerSize*ptPx/2, fs*0.55)
				if r > 0 {
					mx := x + w/2
					pad := r*1.3 + st.w + 2
					c.drawMarkers(c.p.devRect(mx-pad, cy-pad, mx+pad, cy+pad, 0), lp.Marker, r, st, func(yield func(x, y float64)) { yield(mx, cy) })
				}
			}
		}
	}
	rect := func(face, edge plot.Paint, alpha, lw float64) {
		fc, hasFace := c.faceColor(face)
		ec, hasEdge := c.edgeColor(edge)
		h := fs * 0.7
		c.rectShape(x+2, cy-h/2, x+w-2, cy+h/2, fc, hasFace, fc.A*alpha, ec, hasEdge, lw*ptPx, all)
	}
	switch t := o.(type) {
	case *plot.Line:
		line(&t.LineProps)
	case *plot.Stairs:
		line(&t.LineProps)
	case *plot.Stem:
		line(&t.LineProps)
	case *plot.ErrorBar:
		line(&t.LineProps)
	case *plot.RefLine:
		line(&t.LineProps)
	case *plot.Bar:
		rect(t.FaceColor, t.EdgeColor, 1, t.LineWidth)
	case *plot.Area:
		rect(t.FaceColor, t.EdgeColor, t.FaceAlpha, t.LineWidth)
	case *plot.Patch:
		rect(t.FaceColor, t.EdgeColor, t.FaceAlpha, t.LineWidth)
	case *plot.Contour:
		lp := plot.LineProps{Color: t.Color, LineStyle: t.LineStyle, LineWidth: t.LineWidth}
		if t.Color.Mode != plot.PaintSolid && len(l.cmap) > 0 {
			lp.Color = plot.Solid(l.cmap[len(l.cmap)/2])
		}
		line(&lp)
	case *plot.Scatter:
		marker := t.Marker
		if marker == "" || marker == plot.NoMarker {
			marker = "o"
		}
		col, _ := t.Color.Or(c.th.fg)
		if len(t.Colors) > 0 {
			col = t.Colors[0]
		} else if len(t.CData) > 0 && len(l.cmap) > 0 {
			col = l.cmap[len(l.cmap)/2]
		}
		lp := plot.LineProps{Color: plot.Solid(col), LineStyle: plot.NoLine, LineWidth: t.LineWidth, Marker: marker, MarkerSize: 6}
		if t.Filled {
			lp.MarkerFaceColor = plot.Solid(col)
		}
		line(&lp)
	}
}

// image draws a matrix with nearest-neighbour scaling: every device pixel
// takes the colour of the cell its centre falls into.
func (c *canvas) image(l *axesLayout, im *plot.Image) {
	rows, cols := im.Size()
	if rows == 0 || cols == 0 {
		return
	}
	x0, x1, y0, y1 := im.Extent()
	pa, pb, qa, qb := l.px(x0), l.px(x1), l.py(y0), l.py(y1)
	if math.IsNaN(pa) || math.IsNaN(pb) || math.IsNaN(qa) || math.IsNaN(qb) {
		return
	}
	flipX, flipY := pa > pb, qa > qb
	left, top := math.Min(pa, pb), math.Min(qa, qb)
	w, h := math.Abs(pb-pa), math.Abs(qb-qa)
	if !(w > 0) || !(h > 0) || math.IsInf(w, 0) || math.IsInf(h, 0) {
		return
	}
	cellColor := func(r, q int) (plot.Color, bool) {
		if im.RGB != nil {
			if r < len(im.RGB) && q < len(im.RGB[r]) {
				return im.RGB[r][q], true
			}
			return plot.Color{}, false
		}
		if r >= len(im.C) || q >= len(im.C[r]) {
			return plot.Color{}, false
		}
		v := im.C[r][q]
		if im.Scaled {
			return plot.MapColor(l.cmap, v, l.clim[0], l.clim[1])
		}
		if math.IsNaN(v) || len(l.cmap) == 0 {
			return plot.Color{}, false
		}
		return l.cmap[clampInt(int(v)-1, 0, len(l.cmap)-1)], true
	}
	s := c.p.s
	dst := c.p.devRect(left, top, left+w, top+h, 0).Intersect(c.clip).Intersect(c.p.img.Bounds())
	if dst.Empty() {
		return
	}
	// column index of every device column
	colIdx := make([]int, dst.Dx())
	for i := range colIdx {
		f := ((float64(dst.Min.X+i)+0.5)/s - left) / w
		q := int(math.Floor(f * float64(cols)))
		if f < 0 || q >= cols || q < 0 {
			q = -1
		} else if flipX {
			q = cols - 1 - q
		}
		colIdx[i] = q
	}
	img := c.p.img
	for dy := dst.Min.Y; dy < dst.Max.Y; dy++ {
		if c.p.poll() {
			return
		}
		f := ((float64(dy)+0.5)/s - top) / h
		r := int(math.Floor(f * float64(rows)))
		if f < 0 || r >= rows || r < 0 {
			continue
		}
		if flipY {
			r = rows - 1 - r
		}
		row := img.Pix[img.PixOffset(dst.Min.X, dy):]
		lastQ, have := -2, false
		var sr, sg, sb, sa uint32
		for i, q := range colIdx {
			if q < 0 {
				continue
			}
			if q != lastQ {
				lastQ = q
				col, ok := cellColor(r, q)
				have = ok
				if ok {
					sr, sg, sb, sa = nrgba(col, 1).RGBA()
				}
			}
			if !have || sa == 0 {
				continue
			}
			o := row[i*4 : i*4+4 : i*4+4]
			if sa == 0xffff {
				o[0], o[1], o[2], o[3] = uint8(sr>>8), uint8(sg>>8), uint8(sb>>8), 0xff
				continue
			}
			a := 0xffff - sa
			o[0] = uint8((uint32(o[0])*0x101*a/0xffff + sr) >> 8)
			o[1] = uint8((uint32(o[1])*0x101*a/0xffff + sg) >> 8)
			o[2] = uint8((uint32(o[2])*0x101*a/0xffff + sb) >> 8)
			o[3] = uint8((uint32(o[3])*0x101*a/0xffff + sa) >> 8)
		}
	}
}

// chain joins line segments that share end points into polylines, so they
// are stroked with proper joins. The result does not depend on map
// iteration order.
func chain(segs [][2]pt) [][]pt {
	if len(segs) == 0 {
		return nil
	}
	// ends lists, for every end point, the segments touching it
	ends := make(map[pt][]int32, len(segs)*2)
	for i, s := range segs {
		ends[s[0]] = append(ends[s[0]], int32(i))
		if s[1] != s[0] {
			ends[s[1]] = append(ends[s[1]], int32(i))
		}
	}
	used := make([]bool, len(segs))
	// next returns an unused segment at q and its far end
	next := func(q pt) (pt, bool) {
		for _, i := range ends[q] {
			if used[i] {
				continue
			}
			used[i] = true
			if segs[i][0] == q {
				return segs[i][1], true
			}
			return segs[i][0], true
		}
		return pt{}, false
	}
	var out [][]pt
	for i, s := range segs {
		if used[i] {
			continue
		}
		used[i] = true
		line := []pt{s[0], s[1]}
		for {
			q, ok := next(line[len(line)-1])
			if !ok {
				break
			}
			line = append(line, q)
		}
		if line[0] != line[len(line)-1] {
			// extend backwards from the first point
			var back []pt
			for {
				q, ok := next(line[0])
				if ok {
					back = append(back, q)
					line[0], q = q, line[0]
					// keep the walked point: rebuild below
					back[len(back)-1] = q
					continue
				}
				break
			}
			if len(back) > 0 {
				// back holds the old heads in walking order; the new
				// head is line[0]
				full := make([]pt, 0, len(back)+len(line))
				full = append(full, line[0])
				for j := len(back) - 1; j >= 0; j-- {
					full = append(full, back[j])
				}
				full = append(full, line[1:]...)
				line = full
			}
		}
		out = append(out, line)
	}
	return out
}
