package builtin

// Plotting family: line-like plots (plot, line, semilogx, semilogy, loglog,
// stairs, stem, errorbar, polar), scatter, area, fill / patch / rectangle,
// text and pie.

import (
	"fmt"
	"math"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/value"
)

func pltRegisterLines(in *interp.Interp) {
	reg(in, pltPlot, "plot", "semilogx", "semilogy", "loglog")
	reg(in, pltLine, "line")
	reg(in, pltStairs, "stairs")
	reg(in, pltStem, "stem")
	reg(in, pltErrorbar, "errorbar")
	reg(in, pltPolar, "polar")
	reg(in, pltScatter, "scatter")
	reg(in, pltArea, "area")
	reg(in, pltFill, "fill")
	reg(in, pltPatch, "patch")
	reg(in, pltRectangle, "rectangle")
	reg(in, pltTextFn, "text")
	reg(in, pltPie, "pie")
}

// pltMaker builds one series from x and y data and exposes its line
// properties (nil if it has none).
type pltMaker func(x, y []float64) (plot.Object, *plot.LineProps)

func pltMakeLine(x, y []float64) (plot.Object, *plot.LineProps) {
	l := plot.NewLine(pltOrEmpty(x), y)
	return l, &l.LineProps
}

// pltOrEmpty keeps an empty x from being replaced by 1..n in the
// constructors of package plot, where nil means "default".
func pltOrEmpty(x []float64) []float64 {
	if x == nil {
		return []float64{}
	}
	return x
}

// pltSeries implements the argument grammar shared by plot-like functions:
//
//	f(y)  f(x, y)  f(x, y, fmt)  f(x1, y1, fmt1, x2, y2, ...)  f(..., name, value, ...)
//
// A string after data is a format if it parses as one, otherwise it starts
// the property name/value pairs, which apply to every series of the call.
// The series are added to ax; the caller has already called ax.NewPlot.
func pltSeries(c *interp.Call, ax *plot.Axes, args []value.Value, mk pltMaker) ([]plot.Object, error) {
	var objs []plot.Object
	var pending []pltMat
	flush := func(spec *plot.LineSpec) error {
		var xs, ys [][]float64
		var err error
		switch len(pending) {
		case 0:
			return nil
		case 1:
			xs, ys = pltSingle(pending[0])
		default:
			xs, ys, err = pltPairs(c, pending[0], pending[1])
			if err != nil {
				return err
			}
		}
		pending = pending[:0]
		for k := range ys {
			obj, lp := mk(xs[k], ys[k])
			if spec != nil {
				if lp != nil {
					spec.Apply(lp)
				}
				if spec.HasDisplayName {
					obj.Meta().DisplayName = spec.DisplayName
					ax.Legend.Visible = true
				}
			}
			if err := pltAdd(c, ax, obj); err != nil {
				return err
			}
			objs = append(objs, obj)
		}
		return nil
	}
	i := 0
	for ; i < len(args); i++ {
		a := args[i]
		if value.IsString(a) {
			s, ok := pltStr(a)
			if !ok {
				return nil, c.Errorf("invalid format or property name")
			}
			if len(pending) == 0 && len(objs) == 0 {
				return nil, c.Errorf("invalid data: no data to plot before \"%s\"", s)
			}
			if len(pending) > 0 {
				if spec, err := plot.ParseLineSpec(s); err == nil {
					if err := flush(&spec); err != nil {
						return nil, err
					}
					continue
				}
			}
			break
		}
		m, ok := pltNum(a)
		if !ok {
			return nil, c.Errorf("invalid data: arguments must be numeric arrays or strings, not %s", a.Class())
		}
		if len(pending) == 2 {
			if err := flush(nil); err != nil {
				return nil, err
			}
		}
		pending = append(pending, m)
	}
	if err := flush(nil); err != nil {
		return nil, err
	}
	props := args[i:]
	if len(props)%2 != 0 {
		if s, _ := pltStr(props[0]); len(props) == 1 {
			return nil, c.Errorf("properties must appear followed by a value (\"%s\")", s)
		}
		return nil, c.Errorf("properties must appear followed by a value")
	}
	for _, obj := range objs {
		if err := pltSetPairs(c, obj, props); err != nil {
			return nil, err
		}
	}
	return objs, nil
}

