package builtin

// Plotting family: figures, axes management, hold state, output requests
// and the functions that are not available in an embedded interpreter.

import (
	"math"
	"path/filepath"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/value"
)

func pltRegisterFigure(in *interp.Interp) {
	reg(in, pltFigure, "figure")
	reg(in, pltGcf, "gcf")
	reg(in, pltGca, "gca")
	reg(in, pltClf, "clf")
	reg(in, pltCla, "cla")
	reg(in, pltClose, "close")
	reg(in, pltHold, "hold")
	reg(in, pltIsHold, "ishold")
	reg(in, pltSubplot, "subplot")
	reg(in, pltAxesFn, "axes")
	reg(in, pltNewplot, "newplot")
	reg(in, pltShg, "shg", "refresh")
	reg(in, pltIsHandle, "ishandle", "ishghandle", "isfigure", "isaxes")
	reg(in, pltToolkit, "graphics_toolkit")
	reg(in, pltToolkits, "available_graphics_toolkits")
	reg(in, pltPrint, "print", "saveas", "hgsave")
	pltNotAvailable(in, "not available in embedded mode", "ginput", "waitforbuttonpress")
	pltNotAvailable(in, "3-D and this plot type are not implemented yet",
		"plot3", "surf", "mesh", "meshc", "surfc", "contourf", "quiver",
		"surfl", "meshz", "contour3", "quiver3", "scatter3", "bar3", "waterfall", "ribbon")
}

// pltFigure implements figure, figure(n), figure(h) and figure(...,
// name, value, ...).
func pltFigure(c *interp.Call) ([]value.Value, error) {
	st := c.Interp.Plots()
	args := c.Args
	var fig *plot.Figure
	if len(args) > 0 && !value.IsString(args[0]) {
		h, ok := pltScalar(args[0])
		if !ok || h < 1 || h != math.Trunc(h) || h > math.MaxInt32 {
			return nil, c.Errorf("N must be figure handle or figure number")
		}
		if err := pltLimitErr(c, pltState(c).CheckNewFigure(int(h))); err != nil {
			return nil, err
		}
		fig = st.Figure(int(h))
		args = args[1:]
	} else {
		if err := pltLimitErr(c, pltState(c).CheckNewFigure(0)); err != nil {
			return nil, err
		}
		fig = st.NewFigure()
	}
	if len(args)%2 != 0 {
		return nil, c.InvalidCall()
	}
	if err := pltSetPairs(c, fig, args); err != nil {
		return nil, err
	}
	if c.Nargout > 0 {
		return one(num(st.Handle(fig))), nil
	}
	return none(), nil
}

func pltGcf(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 0); err != nil {
		return nil, err
	}
	st := c.Interp.Plots()
	return one(num(st.Handle(st.Gcf()))), nil
}

func pltGca(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 0); err != nil {
		return nil, err
	}
	st := c.Interp.Plots()
	return one(num(st.Handle(st.Gca()))), nil
}

// pltClf implements clf, clf(n) and clf("reset").
func pltClf(c *interp.Call) ([]value.Value, error) {
	st := c.Interp.Plots()
	if err := c.NArgs(0, 2); err != nil {
		return nil, err
	}
	var fig *plot.Figure
	for _, a := range c.Args {
		if s, ok := pltStr(a); ok {
			if !strings.EqualFold(s, "reset") {
				return nil, c.InvalidCall()
			}
			continue
		}
		h, ok := pltScalar(a)
		if !ok {
			return nil, c.InvalidCall()
		}
		obj, ok := pltLookup(st, h)
		f, isFig := obj.(*plot.Figure)
		if !ok || !isFig {
			return nil, c.Errorf("HFIG must be a figure handle")
		}
		fig = f
	}
	if fig == nil {
		fig = st.Clf()
	} else {
		fig.Clear()
	}
	if c.Nargout > 0 {
		return one(num(st.Handle(fig))), nil
	}
	return none(), nil
}

// pltCla implements cla, cla("reset") and cla(hax, ...): the objects of
// the axes are removed; with "reset" the properties are reset as well.
func pltCla(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 2); err != nil {
		return nil, err
	}
	ax, args := pltLeadingAxes(c, c.Args, 0)
	reset := false
	for _, a := range args {
		s, ok := pltStr(a)
		if !ok || !strings.EqualFold(s, "reset") {
			return nil, c.InvalidCall()
		}
		reset = true
	}
	if reset {
		ax.Clear()
	} else {
		ax.Objects = nil
		ax.ColorIndex = 0
	}
	return none(), nil
}

