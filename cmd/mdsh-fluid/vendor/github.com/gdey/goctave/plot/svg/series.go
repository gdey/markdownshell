package svg

import (
	"math"
	"strconv"
	"strings"

	"github.com/gdey/goctave/plot"
)

// lineWidthPx converts a line width in points to pixels. A small constant
// is added so the default 0.5 pt line is a crisp one pixel wide.
func lineWidthPx(pt float64) float64 {
	if !(pt > 0) {
		return 0
	}
	return pt*ptPx + 0.4
}

func dashArray(ls plot.LineStyle, w float64) string {
	u := math.Max(w, 1)
	switch ls {
	case plot.DashedLine:
		return num(6*u) + " " + num(3.5*u)
	case plot.DottedLine:
		return num(1.2*u) + " " + num(2.6*u)
	case plot.DashDotLine:
		return num(6*u) + " " + num(2.6*u) + " " + num(1.2*u) + " " + num(2.6*u)
	}
	return ""
}

// strokeAttrs returns the stroke attributes of a series line.
func strokeAttrs(col plot.Color, w float64, ls plot.LineStyle) string {
	s := paintAttr("stroke", col) + ` stroke-width="` + num(w) + `"`
	if d := dashArray(ls, w); d != "" {
		s += ` stroke-dasharray="` + d + `"`
	}
	return s
}

// openSeries starts the group of an object.
func (c *canvas) openSeries(i int, o plot.Object) {
	c.f(`<g class="series %s" data-index="%d"`, o.Kind(), i)
	name := o.Meta().DisplayName
	if name != "" {
		c.f(` data-name="%s"`, escape(name))
	}
	if tag := o.Meta().Tag; tag != "" {
		c.f(` data-tag="%s"`, escape(tag))
	}
	c.WriteString(">\n")
	if name != "" && !c.opts.OmitTitles {
		c.f("<title>%s</title>\n", escape(name))
	}
}

