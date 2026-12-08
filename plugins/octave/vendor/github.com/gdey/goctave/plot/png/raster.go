package png

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/vector"

	"github.com/gdey/goctave/plot"
)

// pt is a point in logical (unscaled) pixels.
type pt struct{ x, y float64 }

// painter rasterises anti-aliased shapes into an RGBA image. Shapes are
// given in logical pixels and multiplied by the device scale.
//
// A shape is drawn in three steps: begin selects the device rectangle that
// may be touched (which is also the clip), poly/stroke calls accumulate
// coverage, and fill composites the colour. All polygons accumulated by
// poly are given the same orientation, so overlapping pieces of one shape
// (the segments and joins of a stroke) form their union.
type painter struct {
	img *image.RGBA
	s   float64 // device pixels per logical pixel

	ras    vector.Rasterizer
	rect   image.Rectangle // device rectangle of the current shape
	active bool
	dirty  bool
	// clip bounds for polygons in device coordinates (rect plus a guard)
	cx0, cy0, cx1, cy1 float64

	ctx   context.Context
	err   error
	polls int

	buf, buf2 []pt
}

// guard is the distance in device pixels around the raster rectangle
// beyond which geometry is cut off before it reaches the rasteriser, whose
// cost and precision depend on the magnitude of the coordinates.
const guard = 16

// poll reports whether rendering must stop; it checks the context every
// few hundred calls.
func (p *painter) poll() bool {
	if p.err != nil {
		return true
	}
	p.polls++
	if p.polls&0xff == 0 && p.ctx != nil {
		if err := p.ctx.Err(); err != nil {
			p.err = err
			return true
		}
	}
	return false
}

// pollNow checks the context immediately.
func (p *painter) pollNow() bool {
	if p.err == nil && p.ctx != nil {
		p.err = p.ctx.Err()
	}
	return p.err != nil
}

// devRect converts a logical rectangle (grown by pad logical pixels) to
// the device rectangle covering it.
func (p *painter) devRect(x0, y0, x1, y1, pad float64) image.Rectangle {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	b := p.img.Bounds()
	f := func(v float64, hi int, up bool) int {
		v *= p.s
		if !(v > -4) { // also NaN
			return -4
		}
		if v > float64(hi)+4 {
			return hi + 4
		}
		if up {
			return int(math.Ceil(v))
		}
		return int(math.Floor(v))
	}
	return image.Rect(f(x0-pad, b.Max.X, false), f(y0-pad, b.Max.Y, false), f(x1+pad, b.Max.X, true), f(y1+pad, b.Max.Y, true))
}

// begin starts a shape confined to the device rectangle r. It reports
// whether anything can be visible.
func (p *painter) begin(r image.Rectangle) bool {
	p.active, p.dirty = false, false
	if p.err != nil {
		return false
	}
	r = r.Intersect(p.img.Bounds())
	if r.Empty() {
		return false
	}
	p.rect = r
	p.ras.Reset(r.Dx(), r.Dy())
	p.cx0, p.cy0 = float64(r.Min.X-guard), float64(r.Min.Y-guard)
	p.cx1, p.cy1 = float64(r.Max.X+guard), float64(r.Max.Y+guard)
	p.active = true
	return true
}

// beginAll starts a shape that may touch the whole image.
func (p *painter) beginAll() bool { return p.begin(p.img.Bounds()) }

func to8(v float64) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(v * 255))
}

// nrgba converts a colour, with its alpha multiplied by alpha.
func nrgba(c plot.Color, alpha float64) color.NRGBA {
	a := c.A * alpha
	if math.IsNaN(a) {
		a = 1
	}
	return color.NRGBA{R: to8(c.R), G: to8(c.G), B: to8(c.B), A: to8(a)}
}

// fill composites the accumulated shape in the given colour.
func (p *painter) fill(c plot.Color) { p.fillAlpha(c, 1) }

func (p *painter) fillAlpha(c plot.Color, alpha float64) {
	if !p.active {
		return
	}
	p.active = false
	if !p.dirty || p.err != nil {
		return
	}
	col := nrgba(c, alpha)
	if col.A == 0 {
		return
	}
	p.ras.DrawOp = draw.Over
	p.ras.Draw(p.img, p.rect, image.NewUniform(col), image.Point{})
}

