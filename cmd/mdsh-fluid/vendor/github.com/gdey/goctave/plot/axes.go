package plot

import (
	"math"
	"strconv"
)

// Rect is a rectangle [left bottom width height]. For axes positions the
// units are fractions of the figure with the origin at the bottom left, as
// in Octave.
type Rect struct {
	X, Y, W, H float64
}

// DefaultAxesPosition is Octave's default axes position.
var DefaultAxesPosition = Rect{0.13, 0.11, 0.775, 0.815}

// Mode tells whether a property is chosen automatically or set by the user.
type Mode int

// Modes.
const (
	Auto Mode = iota
	Manual
)

func (m Mode) String() string {
	if m == Manual {
		return "manual"
	}
	return "auto"
}

// Scale is an axis scale.
type Scale int

// Scales.
const (
	Linear Scale = iota
	Log
)

func (s Scale) String() string {
	if s == Log {
		return "log"
	}
	return "linear"
}

// Label is a piece of axes text: title or axis label.
type Label struct {
	Text string
	// FontSize is in points; 0 derives it from the axes font size.
	FontSize float64
	// FontWeight is "normal" or "bold"; "" picks the default (titles are
	// bold).
	FontWeight string
	// Color is the text colour (auto: the theme's text colour).
	Color Paint
	// Interpreter is "tex" (default when empty) or "none".
	Interpreter string
}

// Axis is the state of one coordinate direction of an Axes.
type Axis struct {
	Label Label
	// Lim holds the manual limits when LimMode is Manual. An infinite
	// entry leaves that end automatic (xlim([0 Inf])).
	Lim     [2]float64
	LimMode Mode
	Scale   Scale
	// Reversed makes values grow towards the left / bottom ("ij" axes).
	Reversed bool
	// Ticks are the manual tick positions when TickMode is Manual.
	Ticks    []float64
	TickMode Mode
	// TickLabels are the manual labels when TickLabelMode is Manual; they
	// are reused cyclically if there are fewer labels than ticks.
	TickLabels    []string
	TickLabelMode Mode
	// Grid and MinorGrid switch the grid lines of this direction;
	// MinorTicks shows minor tick marks.
	Grid, MinorGrid, MinorTicks bool
}

// SetLim sets manual limits. Use ±Inf to leave one end automatic.
func (ax *Axis) SetLim(lo, hi float64) {
	ax.Lim, ax.LimMode = [2]float64{lo, hi}, Manual
}

// SetTicks sets manual tick positions (sorted ascending by the caller).
func (ax *Axis) SetTicks(t []float64) { ax.Ticks, ax.TickMode = clone(t), Manual }

// SetTickLabels sets manual tick labels.
func (ax *Axis) SetTickLabels(l []string) {
	ax.TickLabels, ax.TickLabelMode = append([]string(nil), l...), Manual
}

// Legend describes the legend of an Axes.
type Legend struct {
	// Visible switches the legend on.
	Visible bool
	// Entries are explicit labels, matched in order with the objects that
	// can appear in a legend. When empty the DisplayName of each object is
	// used.
	Entries []string
	// Location is one of north, south, east, west, northeast (default),
	// northwest, southeast, southwest, best, or any of the first eight
	// with the suffix "outside".
	Location string
	// Box draws the frame around the legend.
	Box bool
	// FontSize is in points; 0 uses the axes font size.
	FontSize float64
}

// LegendLocations lists the valid legend locations.
func LegendLocations() []string {
	base := []string{"north", "south", "east", "west", "northeast", "northwest", "southeast", "southwest"}
	out := append([]string{}, base...)
	out = append(out, "best")
	for _, b := range base {
		out = append(out, b+"outside")
	}
	return out
}

// LegendItem pairs a legend label with the object whose sample is drawn.
type LegendItem struct {
	Label  string
	Object Object
}

// Colorbar describes the colour scale drawn next to an Axes.
type Colorbar struct {
	Visible bool
	// Location is "eastoutside" (default) or "southoutside".
	Location string
	// Label is an optional text along the bar.
	Label string
}

// SubplotInfo records the subplot grid an Axes was created in.
type SubplotInfo struct {
	Rows, Cols int
	Indices    []int
}

