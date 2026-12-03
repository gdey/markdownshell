package plot

import (
	"math"
	"sort"
)

// Histogram bins data into nbins equally wide bins following Octave's hist:
// the centers are equally spaced between min(data) and max(data), the outer
// bins being half a bin width inside the extremes. nbins <= 0 selects the
// default of 10. NaN values are ignored. A value on a bin boundary is
// counted in the upper bin.
func Histogram(data []float64, nbins int) (counts, centers []float64) {
	if nbins <= 0 {
		nbins = 10
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, v := range data {
		if math.IsNaN(v) {
			continue
		}
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	if lo > hi {
		lo, hi = 0, 1
	}
	if lo == hi || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		if math.IsInf(lo, 0) || math.IsInf(hi, 0) {
			lo, hi = 0, 1
		} else {
			lo, hi = lo-0.5, hi+0.5
		}
	}
	w := (hi - lo) / float64(nbins)
	centers = make([]float64, nbins)
	for i := range centers {
		centers[i] = lo + (float64(i)+0.5)*w
	}
	return HistogramCenters(data, centers), centers
}

// HistogramCenters counts data into bins given by their centers (which need
// not be equally spaced; they are used in ascending order). Bin boundaries
// lie midway between adjacent centers and the outer bins extend to
// infinity. The counts are returned in the order of the sorted centers.
func HistogramCenters(data, centers []float64) (counts []float64) {
	counts = make([]float64, len(centers))
	if len(centers) == 0 {
		return counts
	}
	c := append([]float64(nil), centers...)
	sort.Float64s(c)
	edges := make([]float64, len(c)-1)
	for i := range edges {
		edges[i] = (c[i] + c[i+1]) / 2
	}
	for _, v := range data {
		if math.IsNaN(v) {
			continue
		}
		// first edge strictly greater than v: v on an edge goes up.
		i := sort.Search(len(edges), func(k int) bool { return edges[k] > v })
		counts[i]++
	}
	return counts
}
