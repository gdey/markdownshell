package builtin

// Plotting family: axes decoration and limits (title, labels, legend, grid,
// box, axis, xlim / ylim, ticks), colour limits, colormaps and the colorbar.

import (
	"math"
	"sort"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/value"
)

func pltRegisterAxes(in *interp.Interp) {
	reg(in, pltLabelFn, "title", "xlabel", "ylabel", "zlabel")
	reg(in, pltLegend, "legend")
	reg(in, pltGrid, "grid")
	reg(in, pltBox, "box")
	reg(in, pltAxis, "axis")
	reg(in, pltLim, "xlim", "ylim")
	reg(in, pltTicks, "xticks", "yticks")
	reg(in, pltTickLabelsFn, "xticklabels", "yticklabels")
	reg(in, pltCaxis, "caxis", "clim")
	reg(in, pltColormapFn, "colormap")
	reg(in, pltColorbarFn, "colorbar")
	reg(in, pltColorOrderFn, "colororder")
	for _, name := range plot.ColormapNames() {
		reg(in, pltNamedColormap, name)
	}
	reg(in, pltRgb2Hsv, "rgb2hsv")
	reg(in, pltHsv2Rgb, "hsv2rgb")
	reg(in, pltRgb2Gray, "rgb2gray")
}

// pltLabelFn implements title, xlabel, ylabel and zlabel: NAME(str),
// NAME(str, prop, value, ...), NAME(hax, str, ...). The label handle is
// returned when an output is requested.
func pltLabelFn(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	if len(args) == 0 || len(args)%2 != 1 {
		return nil, c.InvalidCall()
	}
	s, err := pltText(c, args[0])
	if err != nil {
		return nil, err
	}
	l := pltAxesLabel(ax, c.Name)
	*l = plot.Label{Text: s}
	if err := pltSetPairs(c, l, args[1:]); err != nil {
		return nil, err
	}
	if c.Nargout > 0 {
		return one(num(c.Interp.Plots().Handle(l))), nil
	}
	return none(), nil
}

// pltLegend implements legend: labels as strings, a cellstr or a char
// matrix, "location" / other property pairs, and the commands
// off / hide / show / toggle / boxon / boxoff.
func pltLegend(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	lg := &ax.Legend
	ret := func() ([]value.Value, error) {
		if c.Nargout > 0 {
			return one(num(c.Interp.Plots().Handle(lg))), nil
		}
		return none(), nil
	}
	// legend(h, ...) with a vector of object handles: the labels apply
	// to those objects in order.
	var targets []plot.Object
	if len(args) > 1 {
		if m, ok := pltNum(args[0]); ok && !m.isEmpty() {
			for _, h := range m.d {
				obj, found := pltPeek(c.Interp.Plots(), h)
				o, isObj := obj.(plot.Object)
				if !found || !isObj {
					return nil, c.Errorf("invalid graphics handle in first argument")
				}
				targets = append(targets, o)
			}
			args = args[1:]
		}
	}
	// A leading command word, alone or followed by property pairs.
	command := ""
	if len(args)%2 == 1 {
		if s, ok := pltStr(args[0]); ok {
			switch l := strings.ToLower(s); l {
			case "off", "hide", "show", "toggle", "boxon", "boxoff", "left", "right":
				if len(args) == 1 || pltIsLegendProp(lg, args[1]) {
					command = l
					args = args[1:]
				}
			}
		}
	}
	var labels []string
	i := 0
	for ; i < len(args); i++ {
		a := args[i]
		if s, ok := pltStr(a); ok {
			if i+1 < len(args) && pltIsLegendProp(lg, a) {
				break
			}
			labels = append(labels, s)
			continue
		}
		ss, ok := pltStrings(a)
		if !ok || pltIsNum(a) {
			return nil, c.Errorf("expecting argument to be a character string or cell array of strings")
		}
		labels = append(labels, ss...)
	}
	props := args[i:]
	if len(props)%2 != 0 {
		return nil, c.InvalidCall()
	}
	for k := 0; k < len(props); k += 2 {
		name, ok := pltStr(props[k])
		if !ok {
			return nil, c.Errorf("property names must be strings")
		}
		switch strings.ToLower(name) {
		case "location":
			loc, ok := pltStr(props[k+1])
			loc = strings.ToLower(loc)
			valid := false
			for _, l := range plot.LegendLocations() {
				valid = valid || l == loc
			}
			if !ok || !valid {
				return nil, c.Errorf("unrecognized legend location")
			}
			lg.Location = loc
		case "orientation":
			o, _ := pltStr(props[k+1])
			if o = strings.ToLower(o); o != "vertical" && o != "horizontal" {
				return nil, c.Errorf("unrecognized legend orientation")
			}
		default:
			if err := pltSetProp(c, lg, name, props[k+1]); err != nil {
				return nil, err
			}
		}
	}
	switch command {
	case "":
	case "off", "hide":
		lg.Visible = false
		return ret()
	case "toggle":
		lg.Visible = !lg.Visible
		return ret()
	case "boxon", "boxoff":
		lg.Box = command == "boxon"
		return ret()
	case "left", "right":
		return ret() // text placement relative to the key: not modelled
	}
	if len(targets) > 0 {
		for k, o := range targets {
			if k < len(labels) {
				o.Meta().DisplayName = labels[k]
			}
		}
		lg.Entries = nil
		lg.Visible = true
		return ret()
	}
	if len(labels) > 0 {
		lg.Entries = labels
		lg.Visible = true
		if n := len(ax.LegendItems()); n < len(labels) {
			if n == 0 {
				c.Interp.Warn("", "legend: plot data is empty; setting key labels has no effect")
			} else {
				c.Interp.Warn("", "legend: ignoring extra labels")
			}
		}
		return ret()
	}
	lg.Visible = true
	return ret()
}