// Axes is a 2-D coordinate system with the objects drawn in it. The ZAxis
// field is reserved for 3-D plots, which are not implemented.
type Axes struct {
	// Position is the plot box in normalised figure units. It is used as
	// is when PositionMode is Manual; otherwise the renderer fits the plot
	// box and its decorations (labels, title, colorbar) into
	// OuterPosition.
	Position      Rect
	OuterPosition Rect
	PositionMode  Mode
	// Subplot is non-nil for axes created by Figure.Subplot.
	Subplot *SubplotInfo

	Title               Label
	XAxis, YAxis, ZAxis Axis

	// Box draws the full frame; when false only the left and bottom axis
	// lines are drawn.
	Box bool
	// Hold keeps existing objects when a new plot is drawn.
	Hold bool
	// Equal forces equal data units on both axes (axis equal); Square
	// makes the plot box square; Tight sets the limits to the data range.
	Equal, Square, Tight bool
	// Hidden hides the axes decoration (axis off); objects are still
	// drawn.
	Hidden bool
	// Color is the background of the plot box (auto: theme default).
	Color Paint
	// FontSize is the base font size in points (default 10).
	FontSize float64
	// Tag is a free-form user label.
	Tag string

	Legend   Legend
	Colorbar Colorbar
	// Colormap overrides the figure colormap when non-empty.
	Colormap []Color
	// CLim are the manual colour limits when CLimMode is Manual.
	CLim     [2]float64
	CLimMode Mode

	// ColorOrder is the list of colours cycled through by new series and
	// ColorIndex the position of the next one.
	ColorOrder []Color
	ColorIndex int

	// Objects are drawn in order.
	Objects []Object

	// Cached sum of Points over Objects (see Axes.Points): valid while
	// ptsValid and len(Objects) == ptsObjs.
	pts, ptsObjs int
	ptsValid     bool
}

// NewAxes returns an axes with Octave's defaults filling the whole figure.
func NewAxes() *Axes {
	a := &Axes{Position: DefaultAxesPosition, OuterPosition: Rect{0, 0, 1, 1}}
	a.resetProps()
	return a
}

func (a *Axes) resetProps() {
	a.Title = Label{}
	a.XAxis, a.YAxis, a.ZAxis = Axis{}, Axis{}, Axis{}
	a.Box = true
	a.Equal, a.Square, a.Tight, a.Hidden = false, false, false, false
	a.Color = Paint{}
	a.FontSize = 10
	a.Legend = Legend{Location: "northeast", Box: true}
	a.Colorbar = Colorbar{Location: "eastoutside"}
	a.CLim, a.CLimMode = [2]float64{0, 1}, Auto
	a.ColorOrder = DefaultColorOrder()
	a.ColorIndex = 0
	a.Objects = nil
}

// Clear removes all objects and resets every property except the position
// (cla reset). The hold state is switched off.
func (a *Axes) Clear() {
	a.resetProps()
	a.Hold = false
	a.Colormap = nil
}

// NewPlot prepares the axes for a high-level plot command: unless hold is
// on, the objects are removed, the axes properties are reset and the colour
// cycle restarts. Built-ins call it once per plot call, before adding
// series.
func (a *Axes) NewPlot() {
	if a.Hold {
		return
	}
	a.resetProps()
}

// NextColor returns the next colour of the colour order and advances the
// cycle.
func (a *Axes) NextColor() Color {
	if len(a.ColorOrder) == 0 {
		a.ColorOrder = DefaultColorOrder()
	}
	c := a.ColorOrder[a.ColorIndex%len(a.ColorOrder)]
	a.ColorIndex++
	return c
}

type autoColorer interface{ setAutoColor(c Color) }

// Add appends objects to the axes. A series whose main colour is still auto
// (lines, scatter, bars, areas, ...) receives the next colour of the colour
// order. Every series advances the cycle, whether or not its colour was set
// explicitly.
func (a *Axes) Add(objs ...Object) {
	for _, o := range objs {
		if o == nil {
			continue
		}
		if ac, ok := o.(autoColorer); ok {
			switch t := o.(type) {
			case *RefLine:
				// reference lines keep the neutral default colour
			case *Patch:
				if t.FaceColor.IsAuto() {
					ac.setAutoColor(a.NextColor())
				}
			default:
				// The cycle advances even when the colour was given
				// explicitly, as in MATLAB.
				ac.setAutoColor(a.NextColor())
			}
		}
		a.Objects = append(a.Objects, o)
	}
}

// Remove deletes an object from the axes; it reports whether it was found.
func (a *Axes) Remove(o Object) bool {
	for i, x := range a.Objects {
		if x == o {
			a.Objects = append(a.Objects[:i], a.Objects[i+1:]...)
			return true
		}
	}
	return false
}