// pltClose implements close, close(n), close([n1 n2]), close("all") and
// close all [force].
func pltClose(c *interp.Call) ([]value.Value, error) {
	st := c.Interp.Plots()
	if err := c.NArgs(0, 2); err != nil {
		return nil, err
	}
	ext := pltExt(c.Interp)
	done := func() ([]value.Value, error) {
		if !st.HasFigures() {
			clear(ext.props)
		}
		if c.Nargout > 0 {
			return one(num(1)), nil
		}
		return none(), nil
	}
	if len(c.Args) == 2 {
		s, ok := pltStr(c.Args[1])
		if !ok || !strings.EqualFold(s, "force") && !strings.EqualFold(s, "hidden") {
			return nil, c.InvalidCall()
		}
	}
	if len(c.Args) == 0 {
		st.CloseCurrent()
		return done()
	}
	if s, ok := pltStr(c.Args[0]); ok {
		switch strings.ToLower(s) {
		case "all":
			st.CloseAll()
			return done()
		case "force":
			st.CloseCurrent()
			return done()
		}
		for _, f := range st.Figures() {
			if f.Name == s {
				st.Close(f.Number)
				return done()
			}
		}
		return nil, c.Errorf("first argument must be \"all\", a figure handle, or a figure name")
	}
	m, ok := pltNum(c.Args[0])
	if !ok {
		return nil, c.Errorf("first argument must be \"all\", a figure handle, or a figure name")
	}
	for _, h := range m.d {
		if h < 1 || h != math.Trunc(h) {
			return nil, c.Errorf("first argument must be \"all\", a figure handle, or a figure name")
		}
		if _, open := st.FigureIfOpen(int(h)); !open {
			return nil, c.Errorf("first argument must be \"all\", a figure handle, or a figure name")
		}
	}
	for _, h := range m.d {
		st.Close(int(h))
	}
	return done()
}

// pltHold implements hold, hold on|off|all|toggle and hold(hax, ...).
func pltHold(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 2); err != nil {
		return nil, err
	}
	ax, args := pltLeadingAxes(c, c.Args, 0)
	switch len(args) {
	case 0:
		ax.Hold = !ax.Hold
	case 1:
		s, ok := pltStr(args[0])
		if !ok {
			return nil, c.Errorf("invalid hold STATE")
		}
		switch strings.ToLower(s) {
		case "on", "all":
			ax.Hold = true
		case "off":
			ax.Hold = false
		case "toggle":
			ax.Hold = !ax.Hold
		default:
			return nil, c.Errorf("invalid hold STATE")
		}
	default:
		return nil, c.InvalidCall()
	}
	return none(), nil
}

func pltIsHold(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 1); err != nil {
		return nil, err
	}
	st := c.Interp.Plots()
	if len(c.Args) == 1 {
		h, ok := pltScalar(c.Args[0])
		if ok {
			switch t := pltPeekObj(st, h).(type) {
			case *plot.Axes:
				return one(boolVal(t.Hold)), nil
			case *plot.Figure:
				return one(boolVal(t.Current != nil && t.Current.Hold)), nil
			}
		}
		return nil, c.Errorf("H must be an axes or figure graphics handle")
	}
	return one(boolVal(st.IsHold())), nil
}

func pltPeekObj(st *plot.State, h float64) any {
	obj, _ := pltPeek(st, h)
	return obj
}

