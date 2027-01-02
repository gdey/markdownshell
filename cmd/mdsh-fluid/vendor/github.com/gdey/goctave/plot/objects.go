package plot

import (
	"math"
	"sort"
)

// Object is anything drawn inside an Axes.
type Object interface {
	// Kind names the object type in lower case: "line", "scatter", "bar",
	// "area", "stairs", "stem", "errorbar", "patch", "text", "refline",
	// "image" or "contour".
	Kind() string
	// Meta returns the properties common to all objects.
	Meta() *Base
	// Bounds returns the extent of the object's data, ignoring NaN and Inf
	// and, on a log axis, non-positive values.
	Bounds(xlog, ylog bool) Bounds
}

// Base holds the properties shared by all objects.
type Base struct {
	// DisplayName is the legend text.
	DisplayName string
	// Tag is a free-form user label.
	Tag string
	// Hidden is the inverse of the "visible" property.
	Hidden bool
}

// Meta returns b itself; it makes every type embedding Base satisfy Object.
func (b *Base) Meta() *Base { return b }

// Bounds is a data extent. XOK / YOK are false when no finite value was seen
// for that direction.
type Bounds struct {
	XMin, XMax, YMin, YMax float64
	XOK, YOK               bool
}

// AddX extends the x extent with v if it is usable.
func (b *Bounds) AddX(v float64, log bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || (log && v <= 0) {
		return
	}
	if !b.XOK {
		b.XMin, b.XMax, b.XOK = v, v, true
		return
	}
	b.XMin, b.XMax = math.Min(b.XMin, v), math.Max(b.XMax, v)
}

// AddY extends the y extent with v if it is usable.
func (b *Bounds) AddY(v float64, log bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || (log && v <= 0) {
		return
	}
	if !b.YOK {
		b.YMin, b.YMax, b.YOK = v, v, true
		return
	}
	b.YMin, b.YMax = math.Min(b.YMin, v), math.Max(b.YMax, v)
}

// Merge extends b with o.
func (b *Bounds) Merge(o Bounds) {
	if o.XOK {
		b.AddX(o.XMin, false)
		b.AddX(o.XMax, false)
	}
	if o.YOK {
		b.AddY(o.YMin, false)
		b.AddY(o.YMax, false)
	}
}

func xyBounds(x, y []float64, xlog, ylog bool) Bounds {
	var b Bounds
	n := minLen(x, y)
	for i := 0; i < n; i++ {
		// A point with an unusable coordinate is not drawn at all, so it
		// must not stretch the other direction either.
		if !usable(x[i], xlog) || !usable(y[i], ylog) {
			continue
		}
		b.AddX(x[i], xlog)
		b.AddY(y[i], ylog)
	}
	return b
}

func usable(v float64, log bool) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && !(log && v <= 0)
}

func minLen(a, b []float64) int {
	if len(a) < len(b) {
		return len(a)
	}
	return len(b)
}

func clone(v []float64) []float64 { return append([]float64(nil), v...) }

// LineProps are the line and marker properties shared by line-like objects.
type LineProps struct {
	// Color is the line colour; auto takes the next colour of the axes.
	Color Paint
	// LineStyle is "-", "--", ":", "-." or "none" ("" means "-").
	LineStyle LineStyle
	// LineWidth is in points (default 0.5).
	LineWidth float64
	// Marker is the marker symbol ("" or "none" for no marker).
	Marker Marker
	// MarkerSize is the marker diameter in points (default 6).
	MarkerSize float64
	// MarkerFaceColor fills the marker; auto means unfilled ("none").
	MarkerFaceColor Paint
	// MarkerEdgeColor outlines the marker; auto means the line colour.
	MarkerEdgeColor Paint
}

func defaultLineProps() LineProps {
	return LineProps{LineStyle: SolidLine, LineWidth: 0.5, Marker: NoMarker, MarkerSize: 6}
}

// HasLine reports whether a line is to be drawn.
func (lp *LineProps) HasLine() bool { return lp.LineStyle != NoLine && lp.LineWidth > 0 }

// HasMarker reports whether markers are to be drawn.
func (lp *LineProps) HasMarker() bool { return lp.Marker != "" && lp.Marker != NoMarker }

