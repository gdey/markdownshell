package png

import (
	"math"

	"github.com/gdey/goctave/plot"
)

// markerStrokeOnly reports whether a marker consists of strokes only and so
// cannot be filled.
func markerStrokeOnly(m plot.Marker) bool {
	return m == "+" || m == "x" || m == "*"
}

func starPts(x, y, r float64, points int, inner float64) []pt {
	pts := make([]pt, 0, points*2)
	for i := 0; i < points*2; i++ {
		rad := r
		if i%2 == 1 {
			rad = r * inner
		}
		a := -math.Pi/2 + float64(i)*math.Pi/float64(points)
		pts = append(pts, pt{x + rad*math.Cos(a), y + rad*math.Sin(a)})
	}
	return pts
}

// markerShape describes marker m centred at (x, y) with "radius" r (half
// the marker size), with the same geometry as the SVG renderer: a circle
// (circleR > 0), a closed polygon, or a set of line segments.
func markerShape(m plot.Marker, x, y, r float64) (circleR float64, poly []pt, lines [][2]pt) {
	switch m {
	case "o":
		return r, nil, nil
	case ".":
		return r * 0.45, nil, nil
	case "s":
		h := r * 0.9
		return 0, []pt{{x - h, y - h}, {x + h, y - h}, {x + h, y + h}, {x - h, y + h}}, nil
	case "d":
		return 0, []pt{{x, y - r*1.15}, {x + r*0.85, y}, {x, y + r*1.15}, {x - r*0.85, y}}, nil
	case "^":
		return 0, []pt{{x, y - r*1.1}, {x + r, y + r*0.75}, {x - r, y + r*0.75}}, nil
	case "v":
		return 0, []pt{{x, y + r*1.1}, {x + r, y - r*0.75}, {x - r, y - r*0.75}}, nil
	case "<":
		return 0, []pt{{x - r*1.1, y}, {x + r*0.75, y - r}, {x + r*0.75, y + r}}, nil
	case ">":
		return 0, []pt{{x + r*1.1, y}, {x - r*0.75, y - r}, {x - r*0.75, y + r}}, nil
	case "p":
		return 0, starPts(x, y, r*1.25, 5, 0.42), nil
	case "h":
		return 0, starPts(x, y, r*1.25, 6, 0.55), nil
	case "+":
		return 0, nil, [][2]pt{{{x - r, y}, {x + r, y}}, {{x, y - r}, {x, y + r}}}
	case "x":
		d := r * 0.8
		return 0, nil, [][2]pt{{{x - d, y - d}, {x + d, y + d}}, {{x - d, y + d}, {x + d, y - d}}}
	case "*":
		dx, dy := r*0.866, r*0.5
		return 0, nil, [][2]pt{{{x, y - r}, {x, y + r}}, {{x - dx, y - dy}, {x + dx, y + dy}}, {{x - dx, y + dy}, {x + dx, y - dy}}}
	}
	return 0, nil, nil
}

// markerFill accumulates the interior of a marker.
func (p *painter) markerFill(m plot.Marker, x, y, r float64) {
	cr, poly, _ := markerShape(m, x, y, r)
	if cr > 0 {
		p.circle(x, y, cr)
	} else if poly != nil {
		p.poly(poly...)
	}
}

// markerStroke accumulates the outline of a marker stroked w wide.
func (p *painter) markerStroke(m plot.Marker, x, y, r, w float64) {
	cr, poly, lines := markerShape(m, x, y, r)
	switch {
	case cr > 0:
		p.ring(x, y, cr, w)
	case poly != nil:
		p.stroke(poly, w, true, joinMiter, false)
	default:
		for _, ln := range lines {
			p.stroke(ln[:], w, false, joinRound, false)
		}
	}
}

// markerStyle is the resolved paint of the markers of a series.
type markerStyle struct {
	face, edge       plot.Color
	hasFace, hasEdge bool
	w                float64 // stroke width in logical pixels
}