func (c *canvas) closeSeries() { c.WriteString("</g>\n") }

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
// point of every pixel column, which draws the same pixels.
func decimate(px, py []float64) ([]float64, []float64) {
	ox := make([]float64, 0, 1024)
	oy := make([]float64, 0, 1024)
	flush := func(first, lo, hi, last int) {
		idx := [4]int{first, lo, hi, last}
		if idx[1] > idx[2] {
			idx[1], idx[2] = idx[2], idx[1]
		}
		prev := -1
		for _, k := range idx {
			if k != prev {
				ox = append(ox, px[k])
				oy = append(oy, py[k])
				prev = k
			}
		}
	}
	first, lo, hi := 0, 0, 0
	col := math.Floor(px[0])
	for i := 1; i < len(px); i++ {
		if cc := math.Floor(px[i]); cc != col {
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
	return ox, oy
}

// writePath writes SVG path data for a polyline with NaN gaps to sb. Each
// run of two or more consecutive valid points becomes one sub-path. Runs
// longer than threshold points are decimated (threshold < 0 disables
// this). stop is polled now and then and ends the output early.
func writePath(sb pathSink, px, py []float64, threshold int, stop func() bool) {
	n := len(px)
	for i := 0; i < n; {
		if math.IsNaN(px[i]) {
			i++
			continue
		}
		j := i
		for j < n && !math.IsNaN(px[j]) {
			j++
		}
		rx, ry := px[i:j], py[i:j]
		if threshold >= 0 && len(rx) > threshold {
			rx, ry = decimate(rx, ry)
		}
		if len(rx) >= 2 {
			for k := range rx {
				if k&1023 == 1023 && stop() {
					return
				}
				switch k {
				case 0:
					sb.WriteByte('M')
				case 1:
					sb.WriteByte('L')
				default:
					sb.WriteByte(' ')
				}
				sb.WriteString(num(rx[k]))
				sb.WriteByte(' ')
				sb.WriteString(num(ry[k]))
			}
		}
		if stop() {
			return
		}
		i = j
	}
}

// pathData returns the path data writePath produces.
func pathData(px, py []float64, threshold int) string {
	var sb strings.Builder
	writePath(&sb, px, py, threshold, func() bool { return false })
	return sb.String()
}

// pixelSet remembers which pixels already carry a marker, so that a
// series with more points than the decimation threshold draws at most one
// marker per pixel.
type pixelSet map[[2]int32]struct{}

// seen reports whether (x, y) falls on a pixel that was marked before,
// and marks it.
func (s pixelSet) seen(x, y float64) bool {
	k := [2]int32{int32(math.Round(x)), int32(math.Round(y))}
	if _, ok := s[k]; ok {
		return true
	}
	s[k] = struct{}{}
	return false
}

// dedupe returns a pixelSet when n points are above the decimation
// threshold, and nil (no deduplication) otherwise.
func (c *canvas) dedupe(n int) pixelSet {
	if c.opts.DecimateThreshold < 0 || n <= c.opts.DecimateThreshold {
		return nil
	}
	return pixelSet{}
}

// markerStyle resolves the fill and stroke of the markers of a line.
func (c *canvas) markerStyle(lp *plot.LineProps, lineCol plot.Color) (attrs string, ok bool) {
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
			return "", false
		}
		return ` fill="none"` + paintAttr("stroke", edge) + ` stroke-width="` + num(w) + `"`, true
	case lp.Marker == ".":
		if !hasEdge {
			return "", false
		}
		return paintAttr("fill", edge) + ` stroke="none"`, true
	}
	if !hasEdge && !hasFace {
		return "", false
	}
	s := ` fill="none"`
	if hasFace {
		s = paintAttr("fill", face)
	}
	if hasEdge {
		s += paintAttr("stroke", edge) + ` stroke-width="` + num(w) + `"`
	} else {
		s += ` stroke="none"`
	}
	return s, true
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
	if lp.HasLine() && hasCol {
		d := c.path(`<path class="line"` + c.clip + ` d="`)
		writePath(d, px, py, c.opts.DecimateThreshold, c.stopped)
		d.end(` fill="none"` + strokeAttrs(col, lineWidthPx(lp.LineWidth), lp.LineStyle) + ` stroke-linejoin="round"`)
	}
	c.markers(l, px, py, lp, col)
}

