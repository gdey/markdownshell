package plot

import (
	"math"
	"strconv"
)

// DefaultMaxTicks is the largest number of tick intervals an automatic
// linear axis is divided into.
const DefaultMaxTicks = 9

// Tick is a major tick: its data value and its label. Labels use the same
// TeX-like markup as other text ("10^{-3}" on log axes).
type Tick struct {
	Value float64
	Label string
}

// AxisView is the resolved state of one axis: final limits and ticks.
type AxisView struct {
	// Lo and Hi are the limits, Lo < Hi.
	Lo, Hi float64
	// Log is set for a logarithmic axis.
	Log bool
	// Reversed is set when values grow towards the left / bottom.
	Reversed bool
	// Ticks are the major ticks within the limits, ascending.
	Ticks []Tick
	// Minor are the minor tick values (log axes, or when minor ticks or
	// the minor grid are enabled).
	Minor []float64
	// Exponent, when non-zero, is a common factor 10^Exponent that was
	// divided out of the tick labels and must be shown next to the axis.
	Exponent int
}

// Frac maps a data value to its position along the axis: 0 at the start
// (left / bottom) and 1 at the end, taking log scaling and reversal into
// account. It returns NaN for values that cannot be shown (NaN, or
// non-positive on a log axis).
func (v AxisView) Frac(x float64) float64 {
	lo, hi := v.Lo, v.Hi
	if v.Log {
		if x <= 0 || lo <= 0 || hi <= 0 {
			return math.NaN()
		}
		x, lo, hi = math.Log10(x), math.Log10(lo), math.Log10(hi)
	}
	if hi == lo {
		return math.NaN()
	}
	t := (x - lo) / (hi - lo)
	if v.Reversed {
		t = 1 - t
	}
	return t
}

// niceStep returns the smallest step of the form {1, 2, 5} x 10^k that is
// not smaller than raw.
func niceStep(raw float64) float64 {
	if !(raw > 0) || math.IsInf(raw, 0) {
		return 1
	}
	p := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 5} {
		if m*p >= raw*(1-1e-9) {
			return m * p
		}
	}
	return 10 * p
}

const tickEps = 1e-9

func floorStep(v, step float64) float64 { return math.Floor(v/step+tickEps) * step }
func ceilStep(v, step float64) float64  { return math.Ceil(v/step-tickEps) * step }

// clean removes binary noise such as 0.30000000000000004.
func clean(v float64) float64 {
	r, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 12, 64), 64)
	if err != nil {
		return v
	}
	if r == 0 {
		return 0
	}
	return r
}

// NiceLimits rounds the data range [lo, hi] outwards to tick boundaries, the
// way an automatic axis does: with at most maxTicks intervals of a step of
// the form {1, 2, 5} x 10^k. maxTicks <= 0 selects DefaultMaxTicks. A
// degenerate range is widened first.
func NiceLimits(lo, hi float64, maxTicks int) (nlo, nhi, step float64) {
	if maxTicks <= 0 {
		maxTicks = DefaultMaxTicks
	}
	lo, hi = widen(lo, hi)
	step = niceStep((hi - lo) / float64(maxTicks))
	for i := 0; i < 8; i++ {
		nlo, nhi = floorStep(lo, step), ceilStep(hi, step)
		if (nhi-nlo)/step <= float64(maxTicks)+tickEps {
			break
		}
		step = niceStep(step * 1.5)
	}
	return clean(nlo), clean(nhi), step
}

// widen turns an empty or reversed range into a usable one.
func widen(lo, hi float64) (float64, float64) {
	if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return 0, 1
	}
	if lo > hi {
		lo, hi = hi, lo
	}
	if hi-lo > 1e-12*math.Max(math.Abs(lo), math.Abs(hi)) {
		return lo, hi
	}
	d := 1.0
	if a := math.Abs(lo); a > 10 {
		d = a * 0.1
	} else if a > 0 && a < 0.1 {
		d = a
	}
	return lo - d, lo + d
}

// logLimits rounds a positive range outwards to whole decades.
func logLimits(lo, hi float64) (float64, float64) {
	if !(lo > 0) || !(hi > 0) || math.IsInf(hi, 0) {
		return 1, 10
	}
	if lo > hi {
		lo, hi = hi, lo
	}
	a := math.Floor(math.Log10(lo) + tickEps)
	b := math.Ceil(math.Log10(hi) - tickEps)
	if b <= a {
		b = a + 1
	}
	return math.Pow(10, a), math.Pow(10, b)
}

// LinearTicks returns the tick values inside [lo, hi] and their step, using
// at most maxTicks intervals (<= 0: DefaultMaxTicks).
func LinearTicks(lo, hi float64, maxTicks int) (ticks []float64, step float64) {
	if maxTicks <= 0 {
		maxTicks = DefaultMaxTicks
	}
	if !(hi > lo) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return nil, 1
	}
	step = niceStep((hi - lo) / float64(maxTicks))
	gen := func(step float64) []float64 {
		first := math.Ceil(lo/step - tickEps)
		last := math.Floor(hi/step + tickEps)
		if last-first > 1000 {
			return nil
		}
		var out []float64
		for i := first; i <= last; i++ {
			out = append(out, clean(i*step))
		}
		return out
	}
	ticks = gen(step)
	// Limits that are not tick aligned can leave too few ticks.
	for i := 0; i < 3 && len(ticks) < 2; i++ {
		step = prevNice(step)
		ticks = gen(step)
	}
	return ticks, step
}