func (lp *LineProps) setAutoColor(c Color) {
	if lp.Color.IsAuto() {
		lp.Color = Solid(c)
	}
}

// Line is a polyline through (X[i], Y[i]); NaN or Inf values break it into
// separate segments.
type Line struct {
	Base
	LineProps
	X, Y []float64
}

// NewLine returns a solid line without markers. If x is nil it defaults to
// 1..len(y). The slices are copied; extra elements of the longer one are
// ignored.
func NewLine(x, y []float64) *Line {
	x, y = xyCopy(x, y)
	return &Line{LineProps: defaultLineProps(), X: x, Y: y}
}

func xyCopy(x, y []float64) ([]float64, []float64) {
	if x == nil {
		x = make([]float64, len(y))
		for i := range x {
			x[i] = float64(i + 1)
		}
		return x, clone(y)
	}
	n := minLen(x, y)
	return clone(x[:n]), clone(y[:n])
}

// Kind returns "line".
func (l *Line) Kind() string { return "line" }

// Bounds implements Object.
func (l *Line) Bounds(xlog, ylog bool) Bounds { return xyBounds(l.X, l.Y, xlog, ylog) }

// Stairs is a staircase plot: the value Y[i] holds from X[i] to X[i+1].
type Stairs struct {
	Base
	LineProps
	X, Y []float64
}

// NewStairs returns a staircase series.
func NewStairs(x, y []float64) *Stairs {
	x, y = xyCopy(x, y)
	return &Stairs{LineProps: defaultLineProps(), X: x, Y: y}
}

// Kind returns "stairs".
func (s *Stairs) Kind() string { return "stairs" }

// Bounds implements Object.
func (s *Stairs) Bounds(xlog, ylog bool) Bounds { return xyBounds(s.X, s.Y, xlog, ylog) }

// StairsPoints returns the vertices of the staircase through (x, y), as the
// two-output form of Octave's stairs does: 2n-1 points for n inputs.
func StairsPoints(x, y []float64) (xs, ys []float64) {
	n := minLen(x, y)
	if n == 0 {
		return nil, nil
	}
	xs = make([]float64, 0, 2*n-1)
	ys = make([]float64, 0, 2*n-1)
	for i := 0; i < n; i++ {
		if i > 0 {
			xs = append(xs, x[i])
			ys = append(ys, y[i-1])
		}
		xs = append(xs, x[i])
		ys = append(ys, y[i])
	}
	return xs, ys
}

// Stem draws a vertical line from BaseValue to each point, with a marker at
// the point.
type Stem struct {
	Base
	LineProps
	X, Y []float64
	// BaseValue is the y value the stems start from.
	BaseValue float64
	// ShowBaseLine draws the horizontal base line.
	ShowBaseLine bool
}

// NewStem returns a stem series with circle markers.
func NewStem(x, y []float64) *Stem {
	x, y = xyCopy(x, y)
	lp := defaultLineProps()
	lp.Marker = "o"
	return &Stem{LineProps: lp, X: x, Y: y, ShowBaseLine: true}
}

// Kind returns "stem".
func (s *Stem) Kind() string { return "stem" }

// Bounds implements Object.
func (s *Stem) Bounds(xlog, ylog bool) Bounds {
	b := xyBounds(s.X, s.Y, xlog, ylog)
	if b.YOK {
		b.AddY(s.BaseValue, ylog)
	}
	return b
}

// ErrorBar is a line with error bars. The error slices hold non-negative
// distances from the point; a nil slice means no bar in that direction.
type ErrorBar struct {
	Base
	LineProps
	X, Y       []float64
	YNeg, YPos []float64
	XNeg, XPos []float64
	// CapSize is the width of the bar caps in points (default 6).
	CapSize float64
}

// NewErrorBar returns a line with symmetric or asymmetric y error bars; pass
// the same slice twice for symmetric errors. Use the XNeg / XPos fields for
// horizontal bars.
func NewErrorBar(x, y, yneg, ypos []float64) *ErrorBar {
	x, y = xyCopy(x, y)
	return &ErrorBar{LineProps: defaultLineProps(), X: x, Y: y, YNeg: clone(yneg), YPos: clone(ypos), CapSize: 6}
}

