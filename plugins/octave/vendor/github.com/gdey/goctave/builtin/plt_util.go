package builtin

// Plotting family (prefix plt): shared helpers. The built-ins translate
// Octave plotting calls into the object model of package plot, which the
// host renders (plot/svg or its own toolkit). Nothing here draws or writes
// files.

import (
	"errors"
	"math"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/value"
)

func init() { addFamily(registerPlt) }

func registerPlt(in *interp.Interp) {
	pltRegisterFigure(in)
	pltRegisterLines(in)
	pltRegisterBars(in)
	pltRegisterAxes(in)
	pltRegisterImages(in)
	pltRegisterProps(in)
}

// pltHostKey is the interp.HostData key of the family's per-interpreter
// state.
const pltHostKey = "plt.state"

// PlotPrintRequest records one call of print, saveas or hgsave. The
// interpreter never writes files itself: the host application decides what
// to do with the request (render the figure with plot/svg and store it,
// offer a download, ignore it, ...).
type PlotPrintRequest struct {
	// Figure is the number of the figure to output.
	Figure int
	// File is the requested file name; it may be empty.
	File string
	// Device is the output format in lower case without the "-d" prefix
	// ("svg", "png", "pdf", ...), taken from a -dDEVICE option, the format
	// argument of saveas, or else the file extension; "" if unknown.
	Device string
	// Options are the remaining options verbatim ("-r300", "-S640,480").
	Options []string
}

// pltExtra is the per-interpreter state of the plotting family.
type pltExtra struct {
	// props holds property values that are accepted but have no
	// counterpart in the plot model (UserData, FontName, ...), per object.
	props  map[any]map[string]value.Value
	prints []PlotPrintRequest
	hook   func(PlotPrintRequest) error
}

func pltExt(in *interp.Interp) *pltExtra {
	if e, ok := in.HostData(pltHostKey).(*pltExtra); ok {
		return e
	}
	e := &pltExtra{props: map[any]map[string]value.Value{}}
	in.SetHostData(pltHostKey, e)
	return e
}

// SetPlotPrintHook installs fn to be called for every print / saveas /
// hgsave request of the interpreter. An error returned by fn becomes the
// error of the Octave call. Without a hook the requests are queued; see
// PlotPrintRequests.
func SetPlotPrintHook(in *interp.Interp, fn func(PlotPrintRequest) error) {
	pltExt(in).hook = fn
}

// PlotPrintRequests returns the print requests queued since the last call
// and empties the queue. Requests are only queued while no hook is set.
func PlotPrintRequests(in *interp.Interp) []PlotPrintRequest {
	e := pltExt(in)
	out := e.prints
	e.prints = nil
	return out
}

// ----- numeric arguments -----

// pltMat is a real 2-D numeric argument in column-major order. im holds the
// imaginary parts of a complex argument.
type pltMat struct {
	r, c int
	d    []float64
	im   []float64
}

func (m pltMat) n() int        { return len(m.d) }
func (m pltMat) isVec() bool   { return m.r == 1 || m.c == 1 }
func (m pltMat) isEmpty() bool { return len(m.d) == 0 }

func (m pltMat) col(j int) []float64 { return m.d[j*m.r : (j+1)*m.r] }

func (m pltMat) row(i int) []float64 {
	out := make([]float64, m.c)
	for j := range out {
		out[j] = m.d[j*m.r+i]
	}
	return out
}

// cols returns the series of the matrix: the vector itself, or one slice
// per column.
func (m pltMat) cols() [][]float64 {
	if m.isVec() || m.isEmpty() {
		return [][]float64{m.d}
	}
	out := make([][]float64, m.c)
	for j := range out {
		out[j] = m.col(j)
	}
	return out
}

// pltNum converts a numeric or logical array of at most two dimensions
// (integer and logical data become double). ok is false for anything else.
func pltNum(v value.Value) (m pltMat, ok bool) {
	a, isArr := v.(*value.Array)
	if !isArr || a.Class() == value.Char {
		return m, false
	}
	if !a.Class().IsNumeric() && a.Class() != value.Logical {
		return m, false
	}
	d := a.Dims()
	if len(d) != 2 {
		return m, false
	}
	m.r, m.c = d[0], d[1]
	if a.IsComplex() {
		zs := a.Complex128s()
		m.d, m.im = make([]float64, len(zs)), make([]float64, len(zs))
		for i, z := range zs {
			m.d[i], m.im[i] = real(z), imag(z)
		}
		return m, true
	}
	m.d = a.Float64s()
	return m, true
}

