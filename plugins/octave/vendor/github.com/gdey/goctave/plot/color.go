package plot

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Color is an RGBA colour with components in [0, 1].
type Color struct {
	R, G, B, A float64
}

// RGB returns an opaque colour.
func RGB(r, g, b float64) Color { return Color{R: r, G: g, B: b, A: 1} }

// Common colours.
var (
	Black = RGB(0, 0, 0)
	White = RGB(1, 1, 1)
)

// Hex returns the colour as "#rrggbb" (alpha is not included).
func (c Color) Hex() string {
	return fmt.Sprintf("#%02x%02x%02x", to8(c.R), to8(c.G), to8(c.B))
}

// Triple returns the colour as an Octave style [r g b] slice.
func (c Color) Triple() []float64 { return []float64{c.R, c.G, c.B} }

// Luminance returns the relative luminance (0 = black, 1 = white).
func (c Color) Luminance() float64 { return 0.2126*c.R + 0.7152*c.G + 0.0722*c.B }

func to8(v float64) int {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return int(math.Round(v * 255))
}

var colorNames = map[string]Color{
	"r": RGB(1, 0, 0), "red": RGB(1, 0, 0),
	"g": RGB(0, 1, 0), "green": RGB(0, 1, 0),
	"b": RGB(0, 0, 1), "blue": RGB(0, 0, 1),
	"c": RGB(0, 1, 1), "cyan": RGB(0, 1, 1),
	"m": RGB(1, 0, 1), "magenta": RGB(1, 0, 1),
	"y": RGB(1, 1, 0), "yellow": RGB(1, 1, 0),
	"k": RGB(0, 0, 0), "black": RGB(0, 0, 0),
	"w": RGB(1, 1, 1), "white": RGB(1, 1, 1),
}

// ParseColor parses a colour name ("red"), short name ("r") or hex string
// ("#RRGGBB", "#RGB", "#RRGGBBAA"). Names are case-insensitive.
func ParseColor(s string) (Color, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	if c, ok := colorNames[t]; ok {
		return c, nil
	}
	if strings.HasPrefix(t, "#") {
		h := t[1:]
		if len(h) == 3 {
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		if len(h) == 6 || len(h) == 8 {
			n, err := strconv.ParseUint(h, 16, 64)
			if err == nil {
				c := Color{A: 1}
				if len(h) == 8 {
					c.A = float64(n&0xff) / 255
					n >>= 8
				}
				c.R = float64(n>>16&0xff) / 255
				c.G = float64(n>>8&0xff) / 255
				c.B = float64(n&0xff) / 255
				return c, nil
			}
		}
	}
	return Color{}, fmt.Errorf("plot: invalid color %q", s)
}

// ColorFromTriple converts an [r g b] or [r g b a] slice with components in
// [0, 1] to a Color.
func ColorFromTriple(v []float64) (Color, error) {
	if len(v) != 3 && len(v) != 4 {
		return Color{}, fmt.Errorf("plot: color must be an [r g b] triple, got %d values", len(v))
	}
	for _, x := range v {
		if math.IsNaN(x) || x < 0 || x > 1 {
			return Color{}, fmt.Errorf("plot: color components must be in [0, 1], got %g", x)
		}
	}
	c := Color{R: v[0], G: v[1], B: v[2], A: 1}
	if len(v) == 4 {
		c.A = v[3]
	}
	return c, nil
}

// ToColor converts a loosely typed colour value: a Color, a name or hex
// string, or an [r g b] slice.
func ToColor(v any) (Color, error) {
	switch t := v.(type) {
	case Color:
		return t, nil
	case string:
		return ParseColor(t)
	case []float64:
		return ColorFromTriple(t)
	case [3]float64:
		return ColorFromTriple(t[:])
	}
	return Color{}, fmt.Errorf("plot: cannot use %T as a color", v)
}

// PaintMode says how a Paint is to be interpreted.
type PaintMode int

// Paint modes.
const (
	// PaintAuto lets the owner pick the colour (next colour of the axes
	// colour order, the line colour for marker edges, the theme colour for
	// text, ...). It is the zero value.
	PaintAuto PaintMode = iota
	// PaintNone draws nothing.
	PaintNone
	// PaintSolid uses Paint.Color.
	PaintSolid
	// PaintFlat takes the colour from colour data through the colormap.
	PaintFlat
)

// Paint is a colour property that may also be "auto", "none" or "flat".
type Paint struct {
	Mode  PaintMode
	Color Color
}

// Solid returns a Paint of the given colour.
func Solid(c Color) Paint { return Paint{Mode: PaintSolid, Color: c} }

// NoPaint is the "none" paint.
var NoPaint = Paint{Mode: PaintNone}

// IsAuto reports whether the paint is unset.
func (p Paint) IsAuto() bool { return p.Mode == PaintAuto }

// Or resolves the paint: a solid paint yields its colour, an auto (or flat)
// paint yields fallback, and "none" yields ok == false.
func (p Paint) Or(fallback Color) (c Color, ok bool) {
	switch p.Mode {
	case PaintSolid:
		return p.Color, true
	case PaintNone:
		return Color{}, false
	}
	return fallback, true
}

// ParsePaint converts a loosely typed value to a Paint: the strings "none",
// "auto" and "flat", or anything ToColor accepts.
func ParsePaint(v any) (Paint, error) {
	if p, ok := v.(Paint); ok {
		return p, nil
	}
	if s, ok := v.(string); ok {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "none":
			return NoPaint, nil
		case "auto":
			return Paint{}, nil
		case "flat":
			return Paint{Mode: PaintFlat}, nil
		}
	}
	c, err := ToColor(v)
	if err != nil {
		return Paint{}, err
	}
	return Solid(c), nil
}