// pltPlot implements plot, semilogx, semilogy and loglog.
func pltPlot(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	if len(args) == 0 {
		return nil, c.InvalidCall()
	}
	ax.NewPlot()
	objs, err := pltSeries(c, ax, args, pltMakeLine)
	if err != nil {
		return nil, err
	}
	switch c.Name {
	case "semilogx":
		ax.XAxis.Scale = plot.Log
	case "semilogy":
		ax.YAxis.Scale = plot.Log
	case "loglog":
		ax.XAxis.Scale, ax.YAxis.Scale = plot.Log, plot.Log
	}
	return pltRet(c, objs...), nil
}

// pltLine implements the low-level line function: line(x, y, ...),
// line("xdata", x, "ydata", y, ...). It never clears the axes.
func pltLine(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	nnum := 0
	for nnum < len(args) && nnum < 3 && pltIsNum(args[nnum]) {
		nnum++
	}
	props := args[nnum:]
	var objs []plot.Object
	switch nnum {
	case 0:
		l := plot.NewLine([]float64{}, []float64{})
		if err := pltAdd(c, ax, l); err != nil {
			return nil, err
		}
		objs = append(objs, l)
	case 1:
		return nil, c.InvalidCall()
	default: // a third numeric argument is z, which a 2-D axes ignores
		x, _ := pltNum(args[0])
		y, _ := pltNum(args[1])
		xs, ys, err := pltPairs(c, x, y)
		if err != nil {
			return nil, err
		}
		for k := range ys {
			l := plot.NewLine(pltOrEmpty(xs[k]), ys[k])
			if err := pltAdd(c, ax, l); err != nil {
				return nil, err
			}
			objs = append(objs, l)
		}
	}
	for _, o := range objs {
		if err := pltSetPairs(c, o, props); err != nil {
			return nil, err
		}
	}
	return pltRet(c, objs...), nil
}

// pltStairs implements stairs; with outputs [xs, ys] = stairs(...) it
// returns the staircase vertices without plotting.
func pltStairs(c *interp.Call) ([]value.Value, error) {
	if c.Nargout >= 2 {
		nnum := 0
		for nnum < len(c.Args) && nnum < 2 && pltIsNum(c.Args[nnum]) {
			nnum++
		}
		if nnum == 0 {
			return nil, c.InvalidCall()
		}
		var xs, ys [][]float64
		if nnum == 1 {
			m, _ := pltNum(c.Args[0])
			xs, ys = pltSingle(m)
		} else {
			x, _ := pltNum(c.Args[0])
			y, _ := pltNum(c.Args[1])
			var err error
			if xs, ys, err = pltPairs(c, x, y); err != nil {
				return nil, err
			}
		}
		var ox, oy []float64
		rows := 0
		for k := range ys {
			sx, sy := plot.StairsPoints(xs[k], ys[k])
			rows = len(sx)
			ox, oy = append(ox, sx...), append(oy, sy...)
		}
		return []value.Value{value.Matrix(rows, len(ys), ox), value.Matrix(rows, len(ys), oy)}, nil
	}
	ax, args := pltLeadingAxes(c, c.Args, 1)
	if len(args) == 0 {
		return nil, c.InvalidCall()
	}
	ax.NewPlot()
	objs, err := pltSeries(c, ax, args, func(x, y []float64) (plot.Object, *plot.LineProps) {
		s := plot.NewStairs(pltOrEmpty(x), y)
		return s, &s.LineProps
	})
	if err != nil {
		return nil, err
	}
	return pltRet(c, objs...), nil
}

// pltStripFlag removes every string argument equal (ignoring case) to flag.
func pltStripFlag(args []value.Value, flag string) (rest []value.Value, found bool) {
	for _, a := range args {
		if s, ok := pltStr(a); ok && strings.EqualFold(s, flag) {
			found = true
			continue
		}
		rest = append(rest, a)
	}
	return rest, found
}

