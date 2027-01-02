package plot

import "sort"

// HoldMode is the argument of State.Hold.
type HoldMode int

// Hold modes.
const (
	HoldOff HoldMode = iota
	HoldOn
	HoldToggle
)

// State is the figure manager an interpreter owns: the set of open figures,
// the current figure and axes, object handles and change tracking.
//
// Change tracking is access based: every State method that hands out a
// figure, axes or object for modification (Gcf, Gca, Figure, NewFigure,
// Subplot, Hold, Clf, Lookup, ...) marks the figure dirty. Code that keeps
// a pointer and modifies it later must call MarkDirty itself. A State is
// not safe for concurrent use.
type State struct {
	figs    map[int]*Figure
	current int
	dirty   map[int]bool
	closed  []int

	handles map[float64]any
	byObj   map[any]float64
	nextH   float64

	limits Limits
}

// NewState returns a manager without figures.
func NewState() *State {
	return &State{
		figs: map[int]*Figure{}, dirty: map[int]bool{},
		handles: map[float64]any{}, byObj: map[any]float64{}, nextH: -1,
	}
}

// HasFigures reports whether any figure is open. Unlike Gcf it never
// creates one.
func (s *State) HasFigures() bool { return len(s.figs) > 0 }

// CurrentFigure returns the current figure or nil, without creating one
// and without marking it dirty.
func (s *State) CurrentFigure() *Figure { return s.figs[s.current] }

