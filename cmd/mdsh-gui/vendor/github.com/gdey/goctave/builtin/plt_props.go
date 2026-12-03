package builtin

// Plotting family: set / get and the translation of property values
// between interpreter values and the loosely typed values of plot.Set.

import (
	"sort"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/value"
)

func pltRegisterProps(in *interp.Interp) {
	reg(in, pltSetFn, "set")
	reg(in, pltGetFn, "get")
	reg(in, pltGroot, "groot")
}

// pltRoot stands for the root object (handle 0).
type pltRoot struct{}

// pltTolerated lists Octave properties without a counterpart in the plot
// model. Setting them is accepted (the value is remembered and returned by
// get) but has no visible effect.
var pltTolerated = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(`
		userdata fontname fontweight fontangle fontunits fontsmoothing units ticklength
		tickdir tickdirmode layer handlevisibility clipping parent uicontextmenu
		contextmenu buttondownfcn createfcn deletefcn busyaction interruptible
		hittest pickableparts selected selectionhighlight xcolor ycolor zcolor
		gridlinestyle gridcolor gridalpha minorgridlinestyle minorgridcolor
		minorgridalpha xaxislocation yaxislocation plotboxaspectratio
		plotboxaspectratiomode dataaspectratiomode activepositionproperty
		positionconstraint ticklabelinterpreter numbertitle menubar toolbar
		paperposition papersize paperunits paperpositionmode paperorientation
		papertype renderer renderermode resize windowstyle edgealpha
		markerfacealpha markeredgealpha alphadata zdata labelfontsizemultiplier
		titlefontsizemultiplier titlefontweight linestyleorder linestyleorderindex
		colororderindex xticklabelrotation yticklabelrotation zlim zlimmode ztick
		ztickmode zticklabel zticklabelmode zscale zdir zgrid zminorgrid zminortick
		view projection cameraposition cameratarget cameraupvector cameraviewangle
		alim alimmode ambientlightcolor linejoin linecap aligned margin editing
		extent backgroundcolor edgecolor linewidth linestyle interpreter
		orientation textcolor autoupdate numcolumns itemhittfcn dockcontrols
		integerhandle inverthardcopy keypressfcn keyreleasefcn pointer
		resizefcn sizechangedfcn windowbuttondownfcn windowbuttonmotionfcn
		windowbuttonupfcn windowkeypressfcn windowkeyreleasefcn windowscrollwheelfcn
		closerequestfcn graphicssmoothing alphamap nextplot visible tag
		displayname string fontsize color horizontalalignment verticalalignment
		rotation box location label limits ticks ticklabels direction
		facelighting edgelighting specularstrength diffusestrength
		ambientstrength facevertexcdata faces vertices cdata xdatasource
		ydatasource markerindices seriesindex annotation baseline barlayout
		showtext labelspacing textlist levelstep levelstepmode levellistmode
		fill curvature`) {
		m[n] = true
	}
	return m
}()

// pltAny converts a property value to the loosely typed value plot.Set
// expects.
func pltAny(v value.Value) (any, bool) {
	switch t := v.(type) {
	case *value.Cell:
		ss, ok := pltStrings(t)
		return ss, ok
	case *value.Array:
		if t.Class() == value.Char {
			if d := t.Dims(); len(d) == 2 && d[0] > 1 {
				ss, ok := pltStrings(t)
				return ss, ok
			}
			s, err := value.StringValue(t)
			return s, err == nil
		}
		m, ok := pltNum(t)
		if !ok {
			return nil, false
		}
		if m.n() == 1 {
			if t.Class() == value.Logical {
				return m.d[0] != 0, true
			}
			return m.d[0], true
		}
		return append([]float64(nil), m.d...), true
	}
	return nil, false
}

// pltValue converts a value returned by plot.Get.
func pltValue(v any) value.Value {
	switch t := v.(type) {
	case float64:
		return value.Scalar(t)
	case int:
		return value.Scalar(float64(t))
	case bool:
		return value.Bool(t)
	case string:
		return value.Str(t)
	case []float64:
		return value.Matrix(1, len(t), append([]float64(nil), t...))
	case [2]float64:
		return value.Row(t[0], t[1])
	case []string:
		return value.CellFrom([]int{len(t), 1}, pltStrValues(t))
	}
	return value.Empty()
}