// Kind returns "errorbar".
func (e *ErrorBar) Kind() string { return "errorbar" }

func at(v []float64, i int) float64 {
	if i < len(v) {
		return v[i]
	}
	return 0
}

// Bounds implements Object.
func (e *ErrorBar) Bounds(xlog, ylog bool) Bounds {
	b := xyBounds(e.X, e.Y, xlog, ylog)
	n := minLen(e.X, e.Y)
	for i := 0; i < n; i++ {
		if !usable(e.X[i], xlog) || !usable(e.Y[i], ylog) {
			continue
		}
		b.AddY(e.Y[i]-at(e.YNeg, i), ylog)
		b.AddY(e.Y[i]+at(e.YPos, i), ylog)
		b.AddX(e.X[i]-at(e.XNeg, i), xlog)
		b.AddX(e.X[i]+at(e.XPos, i), xlog)
	}
	return b
}

// Scatter draws an individual marker per point.
type Scatter struct {
	Base
	X, Y []float64
	// Sizes are marker areas in points squared: empty (default 36), one
	// value for all points, or one per point.
	Sizes []float64
	// Color is the single marker colour (auto cycles the colour order).
	Color Paint
	// Colors, when set, gives one colour per point.
	Colors []Color
	// CData, when set (and Colors is not), gives one value per point that
	// is mapped through the axes colormap and colour limits.
	CData []float64
	// Filled fills the markers.
	Filled bool
	// Marker is the symbol (default "o").
	Marker Marker
	// LineWidth is the marker outline width in points.
	LineWidth float64
}

// NewScatter returns a scatter series with open circles of area 36.
func NewScatter(x, y []float64) *Scatter {
	x, y = xyCopy(x, y)
	return &Scatter{X: x, Y: y, Marker: "o", LineWidth: 0.5}
}

// Kind returns "scatter".
func (s *Scatter) Kind() string { return "scatter" }

// Bounds implements Object.
func (s *Scatter) Bounds(xlog, ylog bool) Bounds { return xyBounds(s.X, s.Y, xlog, ylog) }

func (s *Scatter) setAutoColor(c Color) {
	if s.Color.IsAuto() {
		s.Color = Solid(c)
	}
}

// SizeAt returns the marker area of point i in points squared.
func (s *Scatter) SizeAt(i int) float64 {
	v := 36.0
	switch {
	case len(s.Sizes) == 1:
		v = s.Sizes[0]
	case i < len(s.Sizes):
		v = s.Sizes[i]
	}
	if math.IsNaN(v) || v <= 0 {
		return 36
	}
	return v
}

// BarLayout selects how several bar series share a position.
type BarLayout int

// Bar layouts.
const (
	BarGrouped BarLayout = iota
	BarStacked
)

// Bar is one series of a bar chart. A grouped or stacked chart consists of
// several Bar objects created together by NewBars, one per data column, as
// in Octave.
type Bar struct {
	Base
	// X are the bar positions, Y the bar values.
	X, Y []float64
	// Bottom, when set, holds the value each bar starts from (stacked
	// bars); otherwise bars start at BaseValue.
	Bottom []float64
	// BaseValue is the baseline of unstacked bars.
	BaseValue float64
	// Index and Count place the series within its group: bar Index of
	// Count side by side bars. Stacked series have Count 1.
	Index, Count int
	// Width is the fraction of the spacing between positions taken by the
	// whole group (default 0.8).
	Width float64
	// Step is the spacing between positions the width is relative to.
	Step float64
	// Horizontal draws the bars along x (barh).
	Horizontal bool
	// FaceColor (auto cycles the colour order) and EdgeColor (auto: black).
	FaceColor, EdgeColor Paint
	// LineWidth is the edge width in points.
	LineWidth float64
}

// BarRect is one bar in data coordinates: it spans Pos0..Pos1 on the
// position axis and Val0..Val1 on the value axis.
type BarRect struct {
	Pos0, Pos1, Val0, Val1 float64
}