// Figures returns the open figures ordered by number, without marking them
// dirty.
func (s *State) Figures() []*Figure {
	out := make([]*Figure, 0, len(s.figs))
	for _, f := range s.figs {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out
}

// FigureIfOpen returns the open figure with the given number, without creating
// it and without marking it dirty.
func (s *State) FigureIfOpen(n int) (*Figure, bool) {
	f, ok := s.figs[n]
	return f, ok
}

// Gcf returns the current figure, creating figure 1 if none is open.
func (s *State) Gcf() *Figure {
	if f := s.figs[s.current]; f != nil {
		s.dirty[f.Number] = true
		return f
	}
	return s.NewFigure()
}

// Gca returns the current axes of the current figure, creating both on
// demand.
func (s *State) Gca() *Axes { return s.Gcf().Gca() }

// Figure makes figure n current, creating it if it does not exist
// (figure(n)). n < 1 behaves like NewFigure.
func (s *State) Figure(n int) *Figure {
	if n < 1 {
		return s.NewFigure()
	}
	f := s.figs[n]
	if f == nil {
		f = NewFigureN(n)
		s.figs[n] = f
	}
	s.current = n
	s.dirty[n] = true
	return f
}

// NewFigure creates a figure with the lowest unused number and makes it
// current (figure without arguments).
func (s *State) NewFigure() *Figure {
	n := 1
	for s.figs[n] != nil {
		n++
	}
	return s.Figure(n)
}

// Close closes figure n; it reports whether the figure existed. If it was
// the current figure, the open figure with the highest number becomes
// current.
func (s *State) Close(n int) bool {
	f := s.figs[n]
	if f == nil {
		return false
	}
	s.dropHandles(f)
	delete(s.figs, n)
	delete(s.dirty, n)
	s.closed = append(s.closed, n)
	if s.current == n {
		s.current = 0
		for k := range s.figs {
			if k > s.current {
				s.current = k
			}
		}
	}
	return true
}

// CloseCurrent closes the current figure, if any (close without
// arguments).
func (s *State) CloseCurrent() bool {
	if s.figs[s.current] == nil {
		return false
	}
	return s.Close(s.current)
}

// CloseAll closes every figure (close all).
func (s *State) CloseAll() {
	for _, f := range s.Figures() {
		s.Close(f.Number)
	}
}

// Clf clears the current figure, creating it if needed.
func (s *State) Clf() *Figure {
	f := s.Gcf()
	s.dropHandles(f)
	f.Clear()
	return f
}

// Subplot selects or creates a subplot of the current figure; see
// Figure.Subplot.
func (s *State) Subplot(rows, cols int, index ...int) (*Axes, error) {
	f := s.Gcf()
	before := append([]*Axes(nil), f.Axes...)
	a, err := f.Subplot(rows, cols, index...)
	if err != nil {
		return nil, err
	}
	for _, old := range before {
		if !containsAxes(f.Axes, old) {
			s.dropAxesHandles(old)
		}
	}
	return a, nil
}

func containsAxes(list []*Axes, a *Axes) bool {
	for _, x := range list {
		if x == a {
			return true
		}
	}
	return false
}

// Hold sets or toggles the hold state of the current axes and returns the
// new state.
func (s *State) Hold(mode HoldMode) bool {
	a := s.Gca()
	switch mode {
	case HoldOn:
		a.Hold = true
	case HoldOff:
		a.Hold = false
	default:
		a.Hold = !a.Hold
	}
	return a.Hold
}

// IsHold reports the hold state of the current axes without creating a
// figure (ishold).
func (s *State) IsHold() bool {
	f := s.figs[s.current]
	return f != nil && f.Current != nil && f.Current.Hold
}

// Dirty returns the figures that were created or handed out for
// modification since the last MarkClean, ordered by number.
func (s *State) Dirty() []*Figure {
	var out []*Figure
	for _, f := range s.Figures() {
		if s.dirty[f.Number] {
			out = append(out, f)
		}
	}
	return out
}

// Closed returns the numbers of the figures closed since the last
// MarkClean, in closing order.
func (s *State) Closed() []int { return append([]int(nil), s.closed...) }

// MarkDirty flags a figure as changed.
func (s *State) MarkDirty(f *Figure) {
	if f != nil && s.figs[f.Number] == f {
		s.dirty[f.Number] = true
	}
}

// MarkClean clears the dirty flag of the given figures, or of all figures
// (and the list of closed figures) when called without arguments.
func (s *State) MarkClean(figs ...*Figure) {
	if len(figs) == 0 {
		s.dirty = map[int]bool{}
		s.closed = nil
		return
	}
	for _, f := range figs {
		if f != nil {
			delete(s.dirty, f.Number)
		}
	}
}

// handleFraction is the fractional part of every non-figure handle. It is
// a multiple of 1/1024, so handle values are exact in float64 and survive
// a round trip through the interpreter.
const handleFraction = 375.0 / 1024

// Handle returns the numeric graphics handle of a figure, axes or object,
// allocating one on first use. A figure's handle is its number; other
// handles are negative non-integer values (-1.37..., -2.37..., ...), as in
// Octave, so that they cannot be confused with data: plot(-1, 5) plots a
// point and never addresses an axes.
func (s *State) Handle(obj any) float64 {
	if f, ok := obj.(*Figure); ok {
		return float64(f.Number)
	}
	if obj == nil {
		return 0
	}
	if h, ok := s.byObj[obj]; ok {
		return h
	}
	h := s.nextH - handleFraction
	s.nextH--
	s.handles[h] = obj
	s.byObj[obj] = h
	return h
}

// Lookup resolves a handle to its *Figure, *Axes or Object and marks the
// owning figure dirty, since handles are looked up to modify things.
func (s *State) Lookup(h float64) (any, bool) {
	if h >= 1 && h == float64(int(h)) {
		if f := s.figs[int(h)]; f != nil {
			s.dirty[f.Number] = true
			return f, true
		}
		return nil, false
	}
	obj, ok := s.handles[h]
	if !ok {
		return nil, false
	}
	if f := s.Owner(obj); f != nil {
		s.dirty[f.Number] = true
	}
	return obj, true
}

// Owner returns the open figure that contains the given axes or object, or
// nil.
func (s *State) Owner(obj any) *Figure {
	if f, ok := obj.(*Figure); ok {
		if s.figs[f.Number] == f {
			return f
		}
		return nil
	}
	for _, f := range s.figs {
		for _, a := range f.Axes {
			if any(a) == obj || any(&a.Legend) == obj {
				return f
			}
			for _, o := range a.Objects {
				if any(o) == obj {
					return f
				}
			}
		}
	}
	return nil
}

func (s *State) dropHandle(obj any) {
	if h, ok := s.byObj[obj]; ok {
		delete(s.byObj, obj)
		delete(s.handles, h)
	}
}

func (s *State) dropAxesHandles(a *Axes) {
	s.dropHandle(a)
	s.dropHandle(&a.Legend)
	for _, o := range a.Objects {
		s.dropHandle(o)
	}
}

func (s *State) dropHandles(f *Figure) {
	for _, a := range f.Axes {
		s.dropAxesHandles(a)
	}
}
