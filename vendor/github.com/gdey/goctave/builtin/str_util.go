package builtin

import (
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// This file holds the helpers shared by the string family (str_*.go).
// Octave strings are byte strings; every function of the family works on
// bytes, never on runes.

func init() { addFamily(registerStr) }

// registerStr registers the string family.
func registerStr(in *interp.Interp) {
	strRegisterBasic(in)
	strRegisterCompare(in)
	strRegisterSearch(in)
	strRegisterConvert(in)
	strRegisterBase(in)
	strRegisterRegexp(in)
	strRegisterScan(in)
	strRegisterDate(in)
	applySignatures(in, strArity)
}

// strSpace is the set of bytes isspace accepts.
const strSpace = " \t\n\v\f\r"

// strTrimSet is the set of bytes strtrim and deblank remove.
const strTrimSet = " \t\n\v\f\r\x00"

// strBytes returns the column-major bytes of a char array (nil for any
// other array).
func strBytes(a *value.Array) []byte {
	d, _ := value.Data[uint8](a)
	return d
}

// strChar returns v as a char array.
func strChar(v value.Value) (*value.Array, bool) {
	a, ok := v.(*value.Array)
	if !ok || a.Class() != value.Char {
		return nil, false
	}
	return a, true
}

// strText returns the text of a char array: the row for a row vector, the
// column-major bytes for any other shape. ok is false for a non-char value.
func strText(v value.Value) (s string, ok bool) {
	a, isChar := strChar(v)
	if !isChar {
		return "", false
	}
	return string(strBytes(a)), true
}

// strIsRowText reports whether v is a char array with at most one row
// (what Octave calls a string).
func strIsRowText(v value.Value) bool {
	a, ok := strChar(v)
	if !ok {
		return false
	}
	d := a.Dims()
	return len(d) == 2 && (d[0] == 1 || a.Numel() == 0)
}

// strRow returns s as a 1xN char row; unlike value.Str the empty string
// gives a 1x0 array (the result of indexing such as s(1:0)).
func strRow(s string) *value.Array {
	return value.NewChar([]int{1, len(s)}, []byte(s))
}

// strLike returns s as a char row, 0x0 when s is empty and the source
// value src was itself 0x0, and 1x0 otherwise.
func strLike(s string, src value.Value) *value.Array {
	if s == "" {
		if a, ok := src.(*value.Array); ok {
			if d := a.Dims(); len(d) == 2 && d[0] == 0 && d[1] == 0 {
				return value.Str("")
			}
		}
	}
	return strRow(s)
}

// strRows returns the rows of a char array (N-d arrays are treated as
// their 2-d column-major unfolding).
func strRows(a *value.Array) []string {
	d := a.Dims()
	m := d[0]
	if m == 0 {
		return nil
	}
	b := strBytes(a)
	n := len(b) / m
	out := make([]string, m)
	buf := make([]byte, n)
	for i := 0; i < m; i++ {
		for j := 0; j < n; j++ {
			buf[j] = b[i+j*m]
		}
		out[i] = string(buf)
	}
	return out
}

// strMapCell applies f to every element of c and returns a cell of the
// same dimensions.
func strMapCell(c *value.Cell, f func(v value.Value) (value.Value, error)) (value.Value, error) {
	n := c.Numel()
	out := make([]value.Value, n)
	for i := 0; i < n; i++ {
		v, err := f(c.At(i))
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return value.CellFrom(strDims(c.Dims()), out), nil
}

// strDims copies a dimension vector.
func strDims(d []int) []int {
	return append([]int(nil), d...)
}

// strIsCellstr reports whether v is a cell array whose elements are all
// char arrays.
func strIsCellstr(v value.Value) (*value.Cell, bool) {
	c, ok := v.(*value.Cell)
	if !ok {
		return nil, false
	}
	for i := 0; i < c.Numel(); i++ {
		if _, ok := strChar(c.Peek(i)); !ok {
			return nil, false
		}
	}
	return c, true
}

// strCellTexts returns the texts of a cellstr.
func strCellTexts(c *value.Cell) []string {
	out := make([]string, c.Numel())
	for i := range out {
		out[i], _ = strText(c.Peek(i))
	}
	return out
}

// strList returns the strings of a char row or of a cellstr.
func strList(v value.Value) ([]string, bool) {
	if s, ok := strText(v); ok {
		return []string{s}, true
	}
	if c, ok := strIsCellstr(v); ok {
		return strCellTexts(c), true
	}
	return nil, false
}

// strBools returns a logical array.
func strBools(dims []int, data []bool) *value.Array {
	return value.New(strDims(dims), data)
}

// strFloatRow returns a 1xN double row (1x0 when xs is empty).
func strFloatRow(xs []float64) *value.Array {
	return value.New([]int{1, len(xs)}, append([]float64(nil), xs...))
}

// strCellRow returns a 1xN cell (1x0 when empty).
func strCellRow(vals []value.Value) *value.Cell {
	return value.CellFrom([]int{1, len(vals)}, vals)
}

// strEscapes processes backslash escapes the way do_string_escapes does.
// Unrecognised escapes are reported through warn (which may be nil) and
// converted to the bare character.
func strEscapes(s string, warn func(esc byte)) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch != '\\' || i+1 >= len(s) {
			b.WriteByte(ch)
			continue
		}
		i++
		switch e := s[i]; e {
		case 'a':
			b.WriteByte(7)
		case 'b':
			b.WriteByte(8)
		case 'f':
			b.WriteByte(12)
		case 'n':
			b.WriteByte(10)
		case 'r':
			b.WriteByte(13)
		case 't':
			b.WriteByte(9)
		case 'v':
			b.WriteByte(11)
		case '\\', '\'', '"':
			b.WriteByte(e)
		case '0', '1', '2', '3', '4', '5', '6', '7':
			v, k := 0, 0
			for k < 3 && i+k < len(s) && s[i+k] >= '0' && s[i+k] <= '7' {
				v = v*8 + int(s[i+k]-'0')
				k++
			}
			i += k - 1
			b.WriteByte(byte(v))
		case 'x':
			v, k := 0, 0
			for k < 2 && i+1+k < len(s) && strHexVal(s[i+1+k]) >= 0 {
				v = v*16 + strHexVal(s[i+1+k])
				k++
			}
			if k == 0 {
				if warn != nil {
					warn('x')
				}
				b.WriteByte('x')
				break
			}
			i += k
			b.WriteByte(byte(v))
		default:
			if warn != nil {
				warn(e)
			}
			b.WriteByte(e)
		}
	}
	return b.String()
}

// strHexVal returns the value of a hexadecimal digit or -1.
func strHexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// strOptName returns the lower-cased text of an option-name argument.
func strOptName(v value.Value) (string, bool) {
	if !strIsRowText(v) {
		return "", false
	}
	s, _ := strText(v)
	return strings.ToLower(s), true
}

// strTruth returns the truth value of a scalar option value.
func strTruth(v value.Value) (bool, bool) {
	a, ok := v.(*value.Array)
	if !ok || a.Numel() != 1 || a.Class() == value.Char {
		return false, false
	}
	return a.Float(0) != 0, true
}

// strUpperByte and strLowerByte convert ASCII letters only (the C locale).
func strUpperByte(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 32
	}
	return c
}

func strLowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 32
	}
	return c
}

// strLower lower-cases the ASCII letters of s.
func strLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		b[i] = strLowerByte(c)
	}
	return string(b)
}

// strUpper upper-cases the ASCII letters of s.
func strUpper(s string) string {
	b := []byte(s)
	for i, c := range b {
		b[i] = strUpperByte(c)
	}
	return string(b)
}