// pltIsLegendProp reports whether v names a legend property (the start of
// the name/value pairs of a legend call).
func pltIsLegendProp(lg *plot.Legend, v value.Value) bool {
	s, ok := pltStr(v)
	if !ok {
		return false
	}
	l := strings.ToLower(s)
	return l == "location" || l == "orientation" || plot.HasProperty(lg, l) && l != "string"
}

// pltOnOff parses the state argument of grid / box style commands.
func pltOnOff(c *interp.Call, args []value.Value, cur bool) (bool, error) {
	if len(args) == 0 {
		return !cur, nil
	}
	if s, ok := pltStr(args[0]); ok {
		switch strings.ToLower(s) {
		case "on":
			return true, nil
		case "off":
			return false, nil
		case "toggle":
			return !cur, nil
		}
	} else if x, ok := pltScalar(args[0]); ok {
		return x != 0, nil
	}
	return false, c.Errorf("argument must be \"on\" or \"off\"")
}

// pltGrid implements grid, grid on|off, grid minor [on|off] and
// grid(hax, ...).
func pltGrid(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	if len(args) > 2 {
		return nil, c.InvalidCall()
	}
	major := ax.XAxis.Grid || ax.YAxis.Grid
	minor := ax.XAxis.MinorGrid || ax.YAxis.MinorGrid
	if len(args) > 0 {
		if s, ok := pltStr(args[0]); ok && strings.EqualFold(s, "minor") {
			on, err := pltOnOff(c, args[1:], minor)
			if err != nil {
				return nil, c.Errorf("valid options are \"on\", \"off\", or \"minor\"")
			}
			ax.XAxis.MinorGrid, ax.YAxis.MinorGrid = on, on
			return none(), nil
		}
	}
	if len(args) == 2 {
		return nil, c.InvalidCall()
	}
	on, err := pltOnOff(c, args, major)
	if err != nil {
		return nil, c.Errorf("valid options are \"on\", \"off\", or \"minor\"")
	}
	ax.XAxis.Grid, ax.YAxis.Grid = on, on
	if !on {
		ax.XAxis.MinorGrid, ax.YAxis.MinorGrid = false, false
	}
	return none(), nil
}

// pltBox implements box, box on|off and box(hax, ...).
func pltBox(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	if len(args) > 1 {
		return nil, c.InvalidCall()
	}
	on, err := pltOnOff(c, args, ax.Box)
	if err != nil {
		return nil, err
	}
	ax.Box = on
	return none(), nil
}