// NewBars builds the series of a bar chart. ys[k] is data column k (one
// value per position in x); x == nil means positions 1..n. width <= 0
// selects the default 0.8. With BarStacked, positive values stack upwards
// and negative values downwards from zero.
func NewBars(x []float64, ys [][]float64, layout BarLayout, width float64, horizontal bool) []*Bar {
	if width <= 0 {
		width = 0.8
	}
	n := 0
	for _, y := range ys {
		if len(y) > n {
			n = len(y)
		}
	}
	if x == nil {
		x = make([]float64, n)
		for i := range x {
			x[i] = float64(i + 1)
		}
	}
	if len(x) < n {
		n = len(x)
	}
	step := minSpacing(x[:n])
	pos := make([]float64, n)
	neg := make([]float64, n)
	out := make([]*Bar, 0, len(ys))
	for k, y := range ys {
		b := &Bar{X: clone(x[:n]), Y: make([]float64, n), Width: width, Step: step,
			Horizontal: horizontal, LineWidth: 0.5, Index: k, Count: len(ys)}
		copy(b.Y, y)
		if layout == BarStacked {
			b.Index, b.Count = 0, 1
			b.Bottom = make([]float64, n)
			for i, v := range b.Y {
				if math.IsNaN(v) {
					continue
				}
				if v >= 0 {
					b.Bottom[i] = pos[i]
					pos[i] += v
				} else {
					b.Bottom[i] = neg[i]
					neg[i] += v
				}
			}
		}
		out = append(out, b)
	}
	return out
}

func minSpacing(x []float64) float64 {
	s := append([]float64(nil), x...)
	sort.Float64s(s)
	step := math.Inf(1)
	for i := 1; i < len(s); i++ {
		if d := s[i] - s[i-1]; d > 0 && d < step {
			step = d
		}
	}
	if math.IsInf(step, 1) || math.IsNaN(step) {
		return 1
	}
	return step
}

// Kind returns "bar".
func (b *Bar) Kind() string { return "bar" }

// Rects returns the bars in data coordinates; entry i corresponds to X[i].
// A bar with a NaN value has NaN extents.
func (b *Bar) Rects() []BarRect {
	n := minLen(b.X, b.Y)
	count := b.Count
	if count < 1 {
		count = 1
	}
	step := b.Step
	if step <= 0 {
		step = 1
	}
	total := b.Width * step
	w := total / float64(count)
	out := make([]BarRect, n)
	for i := 0; i < n; i++ {
		p0 := b.X[i] - total/2 + float64(b.Index)*w
		base := b.BaseValue
		top := b.Y[i]
		if i < len(b.Bottom) {
			base = b.Bottom[i]
			top = base + b.Y[i]
		}
		out[i] = BarRect{Pos0: p0, Pos1: p0 + w, Val0: base, Val1: top}
	}
	return out
}

// Bounds implements Object.
func (b *Bar) Bounds(xlog, ylog bool) Bounds {
	var bd Bounds
	for _, r := range b.Rects() {
		if math.IsNaN(r.Val1) || math.IsNaN(r.Pos0) {
			continue
		}
		if b.Horizontal {
			bd.AddY(r.Pos0, ylog)
			bd.AddY(r.Pos1, ylog)
			bd.AddX(r.Val0, xlog)
			bd.AddX(r.Val1, xlog)
		} else {
			bd.AddX(r.Pos0, xlog)
			bd.AddX(r.Pos1, xlog)
			bd.AddY(r.Val0, ylog)
			bd.AddY(r.Val1, ylog)
		}
	}
	return bd
}

func (b *Bar) setAutoColor(c Color) {
	if b.FaceColor.IsAuto() {
		b.FaceColor = Solid(c)
	}
}

// Area is one layer of a (stacked) filled area plot: the region between
// Bottom and Y.
type Area struct {
	Base
	X []float64
	// Y is the upper boundary and Bottom the lower one, both absolute.
	Y, Bottom []float64
	// FaceColor (auto cycles the colour order) and EdgeColor (auto: black).
	FaceColor, EdgeColor Paint
	// FaceAlpha is the fill opacity (default 1).
	FaceAlpha float64
	// LineWidth is the edge width in points.
	LineWidth float64
}