// pltStem implements stem(y), stem(x, y), stem(..., fmt), stem(...,
// "filled") and property pairs.
func pltStem(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	args, filled := pltStripFlag(args, "filled")
	if len(args) == 0 {
		return nil, c.InvalidCall()
	}
	ax.NewPlot()
	var stems []*plot.Stem
	objs, err := pltSeries(c, ax, args, func(x, y []float64) (plot.Object, *plot.LineProps) {
		s := plot.NewStem(pltOrEmpty(x), y)
		stems = append(stems, s)
		return s, &s.LineProps
	})
	if err != nil {
		return nil, err
	}
	for _, s := range stems {
		// A format of a stem plot selects colour, stem style and marker:
		// the stems stay visible when only a marker is given.
		if s.LineStyle == plot.NoLine {
			s.LineStyle = plot.SolidLine
		}
		if filled && s.MarkerFaceColor.IsAuto() {
			if col, ok := s.Color.Or(plot.Black); ok {
				s.MarkerFaceColor = plot.Solid(col)
			}
		}
	}
	return pltRet(c, objs...), nil
}

// pltErrorbar implements errorbar(y, e), errorbar(x, y, e), errorbar(x, y,
// l, u) with an optional format and property pairs.
func pltErrorbar(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	var nums []pltMat
	for len(args) > 0 {
		m, ok := pltNum(args[0])
		if !ok {
			break
		}
		nums = append(nums, m)
		args = args[1:]
	}
	if len(nums) < 2 || len(nums) > 6 {
		return nil, c.InvalidCall()
	}
	var spec *plot.LineSpec
	if len(args) > 0 {
		if s, ok := pltStr(args[0]); ok {
			// Octave's errorbar formats may start with a bar-style prefix
			// (~ > ~> # #~ #~>): only the y-error styles are drawn.
			f := strings.TrimLeft(s, "#~>")
			if sp, err := plot.ParseLineSpec(f); err == nil {
				spec = &sp
				args = args[1:]
			}
		}
	}
	if len(args)%2 != 0 {
		return nil, c.Errorf("properties must appear followed by a value")
	}
	var x, y, lo, hi pltMat
	switch len(nums) {
	case 2:
		y, lo, hi = nums[0], nums[1], nums[1]
		x = pltMat{r: y.r, c: y.c, d: pltSeq(y.n())}
		if !y.isVec() {
			x.d = nil
			for j := 0; j < y.c; j++ {
				x.d = append(x.d, pltSeq(y.r)...)
			}
		}
	case 3:
		x, y, lo, hi = nums[0], nums[1], nums[2], nums[2]
	default:
		x, y, lo, hi = nums[0], nums[1], nums[2], nums[3]
	}
	expand := func(e pltMat) (pltMat, bool) {
		if e.n() == 1 {
			d := make([]float64, y.n())
			for i := range d {
				d[i] = e.d[0]
			}
			return pltMat{r: y.r, c: y.c, d: d}, true
		}
		return e, e.n() == y.n()
	}
	var ok1, ok2 bool
	lo, ok1 = expand(lo)
	hi, ok2 = expand(hi)
	if x.n() != y.n() || !ok1 || !ok2 {
		return nil, c.Errorf("data argument sizes do not match")
	}
	ax.NewPlot()
	var objs []plot.Object
	var addErr error
	add := func(x, y, l, u []float64) {
		if addErr != nil {
			return
		}
		l, u = pltAbs(l), pltAbs(u)
		e := plot.NewErrorBar(pltOrEmpty(x), y, l, u)
		if spec != nil {
			spec.Apply(&e.LineProps)
			if spec.HasDisplayName {
				e.DisplayName = spec.DisplayName
				ax.Legend.Visible = true
			}
		}
		if addErr = pltAdd(c, ax, e); addErr != nil {
			return
		}
		objs = append(objs, e)
	}
	if y.isVec() || y.isEmpty() {
		add(x.d, y.d, lo.d, hi.d)
	} else {
		for j := 0; j < y.c; j++ {
			a, b := j*y.r, (j+1)*y.r
			add(x.d[a:b], y.d[a:b], lo.d[a:b], hi.d[a:b])
		}
	}
	if addErr != nil {
		return nil, addErr
	}
	for _, o := range objs {
		if err := pltSetPairs(c, o, args); err != nil {
			return nil, err
		}
	}
	return pltRet(c, objs...), nil
}