// pltAxis implements axis: no argument returns the limits; a 2-, 4- or
// 6-element vector sets them (Inf leaves an end automatic); option strings
// select equal / square / tight / auto / ij / xy / on / off / image /
// normal / manual and several others that are accepted without effect.
func pltAxis(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	limits := func() []value.Value {
		xl, yl := ax.Limits()
		return one(value.Row(xl[0], xl[1], yl[0], yl[1]))
	}
	if len(args) == 0 {
		return limits(), nil
	}
	for _, a := range args {
		if s, ok := pltStr(a); ok {
			for _, opt := range strings.Fields(strings.ToLower(s)) {
				if ax.SetAxisMode(opt) {
					continue
				}
				switch {
				case opt == "fill", opt == "vis3d", opt == "tic", opt == "label", opt == "nolabel",
					opt == "padded", opt == "tickaligned", opt == "auto[xyz]":
				case strings.HasPrefix(opt, "tic") && strings.Trim(opt[3:], "xyz") == "",
					strings.HasPrefix(opt, "label") && strings.Trim(opt[5:], "xyz") == "":
				case strings.HasPrefix(opt, "auto") && strings.Trim(opt[4:], "xyz") == "":
					if strings.Contains(opt[4:], "x") {
						ax.XAxis.LimMode = plot.Auto
					}
					if strings.Contains(opt[4:], "y") {
						ax.YAxis.LimMode = plot.Auto
					}
				default:
					return nil, c.Errorf("unknown option '%s'", opt)
				}
			}
			continue
		}
		m, ok := pltNum(a)
		if !ok || m.im != nil {
			return nil, c.Errorf("expecting no args, or a numeric vector with 2, 4, or 6 elements")
		}
		if n := m.n(); n != 2 && n != 4 && n != 6 {
			return nil, c.Errorf("expecting no args, or a numeric vector with 2, 4, or 6 elements")
		}
		for k := 0; k+1 < m.n(); k += 2 {
			lo, hi := m.d[k], m.d[k+1]
			if math.IsNaN(lo) || math.IsNaN(hi) || !(lo < hi) {
				return nil, c.Errorf("limits(%d) must be less than limits(%d)", k+1, k+2)
			}
		}
		ax.XAxis.SetLim(m.d[0], m.d[1])
		if m.n() >= 4 {
			ax.YAxis.SetLim(m.d[2], m.d[3])
		}
		ax.Tight = false
	}
	if c.Nargout > 0 {
		return limits(), nil
	}
	return none(), nil
}

func pltAxisOf(c *interp.Call, ax *plot.Axes) *plot.Axis {
	if c.Name[0] == 'y' {
		return &ax.YAxis
	}
	return &ax.XAxis
}

// pltLim implements xlim and ylim: query, set from a 2-vector and
// "auto" / "manual" / "mode".
func pltLim(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	axis := pltAxisOf(c, ax)
	cur := func() [2]float64 {
		xl, yl := ax.Limits()
		if axis == &ax.YAxis {
			return yl
		}
		return xl
	}
	switch len(args) {
	case 0:
		l := cur()
		return one(value.Row(l[0], l[1])), nil
	case 1:
	default:
		return nil, c.InvalidCall()
	}
	if s, ok := pltStr(args[0]); ok {
		switch strings.ToLower(s) {
		case "auto":
			axis.LimMode = plot.Auto
		case "manual":
			l := cur()
			axis.SetLim(l[0], l[1])
		case "mode":
			return one(str(axis.LimMode.String())), nil
		default:
			return nil, c.Errorf("invalid mode <%s>", s)
		}
		return none(), nil
	}
	m, ok := pltNum(args[0])
	if !ok || m.n() != 2 || m.im != nil {
		return nil, c.Errorf("LIMITS must be a 2-element vector")
	}
	if math.IsNaN(m.d[0]) || math.IsNaN(m.d[1]) || !(m.d[0] < m.d[1]) {
		return nil, c.Errorf("axis limits must be increasing")
	}
	axis.SetLim(m.d[0], m.d[1])
	return none(), nil
}

func pltAxisView(c *interp.Call, ax *plot.Axes) plot.AxisView {
	xv, yv := ax.Views(0, 0)
	if c.Name[0] == 'y' {
		return yv
	}
	return xv
}

// pltTicks implements xticks and yticks: query, set and "auto" / "manual" /
// "mode".
func pltTicks(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	axis := pltAxisOf(c, ax)
	switch len(args) {
	case 0:
		return one(pltTickValues(pltAxisView(c, ax))), nil
	case 1:
	default:
		return nil, c.InvalidCall()
	}
	if s, ok := pltStr(args[0]); ok {
		switch strings.ToLower(s) {
		case "auto":
			axis.TickMode = plot.Auto
		case "manual":
			axis.TickMode = plot.Manual
		case "mode":
			return one(str(axis.TickMode.String())), nil
		default:
			return nil, c.Errorf("MODE must be \"auto\" or \"manual\"")
		}
		return none(), nil
	}
	m, ok := pltNum(args[0])
	if !ok || m.im != nil {
		return nil, c.Errorf("TICKS must be numeric")
	}
	t := append([]float64(nil), m.d...)
	sort.Float64s(t)
	axis.SetTicks(t)
	return none(), nil
}