// clipEdge cuts a polygon against one half plane (Sutherland-Hodgman).
func clipEdge(in, out []pt, inside func(pt) bool, cut func(a, b pt) pt) []pt {
	out = out[:0]
	n := len(in)
	if n == 0 {
		return out
	}
	prev := in[n-1]
	pin := inside(prev)
	for _, cur := range in {
		cin := inside(cur)
		if cin != pin {
			out = append(out, cut(prev, cur))
		}
		if cin {
			out = append(out, cur)
		}
		prev, pin = cur, cin
	}
	return out
}

// clipPoly cuts the device-space polygon in p.buf to the guard rectangle;
// the result is in p.buf.
func (p *painter) clipPoly() {
	need := false
	for _, q := range p.buf {
		if q.x < p.cx0 || q.x > p.cx1 || q.y < p.cy0 || q.y > p.cy1 {
			need = true
			break
		}
	}
	if !need {
		return
	}
	x0, y0, x1, y1 := p.cx0, p.cy0, p.cx1, p.cy1
	atX := func(x float64) func(a, b pt) pt {
		return func(a, b pt) pt { return pt{x, a.y + (b.y-a.y)*(x-a.x)/(b.x-a.x)} }
	}
	atY := func(y float64) func(a, b pt) pt {
		return func(a, b pt) pt { return pt{a.x + (b.x-a.x)*(y-a.y)/(b.y-a.y), y} }
	}
	p.buf2 = clipEdge(p.buf, p.buf2, func(q pt) bool { return q.x >= x0 }, atX(x0))
	p.buf = clipEdge(p.buf2, p.buf, func(q pt) bool { return q.x <= x1 }, atX(x1))
	p.buf2 = clipEdge(p.buf, p.buf2, func(q pt) bool { return q.y >= y0 }, atY(y0))
	p.buf = clipEdge(p.buf2, p.buf, func(q pt) bool { return q.y <= y1 }, atY(y1))
}

// poly accumulates a closed polygon given in logical pixels. Points with
// non-finite coordinates make the polygon invalid and it is skipped.
func (p *painter) poly(pts ...pt) { p.polySign(1, pts) }

// hole accumulates a polygon with the opposite orientation, which cuts it
// out of polygons that fully contain it.
func (p *painter) hole(pts ...pt) { p.polySign(-1, pts) }

func (p *painter) polySign(sign float64, pts []pt) {
	if !p.active || len(pts) < 3 {
		return
	}
	p.buf = p.buf[:0]
	for _, q := range pts {
		x, y := q.x*p.s, q.y*p.s
		if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
			return
		}
		p.buf = append(p.buf, pt{x, y})
	}
	p.clipPoly()
	b := p.buf
	if len(b) < 3 {
		return
	}
	area := 0.0
	prev := b[len(b)-1]
	for _, q := range b {
		area += prev.x*q.y - q.x*prev.y
		prev = q
	}
	if area == 0 {
		return
	}
	ox, oy := float64(p.rect.Min.X), float64(p.rect.Min.Y)
	if area*sign > 0 {
		p.ras.MoveTo(float32(b[0].x-ox), float32(b[0].y-oy))
		for _, q := range b[1:] {
			p.ras.LineTo(float32(q.x-ox), float32(q.y-oy))
		}
	} else {
		n := len(b)
		p.ras.MoveTo(float32(b[n-1].x-ox), float32(b[n-1].y-oy))
		for i := n - 2; i >= 0; i-- {
			p.ras.LineTo(float32(b[i].x-ox), float32(b[i].y-oy))
		}
	}
	p.ras.ClosePath()
	p.dirty = true
}

// circlePts returns a polygon approximating a circle.
func (p *painter) circlePts(dst []pt, cx, cy, r float64) []pt {
	n := int(math.Ceil(2 * math.Pi * r * p.s / 1.5))
	if n < 12 {
		n = 12
	}
	if n > 180 {
		n = 180
	}
	dst = dst[:0]
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		dst = append(dst, pt{cx + r*math.Cos(a), cy + r*math.Sin(a)})
	}
	return dst
}

