package builtin

import (
	"bytes"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// strRegisterCompare registers the strcmp family and startsWith/endsWith.
func strRegisterCompare(in *interp.Interp) {
	reg(in, strCmpFn(false, false), "strcmp")
	reg(in, strCmpFn(true, false), "strcmpi")
	reg(in, strCmpFn(false, true), "strncmp")
	reg(in, strCmpFn(true, true), "strncmpi")
	reg(in, strAffixFn(false), "startsWith")
	reg(in, strAffixFn(true), "endsWith")
	in.MarkNonRetaining("strcmp", "strcmpi", "strncmp", "strncmpi", "startsWith", "endsWith")
}

// strCmpFn builds strcmp (plain), strcmpi (fold), strncmp (prefix) and
// strncmpi (both).
func strCmpFn(fold, prefix bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		want := 2
		if prefix {
			want = 3
		}
		if err := c.NArgs(want, want); err != nil {
			return nil, err
		}
		n := -1
		if prefix {
			na, ok := c.Args[2].(*value.Array)
			if !ok || na.Numel() != 1 || na.IsComplex() {
				return nil, c.Errorf("N must be greater than or equal to 0")
			}
			if n = int(na.Float(0)); na.Float(0) < 0 {
				return nil, c.Errorf("N must be greater than or equal to 0")
			}
		}
		eq := func(x, y value.Value) bool {
			xa, ok1 := strChar(x)
			ya, ok2 := strChar(y)
			if !ok1 || !ok2 {
				return false
			}
			xb, yb := strBytes(xa), strBytes(ya)
			if prefix {
				if len(xb) < n || len(yb) < n {
					return false
				}
				xb, yb = xb[:n], yb[:n]
			} else if !strSameDims(xa.Dims(), ya.Dims()) && (len(xb) != 0 || len(yb) != 0) {
				return false
			}
			if fold {
				return strLower(string(xb)) == strLower(string(yb))
			}
			return bytes.Equal(xb, yb)
		}
		a, b := c.Args[0], c.Args[1]
		ca, aCell := a.(*value.Cell)
		cb, bCell := b.(*value.Cell)
		switch {
		case aCell && bCell:
			switch {
			case strSameDims(ca.Dims(), cb.Dims()):
				out := make([]bool, ca.Numel())
				for i := range out {
					out[i] = eq(ca.Peek(i), cb.Peek(i))
				}
				return one(strBools(ca.Dims(), out)), nil
			case cb.Numel() == 1:
				return one(strCmpCell(ca, cb.Peek(0), eq)), nil
			case ca.Numel() == 1:
				return one(strCmpCell(cb, ca.Peek(0), eq)), nil
			}
			return nil, c.Errorf("nonconformant cell arrays")
		case aCell:
			return one(strCmpCell(ca, b, eq)), nil
		case bCell:
			return one(strCmpCell(cb, a, eq)), nil
		}
		return one(boolVal(eq(a, b))), nil
	}
}

// strCmpCell compares every element of a cell with one value.
// A char matrix with several rows is compared row by row with the cell's
// elements.
func strCmpCell(cl *value.Cell, v value.Value, eq func(x, y value.Value) bool) value.Value {
	out := make([]bool, cl.Numel())
	if a, ok := strChar(v); ok && len(a.Dims()) == 2 && a.Dims()[0] > 1 {
		rows := strRows(a)
		if len(rows) == len(out) {
			for i := range rows {
				out[i] = eq(cl.Peek(i), value.Str(rows[i]))
			}
		}
		return strBools(cl.Dims(), out)
	}
	for i := range out {
		out[i] = eq(cl.Peek(i), v)
	}
	return strBools(cl.Dims(), out)
}

// strAffixFn builds startsWith (suffix false) and endsWith (suffix true).
func strAffixFn(suffix bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		if len(c.Args) != 2 && len(c.Args) != 4 {
			return nil, c.InvalidCall()
		}
		strs, ok := strList(c.Args[0])
		if !ok || (!strIsRowText(c.Args[0]) && c.Args[0].Class() != value.CellClass) {
			return nil, c.Errorf("STR must be a string or cell array of strings")
		}
		pats, ok := strList(c.Args[1])
		if !ok || (!strIsRowText(c.Args[1]) && c.Args[1].Class() != value.CellClass) {
			return nil, c.Errorf("PATTERN must be a string or cell array of strings")
		}
		fold := false
		if len(c.Args) == 4 {
			name, ok := strOptName(c.Args[2])
			if !ok || name != "ignorecase" {
				return nil, c.Errorf("third input must be \"IgnoreCase\"")
			}
			if fold, ok = strTruth(c.Args[3]); !ok {
				return nil, c.Errorf("IGNORE_CASE value must be a logical scalar")
			}
		}
		if fold {
			for i := range pats {
				pats[i] = strLower(pats[i])
			}
		}
		out := make([]bool, len(strs))
		for i, s := range strs {
			if fold {
				s = strLower(s)
			}
			for _, p := range pats {
				if len(p) > len(s) {
					continue
				}
				if (!suffix && s[:len(p)] == p) || (suffix && s[len(s)-len(p):] == p) {
					out[i] = true
					break
				}
			}
		}
		dims := []int{1, 1}
		if cl, ok := c.Args[0].(*value.Cell); ok {
			dims = cl.Dims()
		}
		return one(strBools(dims, out)), nil
	}
}