// pltTickLabelsFn implements xticklabels and yticklabels.
func pltTickLabelsFn(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	axis := pltAxisOf(c, ax)
	switch len(args) {
	case 0:
		return one(pltTickLabels(pltAxisView(c, ax))), nil
	case 1:
	default:
		return nil, c.InvalidCall()
	}
	if s, ok := pltStr(args[0]); ok {
		switch strings.ToLower(s) {
		case "auto":
			axis.TickLabelMode = plot.Auto
			return none(), nil
		case "manual":
			axis.TickLabelMode = plot.Manual
			return none(), nil
		case "mode":
			return one(str(axis.TickLabelMode.String())), nil
		}
	}
	ss, ok := pltStrings(args[0])
	if !ok {
		return nil, c.Errorf("LABELS must be a cell array of strings or numeric array")
	}
	axis.SetTickLabels(ss)
	return none(), nil
}

// pltCaxis implements caxis / clim: query, [lo hi] and "auto" / "manual".
func pltCaxis(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	switch len(args) {
	case 0:
		l := ax.CLimits()
		return one(value.Row(l[0], l[1])), nil
	case 1:
	default:
		return nil, c.InvalidCall()
	}
	if s, ok := pltStr(args[0]); ok {
		switch strings.ToLower(s) {
		case "auto":
			ax.CLimMode = plot.Auto
		case "manual":
			ax.CLim, ax.CLimMode = ax.CLimits(), plot.Manual
		default:
			return nil, c.Errorf("invalid mode <%s>", s)
		}
		return none(), nil
	}
	m, ok := pltNum(args[0])
	if !ok || m.n() != 2 || m.im != nil {
		return nil, c.Errorf("LIMITS must be a 2-element vector")
	}
	if !(m.d[0] < m.d[1]) {
		return nil, c.Errorf("axis limits must be increasing")
	}
	ax.CLim, ax.CLimMode = [2]float64{m.d[0], m.d[1]}, plot.Manual
	return none(), nil
}

// pltColormapArg converts a colormap argument: a name or an N x 3 matrix.
func pltColormapArg(c *interp.Call, v value.Value) ([]plot.Color, error) {
	if s, ok := pltStr(v); ok {
		if strings.EqualFold(s, "default") {
			return nil, nil
		}
		cm, err := pltCmap(s, 0)
		if err != nil {
			return nil, c.Errorf("unknown colormap \"%s\"", s)
		}
		return cm, nil
	}
	m, ok := pltNum(v)
	if !ok || m.c != 3 || m.im != nil {
		return nil, c.Errorf("MAP must be a real-valued N x 3 ([R,G,B]) matrix")
	}
	for _, x := range m.d {
		if !(x >= 0 && x <= 1) {
			return nil, c.Errorf("all MAP values must be in the range [0,1]")
		}
	}
	cs, _ := pltColorsFromMat(m)
	return cs, nil
}

// pltCmap returns n entries (n <= 0: 64) of a named colormap. jet and hot
// are sampled the way Octave tabulates them (jet(64) starts at [0 0
// 0.5625], hot(64) at [1/24 0 0]); the other maps come from package plot.
func pltCmap(name string, n int) ([]plot.Color, error) {
	if n <= 0 {
		n = plot.DefaultColormapSize
	}
	clamp := func(x float64) float64 { return math.Max(0, math.Min(1, x)) }
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "jet":
		out := make([]plot.Color, n)
		for i := range out {
			t := float64(i+1) / float64(n)
			if n == 1 {
				t = 0.5
			}
			out[i] = plot.RGB(clamp(1.5-math.Abs(4*t-3)), clamp(1.5-math.Abs(4*t-2)), clamp(1.5-math.Abs(4*t-1)))
		}
		return out, nil
	case "hot":
		m := float64(3 * n / 8)
		if m < 1 {
			m = 1
		}
		out := make([]plot.Color, n)
		for i := range out {
			k := float64(i + 1)
			b := 1.0
			if d := float64(n) - 2*m; d > 0 {
				b = clamp((k - 2*m) / d)
			} else if k <= 2*m {
				b = 0
			}
			out[i] = plot.RGB(clamp(k/m), clamp((k-m)/m), b)
		}
		return out, nil
	}
	return plot.Colormap(name, n)
}