func (c *canvas) markers(l *axesLayout, px, py []float64, lp *plot.LineProps, col plot.Color) {
	if !lp.HasMarker() {
		return
	}
	attrs, ok := c.markerStyle(lp, col)
	if !ok {
		return
	}
	r := lp.MarkerSize * ptPx / 2
	if !(r > 0) {
		return
	}
	d := c.path(`<path class="markers" d="`)
	seen := c.dedupe(len(px))
	for i := range px {
		if i&1023 == 1023 && c.stopped() {
			return
		}
		if math.IsNaN(px[i]) || !l.inside(px[i], py[i]) {
			continue
		}
		if seen != nil && seen.seen(px[i], py[i]) {
			continue
		}
		markerPath(d, lp.Marker, px[i], py[i], r)
	}
	d.end(attrs)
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

func fillStroke(face plot.Color, hasFace bool, alpha float64, edge plot.Color, hasEdge bool, lw float64) string {
	s := ` fill="none"`
	if hasFace {
		s = ` fill="` + face.Hex() + `"`
		if a := face.A * alpha; a < 1 && a >= 0 {
			s += ` fill-opacity="` + num(a) + `"`
		}
	}
	if hasEdge && lw > 0 {
		s += paintAttr("stroke", edge) + ` stroke-width="` + num(lw*ptPx) + `"`
	} else {
		s += ` stroke="none"`
	}
	return s
}

// object draws one object inside the clipped plot area.
func (c *canvas) object(l *axesLayout, i int, o plot.Object) {
	c.openSeries(i, o)
	defer c.closeSeries()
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
		c.f(`<path class="baseline"%s d="M%s %sL%s %s" fill="none"%s stroke-width="1"/>`+"\n",
			c.clip, num(l.plot.x), num(base), num(l.plot.right()), num(base), paintAttr("stroke", c.th.fg))
	}
	if t.HasLine() && hasCol {
		d := c.path(`<path class="stems"` + c.clip + ` d="`)
		if c.opts.DecimateThreshold >= 0 && len(px) > c.opts.DecimateThreshold {
			// One stem per pixel column and direction: the longest.
			type ext struct{ lo, hi float64 }
			cols := map[int32]*ext{}
			var order []int32
			for i := range px {
				if i&1023 == 1023 && c.stopped() {
					return
				}
				if math.IsNaN(px[i]) {
					continue
				}
				k := int32(math.Round(px[i]))
				e := cols[k]
				if e == nil {
					e = &ext{base, base}
					cols[k] = e
					order = append(order, k)
				}
				e.lo, e.hi = math.Min(e.lo, py[i]), math.Max(e.hi, py[i])
			}
			for _, k := range order {
				e := cols[k]
				if e.lo < base {
					strokeLine(d, float64(k), base, float64(k), e.lo)
				}
				if e.hi > base {
					strokeLine(d, float64(k), base, float64(k), e.hi)
				}
			}
		} else {
			for i := range px {
				if !math.IsNaN(px[i]) {
					strokeLine(d, px[i], base, px[i], py[i])
				}
			}
		}
		d.end(` fill="none"` + strokeAttrs(col, lineWidthPx(t.LineWidth), t.LineStyle))
	}
	c.markers(l, px, py, &t.LineProps, col)
}