func prevNice(step float64) float64 {
	p := math.Pow(10, math.Floor(math.Log10(step)+tickEps))
	switch m := math.Round(step / p); {
	case m >= 5:
		return 2 * p
	case m >= 2:
		return p
	}
	return p / 2
}

// FormatTicks formats tick values for display. Trailing zeros are trimmed;
// when the values are very large (>= 1e5) or very small (< 1e-3) a common
// power of ten is divided out and returned as exponent.
func FormatTicks(ticks []float64) (labels []string, exponent int) {
	maxAbs := 0.0
	for _, t := range ticks {
		if a := math.Abs(t); a > maxAbs && !math.IsInf(a, 0) {
			maxAbs = a
		}
	}
	scale := 1.0
	if maxAbs >= 1e5 || (maxAbs > 0 && maxAbs < 1e-3) {
		exponent = int(math.Floor(math.Log10(maxAbs) + tickEps))
		scale = math.Pow(10, float64(exponent))
	}
	labels = make([]string, len(ticks))
	for i, t := range ticks {
		labels[i] = FormatNumber(t / scale)
	}
	return labels, exponent
}

// FormatNumber formats v compactly with up to 10 significant digits and no
// trailing zeros.
func FormatNumber(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	}
	r, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 10, 64), 64)
	if err != nil || r == 0 {
		return "0"
	}
	if a := math.Abs(r); a >= 1e15 || a < 1e-9 {
		return strconv.FormatFloat(r, 'g', -1, 64)
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}

func logLabel(v float64) string {
	e := math.Log10(v)
	if r := math.Round(e); math.Abs(e-r) < 1e-9 {
		return "10^{" + strconv.Itoa(int(r)) + "}"
	}
	return FormatNumber(v)
}

// LinearView resolves a linear axis with the given limits: ticks, labels
// and common exponent. It is also what a colorbar scale uses.
func LinearView(lo, hi float64, maxTicks int) AxisView {
	lo, hi = widen(lo, hi)
	v := AxisView{Lo: lo, Hi: hi}
	vals, _ := LinearTicks(lo, hi, maxTicks)
	labels, exp := FormatTicks(vals)
	v.Exponent = exp
	for i, t := range vals {
		v.Ticks = append(v.Ticks, Tick{Value: t, Label: labels[i]})
	}
	return v
}

// LogView resolves a logarithmic axis with the given positive limits: major
// ticks at decades labelled 10^k and minor ticks at 2..9 times each decade.
// If the range holds fewer than two decades the ticks fall back to linear
// spacing with plain labels.
func LogView(lo, hi float64, maxTicks int) AxisView {
	if maxTicks <= 0 {
		maxTicks = DefaultMaxTicks
	}
	if !(lo > 0) || !(hi > lo) || math.IsInf(hi, 0) {
		lo, hi = logLimits(lo, hi)
	}
	v := AxisView{Lo: lo, Hi: hi, Log: true}
	a := int(math.Ceil(math.Log10(lo) - tickEps))
	b := int(math.Floor(math.Log10(hi) + tickEps))
	n := b - a + 1
	if n < 2 {
		lin := LinearView(lo, hi, maxTicks)
		for _, t := range lin.Ticks {
			if t.Value > 0 {
				t.Label = FormatNumber(t.Value)
				v.Ticks = append(v.Ticks, t)
			}
		}
		return v
	}
	stride := 1
	for (n-1)/stride > maxTicks {
		stride++
	}
	for k := a; k <= b; k += stride {
		val := math.Pow(10, float64(k))
		v.Ticks = append(v.Ticks, Tick{Value: val, Label: logLabel(val)})
	}
	if stride == 1 && n <= 12 {
		for k := a - 1; k <= b; k++ {
			p := math.Pow(10, float64(k))
			for m := 2.0; m <= 9; m++ {
				if t := m * p; t > lo*(1+tickEps) && t < hi*(1-tickEps) {
					v.Minor = append(v.Minor, t)
				}
			}
		}
	} else if stride > 1 {
		for k := a; k <= b; k++ {
			if (k-a)%stride != 0 {
				v.Minor = append(v.Minor, math.Pow(10, float64(k)))
			}
		}
	}
	return v
}

// linearMinor returns minor tick values between the major ticks of step.
func linearMinor(lo, hi, step float64) []float64 {
	if !(step > 0) {
		return nil
	}
	p := math.Pow(10, math.Floor(math.Log10(step)+tickEps))
	div := 5.0
	if math.Round(step/p) == 2 {
		div = 4
	}
	ms := step / div
	first := math.Ceil(lo/ms - tickEps)
	last := math.Floor(hi/ms + tickEps)
	if last-first > 2000 {
		return nil
	}
	var out []float64
	for i := first; i <= last; i++ {
		if math.Mod(math.Abs(i), div) < 0.5 {
			continue // coincides with a major tick
		}
		out = append(out, clean(i*ms))
	}
	return out
}