func pltStrValues(ss []string) []value.Value {
	out := make([]value.Value, len(ss))
	for i, s := range ss {
		out[i] = value.Str(s)
	}
	return out
}

// pltTypeName is the value of the "type" property.
func pltTypeName(obj any) string {
	switch t := obj.(type) {
	case pltRoot:
		return "root"
	case *plot.Figure:
		return "figure"
	case *plot.Axes:
		return "axes"
	case *plot.Legend:
		return "legend"
	case *plot.Label:
		return "text"
	case *plot.Colorbar:
		return "colorbar"
	case *plot.RefLine:
		return "line"
	case *plot.Line, *plot.Text, *plot.Patch, *plot.Image:
		return t.(plot.Object).Kind()
	case plot.Object:
		return "hggroup"
	}
	return ""
}

// pltSetPairs applies name/value pairs to obj.
func pltSetPairs(c *interp.Call, obj any, pairs []value.Value) error {
	if len(pairs)%2 != 0 {
		return c.Errorf("properties must appear followed by a value")
	}
	for i := 0; i < len(pairs); i += 2 {
		name, ok := pltStr(pairs[i])
		if !ok {
			return c.Errorf("property names must be strings")
		}
		if err := pltSetProp(c, obj, name, pairs[i+1]); err != nil {
			return err
		}
	}
	return nil
}

// pltSetLabel sets a property of a title or axis label.
func pltSetLabel(c *interp.Call, l *plot.Label, name string, v value.Value) (handled bool, err error) {
	bad := func() (bool, error) {
		return true, c.Errorf("invalid value for text property \"%s\"", name)
	}
	switch name {
	case "string":
		s, err := pltText(c, v)
		if err != nil {
			return true, err
		}
		l.Text = s
	case "fontsize":
		x, ok := pltScalar(v)
		if !ok || !(x > 0) {
			return bad()
		}
		l.FontSize = x
	case "fontweight":
		s, ok := pltStr(v)
		if !ok {
			return bad()
		}
		switch s = strings.ToLower(s); s {
		case "normal", "bold":
			l.FontWeight = s
		case "light", "demi":
			l.FontWeight = "normal"
		default:
			return bad()
		}
	case "color":
		a, _ := pltAny(v)
		p, err := plot.ParsePaint(a)
		if err != nil {
			return bad()
		}
		l.Color = p
	case "interpreter":
		s, ok := pltStr(v)
		if !ok {
			return bad()
		}
		switch s = strings.ToLower(s); s {
		case "tex", "none":
			l.Interpreter = s
		case "latex":
			l.Interpreter = "tex"
		default:
			return bad()
		}
	default:
		return false, nil
	}
	return true, nil
}

func pltPaintValue(p plot.Paint) value.Value {
	if col, ok := p.Or(plot.Black); ok {
		return value.Row(col.R, col.G, col.B)
	}
	return value.Str("none")
}

func pltGetLabel(l *plot.Label, name string) (value.Value, bool) {
	switch name {
	case "string":
		return value.Str(l.Text), true
	case "fontsize":
		if l.FontSize > 0 {
			return value.Scalar(l.FontSize), true
		}
		return value.Scalar(10), true
	case "fontweight":
		if l.FontWeight == "" {
			return value.Str("normal"), true
		}
		return value.Str(l.FontWeight), true
	case "color":
		return pltPaintValue(l.Color), true
	case "interpreter":
		if l.Interpreter == "" {
			return value.Str("tex"), true
		}
		return value.Str(l.Interpreter), true
	}
	return nil, false
}