// pltSubplot implements subplot(m, n, p), subplot(mnp), subplot(m, n,
// [p1 p2 ...]), subplot(hax) and trailing property pairs.
func pltSubplot(c *interp.Call) ([]value.Value, error) {
	st := c.Interp.Plots()
	args := c.Args
	var ax *plot.Axes
	ret := func() ([]value.Value, error) {
		if c.Nargout > 0 {
			return one(num(st.Handle(ax))), nil
		}
		return none(), nil
	}
	if len(args) == 0 {
		return nil, c.InvalidCall()
	}
	var rows, cols int
	var index []int
	toInt := func(v value.Value) (int, bool) {
		x, ok := pltScalar(v)
		if !ok || x != math.Trunc(x) || x < 1 || x > 1e6 {
			return 0, false
		}
		return int(x), true
	}
	if len(args) >= 3 && pltIsNum(args[1]) {
		var ok1, ok2 bool
		rows, ok1 = toInt(args[0])
		cols, ok2 = toInt(args[1])
		if !ok1 || !ok2 {
			return nil, c.Errorf("ROWS and COLS must be positive integers")
		}
		m, ok := pltNum(args[2])
		if !ok || m.isEmpty() {
			return nil, c.Errorf("INDEX must be a positive integer or vector of integers")
		}
		for _, x := range m.d {
			if x != math.Trunc(x) || x < 1 || x > float64(rows*cols) {
				return nil, c.Errorf("INDEX value must be >= 1 and <= ROWS*COLS")
			}
			index = append(index, int(x))
		}
		args = args[3:]
	} else {
		h, ok := pltScalar(args[0])
		if !ok {
			return nil, c.InvalidCall()
		}
		if h < 0 {
			obj, ok := pltLookup(st, h)
			a, isAx := obj.(*plot.Axes)
			if !ok || !isAx {
				return nil, c.Errorf("HAX must be an axes handle")
			}
			pltMakeCurrent(st, a)
			ax = a
			return ret()
		}
		if h != math.Trunc(h) || h < 111 || h > 999 {
			return nil, c.Errorf("invalid ROWS, COLS, INDEX specification")
		}
		n := int(h)
		rows, cols = n/100, n/10%10
		p := n % 10
		if cols < 1 || p < 1 || p > rows*cols {
			return nil, c.Errorf("INDEX value must be >= 1 and <= ROWS*COLS")
		}
		index = []int{p}
		args = args[1:]
	}
	// Options: "align", "replace" and property pairs.
	for len(args) > 0 {
		s, ok := pltStr(args[0])
		if !ok {
			return nil, c.InvalidCall()
		}
		if l := strings.ToLower(s); l == "align" || l == "replace" {
			args = args[1:]
			continue
		}
		break
	}
	if len(args)%2 != 0 {
		return nil, c.InvalidCall()
	}
	if err := pltCheckData(c, 1); err != nil {
		return nil, err
	}
	a, err := st.Subplot(rows, cols, index...)
	if err != nil {
		return nil, pltErr(c, err)
	}
	ax = a
	if err := pltSetPairs(c, ax, args); err != nil {
		return nil, err
	}
	return ret()
}

// pltMakeCurrent makes ax and its figure current.
func pltMakeCurrent(st *plot.State, ax *plot.Axes) {
	if f := st.Owner(ax); f != nil {
		st.Figure(f.Number)
		f.Current = ax
	}
}

// pltAxesFn implements axes (new axes filling the figure), axes(hax)
// (make current) and axes(name, value, ...).
func pltAxesFn(c *interp.Call) ([]value.Value, error) {
	st := c.Interp.Plots()
	args := c.Args
	var ax *plot.Axes
	if len(args) > 0 && !value.IsString(args[0]) {
		h, ok := pltScalar(args[0])
		if !ok {
			return nil, c.InvalidCall()
		}
		obj, _ := pltLookup(st, h)
		switch t := obj.(type) {
		case *plot.Axes:
			if len(args) != 1 {
				return nil, c.InvalidCall()
			}
			pltMakeCurrent(st, t)
			ax, args = t, nil
		case *plot.Figure:
			if err := pltLimitErr(c, pltState(c).CheckPoints(t)); err != nil {
				return nil, err
			}
			ax = t.AddAxes(plot.NewAxes())
			args = args[1:]
		default:
			return nil, c.Errorf("H must be an axes or figure handle")
		}
	} else {
		if err := pltCheckData(c, 1); err != nil {
			return nil, err
		}
		ax = st.Gcf().AddAxes(plot.NewAxes())
	}
	if len(args)%2 != 0 {
		return nil, c.InvalidCall()
	}
	if err := pltSetPairs(c, ax, args); err != nil {
		return nil, err
	}
	if c.Nargout > 0 {
		return one(num(st.Handle(ax))), nil
	}
	return none(), nil
}

// pltNewplot prepares the current axes for a new plot (honouring hold) and
// returns their handle.
func pltNewplot(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 1); err != nil {
		return nil, err
	}
	ax, _ := pltLeadingAxes(c, c.Args, 0)
	ax.NewPlot()
	if c.Nargout > 0 {
		return one(num(c.Interp.Plots().Handle(ax))), nil
	}
	return none(), nil
}