func (p *painter) circle(cx, cy, r float64) {
	if !(r > 0) || !p.active {
		return
	}
	var tmp [180]pt
	p.poly(p.circlePts(tmp[:0], cx, cy, r)...)
}

// ring accumulates the outline of a circle of radius r stroked w wide.
func (p *painter) ring(cx, cy, r, w float64) {
	if !p.active || !(w > 0) {
		return
	}
	var tmp [180]pt
	p.poly(p.circlePts(tmp[:0], cx, cy, r+w/2)...)
	if r-w/2 > 0 {
		p.hole(p.circlePts(tmp[:0], cx, cy, r-w/2)...)
	}
}

type joinKind int

const (
	joinRound joinKind = iota
	joinMiter
)

// stroke accumulates the outline of a polyline of width w (logical
// pixels) with butt caps (round caps when roundCap is set). Consecutive
// duplicate points are ignored.
func (p *painter) stroke(pts []pt, w float64, closed bool, join joinKind, roundCap bool) {
	if !p.active || !(w > 0) || len(pts) == 0 {
		return
	}
	hw := w / 2
	n := len(pts)
	// find the first and following distinct points
	var prev, cur pt
	var d0, dFirst pt // unit directions of the previous and first segment
	have := false
	first := pts[0]
	cur = first
	seg := func(a, b pt) (pt, bool) {
		dx, dy := b.x-a.x, b.y-a.y
		l := math.Hypot(dx, dy)
		if !(l > 1e-9) || math.IsInf(l, 0) {
			return pt{}, false
		}
		return pt{dx / l, dy / l}, true
	}
	joinAt := func(v, a, b pt) {
		// a, b: unit directions into and out of vertex v
		cross := a.x*b.y - a.y*b.x
		dot := a.x*b.x + a.y*b.y
		if dot > 0 && math.Abs(cross)*hw*p.s < 0.04 {
			return
		}
		// outer side
		sgn := 1.0
		if cross > 0 {
			sgn = -1
		}
		na := pt{-a.y * sgn, a.x * sgn}
		nb := pt{-b.y * sgn, b.x * sgn}
		if join == joinRound {
			// a pie wedge on the outer side only: a full disc would
			// overlap the segments and thicken their anti-aliased edges
			a0 := math.Atan2(na.y, na.x)
			da := math.Atan2(nb.y, nb.x) - a0
			for da > math.Pi {
				da -= 2 * math.Pi
			}
			for da < -math.Pi {
				da += 2 * math.Pi
			}
			p.wedge(v, hw, a0, da)
			return
		}
		pa := pt{v.x + na.x*hw, v.y + na.y*hw}
		pb := pt{v.x + nb.x*hw, v.y + nb.y*hw}
		mx, my := na.x+nb.x, na.y+nb.y
		ml := math.Hypot(mx, my)
		if ml > 0.5 { // miter limit 4
			k := hw / (ml / 2) / ml
			p.poly(v, pa, pt{v.x + mx*k, v.y + my*k}, pb)
			return
		}
		p.poly(v, pa, pb)
	}
	total := n
	if closed {
		total = n + 1
	}
	for i := 1; i < total; i++ {
		if p.poll() {
			return
		}
		next := pts[i%n]
		d, ok := seg(cur, next)
		if !ok {
			continue
		}
		nx, ny := -d.y*hw, d.x*hw
		p.poly(pt{cur.x + nx, cur.y + ny}, pt{next.x + nx, next.y + ny}, pt{next.x - nx, next.y - ny}, pt{cur.x - nx, cur.y - ny})
		if have {
			joinAt(cur, d0, d)
		} else {
			dFirst, have = d, true
			first = cur
		}
		prev, cur, d0 = cur, next, d
	}
	_ = prev
	if !have {
		if roundCap {
			p.circle(first.x, first.y, hw)
		}
		return
	}
	if closed {
		joinAt(first, d0, dFirst)
	} else if roundCap {
		// half discs that touch the end segments without overlapping them
		p.wedge(first, hw, math.Atan2(dFirst.y, dFirst.x)+math.Pi/2, math.Pi)
		p.wedge(cur, hw, math.Atan2(d0.y, d0.x)-math.Pi/2, math.Pi)
	}
}

