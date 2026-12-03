package builtin

// Plotting family: bar charts and histograms.

import (
	"math"
	"sort"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/value"
)

func pltRegisterBars(in *interp.Interp) {
	reg(in, pltBar, "bar", "barh")
	reg(in, pltHist, "hist")
}

// pltBar implements bar and barh: bar(y), bar(x, y), bar(..., width),
// bar(..., "grouped" | "stacked" | "hist" | "histc"), a colour or format
// string and property pairs. The columns of a matrix are the series and its
// rows the positions.
func pltBar(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	var nums []pltMat
	for len(args) > 0 && len(nums) < 3 {
		m, ok := pltNum(args[0])
		if !ok {
			break
		}
		if m.im != nil {
			return nil, c.Errorf("X and Y must be real")
		}
		nums = append(nums, m)
		args = args[1:]
	}
	if len(nums) == 0 {
		return nil, c.InvalidCall()
	}
	width := 0.8
	// A trailing scalar after non-scalar data is the bar width.
	if k := len(nums); k >= 2 && nums[k-1].n() == 1 && (k == 3 || nums[0].n() != 1) {
		width = nums[k-1].d[0]
		nums = nums[:k-1]
		if !(width > 0) {
			return nil, c.Errorf("WIDTH must be a positive scalar")
		}
	}
	var x []float64
	var y pltMat
	switch len(nums) {
	case 1:
		y = nums[0]
	case 2:
		x, y = nums[0].d, nums[1]
		if !nums[0].isVec() {
			return nil, c.Errorf("X must be a vector")
		}
	default:
		return nil, c.InvalidCall()
	}
	if y.isEmpty() {
		return nil, c.Errorf("Y must be a non-empty numeric array")
	}
	if y.r == 1 && (x == nil || len(x) == y.c) { // a row vector is one series
		y.r, y.c = y.c, 1
	}
	if x != nil {
		if len(x) != y.r {
			return nil, c.Errorf("length of X and Y must be equal")
		}
		seen := map[float64]bool{}
		for _, v := range x {
			if seen[v] {
				return nil, c.Errorf("X vector values must be unique")
			}
			seen[v] = true
		}
	}
	layout := plot.BarGrouped
	var face *plot.Color
	var props []value.Value
	for i := 0; i < len(args); i++ {
		s, ok := pltStr(args[i])
		if !ok {
			return nil, c.InvalidCall()
		}
		switch strings.ToLower(s) {
		case "grouped", "group":
			layout = plot.BarGrouped
			continue
		case "stacked", "stack":
			layout = plot.BarStacked
			continue
		case "hist", "histc":
			width = 1
			continue
		}
		if sp, err := plot.ParseLineSpec(s); err == nil && sp.HasColor && !sp.HasMarker && !sp.HasLineStyle {
			col := sp.Color
			face = &col
			continue
		}
		if i+1 >= len(args) {
			return nil, c.Errorf("properties must appear followed by a value (\"%s\")", s)
		}
		props = append(props, args[i], args[i+1])
		i++
	}
	ys := make([][]float64, y.c)
	for j := range ys {
		ys[j] = y.col(j)
	}
	ax.NewPlot()
	var objs []plot.Object
	for _, b := range plot.NewBars(x, ys, layout, width, c.Name == "barh") {
		if face != nil {
			b.FaceColor = plot.Solid(*face)
		}
		if err := pltAdd(c, ax, b); err != nil {
			return nil, err
		}
		objs = append(objs, b)
	}
	for _, o := range objs {
		if err := pltSetPairs(c, o, props); err != nil {
			return nil, err
		}
	}
	return pltRet(c, objs...), nil
}

// pltHist implements hist(y), hist(y, nbins), hist(y, centers), hist(y, x,
// norm) and [nn, xx] = hist(...), which returns the counts and bin centers
// without plotting. The columns of a matrix are binned separately.
func pltHist(c *interp.Call) ([]value.Value, error) {
	args := c.Args
	var hax *plot.Axes
	if len(args) > 1 {
		if h, ok := pltScalar(args[0]); ok && h < 0 {
			if a, isAx := pltPeekObj(c.Interp.Plots(), h).(*plot.Axes); isAx {
				hax = a
				args = args[1:]
			}
		}
	}
	if len(args) < 1 {
		return nil, c.InvalidCall()
	}
	y, ok := pltNum(args[0])
	if !ok || y.im != nil {
		return nil, c.Errorf("Y must be real-valued")
	}
	args = args[1:]
	rowIn := y.r == 1
	if rowIn {
		y.r, y.c = y.c, 1
	}
	if y.isEmpty() {
		return nil, c.Errorf("Y must be a non-empty array")
	}
	nbins := 10
	var centers []float64
	norm := math.NaN()
	nnum := 0
	for len(args) > 0 {
		m, ok := pltNum(args[0])
		if !ok {
			break
		}
		switch nnum {
		case 0:
			switch {
			case m.im != nil:
				return nil, c.Errorf("bin specification must be a numeric scalar or vector")
			case m.isEmpty():
			case m.n() == 1:
				if !(m.d[0] >= 1) || m.d[0] != math.Trunc(m.d[0]) || m.d[0] > 1e7 {
					return nil, c.Errorf("number of bins NBINS must be positive")
				}
				nbins = int(m.d[0])
			default:
				if !m.isVec() {
					return nil, c.Errorf("bin specification must be a numeric scalar or vector")
				}
				centers = append([]float64(nil), m.d...)
				sort.Float64s(centers)
			}
		case 1:
			if m.n() != 1 || !(m.d[0] > 0) {
				return nil, c.Errorf("NORM must be a numeric constant > 0")
			}
			norm = m.d[0]
		default:
			return nil, c.InvalidCall()
		}
		nnum++
		args = args[1:]
	}
	if len(args)%2 != 0 {
		return nil, c.Errorf("properties must appear followed by a value")
	}
	// Common bin centers for all columns, from the range of the whole
	// data set.
	if centers == nil {
		_, centers = plot.Histogram(y.d, nbins)
	}
	nb := len(centers)
	counts := make([][]float64, y.c)
	for j := range counts {
		counts[j] = plot.HistogramCenters(y.col(j), centers)
		if !math.IsNaN(norm) {
			sum := 0.0
			for _, v := range counts[j] {
				sum += v
			}
			if sum > 0 {
				for i := range counts[j] {
					counts[j][i] *= norm / sum
				}
			}
		}
	}
	if c.Nargout > 0 {
		flat := make([]float64, 0, nb*y.c)
		for _, col := range counts {
			flat = append(flat, col...)
		}
		var nn, xx value.Value
		if y.c == 1 {
			// Vector input gives row vectors.
			nn, xx = value.Matrix(1, nb, flat), value.Matrix(1, nb, centers)
		} else {
			nn, xx = value.Matrix(nb, y.c, flat), value.Matrix(nb, 1, centers)
		}
		if c.Nargout == 1 {
			return one(nn), nil
		}
		return []value.Value{nn, xx}, nil
	}
	if hax == nil {
		hax = c.Interp.Plots().Gca()
	} else {
		c.Interp.Plots().MarkDirty(c.Interp.Plots().Owner(hax))
	}
	hax.NewPlot()
	var objs []plot.Object
	for _, b := range plot.NewBars(centers, counts, plot.BarGrouped, 1, false) {
		if err := pltAdd(c, hax, b); err != nil {
			return nil, err
		}
		objs = append(objs, b)
	}
	for _, o := range objs {
		if err := pltSetPairs(c, o, args); err != nil {
			return nil, err
		}
	}
	return none(), nil
}
