package builtin

import (
	"math"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// strRegisterBase registers the number-base conversions.
func strRegisterBase(in *interp.Interp) {
	reg(in, func(c *interp.Call) ([]value.Value, error) { return strDec2base(c, 2) }, "dec2bin")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return strDec2base(c, 16) }, "dec2hex")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return strDec2base(c, 0) }, "dec2base")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return strBase2dec(c, 2) }, "bin2dec")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return strBase2dec(c, 16) }, "hex2dec")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return strBase2dec(c, 0) }, "base2dec")
	in.MarkNonRetaining("dec2bin", "dec2hex", "dec2base", "bin2dec", "hex2dec", "base2dec")
}

const strDigits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// strBaseArg reads the BASE argument of dec2base/base2dec: an integer
// from 2 to 36 or a string of digit symbols.
func strBaseArg(c *interp.Call, v value.Value) (symbols string, custom bool, err error) {
	if s, ok := strText(v); ok {
		if len(s) < 2 {
			return "", false, c.Errorf("symbols representing digits must be unique")
		}
		for i := 0; i < len(s); i++ {
			if strings.IndexByte(s[i+1:], s[i]) >= 0 {
				return "", false, c.Errorf("symbols representing digits must be unique")
			}
			if strings.IndexByte(strSpace, s[i]) >= 0 {
				return "", false, c.Errorf("whitespace characters are not valid symbols")
			}
		}
		return s, true, nil
	}
	a, ok := v.(*value.Array)
	if !ok || a.Numel() != 1 || a.IsComplex() {
		return "", false, c.Errorf("BASE must be an integer between 2 and 36, or a string of symbols")
	}
	b := a.Float(0)
	if b != math.Trunc(b) || b < 2 || b > 36 {
		return "", false, c.Errorf("BASE must be an integer between 2 and 36, or a string of symbols")
	}
	return strDigits[:int(b)], false, nil
}

// strDec2base implements dec2bin (base 2), dec2hex (base 16) and
// dec2base (base 0: taken from the second argument).
func strDec2base(c *interp.Call, base int) ([]value.Value, error) {
	tk := ticker{c: c}
	args := c.Args
	symbols := ""
	if base == 0 {
		if err := c.NArgs(2, 3); err != nil {
			return nil, err
		}
		var err error
		if symbols, _, err = strBaseArg(c, args[1]); err != nil {
			return nil, err
		}
		args = append([]value.Value{args[0]}, args[2:]...)
	} else {
		if err := c.NArgs(1, 2); err != nil {
			return nil, err
		}
		symbols = strDigits[:base]
	}
	var xs []float64
	var collect func(v value.Value) error
	collect = func(v value.Value) error {
		switch t := v.(type) {
		case *value.Cell:
			for i := 0; i < t.Numel(); i++ {
				if err := collect(t.Peek(i)); err != nil {
					return err
				}
			}
			return nil
		case *value.Array:
			if !t.IsComplex() && t.Class() != value.Char {
				xs = append(xs, t.Float64s()...)
				return nil
			}
		}
		return interp.Errorf("", "dec2base: input must be real numbers")
	}
	if err := collect(args[0]); err != nil {
		return nil, err
	}
	for i, x := range xs {
		if err := tk.tick(); err != nil {
			return nil, err
		}
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return nil, interp.Errorf("", "dec2base: input must be real non-negative integers")
		}
		// Fractions are dropped. dec2bin and dec2hex show a negative
		// number in two's complement of the smallest fitting integer
		// width; dec2base uses the magnitude.
		x = math.Trunc(x)
		if x < 0 {
			switch {
			case base == 0:
				x = -x
			case x >= -128:
				x += 256
			case x >= -32768:
				x += 65536
			case x >= -2147483648:
				x += 4294967296
			default:
				x += 18446744073709551616
			}
		}
		xs[i] = x
	}
	width := 0
	if len(args) == 2 {
		l, ok := args[1].(*value.Array)
		if !ok || l.Numel() != 1 || l.IsComplex() || l.Float(0) < 0 || l.Float(0) != math.Trunc(l.Float(0)) {
			return nil, c.Errorf("LEN must be a non-negative integer")
		}
		if l.Float(0) > 1<<40 {
			return nil, errOutOfMemory()
		}
		width = int(l.Float(0))
	}
	if len(xs) == 0 {
		// Octave's dec2base indexes its empty digit table here.
		return nil, interp.Errorf("Octave:index-out-of-bounds", "str(_,1): out of bound 0 (dimensions are 0x0)")
	}
	b := float64(len(symbols))
	rows := make([]string, len(xs))
	for i, x := range xs {
		if err := tk.tick(); err != nil {
			return nil, err
		}
		var digits []byte
		for x > 0 {
			d := math.Mod(x, b)
			digits = append(digits, symbols[int(d)])
			x = math.Floor(x / b)
		}
		if len(digits) == 0 {
			digits = []byte{symbols[0]}
		}
		for l, r := 0, len(digits)-1; l < r; l, r = l+1, r-1 {
			digits[l], digits[r] = digits[r], digits[l]
		}
		rows[i] = string(digits)
		width = max(width, len(rows[i]))
	}
	// The padded rows and the char matrix built from them.
	if err := allocN(mulInt(width, len(rows)), 2*szByte); err != nil {
		return nil, err
	}
	for i, r := range rows {
		if err := tk.tick(); err != nil {
			return nil, err
		}
		rows[i] = strings.Repeat(symbols[:1], width-len(r)) + r
	}
	if len(rows) == 1 {
		return one(value.Str(rows[0])), nil
	}
	return one(value.CharMatrix(rows)), nil
}