// wedge accumulates the circular sector of radius r around v that starts
// at angle a0 and spans da radians.
func (p *painter) wedge(v pt, r, a0, da float64) {
	n := int(math.Ceil(math.Abs(da)*r*p.s/1.5)) + 1
	if n > 90 {
		n = 90
	}
	var tmp [92]pt
	pts := append(tmp[:0], v)
	for i := 0; i <= n; i++ {
		a := a0 + da*float64(i)/float64(n)
		pts = append(pts, pt{v.x + r*math.Cos(a), v.y + r*math.Sin(a)})
	}
	p.poly(pts...)
}

// dashes returns the dash pattern (on, off, on, off...) of a line style
// for a stroke of width w, matching the SVG renderer.
func dashes(ls plot.LineStyle, w float64) []float64 {
	u := math.Max(w, 1)
	switch ls {
	case plot.DashedLine:
		return []float64{6 * u, 3.5 * u}
	case plot.DottedLine:
		return []float64{1.2 * u, 2.6 * u}
	case plot.DashDotLine:
		return []float64{6 * u, 2.6 * u, 1.2 * u, 2.6 * u}
	}
	return nil
}

// strokeStyled strokes an open polyline with a line style.
func (p *painter) strokeStyled(pts []pt, w float64, ls plot.LineStyle, roundCap bool) {
	pat := dashes(ls, w)
	if pat == nil {
		p.stroke(pts, w, false, joinRound, roundCap)
		return
	}
	p.strokeDashed(pts, w, pat)
}

// strokeDashed strokes an open polyline with a dash pattern; the pattern
// starts anew at the first point.
func (p *painter) strokeDashed(pts []pt, w float64, pat []float64) {
	if !p.active || len(pts) < 2 {
		return
	}
	for _, d := range pat {
		if !(d > 0) {
			p.stroke(pts, w, false, joinRound, false)
			return
		}
	}
	// Segments far outside the visible area are skipped analytically so a
	// line reaching to 1e7 pixels does not produce millions of dashes.
	period := 0.0
	for _, d := range pat {
		period += d
	}
	vis := func(a, b pt) bool {
		pad := w + 2
		x0, x1 := math.Min(a.x, b.x)*p.s, math.Max(a.x, b.x)*p.s
		y0, y1 := math.Min(a.y, b.y)*p.s, math.Max(a.y, b.y)*p.s
		return x1 >= p.cx0-pad && x0 <= p.cx1+pad && y1 >= p.cy0-pad && y0 <= p.cy1+pad
	}
	idx, remain, on := 0, pat[0], true
	var dash []pt
	flush := func() {
		if len(dash) >= 2 {
			p.stroke(dash, w, false, joinRound, false)
		}
		dash = dash[:0]
	}
	advance := func(l float64) { // skip length l of the pattern without drawing
		l = math.Mod(l, period)
		for l > 0 {
			if l < remain {
				remain -= l
				return
			}
			l -= remain
			idx = (idx + 1) % len(pat)
			remain = pat[idx]
			on = idx%2 == 0
		}
	}
	for i := 1; i < len(pts); i++ {
		if p.poll() {
			return
		}
		a, b := pts[i-1], pts[i]
		l := math.Hypot(b.x-a.x, b.y-a.y)
		if !(l > 0) || math.IsInf(l, 0) {
			continue
		}
		if !vis(a, b) {
			flush()
			advance(l)
			continue
		}
		// clip the walk to the part of the segment near the visible area
		t0, t1 := p.segmentRange(a, b, w+2)
		if t0 > 0 {
			flush()
			advance(l * t0)
		}
		pos := l * t0
		end := l * t1
		at := func(s float64) pt { return pt{a.x + (b.x-a.x)*s/l, a.y + (b.y-a.y)*s/l} }
		if on && len(dash) == 0 {
			dash = append(dash, at(pos))
		}
		for pos < end {
			if p.poll() {
				return
			}
			step := math.Min(remain, end-pos)
			pos += step
			remain -= step
			if on {
				dash = append(dash, at(pos))
			}
			if remain <= 1e-12 {
				if on {
					flush()
				}
				idx = (idx + 1) % len(pat)
				remain = pat[idx]
				on = idx%2 == 0
				if on {
					dash = append(dash[:0], at(pos))
				}
			}
		}
		if t1 < 1 {
			flush()
			advance(l * (1 - t1))
			if on {
				dash = append(dash[:0], b)
			}
		}
	}
	if on {
		flush()
	}
}