// pltIsNum reports whether v is numeric data (not a string, cell, ...).
func pltIsNum(v value.Value) bool {
	_, ok := pltNum(v)
	return ok
}

func pltSeq(n int) []float64 {
	x := make([]float64, n)
	for i := range x {
		x[i] = float64(i + 1)
	}
	return x
}

// pltPairs matches x and y data the way plot does and returns one (x, y)
// pair per line: vector against vector, a vector against the columns (or
// rows) of a matrix, or matrices column by column.
func pltPairs(c *interp.Call, x, y pltMat) (xs, ys [][]float64, err error) {
	switch {
	case x.isEmpty() && y.isEmpty():
		return [][]float64{nil}, [][]float64{nil}, nil
	case x.isVec() && y.isVec():
		if x.n() != y.n() {
			return nil, nil, c.Errorf("vector lengths must match")
		}
		return [][]float64{x.d}, [][]float64{y.d}, nil
	case x.isVec():
		switch x.n() {
		case y.r:
			for j := 0; j < y.c; j++ {
				xs, ys = append(xs, x.d), append(ys, y.col(j))
			}
		case y.c:
			for i := 0; i < y.r; i++ {
				xs, ys = append(xs, x.d), append(ys, y.row(i))
			}
		default:
			return nil, nil, c.Errorf("matrix dimensions must match")
		}
	case y.isVec():
		switch y.n() {
		case x.r:
			for j := 0; j < x.c; j++ {
				xs, ys = append(xs, x.col(j)), append(ys, y.d)
			}
		case x.c:
			for i := 0; i < x.r; i++ {
				xs, ys = append(xs, x.row(i)), append(ys, y.d)
			}
		default:
			return nil, nil, c.Errorf("matrix dimensions must match")
		}
	default:
		if x.r != y.r || x.c != y.c {
			return nil, nil, c.Errorf("matrix dimensions must match")
		}
		for j := 0; j < y.c; j++ {
			xs, ys = append(xs, x.col(j)), append(ys, y.col(j))
		}
	}
	return xs, ys, nil
}

// pltSingle is pltPairs for a lone y argument: complex data plot real
// against imaginary parts, a vector plots against its index and a matrix
// plots its columns against the row index.
func pltSingle(y pltMat) (xs, ys [][]float64) {
	if y.im != nil {
		re, im := y, y
		im.d, im.im, re.im = y.im, nil, nil
		if y.isVec() || y.isEmpty() {
			return [][]float64{re.d}, [][]float64{im.d}
		}
		return re.cols(), im.cols()
	}
	if y.isVec() || y.isEmpty() {
		return [][]float64{pltSeq(y.n())}, [][]float64{y.d}
	}
	for j := 0; j < y.c; j++ {
		xs, ys = append(xs, pltSeq(y.r)), append(ys, y.col(j))
	}
	return xs, ys
}

// ----- handles -----

// pltPeek resolves a handle without changing the dirty state of its
// figure.
func pltPeek(st *plot.State, h float64) (any, bool) {
	if math.IsNaN(h) || math.IsInf(h, 0) {
		return nil, false
	}
	if h >= 1 && h == math.Trunc(h) {
		f, ok := st.FigureIfOpen(int(h))
		if !ok {
			return nil, false
		}
		return f, true
	}
	if h >= 0 {
		return nil, false
	}
	wasDirty := map[int]bool{}
	for _, f := range st.Dirty() {
		wasDirty[f.Number] = true
	}
	obj, ok := st.Lookup(h)
	for _, f := range st.Dirty() {
		if !wasDirty[f.Number] {
			st.MarkClean(f)
		}
	}
	if !ok {
		return nil, false
	}
	// A handle outlives its object when the object was removed from its
	// axes; such handles are stale.
	if !pltAlive(st, obj) {
		return nil, false
	}
	return obj, true
}

// pltAlive reports whether obj still belongs to an open figure.
func pltAlive(st *plot.State, obj any) bool {
	return pltOwner(st, obj) != nil
}

// pltOwner is State.Owner extended to the label and colorbar pseudo
// objects this family hands out handles for.
func pltOwner(st *plot.State, obj any) *plot.Figure {
	if f := st.Owner(obj); f != nil {
		return f
	}
	if ax := pltOwnerAxes(st, obj); ax != nil {
		return st.Owner(ax)
	}
	return nil
}