// pltColormapFn implements colormap: query, colormap(map), colormap(name),
// colormap("default") and colormap(h, ...) for a figure or axes handle.
func pltColormapFn(c *interp.Call) ([]value.Value, error) {
	st := c.Interp.Plots()
	args := c.Args
	var target any
	if len(args) > 0 {
		if h, ok := pltScalar(args[0]); ok && len(args) <= 2 {
			obj, found := pltLookup(st, h)
			switch obj.(type) {
			case *plot.Figure, *plot.Axes:
				target = obj
				args = args[1:]
			default:
				_ = found
			}
		}
	}
	if len(args) > 1 {
		return nil, c.InvalidCall()
	}
	current := func() value.Value {
		switch t := target.(type) {
		case *plot.Axes:
			if f := st.Owner(t); f != nil {
				return pltColorsValue(f.ColormapFor(t))
			}
		case *plot.Figure:
			if len(t.Colormap) > 0 {
				return pltColorsValue(t.Colormap)
			}
		default:
			if f := st.CurrentFigure(); f != nil && len(f.Colormap) > 0 {
				return pltColorsValue(f.Colormap)
			}
		}
		return pltColorsValue(plot.DefaultColormap())
	}
	if len(args) == 0 {
		return one(current()), nil
	}
	if s, ok := pltStr(args[0]); ok && strings.EqualFold(s, "list") {
		return one(value.CellFrom([]int{len(plot.ColormapNames()), 1}, pltStrValues(plot.ColormapNames()))), nil
	}
	cm, err := pltColormapArg(c, args[0])
	if err != nil {
		return nil, err
	}
	switch t := target.(type) {
	case *plot.Axes:
		t.Colormap = cm
	case *plot.Figure:
		t.Colormap = cm
	default:
		st.Gcf().Colormap = cm
	}
	if c.Nargout > 0 {
		return one(current()), nil
	}
	return none(), nil
}

// pltNamedColormap implements jet, gray, hot, ...: NAME() returns the
// 64-entry map and NAME(n) one with n entries.
func pltNamedColormap(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 1); err != nil {
		return nil, err
	}
	n := plot.DefaultColormapSize
	if len(c.Args) == 1 {
		x, ok := pltScalar(c.Args[0])
		if !ok || math.IsNaN(x) {
			return nil, c.Errorf("N must be a scalar")
		}
		n = int(math.Max(0, math.Min(x, 1e6)))
	}
	if n == 0 {
		return one(value.Zeros(value.Double, 0, 3)), nil
	}
	cm, err := pltCmap(c.Name, n)
	if err != nil {
		return nil, pltErr(c, err)
	}
	return one(pltColorsValue(cm)), nil
}

func pltColorbarLocation(c *interp.Call, cb *plot.Colorbar, loc string) error {
	switch l := strings.ToLower(loc); l {
	case "eastoutside", "east", "westoutside", "west":
		cb.Location = "eastoutside"
	case "southoutside", "south", "northoutside", "north":
		cb.Location = "southoutside"
	default:
		return c.Errorf("unrecognized colorbar location \"%s\"", loc)
	}
	return nil
}

// pltColorbarFn implements colorbar, colorbar("off"), colorbar(location),
// colorbar("location", loc, ...) and colorbar(hax, ...).
func pltColorbarFn(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	cb := &ax.Colorbar
	show := true
	for i := 0; i < len(args); i++ {
		s, ok := pltStr(args[i])
		if !ok {
			return nil, c.InvalidCall()
		}
		switch l := strings.ToLower(s); l {
		case "off", "delete", "hide":
			show = false
		case "peer":
			i++ // colorbar("peer", hax): deprecated form
		case "eastoutside", "east", "westoutside", "west", "southoutside", "south", "northoutside", "north":
			if err := pltColorbarLocation(c, cb, l); err != nil {
				return nil, err
			}
		default:
			if i+1 >= len(args) {
				return nil, c.Errorf("unknown option \"%s\"", s)
			}
			if err := pltSetProp(c, cb, s, args[i+1]); err != nil {
				return nil, err
			}
			i++
		}
	}
	cb.Visible = show
	if c.Nargout > 0 {
		return one(num(c.Interp.Plots().Handle(cb))), nil
	}
	return none(), nil
}