// NewAreas builds a stacked area plot: ys[k] is data column k and each layer
// is stacked on the previous ones, starting at baseValue.
func NewAreas(x []float64, ys [][]float64, baseValue float64) []*Area {
	n := 0
	for _, y := range ys {
		if len(y) > n {
			n = len(y)
		}
	}
	if x == nil {
		x = make([]float64, n)
		for i := range x {
			x[i] = float64(i + 1)
		}
	}
	if len(x) < n {
		n = len(x)
	}
	acc := make([]float64, n)
	for i := range acc {
		acc[i] = baseValue
	}
	out := make([]*Area, 0, len(ys))
	for _, y := range ys {
		a := &Area{X: clone(x[:n]), Bottom: clone(acc), Y: make([]float64, n), FaceAlpha: 1, LineWidth: 0.5}
		for i := 0; i < n; i++ {
			if v := at(y, i); !math.IsNaN(v) {
				acc[i] += v
			}
			a.Y[i] = acc[i]
		}
		out = append(out, a)
	}
	return out
}

// Kind returns "area".
func (a *Area) Kind() string { return "area" }

// Bounds implements Object.
func (a *Area) Bounds(xlog, ylog bool) Bounds {
	b := xyBounds(a.X, a.Y, xlog, ylog)
	b.Merge(xyBounds(a.X, a.Bottom, xlog, ylog))
	return b
}

func (a *Area) setAutoColor(c Color) {
	if a.FaceColor.IsAuto() {
		a.FaceColor = Solid(c)
	}
}

// Patch is a filled polygon (fill / patch).
type Patch struct {
	Base
	X, Y []float64
	// FaceColor (auto cycles the colour order) and EdgeColor (auto: black).
	FaceColor, EdgeColor Paint
	// FaceAlpha is the fill opacity (default 1).
	FaceAlpha float64
	// LineWidth is the edge width in points; LineStyle its pattern.
	LineWidth float64
	LineStyle LineStyle
}

// NewPatch returns a polygon with the given vertices.
func NewPatch(x, y []float64) *Patch {
	x, y = xyCopy(x, y)
	return &Patch{X: x, Y: y, FaceAlpha: 1, LineWidth: 0.5, LineStyle: SolidLine}
}

// Kind returns "patch".
func (p *Patch) Kind() string { return "patch" }

// Bounds implements Object.
func (p *Patch) Bounds(xlog, ylog bool) Bounds { return xyBounds(p.X, p.Y, xlog, ylog) }

func (p *Patch) setAutoColor(c Color) {
	if p.FaceColor.IsAuto() {
		p.FaceColor = Solid(c)
	}
}

// Text is a string placed at a data position. Text does not take part in
// automatic limits.
type Text struct {
	Base
	X, Y   float64
	String string
	// HAlign is "left" (default), "center" or "right".
	HAlign string
	// VAlign is "top", "middle" (default), "bottom" or "baseline".
	VAlign string
	// FontSize is in points; 0 uses the axes font size.
	FontSize float64
	// FontWeight is "normal" or "bold".
	FontWeight string
	// Color is the text colour (auto: the theme's text colour).
	Color Paint
	// Rotation is in degrees, counter-clockwise.
	Rotation float64
	// Interpreter is "tex" (default) or "none".
	Interpreter string
}

// NewText returns a text object anchored left / middle at (x, y).
func NewText(x, y float64, s string) *Text {
	return &Text{X: x, Y: y, String: s, HAlign: "left", VAlign: "middle", FontWeight: "normal", Interpreter: "tex"}
}

// Kind returns "text".
func (t *Text) Kind() string { return "text" }

// Bounds implements Object; text has no extent.
func (t *Text) Bounds(xlog, ylog bool) Bounds { return Bounds{} }

// RefLine is a reference line spanning the whole axes at a constant x or y
// value (xline / yline). It does not take part in automatic limits.
type RefLine struct {
	Base
	LineProps
	// Vertical selects a constant-x line; otherwise the line is constant-y.
	Vertical bool
	Value    float64
	// Label is an optional text drawn next to the line.
	Label string
}

// NewXLine returns a vertical reference line at x.
func NewXLine(x float64) *RefLine {
	return &RefLine{LineProps: defaultLineProps(), Vertical: true, Value: x}
}