// pltSetProp sets one property of a figure, axes, legend, label, colorbar
// or series object. Setting array data (XData, CData, ticks, ...) is
// checked against the point limit of the figure; a violating change is
// undone.
func pltSetProp(c *interp.Call, obj any, name string, v value.Value) error {
	st := pltState(c)
	max := st.Limits().MaxPoints
	if max <= 0 || v == nil || v.Numel() <= 16 {
		return pltSetProp1(c, obj, name, v)
	}
	if v.Numel() > max {
		return pltLimitErr(c, &plot.LimitError{What: "points", Limit: max})
	}
	lname := strings.ToLower(strings.TrimSpace(name))
	old, getErr := plot.Get(obj, lname)
	if err := pltSetProp1(c, obj, name, v); err != nil {
		return err
	}
	f := st.Owner(obj)
	if f == nil {
		return nil
	}
	for _, a := range f.Axes {
		a.InvalidatePoints()
	}
	if err := st.CheckPoints(f); err != nil {
		if getErr == nil {
			_ = plot.Set(obj, lname, old)
			for _, a := range f.Axes {
				a.InvalidatePoints()
			}
		}
		return pltLimitErr(c, err)
	}
	return nil
}

func pltSetProp1(c *interp.Call, obj any, name string, v value.Value) error {
	st := c.Interp.Plots()
	lname := strings.ToLower(strings.TrimSpace(name))
	bad := func() error {
		return c.Errorf("invalid value for %s property \"%s\"", pltTypeName(obj), name)
	}
	switch t := obj.(type) {
	case pltRoot:
		if lname == "currentfigure" {
			h, ok := pltScalar(v)
			if f, isFig := pltPeekObj(st, h).(*plot.Figure); ok && isFig {
				st.Figure(f.Number)
				return nil
			}
			return bad()
		}
		pltStore(c, obj, lname, v) // default* and display settings
		return nil
	case *plot.Label:
		if handled, err := pltSetLabel(c, t, lname, v); handled {
			return err
		}
	case *plot.Colorbar:
		switch lname {
		case "location":
			s, ok := pltStr(v)
			if !ok {
				return bad()
			}
			return pltColorbarLocation(c, t, s)
		case "visible":
			s, _ := pltStr(v)
			switch strings.ToLower(s) {
			case "on":
				t.Visible = true
			case "off":
				t.Visible = false
			default:
				return bad()
			}
			return nil
		case "label", "string":
			s, err := pltText(c, v)
			if err != nil {
				return err
			}
			t.Label = s
			return nil
		}
	case *plot.Figure:
		switch lname {
		case "colormap":
			cm, err := pltColormapArg(c, v)
			if err != nil {
				return err
			}
			t.Colormap = cm
			return nil
		case "currentaxes":
			h, ok := pltScalar(v)
			if a, isAx := pltPeekObj(st, h).(*plot.Axes); ok && isAx && st.Owner(a) == t {
				t.Current = a
				return nil
			}
			return bad()
		}
	case *plot.Axes:
		switch lname {
		case "colormap":
			cm, err := pltColormapArg(c, v)
			if err != nil {
				return err
			}
			t.Colormap = cm
			return nil
		case "colororder":
			m, ok := pltNum(v)
			cs, ok2 := pltColorsFromMat(m)
			if !ok || !ok2 || len(cs) == 0 {
				return bad()
			}
			t.ColorOrder = cs
			return nil
		case "xticklabel", "yticklabel":
			ss, ok := pltStrings(v)
			if !ok {
				return bad()
			}
			if lname[0] == 'x' {
				t.XAxis.SetTickLabels(ss)
			} else {
				t.YAxis.SetTickLabels(ss)
			}
			return nil
		case "xlabel", "ylabel", "zlabel", "title":
			// Octave holds text handles here; a string is accepted as a
			// convenience.
			s, err := pltText(c, v)
			if err != nil {
				return bad()
			}
			pltAxesLabel(t, lname).Text = s
			return nil
		case "dataaspectratio":
			m, ok := pltNum(v)
			if !ok || m.n() != 3 {
				return bad()
			}
			t.Equal = m.d[0] == m.d[1]
			return nil
		}
	case *plot.Image:
		if lname == "cdata" {
			m, ok := pltNum(v)
			if !ok || m.isEmpty() {
				return bad()
			}
			t.C, t.RGB = pltRows(m), nil
			return nil
		}
	case *plot.Text:
		if lname == "string" {
			s, err := pltText(c, v)
			if err != nil {
				return err
			}
			t.String = s
			return nil
		}
	}
	if _, isRoot := obj.(pltRoot); !isRoot && plot.HasProperty(obj, lname) {
		a, ok := pltAny(v)
		if !ok {
			return bad()
		}
		return pltErr(c, plot.Set(obj, lname, a))
	}
	if pltTolerated[lname] {
		pltStore(c, obj, lname, v)
		return nil
	}
	return c.Errorf("unknown %s property %s", pltTypeName(obj), name)
}

