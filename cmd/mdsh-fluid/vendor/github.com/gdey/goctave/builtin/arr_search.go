package builtin

import (
	"math"
	"sort"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// Array family: searching (find, lookup).

func registerArrSearch(in *interp.Interp) {
	regM(in, arrFind, "find")
	regM(in, arrLookup, "lookup")
}

func arrFind(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	if err := c.NArgout(3); err != nil {
		return nil, err
	}
	a, err := arrArray(c, 0)
	if err != nil {
		return nil, err
	}
	limit := -1
	if len(c.Args) >= 2 {
		na, ok := c.Args[1].(*value.Array)
		if !ok || na.Numel() != 1 || na.Float(0) != math.Trunc(na.Float(0)) || na.Float(0) < 0 {
			return nil, c.Errorf("N must be a non-negative integer")
		}
		limit = int(math.Min(na.Float(0), 1<<40))
	}
	last := false
	if len(c.Args) == 3 {
		s, err := value.StringValue(c.Args[2])
		if err != nil || (s != "first" && s != "last") {
			return nil, c.Errorf(`DIRECTION must be "first" or "last"`)
		}
		last = s == "last"
	}
	var pos []int
	if a.IsComplex() {
		for i, z := range a.Complex128s() {
			if z != 0 {
				pos = append(pos, i)
			}
		}
	} else {
		for i, x := range a.Float64s() {
			if x != 0 {
				pos = append(pos, i)
			}
		}
	}
	if limit >= 0 && len(pos) > limit {
		if last {
			pos = pos[len(pos)-limit:]
		} else {
			pos = pos[:limit]
		}
	}
	d := a.Dims()
	k := len(pos)
	var shape []int
	switch {
	case len(d) == 2 && d[0] == 1 && d[1] != 1:
		shape = []int{1, k}
	case len(d) == 2 && d[0] == 0 && d[1] == 0:
		shape = []int{0, 0}
	case a.Numel() == 1 && k == 0:
		shape = []int{0, 0}
	default:
		shape = []int{k, 1}
	}
	mk := func(f func(p int) float64) value.Value {
		xs := make([]float64, k)
		for i, p := range pos {
			xs[i] = f(p)
		}
		return value.New(append([]int(nil), shape...), xs)
	}
	if c.Nargout <= 1 {
		return one(mk(func(p int) float64 { return float64(p + 1) })), nil
	}
	rows := max(d[0], 1)
	out := []value.Value{
		mk(func(p int) float64 { return float64(p%rows + 1) }),
		mk(func(p int) float64 { return float64(p/rows + 1) }),
	}
	if c.Nargout == 3 {
		v, err := arrGather(a, pos, shape)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func arrLookup(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	if tc, ok := c.Args[0].(*value.Cell); ok {
		return arrLookupStrings(c, tc)
	}
	_, table, err := arrRealFloats(c, 0, "TABLE")
	if err != nil {
		return nil, err
	}
	ya, ys, err := arrRealFloats(c, 1, "Y")
	if err != nil {
		return nil, err
	}
	opt := ""
	if len(c.Args) == 3 {
		if opt, err = c.String(2); err != nil {
			return nil, err
		}
		for _, ch := range opt {
			if !strings.ContainsRune("mblr", ch) {
				return nil, c.Errorf("unrecognized option: %c", ch)
			}
		}
	}
	has := func(ch string) bool { return strings.Contains(opt, ch) }
	n := len(table)
	desc := n > 1 && table[0] > table[n-1]
	out := make([]float64, len(ys))
	match := make([]bool, len(ys))
	for i, y := range ys {
		var k int
		if desc {
			k = sort.Search(n, func(j int) bool { return table[j] < y })
		} else {
			k = sort.Search(n, func(j int) bool { return table[j] > y })
		}
		match[i] = k > 0 && table[k-1] == y
		if has("l") {
			k = max(k, 1)
		}
		if has("r") {
			k = max(min(k, n-1), 0)
		}
		out[i] = float64(k)
	}
	dims := append([]int(nil), ya.Dims()...)
	if has("b") {
		return one(value.New(dims, match)), nil
	}
	if has("m") {
		for i := range out {
			if !match[i] {
				out[i] = 0
			}
		}
	}
	return one(value.New(dims, out)), nil
}

// arrLookupStrings implements lookup for a sorted cell array of strings:
// Y is a string or a cell array of strings.
func arrLookupStrings(c *interp.Call, tc *value.Cell) ([]value.Value, error) {
	table := make([]string, tc.Numel())
	for i := range table {
		s, err := value.StringValue(tc.Peek(i))
		if err != nil {
			return nil, c.Errorf("TABLE must be a cell array of strings")
		}
		table[i] = s
	}
	var keys []string
	dims := []int{1, 1}
	switch y := c.Args[1].(type) {
	case *value.Cell:
		dims = append([]int(nil), y.Dims()...)
		for i := 0; i < y.Numel(); i++ {
			s, err := value.StringValue(y.Peek(i))
			if err != nil {
				return nil, c.Errorf("Y must be a string or a cell array of strings")
			}
			keys = append(keys, s)
		}
	default:
		s, err := value.StringValue(c.Args[1])
		if err != nil {
			return nil, c.Errorf("Y must be a string or a cell array of strings")
		}
		keys = []string{s}
	}
	opt := ""
	if len(c.Args) == 3 {
		var err error
		if opt, err = c.String(2); err != nil {
			return nil, err
		}
	}
	n := len(table)
	out := make([]float64, len(keys))
	match := make([]bool, len(keys))
	for i, k := range keys {
		p := sort.Search(n, func(j int) bool { return table[j] > k })
		match[i] = p > 0 && table[p-1] == k
		out[i] = float64(p)
	}
	if strings.Contains(opt, "b") {
		return one(value.New(dims, match)), nil
	}
	if strings.Contains(opt, "m") {
		for i := range out {
			if !match[i] {
				out[i] = 0
			}
		}
	}
	return one(value.New(dims, out)), nil
}
