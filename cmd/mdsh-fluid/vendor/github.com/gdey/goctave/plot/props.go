package plot

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// ErrUnknownProperty and ErrBadPropertyValue classify a *PropertyError; test
// with errors.Is.
var (
	ErrUnknownProperty  = errors.New("unknown property")
	ErrBadPropertyValue = errors.New("invalid property value")
	ErrReadOnlyProperty = errors.New("read-only property")
)

// PropertyError is returned by Set and Get.
type PropertyError struct {
	// Object is the kind of the object ("line", "axes", "figure", ...).
	Object string
	// Name is the property name as given by the caller.
	Name string
	// Kind is ErrUnknownProperty, ErrBadPropertyValue or
	// ErrReadOnlyProperty.
	Kind error
	// Detail explains a bad value.
	Detail string
}

func (e *PropertyError) Error() string {
	switch e.Kind {
	case ErrUnknownProperty:
		return fmt.Sprintf("plot: unknown %s property %q", e.Object, e.Name)
	case ErrReadOnlyProperty:
		return fmt.Sprintf("plot: %s property %q is read-only", e.Object, e.Name)
	}
	return fmt.Sprintf("plot: invalid value for %s property %q: %s", e.Object, e.Name, e.Detail)
}

// Unwrap returns the error class.
func (e *PropertyError) Unwrap() error { return e.Kind }

// prop is one entry of an object's property table.
type prop struct {
	get func() any
	set func(v any) error // nil: read-only
}

type propMap map[string]prop

func asFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case int32:
		return float64(t), true
	case []float64:
		if len(t) == 1 {
			return t[0], true
		}
	}
	return 0, false
}

func asFloats(v any) ([]float64, bool) {
	switch t := v.(type) {
	case []float64:
		return clone(t), true
	case []int:
		out := make([]float64, len(t))
		for i, x := range t {
			out[i] = float64(x)
		}
		return out, true
	case [2]float64:
		return t[:], true
	}
	if f, ok := asFloat(v); ok {
		return []float64{f}, true
	}
	return nil, false
}

func asBool(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "on", "true", "yes":
			return true, true
		case "off", "false", "no":
			return false, true
		}
		return false, false
	}
	if f, ok := asFloat(v); ok {
		return f != 0, true
	}
	return false, false
}