// SetGrid switches the major grid of both directions; minor selects the
// minor grid as well (grid on / grid off / grid minor).
func (a *Axes) SetGrid(on, minor bool) {
	a.XAxis.Grid, a.YAxis.Grid = on, on
	a.XAxis.MinorGrid, a.YAxis.MinorGrid = minor, minor
}

// SetAxisMode applies one option of the Octave axis command: "equal",
// "square", "tight", "normal", "auto", "ij", "xy", "on", "off", "image",
// "manual". It reports whether the option was recognised.
func (a *Axes) SetAxisMode(mode string) bool {
	switch lower(mode) {
	case "equal":
		a.Equal = true
	case "square":
		a.Square = true
	case "tight":
		a.Tight = true
		a.XAxis.LimMode, a.YAxis.LimMode = Auto, Auto
	case "image":
		a.Equal, a.Tight = true, true
		a.XAxis.LimMode, a.YAxis.LimMode = Auto, Auto
	case "normal":
		a.Equal, a.Square = false, false
	case "auto":
		a.Tight = false
		a.XAxis.LimMode, a.YAxis.LimMode = Auto, Auto
	case "manual":
		xl, yl := a.Limits()
		a.XAxis.SetLim(xl[0], xl[1])
		a.YAxis.SetLim(yl[0], yl[1])
	case "ij":
		a.YAxis.Reversed = true
	case "xy":
		a.YAxis.Reversed = false
	case "on":
		a.Hidden = false
	case "off":
		a.Hidden = true
	default:
		return false
	}
	return true
}

// DataBounds returns the extent of all visible objects.
func (a *Axes) DataBounds() Bounds {
	var b Bounds
	xlog, ylog := a.XAxis.Scale == Log, a.YAxis.Scale == Log
	for _, o := range a.Objects {
		if o == nil || o.Meta().Hidden {
			continue
		}
		b.Merge(o.Bounds(xlog, ylog))
	}
	return b
}

func resolveLim(ax *Axis, lo, hi float64, ok, tight bool) [2]float64 {
	log := ax.Scale == Log
	var alo, ahi float64
	switch {
	case !ok && log:
		alo, ahi = 1, 10
	case !ok:
		alo, ahi = 0, 1
	case log && tight:
		alo, ahi = lo, hi
		if alo == ahi {
			alo, ahi = logLimits(lo, hi)
		}
	case log:
		alo, ahi = logLimits(lo, hi)
	case tight:
		alo, ahi = widen(lo, hi)
	default:
		alo, ahi, _ = NiceLimits(lo, hi, 0)
	}
	if ax.LimMode == Manual {
		mlo, mhi := ax.Lim[0], ax.Lim[1]
		valid := func(v float64) bool {
			return !math.IsNaN(v) && !math.IsInf(v, 0) && !(log && v <= 0)
		}
		// An infinite end follows the data exactly.
		tlo, thi := alo, ahi
		if ok {
			tlo, thi = lo, hi
		}
		if valid(mlo) {
			tlo = mlo
		}
		if valid(mhi) {
			thi = mhi
		}
		if thi > tlo {
			return [2]float64{tlo, thi}
		}
		if valid(mlo) && valid(mhi) && mlo == mhi {
			l, h := widen(mlo, mhi)
			return [2]float64{l, h}
		}
	}
	return [2]float64{alo, ahi}
}

// Limits returns the resolved x and y limits: the manual limits where set,
// otherwise automatic limits derived from the data (rounded outwards to
// tick boundaries, or exact with Tight). The result does not depend on the
// rendered size.
func (a *Axes) Limits() (xlim, ylim [2]float64) {
	b := a.DataBounds()
	xlim = resolveLim(&a.XAxis, b.XMin, b.XMax, b.XOK, a.Tight)
	ylim = resolveLim(&a.YAxis, b.YMin, b.YMax, b.YOK, a.Tight)
	return xlim, ylim
}