func (c *canvas) errorBar(l *axesLayout, t *plot.ErrorBar) {
	px, py := l.project(t.X, t.Y)
	col, hasCol := c.lineColor(&t.LineProps)
	if hasCol {
		capHalf := t.CapSize * ptPx / 2
		sb := c.path(`<path class="errorbars"` + c.clip + ` d="`)
		get := func(v []float64, i int) (float64, bool) {
			if i < len(v) && !math.IsNaN(v[i]) {
				return v[i], true
			}
			return 0, false
		}
		for i := range px {
			if i&1023 == 1023 && c.stopped() {
				return
			}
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
					strokeLine(sb, px[i], y0, px[i], y1)
					if capHalf > 0 {
						strokeLine(sb, px[i]-capHalf, y0, px[i]+capHalf, y0)
						strokeLine(sb, px[i]-capHalf, y1, px[i]+capHalf, y1)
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
					strokeLine(sb, x0, py[i], x1, py[i])
					if capHalf > 0 {
						strokeLine(sb, x0, py[i]-capHalf, x0, py[i]+capHalf)
						strokeLine(sb, x1, py[i]-capHalf, x1, py[i]+capHalf)
					}
				}
			}
		}
		sb.end(` fill="none"` + strokeAttrs(col, lineWidthPx(t.LineWidth), plot.SolidLine))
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
	style := func(col plot.Color) string {
		switch {
		case markerStrokeOnly(marker):
			return ` fill="none"` + paintAttr("stroke", col) + ` stroke-width="` + num(w) + `"`
		case t.Filled || marker == ".":
			return paintAttr("fill", col) + ` stroke="none"`
		}
		return ` fill="none"` + paintAttr("stroke", col) + ` stroke-width="` + num(w) + `"`
	}
	perPoint := len(t.Colors) > 0 || len(t.CData) > 0
	uniformSize := len(t.Sizes) <= 1
	radius := func(i int) float64 { return math.Sqrt(t.SizeAt(i)) * ptPx / 2 }
	if !perPoint && uniformSize {
		if !hasBase {
			return
		}
		d := c.path(`<path class="markers" d="`)
		seen := c.dedupe(len(px))
		r := radius(0)
		for i := range px {
			if i&1023 == 1023 && c.stopped() {
				return
			}
			if !math.IsNaN(px[i]) && l.inside(px[i], py[i]) && (seen == nil || !seen.seen(px[i], py[i])) {
				markerPath(d, marker, px[i], py[i], r)
			}
		}
		d.end(style(base))
		return
	}
	for i := range px {
		if i&255 == 255 && c.stopped() {
			return
		}
		r := radius(i)
		if math.IsNaN(px[i]) || !l.inside(px[i], py[i]) {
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
		var sb strings.Builder
		markerPath(&sb, marker, px[i], py[i], r)
		c.f(`<path class="marker" d="%s"%s/>`+"\n", sb.String(), style(col))
	}
}

func (c *canvas) bar(l *axesLayout, t *plot.Bar) {
	face, hasFace := c.faceColor(t.FaceColor)
	edge, hasEdge := c.edgeColor(t.EdgeColor)
	attrs := fillStroke(face, hasFace, 1, edge, hasEdge, t.LineWidth)
	for i, r := range t.Rects() {
		if i&255 == 255 && c.stopped() {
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
		c.f(`<rect%s x="%s" y="%s" width="%s" height="%s"%s/>`+"\n",
			c.clip, num(math.Min(x0, x1)), num(math.Min(y0, y1)), num(math.Abs(x1-x0)), num(math.Abs(y1-y0)), attrs)
	}
}

func (c *canvas) area(l *axesLayout, t *plot.Area) {
	tx, ty := l.project(t.X, t.Y)
	bx, by := l.project(t.X, t.Bottom)
	tx, ty = c.outline(tx, ty)
	bx, by = c.outline(bx, by)
	sb := c.path(`<path class="area"` + c.clip + ` d="`)
	first := true
	add := func(x, y float64) {
		if first {
			sb.WriteByte('M')
			first = false
		} else {
			sb.WriteByte('L')
		}
		sb.WriteString(num(x) + " " + num(y))
	}
	for i := range tx {
		if i&1023 == 1023 && c.stopped() {
			return
		}
		add(tx[i], ty[i])
	}
	for i := len(bx) - 1; i >= 0; i-- {
		if i&1023 == 1023 && c.stopped() {
			return
		}
		add(bx[i], by[i])
	}
	if first {
		return
	}
	sb.WriteByte('Z')
	face, hasFace := c.faceColor(t.FaceColor)
	edge, hasEdge := c.edgeColor(t.EdgeColor)
	sb.end(fillStroke(face, hasFace, t.FaceAlpha, edge, hasEdge, t.LineWidth) + ` stroke-linejoin="round"`)
}

// outline drops the unusable (NaN) points of an outline and decimates it
// like a line when it has more points than the threshold.
func (c *canvas) outline(px, py []float64) ([]float64, []float64) {
	k := 0
	for i := range px {
		if !math.IsNaN(px[i]) {
			px[k], py[k] = px[i], py[i]
			k++
		}
	}
	px, py = px[:k], py[:k]
	if c.opts.DecimateThreshold >= 0 && k > c.opts.DecimateThreshold && k > 0 {
		return decimate(px, py)
	}
	return px, py
}

func (c *canvas) patch(l *axesLayout, t *plot.Patch) {
	px, py := l.project(t.X, t.Y)
	sb := c.path(`<path class="patch"` + c.clip + ` d="`)
	first := true
	for i := range px {
		if i&1023 == 1023 && c.stopped() {
			return
		}
		if math.IsNaN(px[i]) {
			continue
		}
		if first {
			sb.WriteByte('M')
			first = false
		} else {
			sb.WriteByte('L')
		}
		sb.WriteString(num(px[i]) + " " + num(py[i]))
	}
	if first {
		return
	}
	sb.WriteByte('Z')
	face, hasFace := c.faceColor(t.FaceColor)
	edge, hasEdge := c.edgeColor(t.EdgeColor)
	if t.LineStyle == plot.NoLine {
		hasEdge = false
	}
	attrs := fillStroke(face, hasFace, t.FaceAlpha, edge, hasEdge, t.LineWidth)
	if d := dashArray(t.LineStyle, t.LineWidth*ptPx); d != "" && hasEdge {
		attrs += ` stroke-dasharray="` + d + `"`
	}
	sb.end(attrs + ` stroke-linejoin="round"`)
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
	c.f(`<path class="line"%s d="M%s %sL%s %s" fill="none"%s/>`+"\n", c.clip, num(x0), num(y0), num(x1), num(y1),
		strokeAttrs(col, lineWidthPx(t.LineWidth), t.LineStyle))
	if t.Label != "" {
		if t.Vertical {
			c.text(x0+4, p.y+l.fs*1.1, t.Label, textOpt{size: l.fs, fill: col, class: "refline-label"})
		} else {
			c.text(p.right()-4, y0-4, t.Label, textOpt{size: l.fs, anchor: "end", fill: col, class: "refline-label"})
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
	for _, lv := range levels {
		if c.stopped() {
			return
		}
		var sb strings.Builder
		for _, s := range t.Segments(lv) {
			x0, y0, x1, y1 := l.px(s[0]), l.py(s[1]), l.px(s[2]), l.py(s[3])
			if math.IsNaN(x0) || math.IsNaN(y0) || math.IsNaN(x1) || math.IsNaN(y1) {
				continue
			}
			strokeLine(&sb, x0, y0, x1, y1)
		}
		if sb.Len() == 0 {
			continue
		}
		var col plot.Color
		if t.Color.Mode == plot.PaintSolid {
			col = c.series(t.Color.Color)
		} else if mc, ok := plot.MapColor(l.cmap, lv, lo, hi); ok {
			col = mc
		} else {
			col = c.th.fg
		}
		c.f(`<path class="level"%s data-level="%s" d="%s" fill="none"%s stroke-linecap="round"/>`+"\n",
			c.clip, strconv.FormatFloat(lv, 'g', 6, 64), sb.String(), strokeAttrs(col, w, t.LineStyle))
	}
}

func (c *canvas) textObject(l *axesLayout, i int, t *plot.Text) {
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
	c.openSeries(i, t)
	c.text(x, y, t.String, textOpt{size: size, anchor: anchor, bold: strings.EqualFold(t.FontWeight, "bold"),
		rotate: t.Rotation, fill: col, interp: t.Interpreter})
	c.closeSeries()
}

// swatch draws the legend sample of an object in the box starting at x,
// centred vertically on cy, w pixels wide.
func (c *canvas) swatch(l *axesLayout, o plot.Object, x, cy, w, fs float64) {
	line := func(lp *plot.LineProps) {
		col, hasCol := c.lineColor(lp)
		if lp.HasLine() && hasCol {
			c.f(`<path class="line" d="M%s %sL%s %s" fill="none"%s/>`+"\n", num(x), num(cy), num(x+w), num(cy),
				strokeAttrs(col, lineWidthPx(lp.LineWidth), lp.LineStyle))
		}
		if lp.HasMarker() {
			if attrs, ok := c.markerStyle(lp, col); ok {
				var sb strings.Builder
				r := math.Min(lp.MarkerSize*ptPx/2, fs*0.55)
				markerPath(&sb, lp.Marker, x+w/2, cy, r)
				c.f(`<path class="markers" d="%s"%s/>`+"\n", sb.String(), attrs)
			}
		}
	}
	rect := func(face, edge plot.Paint, alpha, lw float64) {
		fc, hasFace := c.faceColor(face)
		ec, hasEdge := c.edgeColor(edge)
		h := fs * 0.7
		c.f(`<rect x="%s" y="%s" width="%s" height="%s"%s/>`+"\n", num(x+2), num(cy-h/2), num(w-4), num(h),
			fillStroke(fc, hasFace, alpha, ec, hasEdge, lw))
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