// pltOwnerAxes returns the axes a label, legend, colorbar or series
// belongs to.
func pltOwnerAxes(st *plot.State, obj any) *plot.Axes {
	for _, f := range st.Figures() {
		for _, a := range f.Axes {
			switch obj {
			case any(&a.Title), any(&a.XAxis.Label), any(&a.YAxis.Label), any(&a.ZAxis.Label),
				any(&a.Colorbar), any(&a.Legend):
				return a
			}
			for _, o := range a.Objects {
				if any(o) == obj {
					return a
				}
			}
		}
	}
	return nil
}

// pltLookup resolves a handle for modification and marks its figure dirty.
func pltLookup(st *plot.State, h float64) (any, bool) {
	obj, ok := pltPeek(st, h)
	if !ok {
		return nil, false
	}
	if f := pltOwner(st, obj); f != nil {
		st.MarkDirty(f)
	}
	return obj, true
}

// pltScalar returns v as a real scalar.
func pltScalar(v value.Value) (float64, bool) {
	m, ok := pltNum(v)
	if !ok || m.n() != 1 || m.im != nil {
		return 0, false
	}
	return m.d[0], true
}

// pltLeadingAxes strips a leading axes handle from args. minRest is the
// number of arguments that must remain for the first one to be taken as a
// handle (1 for plot-like functions, where a lone scalar is data). Without
// a handle the current axes are returned (and created if needed).
func pltLeadingAxes(c *interp.Call, args []value.Value, minRest int) (*plot.Axes, []value.Value) {
	st := c.Interp.Plots()
	if len(args) > minRest {
		if h, ok := pltScalar(args[0]); ok && h < 0 {
			if obj, ok := pltPeek(st, h); ok {
				if ax, ok := obj.(*plot.Axes); ok {
					st.MarkDirty(st.Owner(ax))
					return ax, args[1:]
				}
			}
		}
	}
	return st.Gca(), args
}

func pltHandles(st *plot.State, objs []plot.Object) value.Value {
	hs := make([]float64, len(objs))
	for i, o := range objs {
		hs[i] = st.Handle(o)
	}
	if len(hs) == 1 {
		return value.Scalar(hs[0])
	}
	return value.Matrix(len(hs), 1, hs)
}

// pltRet returns the handles when an output was requested.
func pltRet(c *interp.Call, objs ...plot.Object) []value.Value {
	if c.Nargout < 1 {
		return nil
	}
	return one(pltHandles(c.Interp.Plots(), objs))
}

// ----- strings and colours -----

func pltStr(v value.Value) (string, bool) {
	if v == nil || !value.IsString(v) {
		return "", false
	}
	if d := v.Dims(); len(d) != 2 || d[0] > 1 {
		return "", false
	}
	s, err := value.StringValue(v)
	return s, err == nil
}

// pltText converts a text argument to a string: a char row, a char matrix
// or cellstr (lines joined with newlines) or a number.
func pltText(c *interp.Call, v value.Value) (string, error) {
	switch t := v.(type) {
	case *value.Cell:
		ss, err := value.CellStrings(t)
		if err != nil {
			return "", c.Errorf("STRING must be a string or cell array of strings")
		}
		return strings.Join(ss, "\n"), nil
	case *value.Array:
		if t.Class() == value.Char {
			if t.Dims()[0] <= 1 {
				s, _ := value.StringValue(t)
				return s, nil
			}
			rows, err := value.CharRows(t)
			if err != nil {
				return "", c.Errorf("STRING must be a string or cell array of strings")
			}
			for i := range rows {
				rows[i] = strings.TrimRight(rows[i], " ")
			}
			return strings.Join(rows, "\n"), nil
		}
		if t.Numel() == 1 && !t.IsComplex() {
			return plot.FormatNumber(t.Float(0)), nil
		}
		if t.Numel() == 0 {
			return "", nil
		}
	}
	return "", c.Errorf("STRING must be a string or cell array of strings")
}

