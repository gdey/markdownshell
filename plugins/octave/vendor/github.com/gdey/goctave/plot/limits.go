package plot

import (
	"errors"
	"strconv"
)

// Limits bounds what scripts may put into the figures of a State. A zero
// field means unlimited. The limits are enforced by the functions of this
// file (CheckNewFigure, Add, CheckPoints), which the plotting built-ins
// call before they create figures or add data; the plain model methods
// (Figure, NewFigure, Axes.Add) do not check them.
type Limits struct {
	// MaxFigures is the largest number of figures that may be open.
	MaxFigures int
	// MaxPoints is the largest number of data points one figure may hold,
	// summed over all axes and series (see Points).
	MaxPoints int
}

// ErrLimit is matched (errors.Is) by every *LimitError.
var ErrLimit = errors.New("plot: limit exceeded")

// LimitError reports a violated limit of a State.
type LimitError struct {
	// What is "figures" or "points".
	What string
	// Limit is the value of the violated limit.
	Limit int
}

func (e *LimitError) Error() string {
	if e.What == "figures" {
		return "too many open figures (limit " + strconv.Itoa(e.Limit) + ")"
	}
	return "too many points for this figure (limit " + strconv.Itoa(e.Limit) + ")"
}

// Is reports whether target is ErrLimit.
func (e *LimitError) Is(target error) bool { return target == ErrLimit }

// SetLimits installs the limits checked by CheckNewFigure, Add and
// CheckPoints.
func (s *State) SetLimits(l Limits) { s.limits = l }

// Limits returns the installed limits.
func (s *State) Limits() Limits { return s.limits }

// CheckNewFigure reports whether making figure n current would open one
// figure too many: nil when figure n is already open or the limit allows
// another one, a *LimitError otherwise. n < 1 stands for a new figure.
func (s *State) CheckNewFigure(n int) error {
	if s.limits.MaxFigures <= 0 {
		return nil
	}
	if n >= 1 {
		if _, open := s.figs[n]; open {
			return nil
		}
	}
	if len(s.figs) >= s.limits.MaxFigures {
		return &LimitError{What: "figures", Limit: s.limits.MaxFigures}
	}
	return nil
}

func rowsLen(m [][]float64) int {
	n := 0
	for _, r := range m {
		n += len(r)
	}
	return n
}

// Points returns the number of data points of an object as counted
// against Limits.MaxPoints: the stored samples that the renderer turns
// into output (vertices, bars, markers, image cells, text characters in
// hundreds), and at least 1.
func Points(o Object) int {
	n := 0
	switch t := o.(type) {
	case *Line:
		n = len(t.X)
	case *Stairs:
		n = 2 * len(t.X)
	case *Stem:
		n = len(t.X)
	case *ErrorBar:
		n = 3 * len(t.X)
	case *Scatter:
		n = len(t.X)
	case *Bar:
		n = len(t.X)
	case *Area:
		n = 2 * len(t.X)
	case *Patch:
		n = len(t.X)
	case *Image:
		n = rowsLen(t.C)
		for _, r := range t.RGB {
			n += len(r)
		}
	case *Contour:
		levels := len(t.Levels)
		if levels == 0 {
			levels = t.NLevels
		}
		if levels < 1 {
			levels = 1
		}
		cells := rowsLen(t.Z)
		if cells > 0 && levels > (1<<40)/cells {
			return 1 << 40
		}
		n = cells * levels
	case *Text:
		n = len(t.String) / 100
	}
	if n < 1 {
		n = 1
	}
	return n
}

// Points returns the points of the axes: those of its objects plus its
// manual ticks and tick labels, and 1 for the axes themselves.
func (a *Axes) Points() int {
	if a == nil {
		return 0
	}
	if a.ptsValid && a.ptsObjs == len(a.Objects) {
		return a.pts + a.decorPoints()
	}
	n := 0
	for _, o := range a.Objects {
		if o != nil {
			n += Points(o)
		}
	}
	a.pts, a.ptsObjs, a.ptsValid = n, len(a.Objects), true
	return n + a.decorPoints()
}

func (a *Axes) decorPoints() int {
	n := 1
	for _, ax := range [...]*Axis{&a.XAxis, &a.YAxis} {
		n += len(ax.Ticks) + len(ax.TickLabels)
	}
	return n
}

// InvalidatePoints must be called after the data of an object already in
// the axes was replaced (Points caches the per-object sum).
func (a *Axes) InvalidatePoints() { a.ptsValid = false }

// Points returns the number of data points of the figure (the sum over
// its axes).
func (f *Figure) Points() int {
	n := 0
	for _, a := range f.Axes {
		n += a.Points()
	}
	return n
}

// Add appends objects to the axes a like a.Add, after checking that the
// figure owning a stays within Limits.MaxPoints. On a violation nothing is
// added and a *LimitError is returned.
func (s *State) Add(a *Axes, objs ...Object) error {
	if max := s.limits.MaxPoints; max > 0 {
		extra := 0
		for _, o := range objs {
			if o != nil {
				extra += Points(o)
			}
		}
		have := a.Points()
		if f := s.Owner(a); f != nil {
			have = f.Points()
		}
		if have+extra > max {
			return &LimitError{What: "points", Limit: max}
		}
	}
	before := len(a.Objects)
	valid := a.ptsValid && a.ptsObjs == before
	a.Add(objs...)
	if valid {
		for _, o := range a.Objects[before:] {
			a.pts += Points(o)
		}
		a.ptsObjs = len(a.Objects)
	}
	return nil
}

// CheckPoints reports whether figure f is within Limits.MaxPoints (nil) or
// not (a *LimitError). Use it after changing data in place.
func (s *State) CheckPoints(f *Figure) error {
	if max := s.limits.MaxPoints; max > 0 && f != nil && f.Points() > max {
		return &LimitError{What: "points", Limit: max}
	}
	return nil
}

// CheckData reports whether n more data points would fit in the current
// figure, without creating a figure: built-ins call it before they copy
// script data into new objects.
func (s *State) CheckData(n int) error {
	max := s.limits.MaxPoints
	if max <= 0 {
		return nil
	}
	have := 0
	if f := s.CurrentFigure(); f != nil {
		have = f.Points()
	}
	if n > max || have+n > max {
		return &LimitError{What: "points", Limit: max}
	}
	return nil
}