// DefaultColorOrder returns a fresh copy of the default 7-colour order used
// to cycle series colours.
func DefaultColorOrder() []Color {
	return []Color{
		RGB(0, 0.4470, 0.7410),
		RGB(0.8500, 0.3250, 0.0980),
		RGB(0.9290, 0.6940, 0.1250),
		RGB(0.4940, 0.1840, 0.5560),
		RGB(0.4660, 0.6740, 0.1880),
		RGB(0.3010, 0.7450, 0.9330),
		RGB(0.6350, 0.0780, 0.1840),
	}
}

// DefaultColormapSize is the number of entries of a colormap when none is
// requested.
const DefaultColormapSize = 64

// viridisAnchors are equally spaced samples of the viridis map; values in
// between are interpolated linearly.
var viridisAnchors = []Color{
	RGB(0.267, 0.005, 0.329), RGB(0.283, 0.141, 0.458), RGB(0.254, 0.265, 0.530),
	RGB(0.207, 0.372, 0.553), RGB(0.164, 0.471, 0.558), RGB(0.128, 0.567, 0.551),
	RGB(0.135, 0.659, 0.518), RGB(0.267, 0.749, 0.441), RGB(0.478, 0.821, 0.318),
	RGB(0.741, 0.873, 0.150), RGB(0.993, 0.906, 0.144),
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func lerpAnchors(a []Color, t float64) Color {
	p := clamp01(t) * float64(len(a)-1)
	i := int(p)
	if i >= len(a)-1 {
		return a[len(a)-1]
	}
	f := p - float64(i)
	return RGB(a[i].R+(a[i+1].R-a[i].R)*f, a[i].G+(a[i+1].G-a[i].G)*f, a[i].B+(a[i+1].B-a[i].B)*f)
}

func hsvColor(h, s, v float64) Color {
	h = (h - math.Floor(h)) * 6
	i := math.Floor(h)
	f := h - i
	p, q, t := v*(1-s), v*(1-s*f), v*(1-s*(1-f))
	switch int(i) % 6 {
	case 0:
		return RGB(v, t, p)
	case 1:
		return RGB(q, v, p)
	case 2:
		return RGB(p, v, t)
	case 3:
		return RGB(p, q, v)
	case 4:
		return RGB(t, p, v)
	}
	return RGB(v, p, q)
}

var colormapFuncs = map[string]func(t float64) Color{
	"viridis": func(t float64) Color { return lerpAnchors(viridisAnchors, t) },
	"jet": func(t float64) Color {
		return RGB(clamp01(1.5-math.Abs(4*t-3)), clamp01(1.5-math.Abs(4*t-2)), clamp01(1.5-math.Abs(4*t-1)))
	},
	"gray": func(t float64) Color { return RGB(t, t, t) },
	"hot": func(t float64) Color {
		return RGB(clamp01(t*8/3), clamp01(t*8/3-1), clamp01(t*4-3))
	},
	"cool":   func(t float64) Color { return RGB(t, 1-t, 1) },
	"spring": func(t float64) Color { return RGB(1, t, 1-t) },
	"summer": func(t float64) Color { return RGB(t, 0.5+t/2, 0.4) },
	"autumn": func(t float64) Color { return RGB(1, t, 0) },
	"winter": func(t float64) Color { return RGB(0, t, 1-t/2) },
	"copper": func(t float64) Color { return RGB(clamp01(1.25*t), 0.7812*t, 0.4975*t) },
	"hsv":    func(t float64) Color { return hsvColor(t, 1, 1) },
}

// ColormapNames lists the built-in colormaps.
func ColormapNames() []string {
	return []string{"autumn", "cool", "copper", "gray", "hot", "hsv", "jet", "spring", "summer", "viridis", "winter"}
}

// Colormap returns n colours of the named built-in colormap ("viridis",
// "jet", "gray", "hot", "cool", ...). n <= 0 selects DefaultColormapSize.
// "grey" is accepted as an alias of "gray".
func Colormap(name string, n int) ([]Color, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "grey" {
		key = "gray"
	}
	f, ok := colormapFuncs[key]
	if !ok {
		return nil, fmt.Errorf("plot: unknown colormap %q", name)
	}
	if n <= 0 {
		n = DefaultColormapSize
	}
	out := make([]Color, n)
	for i := range out {
		t := 0.0
		if n > 1 {
			t = float64(i) / float64(n-1)
		}
		if key == "hsv" && n > 1 {
			t = float64(i) / float64(n)
		}
		out[i] = f(t)
	}
	return out, nil
}

// DefaultColormap returns the default colormap (viridis, 64 entries).
func DefaultColormap() []Color {
	m, _ := Colormap("viridis", 0)
	return m
}

// MapColor maps v, scaled from [lo, hi], onto the colormap, clamping at the
// ends. ok is false for NaN values or an empty map.
func MapColor(cmap []Color, v, lo, hi float64) (c Color, ok bool) {
	if len(cmap) == 0 || math.IsNaN(v) {
		return Color{}, false
	}
	t := 0.0
	if hi > lo {
		t = (v - lo) / (hi - lo)
	}
	i := int(math.Floor(t * float64(len(cmap))))
	if i < 0 {
		i = 0
	}
	if i >= len(cmap) {
		i = len(cmap) - 1
	}
	return cmap[i], true
}
