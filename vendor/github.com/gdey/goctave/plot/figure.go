package plot

import (
	"fmt"
	"math"
)

// Default figure size in pixels, as in Octave.
const (
	DefaultWidth  = 560
	DefaultHeight = 420
)

// Figure is a window-sized canvas holding one or more Axes.
type Figure struct {
	// Number is the figure number (figure(n)).
	Number int
	// Name is the optional window title.
	Name string
	// Width and Height are in pixels.
	Width, Height float64
	// Color is the background (auto: theme default, white for light).
	Color Paint
	// Axes are drawn in order; Current is the current axes (gca) or nil.
	Axes    []*Axes
	Current *Axes
	// Colormap is the figure colormap; empty means the default (viridis).
	Colormap []Color
	// Hidden is the inverse of the "visible" property.
	Hidden bool
	// Tag is a free-form user label.
	Tag string
}

// NewFigureN returns an empty figure with the given number and the default
// size. Figures are normally created through a State.
func NewFigureN(n int) *Figure {
	return &Figure{Number: n, Width: DefaultWidth, Height: DefaultHeight}
}

// Gca returns the current axes, creating default axes if there are none.
func (f *Figure) Gca() *Axes {
	if f.Current == nil {
		if len(f.Axes) > 0 {
			f.Current = f.Axes[len(f.Axes)-1]
		} else {
			f.AddAxes(NewAxes())
		}
	}
	return f.Current
}

// AddAxes appends axes to the figure and makes them current.
func (f *Figure) AddAxes(a *Axes) *Axes {
	f.Axes = append(f.Axes, a)
	f.Current = a
	return a
}

// RemoveAxes deletes axes from the figure; it reports whether they were
// found.
func (f *Figure) RemoveAxes(a *Axes) bool {
	for i, x := range f.Axes {
		if x == a {
			f.Axes = append(f.Axes[:i], f.Axes[i+1:]...)
			if f.Current == a {
				f.Current = nil
				if len(f.Axes) > 0 {
					f.Current = f.Axes[len(f.Axes)-1]
				}
			}
			return true
		}
	}
	return false
}

// Clear removes all axes (clf).
func (f *Figure) Clear() {
	f.Axes, f.Current = nil, nil
}

// ColormapFor returns the colormap in effect for the axes: its own, the
// figure's, or the default.
func (f *Figure) ColormapFor(a *Axes) []Color {
	if a != nil && len(a.Colormap) > 0 {
		return a.Colormap
	}
	if len(f.Colormap) > 0 {
		return f.Colormap
	}
	return DefaultColormap()
}

// SubplotRect returns the rectangles of a subplot in a rows x cols grid.
// Indices count row by row from the top left, starting at 1; several
// indices select the bounding box of their cells. outer is the full grid
// cell (where the renderer fits labels and title) and inner the default
// plot box inside it, both in normalised figure units.
func SubplotRect(rows, cols int, index ...int) (outer, inner Rect, err error) {
	if rows < 1 || cols < 1 {
		return Rect{}, Rect{}, fmt.Errorf("plot: subplot: rows and cols must be positive, got %d and %d", rows, cols)
	}
	if len(index) == 0 {
		return Rect{}, Rect{}, fmt.Errorf("plot: subplot: index is missing")
	}
	r0, r1, c0, c1 := rows, -1, cols, -1
	for _, p := range index {
		if p < 1 || p > rows*cols {
			return Rect{}, Rect{}, fmt.Errorf("plot: subplot: index (%d) out of range [1, %d]", p, rows*cols)
		}
		r, c := (p-1)/cols, (p-1)%cols
		r0, r1 = min(r0, r), max(r1, r)
		c0, c1 = min(c0, c), max(c1, c)
	}
	cw, ch := 1/float64(cols), 1/float64(rows)
	outer = Rect{X: float64(c0) * cw, Y: 1 - float64(r1+1)*ch, W: float64(c1-c0+1) * cw, H: float64(r1-r0+1) * ch}
	d := DefaultAxesPosition
	inner = Rect{X: outer.X + d.X*outer.W, Y: outer.Y + d.Y*outer.H, W: d.W * outer.W, H: d.H * outer.H}
	return outer, inner, nil
}

func rectsEqual(a, b Rect) bool {
	const e = 1e-9
	return math.Abs(a.X-b.X) < e && math.Abs(a.Y-b.Y) < e && math.Abs(a.W-b.W) < e && math.Abs(a.H-b.H) < e
}

func rectsOverlap(a, b Rect) bool {
	const e = 1e-9
	return a.X < b.X+b.W-e && b.X < a.X+a.W-e && a.Y < b.Y+b.H-e && b.Y < a.Y+a.H-e
}

// Subplot makes the axes at the given grid position current, creating them
// if needed. As in Octave, existing axes that overlap the new position
// (without matching it exactly) are deleted.
func (f *Figure) Subplot(rows, cols int, index ...int) (*Axes, error) {
	outer, inner, err := SubplotRect(rows, cols, index...)
	if err != nil {
		return nil, err
	}
	var found *Axes
	kept := f.Axes[:0:0]
	for _, a := range f.Axes {
		switch {
		case found == nil && a.PositionMode == Auto && rectsEqual(a.OuterPosition, outer):
			found = a
			kept = append(kept, a)
		case a.PositionMode == Auto && rectsOverlap(a.OuterPosition, outer),
			a.PositionMode == Manual && rectsOverlap(a.Position, outer):
			// dropped
		default:
			kept = append(kept, a)
		}
	}
	f.Axes = kept
	if found == nil {
		found = NewAxes()
		found.Position, found.OuterPosition = inner, outer
		f.Axes = append(f.Axes, found)
	}
	found.Subplot = &SubplotInfo{Rows: rows, Cols: cols, Indices: append([]int(nil), index...)}
	f.Current = found
	return found, nil
}