func pltAbs(v []float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = math.Abs(x)
	}
	return out
}

// pltPolar implements polar(theta, rho, fmt) by converting to Cartesian
// coordinates on equal axes.
func pltPolar(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	if len(args) == 0 || !pltIsNum(args[0]) {
		return nil, c.InvalidCall()
	}
	conv := make([]value.Value, 0, len(args))
	theta, _ := pltNum(args[0])
	rest := args[1:]
	if len(rest) > 0 && pltIsNum(rest[0]) {
		rho, _ := pltNum(rest[0])
		rest = rest[1:]
		var t, r pltMat
		switch {
		case theta.n() == rho.n():
			t, r = theta, rho
		case theta.isVec() && theta.n() == rho.r:
			t = pltMat{r: rho.r, c: rho.c}
			for j := 0; j < rho.c; j++ {
				t.d = append(t.d, theta.d...)
			}
			r = rho
		default:
			return nil, c.Errorf("THETA and RHO must have matching dimensions")
		}
		x, y := make([]float64, r.n()), make([]float64, r.n())
		for i := range x {
			x[i], y[i] = r.d[i]*math.Cos(t.d[i]), r.d[i]*math.Sin(t.d[i])
		}
		conv = append(conv, value.Matrix(r.r, r.c, x), value.Matrix(r.r, r.c, y))
	} else {
		// polar(rho): the angle is the index.
		x, y := make([]float64, theta.n()), make([]float64, theta.n())
		for i, r := range theta.d {
			x[i], y[i] = r*math.Cos(float64(i+1)), r*math.Sin(float64(i+1))
		}
		conv = append(conv, value.Matrix(theta.r, theta.c, x), value.Matrix(theta.r, theta.c, y))
	}
	conv = append(conv, rest...)
	ax.NewPlot()
	objs, err := pltSeries(c, ax, conv, pltMakeLine)
	if err != nil {
		return nil, err
	}
	ax.SetAxisMode("equal")
	ax.SetGrid(true, false)
	return pltRet(c, objs...), nil
}