func pltStore(c *interp.Call, obj any, lname string, v value.Value) {
	ext := pltExt(c.Interp)
	if ext.props[obj] == nil {
		ext.props[obj] = map[string]value.Value{}
	}
	value.Share(v)
	ext.props[obj][lname] = v
}

func pltAxesLabel(ax *plot.Axes, lname string) *plot.Label {
	switch lname {
	case "xlabel":
		return &ax.XAxis.Label
	case "ylabel":
		return &ax.YAxis.Label
	case "zlabel":
		return &ax.ZAxis.Label
	}
	return &ax.Title
}

func pltTickValues(v plot.AxisView) value.Value {
	t := make([]float64, len(v.Ticks))
	for i, tk := range v.Ticks {
		t[i] = tk.Value
	}
	return value.Matrix(1, len(t), t)
}

func pltTickLabels(v plot.AxisView) value.Value {
	ss := make([]string, len(v.Ticks))
	for i, tk := range v.Ticks {
		ss[i] = tk.Label
	}
	return value.CellFrom([]int{len(ss), 1}, pltStrValues(ss))
}

// pltGetProp reads one property.
func pltGetProp(c *interp.Call, obj any, name string) (value.Value, error) {
	st := c.Interp.Plots()
	lname := strings.ToLower(strings.TrimSpace(name))
	handlesOf := func(objs []any) value.Value {
		hs := make([]float64, len(objs))
		for i, o := range objs {
			hs[i] = st.Handle(o)
		}
		return value.Matrix(len(hs), 1, hs)
	}
	switch lname {
	case "type":
		return value.Str(pltTypeName(obj)), nil
	case "parent":
		switch obj.(type) {
		case pltRoot:
			return value.Empty(), nil
		case *plot.Figure:
			return value.Scalar(0), nil
		case *plot.Axes:
			return value.Scalar(st.Handle(st.Owner(obj))), nil
		}
		if ax := pltOwnerAxes(st, obj); ax != nil {
			return value.Scalar(st.Handle(ax)), nil
		}
		return value.Empty(), nil
	case "children":
		var kids []any
		switch t := obj.(type) {
		case pltRoot:
			for _, f := range st.Figures() {
				kids = append(kids, f)
			}
		case *plot.Figure:
			for i := len(t.Axes) - 1; i >= 0; i-- {
				kids = append(kids, t.Axes[i])
			}
		case *plot.Axes:
			for i := len(t.Objects) - 1; i >= 0; i-- {
				kids = append(kids, t.Objects[i])
			}
		}
		return handlesOf(kids), nil
	}
	switch t := obj.(type) {
	case pltRoot:
		switch lname {
		case "currentfigure":
			if f := st.CurrentFigure(); f != nil {
				return value.Scalar(float64(f.Number)), nil
			}
			return value.Empty(), nil
		case "screensize":
			return value.Row(1, 1, 1920, 1080), nil
		case "screenpixelsperinch":
			return value.Scalar(96), nil
		case "units":
			return value.Str("pixels"), nil
		case "showhiddenhandles":
			return value.Str("off"), nil
		}
	case *plot.Label:
		if v, ok := pltGetLabel(t, lname); ok {
			return v, nil
		}
	case *plot.Colorbar:
		switch lname {
		case "location":
			return value.Str(t.Location), nil
		case "visible":
			if t.Visible {
				return value.Str("on"), nil
			}
			return value.Str("off"), nil
		case "label", "string":
			return value.Str(t.Label), nil
		}
	case *plot.Figure:
		switch lname {
		case "colormap":
			cm := t.Colormap
			if len(cm) == 0 {
				cm = plot.DefaultColormap()
			}
			return pltColorsValue(cm), nil
		case "currentaxes":
			if t.Current == nil {
				return value.Empty(), nil
			}
			return value.Scalar(st.Handle(t.Current)), nil
		}
	case *plot.Axes:
		switch lname {
		case "colormap":
			f := st.Owner(t)
			if f == nil {
				return pltColorsValue(plot.DefaultColormap()), nil
			}
			return pltColorsValue(f.ColormapFor(t)), nil
		case "colororder":
			co := t.ColorOrder
			if len(co) == 0 {
				co = plot.DefaultColorOrder()
			}
			return pltColorsValue(co), nil
		case "xlim", "ylim":
			xl, yl := t.Limits()
			if lname[0] == 'x' {
				return value.Row(xl[0], xl[1]), nil
			}
			return value.Row(yl[0], yl[1]), nil
		case "clim":
			cl := t.CLimits()
			return value.Row(cl[0], cl[1]), nil
		case "xtick", "ytick", "xticklabel", "yticklabel":
			xv, yv := t.Views(0, 0)
			v := xv
			if lname[0] == 'y' {
				v = yv
			}
			if strings.HasSuffix(lname, "label") {
				return pltTickLabels(v), nil
			}
			return pltTickValues(v), nil
		case "xlabel", "ylabel", "zlabel", "title":
			return value.Scalar(st.Handle(pltAxesLabel(t, lname))), nil
		case "dataaspectratio":
			return value.Row(1, 1, 1), nil
		case "legend":
			return value.Scalar(st.Handle(&t.Legend)), nil
		case "colorbar":
			return value.Scalar(st.Handle(&t.Colorbar)), nil
		}
	case *plot.Image:
		if lname == "cdata" {
			return pltFromRows(t.C), nil
		}
	}
	if _, isRoot := obj.(pltRoot); !isRoot && plot.HasProperty(obj, lname) {
		v, err := plot.Get(obj, lname)
		if err != nil {
			return nil, pltErr(c, err)
		}
		return pltValue(v), nil
	}
	if v, ok := pltExt(c.Interp).props[obj][lname]; ok {
		return v, nil
	}
	if pltTolerated[lname] || strings.HasPrefix(lname, "default") {
		return value.Empty(), nil
	}
	return nil, c.Errorf("unknown %s property %s", pltTypeName(obj), name)
}