// CLimits returns the resolved colour limits: manual if set, otherwise the
// range of the colour data of the scaled images, contours and scatter
// series in the axes ([0 1] if there is none).
func (a *Axes) CLimits() [2]float64 {
	if a.CLimMode == Manual && a.CLim[1] > a.CLim[0] {
		return a.CLim
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	add := func(l, h float64, ok bool) {
		if ok {
			lo, hi = math.Min(lo, l), math.Max(hi, h)
		}
	}
	for _, o := range a.Objects {
		switch t := o.(type) {
		case *Image:
			if t.Scaled && t.RGB == nil {
				add(t.Range())
			}
		case *Contour:
			add(t.Range())
		case *Scatter:
			for _, v := range t.CData {
				if !math.IsNaN(v) && !math.IsInf(v, 0) {
					add(v, v, true)
				}
			}
		}
	}
	if lo > hi {
		return [2]float64{0, 1}
	}
	if lo == hi {
		return [2]float64{lo, lo + 1}
	}
	return [2]float64{lo, hi}
}

// View resolves one axis for the given limits: ticks (automatic or manual),
// labels, minor ticks and common exponent. maxTicks bounds the number of
// automatic tick intervals (<= 0: DefaultMaxTicks); renderers pass a
// smaller number for small plot boxes.
func (ax *Axis) View(lo, hi float64, maxTicks int) AxisView {
	var v AxisView
	if ax.Scale == Log {
		v = LogView(lo, hi, maxTicks)
	} else {
		v = LinearView(lo, hi, maxTicks)
	}
	v.Reversed = ax.Reversed
	if ax.TickMode == Manual {
		var vals []float64
		for _, t := range ax.Ticks {
			span := v.Hi - v.Lo
			if t >= v.Lo-1e-9*span && t <= v.Hi+1e-9*span && !(v.Log && t <= 0) {
				vals = append(vals, t)
			}
		}
		v.Ticks, v.Exponent, v.Minor = nil, 0, nil
		var labels []string
		if v.Log {
			for _, t := range vals {
				labels = append(labels, logLabel(t))
			}
		} else {
			labels, v.Exponent = FormatTicks(vals)
		}
		for i, t := range vals {
			v.Ticks = append(v.Ticks, Tick{Value: t, Label: labels[i]})
		}
	} else if !v.Log && (ax.MinorGrid || ax.MinorTicks) && len(v.Ticks) >= 2 {
		v.Minor = linearMinor(v.Lo, v.Hi, v.Ticks[1].Value-v.Ticks[0].Value)
	}
	if ax.TickLabelMode == Manual {
		v.Exponent = 0
		// Manual labels belong to the tick positions in order, counted
		// over all manual ticks when those are given.
		idx := 0
		for i := range v.Ticks {
			k := i
			if ax.TickMode == Manual {
				for idx < len(ax.Ticks) && ax.Ticks[idx] != v.Ticks[i].Value {
					idx++
				}
				k = idx
				idx++
			}
			if len(ax.TickLabels) == 0 {
				v.Ticks[i].Label = ""
			} else {
				v.Ticks[i].Label = ax.TickLabels[k%len(ax.TickLabels)]
			}
		}
	}
	return v
}

// Views resolves both axes with the limits from Limits. maxX and maxY bound
// the number of automatic tick intervals (<= 0: DefaultMaxTicks).
func (a *Axes) Views(maxX, maxY int) (x, y AxisView) {
	xl, yl := a.Limits()
	return a.XAxis.View(xl[0], xl[1], maxX), a.YAxis.View(yl[0], yl[1], maxY)
}

// legendEligible reports whether an object gets a legend entry by default.
func legendEligible(o Object) bool {
	switch o.(type) {
	case *Text, *Image:
		return false
	case *RefLine:
		return o.Meta().DisplayName != ""
	}
	return true
}

// LegendItems returns the entries the legend shows. With explicit
// Legend.Entries the labels are matched in order with the objects of the
// axes; otherwise every object with a DisplayName is listed, and if no
// object has one the objects are labelled "data1", "data2", ... . The
// result is nil when the legend is not visible.
func (a *Axes) LegendItems() []LegendItem {
	if !a.Legend.Visible {
		return nil
	}
	var cand []Object
	for _, o := range a.Objects {
		if o != nil && !o.Meta().Hidden && legendEligible(o) {
			cand = append(cand, o)
		}
	}
	var items []LegendItem
	if len(a.Legend.Entries) > 0 {
		for i, o := range cand {
			if i >= len(a.Legend.Entries) {
				break
			}
			items = append(items, LegendItem{Label: a.Legend.Entries[i], Object: o})
		}
		return items
	}
	for _, o := range cand {
		if n := o.Meta().DisplayName; n != "" {
			items = append(items, LegendItem{Label: n, Object: o})
		}
	}
	if len(items) == 0 {
		for i, o := range cand {
			items = append(items, LegendItem{Label: "data" + strconv.Itoa(i+1), Object: o})
		}
	}
	return items
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