// strBase2dec implements bin2dec, hex2dec and base2dec (base 0: taken
// from the second argument).
func strBase2dec(c *interp.Call, base int) ([]value.Value, error) {
	tk := ticker{c: c}
	symbols, custom := "", false
	if base == 0 {
		if err := c.NArgs(2, 2); err != nil {
			return nil, err
		}
		var err error
		if symbols, custom, err = strBaseArg(c, c.Args[1]); err != nil {
			return nil, err
		}
	} else {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		symbols = strDigits[:base]
	}
	var rows []string
	dims := []int{1, 1}
	switch t := c.Args[0].(type) {
	case *value.Cell:
		cl, ok := strIsCellstr(t)
		if !ok {
			return nil, interp.Errorf("", "base2dec: STR must be a string or cellstring")
		}
		rows = strCellTexts(cl)
		dims = []int{len(rows), 1}
		if len(rows) == 0 {
			return one(value.Zeros(value.Double, 0, 1)), nil
		}
	case *value.Array:
		if t.Class() != value.Char {
			return nil, interp.Errorf("", "base2dec: STR must be a string or cellstring")
		}
		if t.Numel() == 0 {
			return one(value.Zeros(value.Double, 0, 1)), nil
		}
		rows = strRows(t)
		dims = []int{len(rows), 1}
	default:
		return nil, interp.Errorf("", "base2dec: STR must be a string or cellstring")
	}
	b := float64(len(symbols))
	out := make([]float64, len(rows))
	for i, r := range rows {
		if err := tk.tick(); err != nil {
			return nil, err
		}
		if !custom {
			r = strings.ReplaceAll(r, " ", "") // spaces are ignored
		} else {
			r = strings.Trim(r, " ")
		}
		if !custom {
			r = strUpper(r)
		}
		x := 0.0
		if r == "" {
			x = math.NaN()
		}
		for j := 0; j < len(r); j++ {
			d := strings.IndexByte(symbols, r[j])
			if d < 0 {
				x = math.NaN()
				break
			}
			x = x*b + float64(d)
		}
		out[i] = x
	}
	return one(value.New(dims, out)), nil
}