// pltObjects resolves a handle argument (scalar or array of handles).
func pltObjects(c *interp.Call, v value.Value) ([]any, error) {
	st := c.Interp.Plots()
	m, ok := pltNum(v)
	if !ok || m.im != nil {
		return nil, c.Errorf("invalid handle (= %s)", pltDescribe(v))
	}
	objs := make([]any, 0, m.n())
	for _, h := range m.d {
		if h == 0 {
			objs = append(objs, pltRoot{})
			continue
		}
		obj, found := pltLookup(st, h)
		if !found {
			return nil, c.Errorf("invalid handle (= %s)", plot.FormatNumber(h))
		}
		objs = append(objs, obj)
	}
	return objs, nil
}

func pltDescribe(v value.Value) string {
	if s, ok := pltStr(v); ok {
		return s
	}
	return "<" + v.Class().String() + ">"
}

// pltSetFn implements set(h, name, value, ...), set(h, struct) and
// set(h, {names}, {values}).
func pltSetFn(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) < 2 {
		return nil, c.InvalidCall()
	}
	objs, err := pltObjects(c, c.Args[0])
	if err != nil {
		return nil, err
	}
	var pairs []value.Value
	rest := c.Args[1:]
	for len(rest) > 0 {
		switch t := rest[0].(type) {
		case *value.Struct:
			if t.Numel() != 1 {
				return nil, c.Errorf("property structure must be a scalar struct")
			}
			for _, f := range t.Fields() {
				v, _ := t.Get(f)
				pairs = append(pairs, value.Str(f), v)
			}
			rest = rest[1:]
		case *value.Cell:
			if len(rest) < 2 {
				return nil, c.InvalidCall()
			}
			vals, ok := rest[1].(*value.Cell)
			if !ok || vals.Numel() != t.Numel() {
				return nil, c.Errorf("number of names must match number of values in cell array of values")
			}
			for i, n := range t.Elems() {
				pairs = append(pairs, n, vals.At(i))
			}
			rest = rest[2:]
		default:
			if len(rest) < 2 {
				return nil, c.Errorf("invalid number of arguments")
			}
			pairs = append(pairs, rest[0], rest[1])
			rest = rest[2:]
		}
	}
	for _, obj := range objs {
		if err := pltSetPairs(c, obj, pairs); err != nil {
			return nil, err
		}
	}
	return none(), nil
}