// segmentRange returns the parameter range [t0, t1] of segment a-b that
// lies within pad logical pixels of the clip rectangle (Liang-Barsky).
func (p *painter) segmentRange(a, b pt, pad float64) (float64, float64) {
	x0, y0 := p.cx0/p.s-pad, p.cy0/p.s-pad
	x1, y1 := p.cx1/p.s+pad, p.cy1/p.s+pad
	t0, t1 := 0.0, 1.0
	dx, dy := b.x-a.x, b.y-a.y
	clip := func(pp, q float64) bool {
		if pp == 0 {
			return q >= 0
		}
		r := q / pp
		if pp < 0 {
			if r > t1 {
				return false
			}
			if r > t0 {
				t0 = r
			}
		} else {
			if r < t0 {
				return false
			}
			if r < t1 {
				t1 = r
			}
		}
		return true
	}
	if clip(-dx, a.x-x0) && clip(dx, x1-a.x) && clip(-dy, a.y-y0) && clip(dy, y1-a.y) {
		return t0, t1
	}
	return 0, 0
}

// snap returns the device pixel span [a, b) of a crisp line of logical
// width w centred on logical coordinate v.
func (p *painter) snap(v, w float64) (int, int) {
	dw := int(math.Round(w * p.s))
	if dw < 1 {
		dw = 1
	}
	c := v * p.s
	if !(c > -1e6) {
		c = -1e6
	} else if c > 1e6 {
		c = 1e6
	}
	a := int(math.Round(c - float64(dw)/2))
	return a, a + dw
}

// edge returns the device coordinate of a logical coordinate rounded to
// the pixel grid.
func (p *painter) edge(v float64) int {
	c := v * p.s
	if !(c > -1e6) {
		return -1000000
	} else if c > 1e6 {
		return 1000000
	}
	return int(math.Round(c))
}

// fillDev fills a device rectangle (clipped to clip) with a colour.
func (p *painter) fillDev(r, clip image.Rectangle, c plot.Color, alpha float64) {
	r = r.Intersect(clip).Intersect(p.img.Bounds())
	if r.Empty() || p.err != nil {
		return
	}
	col := nrgba(c, alpha)
	if col.A == 0 {
		return
	}
	draw.Draw(p.img, r, image.NewUniform(col), image.Point{}, draw.Over)
}

// hline draws a crisp horizontal line of logical width w.
func (p *painter) hline(x0, x1, y, w float64, c plot.Color, clip image.Rectangle) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	a, b := p.snap(y, w)
	p.fillDev(image.Rect(p.edge(x0), a, p.edge(x1), b), clip, c, 1)
}

// vline draws a crisp vertical line of logical width w.
func (p *painter) vline(x, y0, y1, w float64, c plot.Color, clip image.Rectangle) {
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	a, b := p.snap(x, w)
	p.fillDev(image.Rect(a, p.edge(y0), b, p.edge(y1)), clip, c, 1)
}

// boxLines draws the crisp outline of a rectangle; the corners are closed.
func (p *painter) boxLines(x0, y0, x1, y1, w float64, c plot.Color, sides [4]bool) {
	all := p.img.Bounds()
	xa, xb := p.snap(x0, w)
	xc, xd := p.snap(x1, w)
	ya, yb := p.snap(y0, w)
	yc, yd := p.snap(y1, w)
	if sides[0] { // top
		p.fillDev(image.Rect(xa, ya, xd, yb), all, c, 1)
	}
	if sides[1] { // right
		p.fillDev(image.Rect(xc, ya, xd, yd), all, c, 1)
	}
	if sides[2] { // bottom
		p.fillDev(image.Rect(xa, yc, xd, yd), all, c, 1)
	}
	if sides[3] { // left
		p.fillDev(image.Rect(xa, ya, xb, yd), all, c, 1)
	}
}
