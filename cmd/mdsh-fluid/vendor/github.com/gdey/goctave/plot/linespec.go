package plot

import (
	"fmt"
	"strings"
)

// LineStyle is a line pattern: "-", "--", ":", "-." or "none".
type LineStyle string

// Marker is a marker symbol: one of "o + * . x s d ^ v < > p h" or "none".
type Marker string

// Line styles.
const (
	SolidLine   LineStyle = "-"
	DashedLine  LineStyle = "--"
	DottedLine  LineStyle = ":"
	DashDotLine LineStyle = "-."
	NoLine      LineStyle = "none"
)

// NoMarker is the "none" marker.
const NoMarker Marker = "none"

// ParseLineStyle validates a line style name.
func ParseLineStyle(s string) (LineStyle, error) {
	switch t := strings.ToLower(strings.TrimSpace(s)); t {
	case "-", "--", ":", "-.", "none":
		return LineStyle(t), nil
	}
	return "", fmt.Errorf("plot: invalid line style %q", s)
}

var markerLong = map[string]Marker{
	"square": "s", "diamond": "d", "pentagram": "p", "hexagram": "h",
	"circle": "o", "point": ".", "plus": "+", "asterisk": "*", "cross": "x",
}

// ParseMarker validates a marker name; long names such as "square" and
// "diamond" are accepted.
func ParseMarker(s string) (Marker, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	if m, ok := markerLong[t]; ok {
		return m, nil
	}
	if t == "none" {
		return NoMarker, nil
	}
	if len(t) == 1 && strings.Contains("o+*.xsd^v<>ph", t) {
		return Marker(t), nil
	}
	return "", fmt.Errorf("plot: invalid marker %q", s)
}

// LineSpec is the result of parsing an Octave format string such as "r--o".
// The Has* fields tell which parts were present.
type LineSpec struct {
	Color          Color
	HasColor       bool
	LineStyle      LineStyle
	HasLineStyle   bool
	Marker         Marker
	HasMarker      bool
	DisplayName    string
	HasDisplayName bool
}

// ParseLineSpec parses an Octave plot format string: any order of a colour
// letter (r g b c m y k w, or a full colour name), a line style (- -- : -.),
// a marker (o + * . x s d ^ v < > p h) and a legend key between semicolons
// (";text;"). Each part may appear at most once.
func ParseLineSpec(s string) (LineSpec, error) {
	var sp LineSpec
	bad := func(msg string) (LineSpec, error) {
		return LineSpec{}, fmt.Errorf("plot: invalid line specification %q: %s", s, msg)
	}
	longColors := []string{"magenta", "yellow", "black", "white", "green", "cyan", "blue", "red"}
	i := 0
	for i < len(s) {
		ch := s[i]
		rest := s[i:]
		switch {
		case ch == ';':
			j := strings.IndexByte(rest[1:], ';')
			if j < 0 {
				return bad("unterminated legend key")
			}
			if sp.HasDisplayName {
				return bad("more than one legend key")
			}
			sp.DisplayName, sp.HasDisplayName = rest[1:1+j], true
			i += j + 2
		case ch == '-' || ch == ':':
			if sp.HasLineStyle {
				return bad("more than one line style")
			}
			st := LineStyle(rest[:1])
			if strings.HasPrefix(rest, "--") || strings.HasPrefix(rest, "-.") {
				st = LineStyle(rest[:2])
			}
			sp.LineStyle, sp.HasLineStyle = st, true
			i += len(st)
		case ch == ' ':
			i++
		default:
			matched := false
			low := strings.ToLower(rest)
			for _, name := range longColors {
				if strings.HasPrefix(low, name) {
					if sp.HasColor {
						return bad("more than one color")
					}
					sp.Color, sp.HasColor = colorNames[name], true
					i += len(name)
					matched = true
					break
				}
			}
			if matched {
				continue
			}
			if c, ok := colorNames[string(ch)]; ok {
				if sp.HasColor {
					return bad("more than one color")
				}
				sp.Color, sp.HasColor = c, true
				i++
				continue
			}
			if strings.IndexByte("o+*.xsd^v<>ph", ch) >= 0 {
				if sp.HasMarker {
					return bad("more than one marker")
				}
				sp.Marker, sp.HasMarker = Marker(ch), true
				i++
				continue
			}
			return bad(fmt.Sprintf("unexpected %q", string(ch)))
		}
	}
	return sp, nil
}

// IsLineSpec reports whether s parses as a format string. Built-ins use it to
// tell a format argument from a property name.
func IsLineSpec(s string) bool {
	_, err := ParseLineSpec(s)
	return err == nil
}

// Apply copies the parsed parts into lp. Following Octave, a marker without
// a line style means "markers only": the line style becomes "none".
func (sp LineSpec) Apply(lp *LineProps) {
	if sp.HasColor {
		lp.Color = Solid(sp.Color)
	}
	if sp.HasLineStyle {
		lp.LineStyle = sp.LineStyle
	}
	if sp.HasMarker {
		lp.Marker = sp.Marker
		if !sp.HasLineStyle {
			lp.LineStyle = NoLine
		}
	}
}