// pltStrings converts a cellstr, char matrix or numeric vector to a list of
// strings (tick labels, legend entries).
func pltStrings(v value.Value) ([]string, bool) {
	switch t := v.(type) {
	case *value.Cell:
		out := make([]string, 0, t.Numel())
		for _, e := range t.Elems() {
			s, ok := pltStringsElem(e)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	case *value.Array:
		if t.Class() == value.Char {
			if t.Numel() == 0 {
				return []string{}, true
			}
			rows, err := value.CharRows(t)
			if err != nil {
				return nil, false
			}
			for i := range rows {
				rows[i] = strings.TrimRight(rows[i], " ")
			}
			if len(rows) == 1 && strings.Contains(rows[0], "|") {
				return strings.Split(rows[0], "|"), true
			}
			return rows, true
		}
		if m, ok := pltNum(v); ok {
			out := make([]string, m.n())
			for i, x := range m.d {
				out[i] = plot.FormatNumber(x)
			}
			return out, true
		}
	}
	return nil, false
}

func pltStringsElem(e value.Value) (string, bool) {
	if s, ok := pltStr(e); ok {
		return s, true
	}
	if x, ok := pltScalar(e); ok {
		return plot.FormatNumber(x), true
	}
	if a, ok := e.(*value.Array); ok && a.Numel() == 0 {
		return "", true
	}
	return "", false
}

// pltColor converts a colour argument: a name, hex string or [r g b].
func pltColor(v value.Value) (plot.Color, bool) {
	if s, ok := pltStr(v); ok {
		col, err := plot.ParseColor(s)
		return col, err == nil
	}
	if m, ok := pltNum(v); ok && m.n() == 3 && m.im == nil {
		col, err := plot.ColorFromTriple(m.d)
		return col, err == nil
	}
	return plot.Color{}, false
}

// pltColorsFromMat converts an N x 3 matrix to colours.
func pltColorsFromMat(m pltMat) ([]plot.Color, bool) {
	if m.c != 3 || m.im != nil {
		return nil, false
	}
	out := make([]plot.Color, m.r)
	for i := range out {
		col, err := plot.ColorFromTriple([]float64{m.d[i], m.d[m.r+i], m.d[2*m.r+i]})
		if err != nil {
			return nil, false
		}
		out[i] = col
	}
	return out, true
}

func pltColorsValue(cs []plot.Color) value.Value {
	n := len(cs)
	d := make([]float64, 3*n)
	for i, col := range cs {
		d[i], d[n+i], d[2*n+i] = col.R, col.G, col.B
	}
	return value.Matrix(n, 3, d)
}

// pltErr converts an error of package plot into an Octave-style error of
// the calling function.
func pltErr(c *interp.Call, err error) error {
	if err == nil {
		return nil
	}
	var pe *plot.PropertyError
	if errors.As(err, &pe) {
		switch {
		case errors.Is(pe.Kind, plot.ErrUnknownProperty):
			return c.Errorf("unknown %s property %s", pe.Object, pe.Name)
		case errors.Is(pe.Kind, plot.ErrReadOnlyProperty):
			return c.Errorf("%s property %s is read-only", pe.Object, pe.Name)
		}
		return c.Errorf("invalid value for %s property \"%s\"", pe.Object, pe.Name)
	}
	return c.Errorf("%s", strings.TrimPrefix(err.Error(), "plot: "))
}

// pltNotAvailable registers names that always fail with msg.
func pltNotAvailable(in *interp.Interp, msg string, names ...string) {
	for _, n := range names {
		in.Register(n, func(c *interp.Call) ([]value.Value, error) {
			return nil, c.Errorf("%s", msg)
		})
	}
}

// pltState returns the figure manager of the interpreter with the figure
// limits of the evaluation (Limits.MaxFigures, Limits.MaxPlotPoints)
// installed.
func pltState(c *interp.Call) *plot.State {
	st := c.Interp.Plots()
	l := c.Interp.Limits()
	st.SetLimits(plot.Limits{MaxFigures: l.MaxFigures, MaxPoints: l.MaxPlotPoints})
	return st
}

// pltLimitErr converts a figure limit error into the error of the
// built-in ("plot: too many points for this figure (limit N)"); other
// errors are returned unchanged.
func pltLimitErr(c *interp.Call, err error) error {
	var le *plot.LimitError
	if errors.As(err, &le) {
		e := interp.LimitError(interp.ErrFigureLimit, "%s: %s", c.Name, le.Error())
		e.Identifier = "Octave:plot-limit"
		return e
	}
	return err
}

// pltAdd adds objects to ax unless that would exceed the point limit of
// the figure.
func pltAdd(c *interp.Call, ax *plot.Axes, objs ...plot.Object) error {
	// Figure data lives outside the workspaces: charge it to the memory
	// budget when it is created (two coordinates per point).
	pts := 0
	for _, o := range objs {
		if o != nil {
			pts += plot.Points(o)
		}
	}
	if err := allocN(pts, 2*szFloat); err != nil {
		return err
	}
	return pltLimitErr(c, pltState(c).Add(ax, objs...))
}

// pltCheckData fails when n more data points do not fit in the current
// figure; plotting built-ins call it before copying their arguments.
func pltCheckData(c *interp.Call, n int) error {
	return pltLimitErr(c, pltState(c).CheckData(n))
}