func asStrings(v any) ([]string, bool) {
	switch t := v.(type) {
	case []string:
		return append([]string(nil), t...), true
	case string:
		if t == "" {
			return []string{}, true
		}
		return strings.Split(t, "|"), true
	case []float64:
		out := make([]string, len(t))
		for i, x := range t {
			out[i] = FormatNumber(x)
		}
		return out, true
	}
	if f, ok := asFloat(v); ok {
		return []string{FormatNumber(f)}, true
	}
	return nil, false
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func pFloat(p *float64, positive bool) prop {
	return prop{
		get: func() any { return *p },
		set: func(v any) error {
			f, ok := asFloat(v)
			if !ok || f != f {
				return fmt.Errorf("expected a number, got %T", v)
			}
			if positive && f <= 0 {
				return fmt.Errorf("must be positive, got %g", f)
			}
			*p = f
			return nil
		},
	}
}

func pString(p *string) prop {
	return prop{
		get: func() any { return *p },
		set: func(v any) error {
			switch t := v.(type) {
			case string:
				*p = t
			case []string:
				*p = strings.Join(t, "\n")
			default:
				if f, ok := asFloat(v); ok {
					*p = FormatNumber(f)
					return nil
				}
				return fmt.Errorf("expected a string, got %T", v)
			}
			return nil
		},
	}
}

// pOnOff exposes a bool as "on"/"off"; invert flips the stored sense.
func pOnOff(p *bool, invert bool) prop {
	return prop{
		get: func() any { return onOff(*p != invert) },
		set: func(v any) error {
			b, ok := asBool(v)
			if !ok {
				return fmt.Errorf(`expected "on" or "off", got %v`, v)
			}
			*p = b != invert
			return nil
		},
	}
}

func pPaint(p *Paint) prop {
	return prop{
		get: func() any {
			switch p.Mode {
			case PaintNone:
				return "none"
			case PaintAuto:
				return "auto"
			case PaintFlat:
				return "flat"
			}
			return p.Color.Triple()
		},
		set: func(v any) error {
			np, err := ParsePaint(v)
			if err != nil {
				return errors.New(strings.TrimPrefix(err.Error(), "plot: "))
			}
			*p = np
			return nil
		},
	}
}

func pFloats(p *[]float64) prop {
	return prop{
		get: func() any { return clone(*p) },
		set: func(v any) error {
			f, ok := asFloats(v)
			if !ok {
				return fmt.Errorf("expected a numeric vector, got %T", v)
			}
			*p = f
			return nil
		},
	}
}

func pEnum(p *string, allowed ...string) prop {
	return prop{
		get: func() any { return *p },
		set: func(v any) error {
			s, ok := v.(string)
			if ok {
				s = strings.ToLower(strings.TrimSpace(s))
				for _, a := range allowed {
					if a == s {
						*p = s
						return nil
					}
				}
			}
			return fmt.Errorf("expected one of %s, got %v", strings.Join(allowed, " | "), v)
		},
	}
}

func pMode(p *Mode) prop {
	return prop{
		get: func() any { return p.String() },
		set: func(v any) error {
			s, _ := v.(string)
			switch strings.ToLower(strings.TrimSpace(s)) {
			case "auto":
				*p = Auto
			case "manual":
				*p = Manual
			default:
				return fmt.Errorf(`expected "auto" or "manual", got %v`, v)
			}
			return nil
		},
	}
}

func pPair(p *[2]float64, mode *Mode) prop {
	return prop{
		get: func() any { return []float64{p[0], p[1]} },
		set: func(v any) error {
			f, ok := asFloats(v)
			if !ok || len(f) != 2 {
				return fmt.Errorf("expected a 2-element vector [lo hi]")
			}
			if f[0] != f[0] || f[1] != f[1] || !(f[0] < f[1]) {
				return fmt.Errorf("limits must be increasing, got [%g %g]", f[0], f[1])
			}
			*p = [2]float64{f[0], f[1]}
			if mode != nil {
				*mode = Manual
			}
			return nil
		},
	}
}

func pRect(p *Rect, mode *Mode) prop {
	return prop{
		get: func() any { return []float64{p.X, p.Y, p.W, p.H} },
		set: func(v any) error {
			f, ok := asFloats(v)
			if !ok || len(f) != 4 {
				return fmt.Errorf("expected a 4-element vector [left bottom width height]")
			}
			if !(f[2] > 0) || !(f[3] > 0) {
				return fmt.Errorf("width and height must be positive")
			}
			*p = Rect{f[0], f[1], f[2], f[3]}
			if mode != nil {
				*mode = Manual
			}
			return nil
		},
	}
}

func baseProps(m propMap, b *Base) {
	m["displayname"] = pString(&b.DisplayName)
	m["tag"] = pString(&b.Tag)
	m["visible"] = pOnOff(&b.Hidden, true)
}

func pLineStyle(p *LineStyle) prop {
	return prop{
		get: func() any {
			if *p == "" {
				return "-"
			}
			return string(*p)
		},
		set: func(v any) error {
			s, _ := v.(string)
			ls, err := ParseLineStyle(s)
			if err != nil {
				return fmt.Errorf(`expected one of - | -- | : | -. | none, got %v`, v)
			}
			*p = ls
			return nil
		},
	}
}

func pMarker(p *Marker) prop {
	return prop{
		get: func() any {
			if *p == "" {
				return "none"
			}
			return string(*p)
		},
		set: func(v any) error {
			s, _ := v.(string)
			mk, err := ParseMarker(s)
			if err != nil {
				return fmt.Errorf("expected a marker symbol (o + * . x s d ^ v < > p h none), got %v", v)
			}
			*p = mk
			return nil
		},
	}
}

func lineProps(m propMap, lp *LineProps) {
	m["color"] = pPaint(&lp.Color)
	m["linestyle"] = pLineStyle(&lp.LineStyle)
	m["linewidth"] = pFloat(&lp.LineWidth, true)
	m["marker"] = pMarker(&lp.Marker)
	m["markersize"] = pFloat(&lp.MarkerSize, true)
	m["markerfacecolor"] = pPaint(&lp.MarkerFaceColor)
	m["markeredgecolor"] = pPaint(&lp.MarkerEdgeColor)
}

func labelProp(l *Label) prop { return pString(&l.Text) }

func axisProps(m propMap, pre string, ax *Axis) {
	m[pre+"lim"] = pPair(&ax.Lim, &ax.LimMode)
	m[pre+"limmode"] = pMode(&ax.LimMode)
	m[pre+"label"] = labelProp(&ax.Label)
	m[pre+"scale"] = prop{
		get: func() any { return ax.Scale.String() },
		set: func(v any) error {
			s, _ := v.(string)
			switch strings.ToLower(strings.TrimSpace(s)) {
			case "linear":
				ax.Scale = Linear
			case "log":
				ax.Scale = Log
			default:
				return fmt.Errorf(`expected "linear" or "log", got %v`, v)
			}
			return nil
		},
	}
	m[pre+"dir"] = prop{
		get: func() any {
			if ax.Reversed {
				return "reverse"
			}
			return "normal"
		},
		set: func(v any) error {
			s, _ := v.(string)
			switch strings.ToLower(strings.TrimSpace(s)) {
			case "normal":
				ax.Reversed = false
			case "reverse":
				ax.Reversed = true
			default:
				return fmt.Errorf(`expected "normal" or "reverse", got %v`, v)
			}
			return nil
		},
	}
	m[pre+"tick"] = prop{
		get: func() any { return clone(ax.Ticks) },
		set: func(v any) error {
			f, ok := asFloats(v)
			if !ok {
				return fmt.Errorf("expected a numeric vector, got %T", v)
			}
			sort.Float64s(f)
			ax.Ticks, ax.TickMode = f, Manual
			return nil
		},
	}
	m[pre+"tickmode"] = pMode(&ax.TickMode)
	m[pre+"ticklabel"] = prop{
		get: func() any { return append([]string{}, ax.TickLabels...) },
		set: func(v any) error {
			s, ok := asStrings(v)
			if !ok {
				return fmt.Errorf("expected strings, got %T", v)
			}
			ax.TickLabels, ax.TickLabelMode = s, Manual
			return nil
		},
	}
	m[pre+"ticklabelmode"] = pMode(&ax.TickLabelMode)
	m[pre+"grid"] = pOnOff(&ax.Grid, false)
	m[pre+"minorgrid"] = pOnOff(&ax.MinorGrid, false)
	m[pre+"minortick"] = pOnOff(&ax.MinorTicks, false)
}

// propsOf builds the property table of an object.
func propsOf(obj any) (kind string, m propMap) {
	if v := reflect.ValueOf(obj); !v.IsValid() || (v.Kind() == reflect.Ptr && v.IsNil()) {
		return "", nil
	}
	m = propMap{}
	switch t := obj.(type) {
	case *Figure:
		m["name"] = pString(&t.Name)
		m["tag"] = pString(&t.Tag)
		m["color"] = pPaint(&t.Color)
		m["visible"] = pOnOff(&t.Hidden, true)
		m["number"] = prop{get: func() any { return float64(t.Number) }}
		m["position"] = prop{
			get: func() any { return []float64{0, 0, t.Width, t.Height} },
			set: func(v any) error {
				f, ok := asFloats(v)
				if !ok || len(f) != 4 {
					return fmt.Errorf("expected a 4-element vector [left bottom width height]")
				}
				if !(f[2] >= 1) || !(f[3] >= 1) || f[2] > 1e5 || f[3] > 1e5 {
					return fmt.Errorf("width and height must be between 1 and 1e5 pixels")
				}
				t.Width, t.Height = f[2], f[3]
				return nil
			},
		}
		return "figure", m
	case *Axes:
		axisProps(m, "x", &t.XAxis)
		axisProps(m, "y", &t.YAxis)
		axisProps(m, "z", &t.ZAxis)
		m["title"] = labelProp(&t.Title)
		m["position"] = pRect(&t.Position, &t.PositionMode)
		m["outerposition"] = pRect(&t.OuterPosition, nil)
		m["box"] = pOnOff(&t.Box, false)
		m["visible"] = pOnOff(&t.Hidden, true)
		m["color"] = pPaint(&t.Color)
		m["fontsize"] = pFloat(&t.FontSize, true)
		m["tag"] = pString(&t.Tag)
		m["clim"] = pPair(&t.CLim, &t.CLimMode)
		m["climmode"] = pMode(&t.CLimMode)
		m["nextplot"] = prop{
			get: func() any {
				if t.Hold {
					return "add"
				}
				return "replace"
			},
			set: func(v any) error {
				s, _ := v.(string)
				switch strings.ToLower(s) {
				case "add":
					t.Hold = true
				case "replace":
					t.Hold = false
				default:
					return fmt.Errorf(`expected "add" or "replace", got %v`, v)
				}
				return nil
			},
		}
		return "axes", m
	case *Legend:
		m["visible"] = pOnOff(&t.Visible, false)
		m["box"] = pOnOff(&t.Box, false)
		m["fontsize"] = pFloat(&t.FontSize, true)
		m["location"] = pEnum(&t.Location, LegendLocations()...)
		m["string"] = prop{
			get: func() any { return append([]string{}, t.Entries...) },
			set: func(v any) error {
				s, ok := asStrings(v)
				if !ok {
					return fmt.Errorf("expected strings, got %T", v)
				}
				t.Entries = s
				return nil
			},
		}
		return "legend", m
	case *Line:
		baseProps(m, &t.Base)
		lineProps(m, &t.LineProps)
		m["xdata"], m["ydata"] = pFloats(&t.X), pFloats(&t.Y)
	case *Stairs:
		baseProps(m, &t.Base)
		lineProps(m, &t.LineProps)
		m["xdata"], m["ydata"] = pFloats(&t.X), pFloats(&t.Y)
	case *Stem:
		baseProps(m, &t.Base)
		lineProps(m, &t.LineProps)
		m["xdata"], m["ydata"] = pFloats(&t.X), pFloats(&t.Y)
		m["basevalue"] = pFloat(&t.BaseValue, false)
		m["showbaseline"] = pOnOff(&t.ShowBaseLine, false)
	case *ErrorBar:
		baseProps(m, &t.Base)
		lineProps(m, &t.LineProps)
		m["xdata"], m["ydata"] = pFloats(&t.X), pFloats(&t.Y)
		m["ynegativedelta"], m["ypositivedelta"] = pFloats(&t.YNeg), pFloats(&t.YPos)
		m["xnegativedelta"], m["xpositivedelta"] = pFloats(&t.XNeg), pFloats(&t.XPos)
		m["capsize"] = pFloat(&t.CapSize, false)
	case *RefLine:
		baseProps(m, &t.Base)
		lineProps(m, &t.LineProps)
		m["value"] = pFloat(&t.Value, false)
		m["label"] = pString(&t.Label)
	case *Scatter:
		baseProps(m, &t.Base)
		m["xdata"], m["ydata"] = pFloats(&t.X), pFloats(&t.Y)
		m["sizedata"] = pFloats(&t.Sizes)
		m["cdata"] = pFloats(&t.CData)
		m["marker"] = pMarker(&t.Marker)
		m["linewidth"] = pFloat(&t.LineWidth, true)
		col := pPaint(&t.Color)
		m["color"], m["markeredgecolor"] = col, col
		m["filled"] = pOnOff(&t.Filled, false)
		m["markerfacecolor"] = prop{
			get: func() any {
				if !t.Filled {
					return "none"
				}
				return col.get()
			},
			set: func(v any) error {
				if s, ok := v.(string); ok && strings.EqualFold(s, "none") {
					t.Filled = false
					return nil
				}
				if err := col.set(v); err != nil {
					return err
				}
				t.Filled = true
				return nil
			},
		}
	case *Bar:
		baseProps(m, &t.Base)
		m["xdata"], m["ydata"] = pFloats(&t.X), pFloats(&t.Y)
		m["facecolor"], m["edgecolor"] = pPaint(&t.FaceColor), pPaint(&t.EdgeColor)
		m["color"] = m["facecolor"]
		m["barwidth"] = pFloat(&t.Width, true)
		m["basevalue"] = pFloat(&t.BaseValue, false)
		m["linewidth"] = pFloat(&t.LineWidth, true)
		m["horizontal"] = pOnOff(&t.Horizontal, false)
	case *Area:
		baseProps(m, &t.Base)
		m["xdata"], m["ydata"] = pFloats(&t.X), pFloats(&t.Y)
		m["facecolor"], m["edgecolor"] = pPaint(&t.FaceColor), pPaint(&t.EdgeColor)
		m["color"] = m["facecolor"]
		m["facealpha"] = pFloat(&t.FaceAlpha, false)
		m["linewidth"] = pFloat(&t.LineWidth, true)
	case *Patch:
		baseProps(m, &t.Base)
		m["xdata"], m["ydata"] = pFloats(&t.X), pFloats(&t.Y)
		m["facecolor"], m["edgecolor"] = pPaint(&t.FaceColor), pPaint(&t.EdgeColor)
		m["color"] = m["facecolor"]
		m["facealpha"] = pFloat(&t.FaceAlpha, false)
		m["linewidth"] = pFloat(&t.LineWidth, true)
		m["linestyle"] = pLineStyle(&t.LineStyle)
	case *Text:
		baseProps(m, &t.Base)
		m["string"] = pString(&t.String)
		m["fontsize"] = pFloat(&t.FontSize, true)
		m["fontweight"] = pEnum(&t.FontWeight, "normal", "bold")
		m["color"] = pPaint(&t.Color)
		m["rotation"] = pFloat(&t.Rotation, false)
		m["horizontalalignment"] = pEnum(&t.HAlign, "left", "center", "right")
		m["verticalalignment"] = pEnum(&t.VAlign, "top", "middle", "bottom", "baseline")
		m["interpreter"] = pEnum(&t.Interpreter, "tex", "none")
		m["position"] = prop{
			get: func() any { return []float64{t.X, t.Y, 0} },
			set: func(v any) error {
				f, ok := asFloats(v)
				if !ok || (len(f) != 2 && len(f) != 3) {
					return fmt.Errorf("expected an [x y] vector")
				}
				t.X, t.Y = f[0], f[1]
				return nil
			},
		}
	case *Image:
		baseProps(m, &t.Base)
		xd, yd := pPair(&t.XData, nil), pPair(&t.YData, nil)
		m["xdata"], m["ydata"] = xd, yd
		m["cdatamapping"] = prop{
			get: func() any {
				if t.Scaled {
					return "scaled"
				}
				return "direct"
			},
			set: func(v any) error {
				s, _ := v.(string)
				switch strings.ToLower(s) {
				case "scaled":
					t.Scaled = true
				case "direct":
					t.Scaled = false
				default:
					return fmt.Errorf(`expected "scaled" or "direct", got %v`, v)
				}
				return nil
			},
		}
	case *Contour:
		baseProps(m, &t.Base)
		m["linecolor"] = pPaint(&t.Color)
		m["color"] = m["linecolor"]
		m["linewidth"] = pFloat(&t.LineWidth, true)
		m["linestyle"] = pLineStyle(&t.LineStyle)
		m["levellist"] = pFloats(&t.Levels)
	default:
		return "", nil
	}
	return obj.(Object).Kind(), m
}

func objectName(obj any) string {
	return fmt.Sprintf("%T", obj)
}

func lookupProp(obj any, name string) (string, prop, error) {
	kind, m := propsOf(obj)
	if m == nil {
		return "", prop{}, &PropertyError{Object: objectName(obj), Name: name, Kind: ErrUnknownProperty}
	}
	p, ok := m[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return kind, prop{}, &PropertyError{Object: kind, Name: name, Kind: ErrUnknownProperty}
	}
	return kind, p, nil
}

// Set assigns a handle-graphics style property by case-insensitive name.
// obj is a *Figure, *Axes, *Legend or any object type of this package.
// Values are loosely typed: numbers (float64, int), strings, []float64,
// []string, bool, Color or Paint, as fits the property; on/off properties
// accept "on"/"off" or a bool, colours accept names, hex strings and
// [r g b] triples. Errors are *PropertyError values: unknown names match
// ErrUnknownProperty and unusable values ErrBadPropertyValue.
func Set(obj any, name string, val any) error {
	kind, p, err := lookupProp(obj, name)
	if err != nil {
		return err
	}
	if p.set == nil {
		return &PropertyError{Object: kind, Name: name, Kind: ErrReadOnlyProperty}
	}
	if err := p.set(val); err != nil {
		return &PropertyError{Object: kind, Name: name, Kind: ErrBadPropertyValue, Detail: err.Error()}
	}
	return nil
}

// SetAll applies name/value pairs in order, as in set(h, 'LineWidth', 2,
// 'Color', 'r'). It stops at the first error.
func SetAll(obj any, pairs ...any) error {
	if len(pairs)%2 != 0 {
		return &PropertyError{Object: objectName(obj), Name: "", Kind: ErrBadPropertyValue, Detail: "property names and values must come in pairs"}
	}
	for i := 0; i < len(pairs); i += 2 {
		name, ok := pairs[i].(string)
		if !ok {
			return &PropertyError{Object: objectName(obj), Name: fmt.Sprint(pairs[i]), Kind: ErrBadPropertyValue, Detail: "property name must be a string"}
		}
		if err := Set(obj, name, pairs[i+1]); err != nil {
			return err
		}
	}
	return nil
}

// Get reads a property by case-insensitive name. Numbers come back as
// float64, vectors as []float64, on/off switches as "on"/"off", colours as
// an [r g b] []float64 or one of the strings "none", "auto", "flat", and
// string lists as []string.
func Get(obj any, name string) (any, error) {
	_, p, err := lookupProp(obj, name)
	if err != nil {
		return nil, err
	}
	return p.get(), nil
}

// HasProperty reports whether obj has the named property.
func HasProperty(obj any, name string) bool {
	_, _, err := lookupProp(obj, name)
	return err == nil
}

// Properties lists the property names of obj in lower case, sorted; nil
// for an unsupported object.
func Properties(obj any) []string {
	_, m := propsOf(obj)
	if m == nil {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