// pltScatter implements scatter(x, y, s, c, "filled", marker, props...).
func pltScatter(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	if len(args) < 2 {
		return nil, c.InvalidCall()
	}
	x, ok1 := pltNum(args[0])
	y, ok2 := pltNum(args[1])
	if !ok1 || !ok2 {
		return nil, c.Errorf("X and Y must be numeric vectors")
	}
	if x.n() != y.n() {
		return nil, c.Errorf("X and Y must have the same number of elements")
	}
	sc := plot.NewScatter(pltOrEmpty(x.d), y.d)
	n := x.n()
	args = args[2:]
	// optional size
	if len(args) > 0 {
		if s, ok := pltNum(args[0]); ok {
			switch {
			case s.isEmpty():
			case s.n() == 1 || s.n() == n:
				sc.Sizes = append([]float64(nil), s.d...)
			default:
				return nil, c.Errorf("size of S must match X, Y")
			}
			args = args[1:]
		}
	}
	// optional colour
	if len(args) > 0 {
		if m, ok := pltNum(args[0]); ok {
			switch {
			case m.isEmpty():
			case m.n() == 3 && m.isVec() && n != 3 || m.r == 1 && m.c == 3:
				col, ok := pltColor(args[0])
				if !ok {
					return nil, c.Errorf("invalid color specification C")
				}
				sc.Color = plot.Solid(col)
			case m.c == 3 && m.r == n && n != 1:
				cs, ok := pltColorsFromMat(m)
				if !ok {
					return nil, c.Errorf("invalid color specification C")
				}
				sc.Colors = cs
			case m.n() == n:
				sc.CData = append([]float64(nil), m.d...)
			default:
				return nil, c.Errorf("number of colors in C must match number of points in X")
			}
			args = args[1:]
		} else if s, ok := pltStr(args[0]); ok && !strings.EqualFold(s, "filled") {
			if col, err := plot.ParseColor(s); err == nil {
				sc.Color = plot.Solid(col)
				args = args[1:]
			}
		}
	}
	// "filled", a marker / format, then property pairs
	var rest []value.Value
	for i := 0; i < len(args); i++ {
		s, ok := pltStr(args[i])
		if !ok {
			return nil, c.InvalidCall()
		}
		if strings.EqualFold(s, "filled") || strings.EqualFold(s, "fill") {
			sc.Filled = true
			continue
		}
		if !plot.HasProperty(sc, s) && !pltTolerated[strings.ToLower(s)] {
			if sp, err := plot.ParseLineSpec(s); err == nil && s != "" {
				if sp.HasMarker {
					sc.Marker = sp.Marker
				}
				if sp.HasColor {
					sc.Color = plot.Solid(sp.Color)
				}
				continue
			}
		}
		if i+1 >= len(args) {
			return nil, c.Errorf("properties must appear followed by a value (\"%s\")", s)
		}
		rest = append(rest, args[i], args[i+1])
		i++
	}
	ax.NewPlot()
	if err := pltAdd(c, ax, sc); err != nil {
		return nil, err
	}
	if err := pltSetPairs(c, sc, rest); err != nil {
		return nil, err
	}
	return pltRet(c, sc), nil
}

// pltArea implements area(y), area(x, y), area(..., level) and property
// pairs; the columns of a matrix are stacked.
func pltArea(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	var nums []pltMat
	for len(args) > 0 && len(nums) < 3 {
		m, ok := pltNum(args[0])
		if !ok {
			break
		}
		nums = append(nums, m)
		args = args[1:]
	}
	if len(nums) == 0 {
		return nil, c.InvalidCall()
	}
	base := 0.0
	// area(y, level) / area(x, y, level): a trailing scalar is the base
	// level when the argument before it is not a scalar as well.
	if k := len(nums); k >= 2 && nums[k-1].n() == 1 && nums[k-2].n() != 1 {
		base = nums[k-1].d[0]
		nums = nums[:k-1]
	}
	var x []float64
	var y pltMat
	switch len(nums) {
	case 1:
		y = nums[0]
	case 2:
		x, y = nums[0].d, nums[1]
	default:
		return nil, c.InvalidCall()
	}
	if y.r == 1 { // a row vector is one series
		y.r, y.c = y.c, 1
	}
	if x == nil {
		x = pltSeq(y.r)
	} else if len(x) != y.r {
		if len(x) == y.n() && nums[0].c == y.c {
			x = x[:y.r] // matrix x: the first column is used
		} else {
			return nil, c.Errorf("X and Y must have the same number of rows")
		}
	}
	if len(args)%2 != 0 {
		return nil, c.Errorf("properties must appear followed by a value")
	}
	ys := make([][]float64, y.c)
	for j := range ys {
		ys[j] = y.col(j)
	}
	ax.NewPlot()
	var objs []plot.Object
	for _, a := range plot.NewAreas(x, ys, base) {
		if err := pltAdd(c, ax, a); err != nil {
			return nil, err
		}
		objs = append(objs, a)
	}
	for _, o := range objs {
		if err := pltSetPairs(c, o, args); err != nil {
			return nil, err
		}
	}
	return pltRet(c, objs...), nil
}