// pltColorOrderFn implements colororder: query and colororder(map) for the
// current axes.
func pltColorOrderFn(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 0)
	switch len(args) {
	case 0:
		return pltOne(pltGetProp(c, ax, "colororder"))
	case 1:
		if s, ok := pltStr(args[0]); ok && strings.EqualFold(s, "default") {
			ax.ColorOrder = plot.DefaultColorOrder()
			return none(), nil
		}
		return none(), pltSetProp(c, ax, "colororder", args[0])
	}
	return nil, c.InvalidCall()
}

func pltOne(v value.Value, err error) ([]value.Value, error) {
	if err != nil {
		return nil, err
	}
	return one(v), nil
}

// pltRGBPlanes splits an N x 3 colormap or M x N x 3 image into its three
// planes.
func pltRGBPlanes(c *interp.Call, what string) (dims []int, p [3][]float64, err error) {
	if e := c.NArgs(1, 1); e != nil {
		return nil, p, e
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || (!a.Class().IsNumeric() && a.Class() != value.Logical) || a.IsComplex() {
		return nil, p, c.Errorf("%s must be a colormap or image", what)
	}
	dims = a.Dims()
	valid := len(dims) == 2 && dims[1] == 3 || len(dims) == 3 && dims[2] == 3
	if !valid {
		return nil, p, c.Errorf("%s must be a colormap or image", what)
	}
	d := a.Float64s()
	scale := 1.0
	if a.Class() == value.UInt8 {
		scale = 1.0 / 255
	} else if a.Class() == value.UInt16 {
		scale = 1.0 / 65535
	}
	n := len(d) / 3
	for k := range p {
		p[k] = make([]float64, n)
		for i := range p[k] {
			p[k][i] = d[k*n+i] * scale
		}
	}
	return dims, p, nil
}

func pltJoinPlanes(dims []int, p [3][]float64) value.Value {
	out := make([]float64, 0, 3*len(p[0]))
	for k := range p {
		out = append(out, p[k]...)
	}
	return value.New(append([]int(nil), dims...), out)
}

func pltRgb2Hsv(c *interp.Call) ([]value.Value, error) {
	dims, p, err := pltRGBPlanes(c, "RGB")
	if err != nil {
		return nil, err
	}
	for i := range p[0] {
		r, g, b := p[0][i], p[1][i], p[2][i]
		mx, mn := max(r, g, b), min(r, g, b)
		d := mx - mn
		var h, s float64
		if d > 0 {
			switch mx {
			case r:
				h = math.Mod((g-b)/d, 6)
			case g:
				h = (b-r)/d + 2
			default:
				h = (r-g)/d + 4
			}
			h /= 6
			if h < 0 {
				h++
			}
		}
		if mx > 0 {
			s = d / mx
		}
		p[0][i], p[1][i], p[2][i] = h, s, mx
	}
	return one(pltJoinPlanes(dims, p)), nil
}

func pltHsv2Rgb(c *interp.Call) ([]value.Value, error) {
	dims, p, err := pltRGBPlanes(c, "HSV")
	if err != nil {
		return nil, err
	}
	for i := range p[0] {
		h, s, v := p[0][i], p[1][i], p[2][i]
		h = (h - math.Floor(h)) * 6
		k := math.Floor(h)
		f := h - k
		a, b, d := v*(1-s), v*(1-s*f), v*(1-s*(1-f))
		var r, g, bl float64
		switch int(k) % 6 {
		case 0:
			r, g, bl = v, d, a
		case 1:
			r, g, bl = b, v, a
		case 2:
			r, g, bl = a, v, d
		case 3:
			r, g, bl = a, b, v
		case 4:
			r, g, bl = d, a, v
		default:
			r, g, bl = v, a, b
		}
		p[0][i], p[1][i], p[2][i] = r, g, bl
	}
	return one(pltJoinPlanes(dims, p)), nil
}

// pltRgb2Gray converts with the NTSC luminance weights; a colormap stays
// N x 3 (three equal columns) and an image becomes M x N.
func pltRgb2Gray(c *interp.Call) ([]value.Value, error) {
	dims, p, err := pltRGBPlanes(c, "RGB")
	if err != nil {
		return nil, err
	}
	g := make([]float64, len(p[0]))
	for i := range g {
		g[i] = 0.298936*p[0][i] + 0.587043*p[1][i] + 0.114021*p[2][i]
	}
	if len(dims) == 3 {
		return one(value.Matrix(dims[0], dims[1], g)), nil
	}
	return one(pltJoinPlanes(dims, [3][]float64{g, g, g})), nil
}