// pltGetFn implements get(h, name), get(h) and get(h, {names}).
func pltGetFn(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	objs, err := pltObjects(c, c.Args[0])
	if err != nil {
		return nil, err
	}
	if len(c.Args) == 1 {
		if len(objs) != 1 {
			return nil, c.Errorf("H must be a single graphics handle when no property is given")
		}
		s := value.NewStruct()
		names := pltPropNames(c, objs[0])
		for _, n := range names {
			v, err := pltGetProp(c, objs[0], n)
			if err != nil {
				continue
			}
			s.Set(n, v)
		}
		return one(s), nil
	}
	if names, isCell := c.Args[1].(*value.Cell); isCell {
		out := make([]value.Value, 0, len(objs)*names.Numel())
		// row per object, column per property (filled column-major below)
		vals := make([][]value.Value, len(objs))
		for i, obj := range objs {
			for _, n := range names.Elems() {
				name, ok := pltStr(n)
				if !ok {
					return nil, c.Errorf("property names must be strings")
				}
				v, err := pltGetProp(c, obj, name)
				if err != nil {
					return nil, err
				}
				vals[i] = append(vals[i], v)
			}
		}
		for j := 0; j < names.Numel(); j++ {
			for i := range objs {
				out = append(out, vals[i][j])
			}
		}
		return one(value.CellFrom([]int{len(objs), names.Numel()}, out)), nil
	}
	name, ok := pltStr(c.Args[1])
	if !ok {
		return nil, c.Errorf("second argument must be a property name or cell array of property names")
	}
	if len(objs) == 1 {
		v, err := pltGetProp(c, objs[0], name)
		if err != nil {
			return nil, err
		}
		return one(v), nil
	}
	out := make([]value.Value, len(objs))
	for i, obj := range objs {
		if out[i], err = pltGetProp(c, obj, name); err != nil {
			return nil, err
		}
	}
	return one(value.CellFrom([]int{len(objs), 1}, out)), nil
}

func pltPropNames(c *interp.Call, obj any) []string {
	set := map[string]bool{"type": true, "parent": true, "children": true}
	for _, n := range plot.Properties(obj) {
		set[n] = true
	}
	switch obj.(type) {
	case pltRoot:
		set["currentfigure"], set["screensize"] = true, true
		delete(set, "parent")
	case *plot.Label:
		for _, n := range []string{"string", "fontsize", "fontweight", "color", "interpreter"} {
			set[n] = true
		}
	case *plot.Colorbar:
		set["location"], set["visible"], set["label"] = true, true, true
	case *plot.Figure:
		set["colormap"], set["currentaxes"] = true, true
	case *plot.Axes:
		set["colormap"], set["colororder"] = true, true
	case *plot.Image:
		set["cdata"] = true
	}
	for n := range pltExt(c.Interp).props[obj] {
		set[n] = true
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func pltGroot(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 0); err != nil {
		return nil, err
	}
	return one(num(0)), nil
}

// pltRows converts a matrix to row slices (Z[row][col]).
func pltRows(m pltMat) [][]float64 {
	out := make([][]float64, m.r)
	for i := range out {
		out[i] = m.row(i)
	}
	return out
}

func pltFromRows(rows [][]float64) value.Value {
	if len(rows) == 0 {
		return value.Empty()
	}
	return value.FromRows(rows)
}