// pltFaceColor resolves the colour argument of fill / patch: a colour name
// or triple, or a scalar mapped through the colormap of the axes.
func pltFaceColor(c *interp.Call, ax *plot.Axes, v value.Value) (plot.Paint, error) {
	if col, ok := pltColor(v); ok {
		return plot.Solid(col), nil
	}
	if s, ok := pltStr(v); ok {
		if p, err := plot.ParsePaint(s); err == nil {
			return p, nil
		}
		return plot.Paint{}, c.Errorf("invalid color specification \"%s\"", s)
	}
	if m, ok := pltNum(v); ok && m.n() >= 1 {
		// Index colour: mapped at creation time through the colormap in
		// effect (a simplification of Octave's "flat" colouring).
		var cmap []plot.Color
		if f := c.Interp.Plots().Owner(ax); f != nil {
			cmap = f.ColormapFor(ax)
		} else {
			cmap = plot.DefaultColormap()
		}
		cl := ax.CLimits()
		if ax.CLimMode != plot.Manual {
			cl = [2]float64{1, float64(len(cmap))}
		}
		sum := 0.0
		for _, x := range m.d {
			sum += x
		}
		if col, ok := plot.MapColor(cmap, sum/float64(m.n()), cl[0], cl[1]); ok {
			return plot.Solid(col), nil
		}
	}
	return plot.Paint{}, c.Errorf("invalid color specification")
}

// pltPolys adds one patch per column of x / y.
func pltPolys(c *interp.Call, ax *plot.Axes, x, y pltMat, face plot.Paint) ([]plot.Object, error) {
	xs, ys, err := pltPairs(c, x, y)
	if err != nil {
		return nil, err
	}
	var objs []plot.Object
	for k := range ys {
		p := plot.NewPatch(pltOrEmpty(xs[k]), ys[k])
		p.FaceColor = face
		if err := pltAdd(c, ax, p); err != nil {
			return nil, err
		}
		objs = append(objs, p)
	}
	return objs, nil
}

// pltFill implements fill(x, y, c, ...) with any number of triples and
// trailing property pairs.
func pltFill(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	if len(args) < 3 {
		return nil, c.InvalidCall()
	}
	ax.NewPlot()
	var objs []plot.Object
	for len(args) >= 3 && pltIsNum(args[0]) && pltIsNum(args[1]) {
		x, _ := pltNum(args[0])
		y, _ := pltNum(args[1])
		face, err := pltFaceColor(c, ax, args[2])
		if err != nil {
			return nil, err
		}
		ps, err := pltPolys(c, ax, x, y, face)
		if err != nil {
			return nil, err
		}
		objs = append(objs, ps...)
		args = args[3:]
	}
	if len(objs) == 0 {
		return nil, c.InvalidCall()
	}
	for _, o := range objs {
		if err := pltSetPairs(c, o, args); err != nil {
			return nil, err
		}
	}
	return pltRet(c, objs...), nil
}

// pltPatch implements patch(x, y, c, props...), patch(x, y, props...) and
// patch("XData", x, "YData", y, ...). It does not clear the axes.
func pltPatch(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	var objs []plot.Object
	if len(args) >= 2 && pltIsNum(args[0]) && pltIsNum(args[1]) {
		x, _ := pltNum(args[0])
		y, _ := pltNum(args[1])
		args = args[2:]
		var face plot.Paint
		if len(args)%2 == 1 {
			var err error
			if face, err = pltFaceColor(c, ax, args[0]); err != nil {
				return nil, err
			}
			args = args[1:]
		}
		ps, err := pltPolys(c, ax, x, y, face)
		if err != nil {
			return nil, err
		}
		objs = ps
	} else {
		if len(args)%2 != 0 {
			return nil, c.InvalidCall()
		}
		p := plot.NewPatch([]float64{}, []float64{})
		if err := pltAdd(c, ax, p); err != nil {
			return nil, err
		}
		objs = append(objs, p)
	}
	for _, o := range objs {
		if err := pltSetPairs(c, o, args); err != nil {
			return nil, err
		}
	}
	return pltRet(c, objs...), nil
}