// pltShg implements shg and refresh: the host shows figures, so there is
// nothing to do beyond flagging the current figure for redisplay.
func pltShg(c *interp.Call) ([]value.Value, error) {
	st := c.Interp.Plots()
	if st.HasFigures() {
		st.MarkDirty(st.CurrentFigure())
	}
	return none(), nil
}

// pltIsHandle implements ishandle, ishghandle, isfigure and isaxes
// element-wise.
func pltIsHandle(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	st := c.Interp.Plots()
	m, ok := pltNum(c.Args[0])
	if !ok {
		a, isArr := c.Args[0].(*value.Array)
		if !isArr {
			return one(boolVal(false)), nil
		}
		return one(value.Zeros(value.Logical, a.Dims()...)), nil
	}
	out := make([]bool, m.n())
	for i, h := range m.d {
		if m.im != nil && m.im[i] != 0 {
			continue
		}
		if h == 0 && c.Name != "isfigure" && c.Name != "isaxes" {
			out[i] = true // the root object
			continue
		}
		obj, found := pltPeek(st, h)
		if !found {
			continue
		}
		switch c.Name {
		case "isfigure":
			_, out[i] = obj.(*plot.Figure)
		case "isaxes":
			_, out[i] = obj.(*plot.Axes)
		default:
			out[i] = true
		}
	}
	return one(value.New([]int{m.r, m.c}, out)), nil
}

const pltToolkitName = "goctave"

func pltToolkit(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 2); err != nil {
		return nil, err
	}
	for _, a := range c.Args {
		s, ok := pltStr(a)
		if !ok {
			continue // a figure handle
		}
		if s != pltToolkitName {
			return nil, c.Errorf("%s toolkit is not available", s)
		}
	}
	if len(c.Args) == 0 || c.Nargout > 0 {
		return one(str(pltToolkitName)), nil
	}
	return none(), nil
}

func pltToolkits(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 0); err != nil {
		return nil, err
	}
	return one(value.CellOfStrings([]string{pltToolkitName})), nil
}

// pltPrint implements print, saveas and hgsave. No file is written: the
// request is passed to the host hook (SetPlotPrintHook) or queued for
// PlotPrintRequests, and the figure is flagged for redisplay.
func pltPrint(c *interp.Call) ([]value.Value, error) {
	st := c.Interp.Plots()
	args := c.Args
	req := PlotPrintRequest{}
	var fig *plot.Figure
	if len(args) > 0 {
		if h, ok := pltScalar(args[0]); ok {
			obj, found := pltLookup(st, h)
			if !found {
				return nil, c.Errorf("invalid graphics handle")
			}
			f, isFig := obj.(*plot.Figure)
			if !isFig {
				f = pltOwner(st, obj)
			}
			if f == nil {
				return nil, c.Errorf("invalid graphics handle")
			}
			fig = f
			args = args[1:]
		}
	}
	for i, a := range args {
		s, ok := pltStr(a)
		if !ok {
			return nil, c.Errorf("arguments must be strings")
		}
		switch {
		case c.Name == "print" && strings.HasPrefix(s, "-d"):
			req.Device = strings.ToLower(s[2:])
		case c.Name == "print" && strings.HasPrefix(s, "-"):
			req.Options = append(req.Options, s)
		case req.File == "":
			req.File = s
		case c.Name == "saveas" && i == len(args)-1:
			req.Device = strings.ToLower(s)
		default:
			return nil, c.InvalidCall()
		}
	}
	if c.Name != "print" && req.File == "" {
		return nil, c.InvalidCall()
	}
	if fig == nil {
		if !st.HasFigures() {
			return nil, c.Errorf("no figure to print")
		}
		fig = st.CurrentFigure()
	}
	if req.Device == "" {
		req.Device = strings.ToLower(strings.TrimPrefix(filepath.Ext(req.File), "."))
		if req.Device == "jpeg" {
			req.Device = "jpg"
		}
	}
	if c.Name == "hgsave" && req.Device == "" {
		req.Device = "ofig"
	}
	req.Figure = fig.Number
	st.MarkDirty(fig)
	ext := pltExt(c.Interp)
	if ext.hook != nil {
		if err := ext.hook(req); err != nil {
			return nil, c.Errorf("%v", err)
		}
		return none(), nil
	}
	ext.prints = append(ext.prints, req)
	return none(), nil
}