// NewYLine returns a horizontal reference line at y.
func NewYLine(y float64) *RefLine {
	return &RefLine{LineProps: defaultLineProps(), Value: y}
}

// Kind returns "refline".
func (r *RefLine) Kind() string { return "refline" }

// Bounds implements Object; reference lines have no extent.
func (r *RefLine) Bounds(xlog, ylog bool) Bounds { return Bounds{} }

// Image is a matrix shown as coloured cells (image / imagesc / imshow).
type Image struct {
	Base
	// C holds the values, C[row][col]; row 0 is drawn at YData[0].
	C [][]float64
	// RGB, when set, holds true colours and C is ignored.
	RGB [][]Color
	// XData and YData are the coordinates of the centers of the first and
	// last column / row (default 1..cols and 1..rows).
	XData, YData [2]float64
	// Scaled maps C through the colour limits of the axes (imagesc); when
	// false C holds 1-based colormap indices (image).
	Scaled bool
}

// NewImage returns a scaled-colour image of the matrix c (rows of equal
// length), positioned at 1..cols by 1..rows. The caller normally also sets
// the axes to "ij" and "tight", as imagesc does.
func NewImage(c [][]float64) *Image {
	im := &Image{Scaled: true}
	for _, row := range c {
		im.C = append(im.C, clone(row))
	}
	rows, cols := im.Size()
	im.XData = [2]float64{1, math.Max(1, float64(cols))}
	im.YData = [2]float64{1, math.Max(1, float64(rows))}
	return im
}

// NewImageRGB returns a true-colour image.
func NewImageRGB(rgb [][]Color) *Image {
	im := &Image{}
	for _, row := range rgb {
		im.RGB = append(im.RGB, append([]Color(nil), row...))
	}
	rows, cols := im.Size()
	im.XData = [2]float64{1, math.Max(1, float64(cols))}
	im.YData = [2]float64{1, math.Max(1, float64(rows))}
	return im
}

// Kind returns "image".
func (im *Image) Kind() string { return "image" }

// Size returns the number of rows and columns.
func (im *Image) Size() (rows, cols int) {
	if im.RGB != nil {
		if len(im.RGB) == 0 {
			return 0, 0
		}
		return len(im.RGB), len(im.RGB[0])
	}
	if len(im.C) == 0 {
		return 0, 0
	}
	return len(im.C), len(im.C[0])
}

// Extent returns the data rectangle covered by the image cells, half a cell
// beyond the centers given by XData and YData.
func (im *Image) Extent() (x0, x1, y0, y1 float64) {
	rows, cols := im.Size()
	dx, dy := 1.0, 1.0
	if cols > 1 {
		dx = (im.XData[1] - im.XData[0]) / float64(cols-1)
	}
	if rows > 1 {
		dy = (im.YData[1] - im.YData[0]) / float64(rows-1)
	}
	return im.XData[0] - dx/2, im.XData[1] + dx/2, im.YData[0] - dy/2, im.YData[1] + dy/2
}

// Bounds implements Object.
func (im *Image) Bounds(xlog, ylog bool) Bounds {
	var b Bounds
	if rows, cols := im.Size(); rows == 0 || cols == 0 {
		return b
	}
	x0, x1, y0, y1 := im.Extent()
	b.AddX(x0, xlog)
	b.AddX(x1, xlog)
	b.AddY(y0, ylog)
	b.AddY(y1, ylog)
	return b
}

// Range returns the smallest and largest finite value of C.
func (im *Image) Range() (lo, hi float64, ok bool) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, row := range im.C {
		for _, v := range row {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
	}
	return lo, hi, lo <= hi
}

// Contour draws iso-lines of Z over the grid X (columns) by Y (rows).
type Contour struct {
	Base
	X, Y []float64
	// Z holds the samples, Z[row][col] at (X[col], Y[row]).
	Z [][]float64
	// Levels are the iso values; when empty NLevels automatic levels are
	// used (default 10).
	Levels  []float64
	NLevels int
	// Color is the line colour; auto colours each level through the
	// colormap.
	Color     Paint
	LineWidth float64
	LineStyle LineStyle
}