// pltRectangle implements rectangle("Position", [x y w h], "Curvature",
// [cx cy], ...): a patch that is unfilled unless FaceColor is given.
// Rounded corners and ellipses are approximated by polygons.
func pltRectangle(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	if len(args)%2 != 0 {
		return nil, c.InvalidCall()
	}
	pos := []float64{0, 0, 1, 1}
	curv := []float64{0, 0}
	var rest []value.Value
	for i := 0; i < len(args); i += 2 {
		name, ok := pltStr(args[i])
		if !ok {
			return nil, c.Errorf("property names must be strings")
		}
		switch strings.ToLower(name) {
		case "position":
			m, ok := pltNum(args[i+1])
			if !ok || m.n() != 4 || m.d[2] < 0 || m.d[3] < 0 {
				return nil, c.Errorf("invalid value for rectangle property \"position\"")
			}
			pos = m.d
		case "curvature":
			m, ok := pltNum(args[i+1])
			if !ok || m.n() < 1 || m.n() > 2 {
				return nil, c.Errorf("invalid value for rectangle property \"curvature\"")
			}
			curv = []float64{m.d[0], m.d[m.n()-1]}
			for _, v := range curv {
				if !(v >= 0 && v <= 1) {
					return nil, c.Errorf("invalid value for rectangle property \"curvature\"")
				}
			}
		default:
			rest = append(rest, args[i], args[i+1])
		}
	}
	xs, ys := pltRoundRect(pos[0], pos[1], pos[2], pos[3], curv[0], curv[1])
	p := plot.NewPatch(xs, ys)
	p.FaceColor = plot.NoPaint
	p.EdgeColor = plot.Solid(plot.Black)
	if err := pltAdd(c, ax, p); err != nil {
		return nil, err
	}
	if err := pltSetPairs(c, p, rest); err != nil {
		return nil, err
	}
	return pltRet(c, p), nil
}

// pltRoundRect returns the outline of a rectangle whose corners are
// quarter ellipses with radii cx*w/2 and cy*h/2.
func pltRoundRect(x, y, w, h, cx, cy float64) (xs, ys []float64) {
	rx, ry := cx*w/2, cy*h/2
	if rx == 0 || ry == 0 {
		return []float64{x, x + w, x + w, x}, []float64{y, y, y + h, y + h}
	}
	const seg = 16
	corners := [4][3]float64{ // centre x, centre y, start angle
		{x + w - rx, y + h - ry, 0},
		{x + rx, y + h - ry, math.Pi / 2},
		{x + rx, y + ry, math.Pi},
		{x + w - rx, y + ry, 3 * math.Pi / 2},
	}
	for _, cn := range corners {
		for k := 0; k <= seg; k++ {
			a := cn[2] + float64(k)/seg*math.Pi/2
			xs = append(xs, cn[0]+rx*math.Cos(a))
			ys = append(ys, cn[1]+ry*math.Sin(a))
		}
	}
	return xs, ys
}

// pltTextFn implements text(x, y, str, props...); vector positions create
// one object per point. A z coordinate is accepted and ignored.
func pltTextFn(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 2)
	nnum := 0
	for nnum < len(args) && nnum < 3 && pltIsNum(args[nnum]) {
		nnum++
	}
	var x, y pltMat
	var labels []string
	switch {
	case nnum >= 2 && len(args) > nnum:
		x, _ = pltNum(args[0])
		y, _ = pltNum(args[1])
		var err error
		switch t := args[nnum].(type) {
		case *value.Cell:
			ss, ok := pltStrings(t)
			if !ok {
				return nil, c.Errorf("STRING must be a character string or cell array of character strings")
			}
			labels = ss
		default:
			if a, ok := t.(*value.Array); ok && a.Class() == value.Char && a.Dims()[0] > 1 && x.n() > 1 {
				labels, _ = pltStrings(a)
				break
			}
			var s string
			if s, err = pltText(c, args[nnum]); err != nil {
				return nil, c.Errorf("STRING must be a character string or cell array of character strings")
			}
			labels = []string{s}
		}
		args = args[nnum+1:]
	case nnum == 0:
		// text("Position", [x y], "String", s, ...)
		x, y = pltMat{r: 1, c: 1, d: []float64{0}}, pltMat{r: 1, c: 1, d: []float64{0}}
		labels = []string{""}
	default:
		return nil, c.InvalidCall()
	}
	if x.n() != y.n() {
		return nil, c.Errorf("number of X, Y, and Z coordinates must match")
	}
	n := x.n()
	if len(labels) != 1 && len(labels) != n {
		if n == 1 {
			labels = []string{strings.Join(labels, "\n")}
		} else {
			return nil, c.Errorf("number of strings must match number of coordinates")
		}
	}
	if len(args)%2 != 0 {
		return nil, c.Errorf("properties must appear followed by a value")
	}
	var objs []plot.Object
	for i := 0; i < n; i++ {
		t := plot.NewText(x.d[i], y.d[i], labels[i%len(labels)])
		if err := pltAdd(c, ax, t); err != nil {
			return nil, err
		}
		objs = append(objs, t)
		if err := pltSetPairs(c, t, args); err != nil {
			return nil, err
		}
	}
	return pltRet(c, objs...), nil
}

