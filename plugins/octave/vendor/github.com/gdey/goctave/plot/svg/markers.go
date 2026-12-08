package svg

import (
	"math"

	"github.com/gdey/goctave/plot"
)

// markerStrokeOnly reports whether a marker consists of strokes only and so
// cannot be filled.
func markerStrokeOnly(m plot.Marker) bool {
	return m == "+" || m == "x" || m == "*"
}

func polygon(sb pathSink, pts ...float64) {
	for i := 0; i+1 < len(pts); i += 2 {
		if i == 0 {
			sb.WriteByte('M')
		} else {
			sb.WriteByte('L')
		}
		sb.WriteString(num(pts[i]))
		sb.WriteByte(' ')
		sb.WriteString(num(pts[i+1]))
	}
	sb.WriteByte('Z')
}

func strokeLine(sb pathSink, x0, y0, x1, y1 float64) {
	sb.WriteString("M" + num(x0) + " " + num(y0) + "L" + num(x1) + " " + num(y1))
}

func star(sb pathSink, x, y, r float64, points int, inner float64) {
	pts := make([]float64, 0, points*4)
	for i := 0; i < points*2; i++ {
		rad := r
		if i%2 == 1 {
			rad = r * inner
		}
		a := -math.Pi/2 + float64(i)*math.Pi/float64(points)
		pts = append(pts, x+rad*math.Cos(a), y+rad*math.Sin(a))
	}
	polygon(sb, pts...)
}

// markerPath appends the outline of marker m centred at (x, y) with
// "radius" r (half the marker size) to sb, as SVG path data.
func markerPath(sb pathSink, m plot.Marker, x, y, r float64) {
	switch m {
	case "o", ".":
		if m == "." {
			r *= 0.45
		}
		sb.WriteString("M" + num(x-r) + " " + num(y) +
			"a" + num(r) + " " + num(r) + " 0 1 0 " + num(2*r) + " 0" +
			"a" + num(r) + " " + num(r) + " 0 1 0 " + num(-2*r) + " 0Z")
	case "s":
		h := r * 0.9
		polygon(sb, x-h, y-h, x+h, y-h, x+h, y+h, x-h, y+h)
	case "d":
		polygon(sb, x, y-r*1.15, x+r*0.85, y, x, y+r*1.15, x-r*0.85, y)
	case "^":
		polygon(sb, x, y-r*1.1, x+r, y+r*0.75, x-r, y+r*0.75)
	case "v":
		polygon(sb, x, y+r*1.1, x+r, y-r*0.75, x-r, y-r*0.75)
	case "<":
		polygon(sb, x-r*1.1, y, x+r*0.75, y-r, x+r*0.75, y+r)
	case ">":
		polygon(sb, x+r*1.1, y, x-r*0.75, y-r, x-r*0.75, y+r)
	case "p":
		star(sb, x, y, r*1.25, 5, 0.42)
	case "h":
		star(sb, x, y, r*1.25, 6, 0.55)
	case "+":
		strokeLine(sb, x-r, y, x+r, y)
		strokeLine(sb, x, y-r, x, y+r)
	case "x":
		d := r * 0.8
		strokeLine(sb, x-d, y-d, x+d, y+d)
		strokeLine(sb, x-d, y+d, x+d, y-d)
	case "*":
		strokeLine(sb, x, y-r, x, y+r)
		dx, dy := r*0.866, r*0.5
		strokeLine(sb, x-dx, y-dy, x+dx, y+dy)
		strokeLine(sb, x-dx, y+dy, x+dx, y-dy)
	}
}