// NewContour returns a contour plot of z; nil x or y default to 1..n.
func NewContour(x, y []float64, z [][]float64) *Contour {
	c := &Contour{LineWidth: 0.5, LineStyle: SolidLine}
	for _, row := range z {
		c.Z = append(c.Z, clone(row))
	}
	rows, cols := len(c.Z), 0
	if rows > 0 {
		cols = len(c.Z[0])
	}
	seq := func(v []float64, n int) []float64 {
		if v != nil {
			return clone(v)
		}
		out := make([]float64, n)
		for i := range out {
			out[i] = float64(i + 1)
		}
		return out
	}
	c.X, c.Y = seq(x, cols), seq(y, rows)
	return c
}

// Kind returns "contour".
func (c *Contour) Kind() string { return "contour" }

// Bounds implements Object.
func (c *Contour) Bounds(xlog, ylog bool) Bounds {
	var b Bounds
	for _, v := range c.X {
		b.AddX(v, xlog)
	}
	for _, v := range c.Y {
		b.AddY(v, ylog)
	}
	return b
}

// Range returns the smallest and largest finite value of Z.
func (c *Contour) Range() (lo, hi float64, ok bool) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, row := range c.Z {
		for _, v := range row {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
	}
	return lo, hi, lo <= hi
}

// LevelValues returns the iso values to draw: Levels if set, otherwise
// NLevels values evenly spaced strictly inside the range of Z.
func (c *Contour) LevelValues() []float64 {
	if len(c.Levels) > 0 {
		return c.Levels
	}
	lo, hi, ok := c.Range()
	if !ok || lo == hi {
		return nil
	}
	n := c.NLevels
	if n <= 0 {
		n = 10
	}
	out := make([]float64, n)
	for i := range out {
		out[i] = lo + float64(i+1)*(hi-lo)/float64(n+1)
	}
	return out
}

// Segments returns the line segments {x0, y0, x1, y1} of the iso-line at
// the given level, found by marching squares with linear interpolation.
// Cells touching a NaN sample are skipped.
func (c *Contour) Segments(level float64) [][4]float64 {
	var out [][4]float64
	rows := len(c.Z)
	if rows > len(c.Y) {
		rows = len(c.Y)
	}
	for r := 0; r+1 < rows; r++ {
		cols := minLen(c.Z[r], c.Z[r+1])
		if cols > len(c.X) {
			cols = len(c.X)
		}
		for q := 0; q+1 < cols; q++ {
			// corners: 0 = (q, r), 1 = (q+1, r), 2 = (q+1, r+1), 3 = (q, r+1)
			xs := [4]float64{c.X[q], c.X[q+1], c.X[q+1], c.X[q]}
			ys := [4]float64{c.Y[r], c.Y[r], c.Y[r+1], c.Y[r+1]}
			zs := [4]float64{c.Z[r][q], c.Z[r][q+1], c.Z[r+1][q+1], c.Z[r+1][q]}
			if math.IsNaN(zs[0] + zs[1] + zs[2] + zs[3]) {
				continue
			}
			var pts [][2]float64
			for e := 0; e < 4; e++ {
				a, b := e, (e+1)%4
				za, zb := zs[a]-level, zs[b]-level
				if (za < 0) == (zb < 0) {
					continue
				}
				t := za / (za - zb)
				pts = append(pts, [2]float64{xs[a] + t*(xs[b]-xs[a]), ys[a] + t*(ys[b]-ys[a])})
			}
			switch len(pts) {
			case 2:
				out = append(out, [4]float64{pts[0][0], pts[0][1], pts[1][0], pts[1][1]})
			case 4:
				// Saddle: pair the crossings by the sign of the cell center.
				center := (zs[0]+zs[1]+zs[2]+zs[3])/4 - level
				if (center < 0) == (zs[0]-level < 0) {
					out = append(out, [4]float64{pts[0][0], pts[0][1], pts[1][0], pts[1][1]},
						[4]float64{pts[2][0], pts[2][1], pts[3][0], pts[3][1]})
				} else {
					out = append(out, [4]float64{pts[3][0], pts[3][1], pts[0][0], pts[0][1]},
						[4]float64{pts[1][0], pts[1][1], pts[2][0], pts[2][1]})
				}
			}
		}
	}
	return out
}