// pltPie implements pie(x), pie(x, explode) and pie(..., labels): wedges
// are patches, drawn counter-clockwise from the top as in Octave. If the
// values sum to less than 1 a partial pie is drawn.
func pltPie(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	if len(args) < 1 || len(args) > 3 {
		return nil, c.InvalidCall()
	}
	x, ok := pltNum(args[0])
	if !ok || x.isEmpty() {
		return nil, c.Errorf("X must be a numeric vector")
	}
	n := x.n()
	// Every wedge is a polygon plus a label: fail before building them.
	if err := pltCheckData(c, mulInt(n, 4)); err != nil {
		return nil, err
	}
	explode := make([]float64, n)
	var labels []string
	for _, a := range args[1:] {
		if m, ok := pltNum(a); ok {
			if m.n() != n {
				return nil, c.Errorf("XPLODE must have the same size as X")
			}
			explode = m.d
			continue
		}
		ss, ok := pltStrings(a)
		if !ok || len(ss) != n {
			return nil, c.Errorf("LABELS must be a cell array of strings with one entry per element of X")
		}
		labels = ss
	}
	total := 0.0
	for _, v := range x.d {
		if !(v >= 0) || math.IsInf(v, 0) {
			return nil, c.Errorf("X must contain finite non-negative values")
		}
		total += v
	}
	if total == 0 {
		return nil, c.Errorf("X must contain at least one positive value")
	}
	scale := 1.0
	if total > 1 {
		scale = 1 / total
	}
	ax.NewPlot()
	var objs []plot.Object
	start := math.Pi / 2
	for i, v := range x.d {
		frac := v * scale
		sweep := 2 * math.Pi * frac
		mid := start + sweep/2
		ox, oy := 0.0, 0.0
		if explode[i] != 0 {
			ox, oy = 0.1*math.Cos(mid), 0.1*math.Sin(mid)
		}
		seg := max(2, int(math.Ceil(frac*100)))
		xs, ys := []float64{ox}, []float64{oy}
		for k := 0; k <= seg; k++ {
			a := start + sweep*float64(k)/float64(seg)
			xs, ys = append(xs, ox+math.Cos(a)), append(ys, oy+math.Sin(a))
		}
		p := plot.NewPatch(xs, ys)
		if err := pltAdd(c, ax, p); err != nil {
			return nil, err
		}
		label := fmt.Sprintf("%d%%", int(math.Round(frac*100)))
		if labels != nil {
			label = labels[i]
		}
		p.DisplayName = label
		t := plot.NewText(ox+1.15*math.Cos(mid), oy+1.15*math.Sin(mid), label)
		t.HAlign = "center"
		switch cs := math.Cos(mid); {
		case cs > 0.2:
			t.HAlign = "left"
		case cs < -0.2:
			t.HAlign = "right"
		}
		if err := pltAdd(c, ax, t); err != nil {
			return nil, err
		}
		objs = append(objs, p, t)
		start += sweep
	}
	ax.SetAxisMode("equal")
	ax.SetAxisMode("off")
	ax.XAxis.SetLim(-1.5, 1.5)
	ax.YAxis.SetLim(-1.5, 1.5)
	return pltRet(c, objs...), nil
}
