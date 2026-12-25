package builtin

import (
	"fmt"
	"math"
	"time"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// OctaveVersion is the Octave version goctave reports and models.
const OctaveVersion = "9.2.0"

// registerCoreSystem registers time, random-number and environment
// functions.
func registerCoreSystem(in *interp.Interp) {
	reg(in, biTic, "tic")
	reg(in, biToc, "toc")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		t := time.Now()
		sec := float64(t.Second()) + float64(t.Nanosecond())/1e9
		return one(value.Row(float64(t.Year()), float64(t.Month()), float64(t.Day()),
			float64(t.Hour()), float64(t.Minute()), sec)), nil
	}, "clock")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		return one(num(float64(time.Now().UnixNano()) / 1e9)), nil
	}, "time")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		return one(num(datenum(time.Now()))), nil
	}, "now")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		return one(str(time.Now().Format("02-Jan-2006"))), nil
	}, "date")
	start := time.Now()
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		return one(num(time.Since(start).Seconds())), nil
	}, "cputime")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return none(), nil }, "pause", "drawnow")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return one(str(OctaveVersion)), nil },
		"version", "OCTAVE_VERSION")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return one(boolVal(true)), nil }, "isdeployed")

	reg(in, randFn(false), "rand")
	reg(in, randFn(true), "randn")
	reg(in, biRandi, "randi")
	reg(in, biRandperm, "randperm")
}

// datenum converts a time to Octave's serial date number (days from year
// 0000, with 1 = January 1 of year 0).
func datenum(t time.Time) float64 {
	const unixEpochDatenum = 719529 // datenum(1970, 1, 1)
	_, off := t.Zone()
	return unixEpochDatenum + (float64(t.UnixNano())/1e9+float64(off))/86400
}

func biTic(c *interp.Call) ([]value.Value, error) {
	now := time.Now()
	if c.Nargout > 0 {
		return one(value.ScalarOf(value.UInt64, float64(now.UnixMicro()))), nil
	}
	c.Interp.SetTicBase(now)
	return none(), nil
}

func biToc(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 1); err != nil {
		return nil, err
	}
	base := c.Interp.TicBase()
	if len(c.Args) == 1 {
		us, err := c.Float(0)
		if err != nil {
			return nil, err
		}
		base = time.UnixMicro(int64(us))
	}
	el := time.Since(base).Seconds()
	if c.Nargout > 0 {
		return one(num(el)), nil
	}
	_, err := fmt.Fprintf(c.Interp.Stdout(), "Elapsed time is %g seconds\n", el)
	return none(), err
}

// randFn implements rand and randn, including the seeding forms
// rand("seed", x), rand("state", x) and rand("twister", x).
func randFn(normal bool) interp.Builtin {
	return func(c *interp.Call) ([]value.Value, error) {
		in := c.Interp
		if len(c.Args) >= 1 && c.IsString(0) {
			kw, _ := c.String(0)
			switch kw {
			case "seed", "state", "twister":
				if len(c.Args) == 1 {
					return one(num(0)), nil
				}
				seed := int64(42)
				if c.IsString(1) {
					// "reset": back to the default seed
				} else {
					xs, err := c.Floats(1)
					if err != nil {
						return nil, err
					}
					h := uint64(1469598103934665603)
					for _, x := range xs {
						h = (h ^ math.Float64bits(x)) * 1099511628211
					}
					if len(xs) == 1 {
						h = uint64(int64(xs[0]))
					}
					seed = int64(h)
				}
				in.SeedRand(seed)
				return none(), nil
			}
		}
		args, cls, err := c.TrailingClass(value.Double, value.Double, value.Single)
		if err != nil {
			return nil, err
		}
		dims, err := c.DimsOf(args)
		if err != nil {
			return nil, err
		}
		n := arrNumel(dims)
		rng := in.Rand()
		if err := allocN(arrNumel(dims), szFloat); err != nil {
			return nil, err
		}
		data := make([]float64, n)
		for i := range data {
			if normal {
				data[i] = rng.NormFloat64()
			} else {
				// Octave's rand never returns exactly 0.
				x := rng.Float64()
				for x == 0 {
					x = rng.Float64()
				}
				data[i] = x
			}
		}
		v := value.Value(value.New(dims, data))
		if cls == value.Single {
			return oneErr(value.ToSingle(v))
		}
		return one(v), nil
	}
}

func biRandi(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	args, cls, err := c.TrailingClass(value.Double)
	if err != nil {
		return nil, err
	}
	if len(args) == 0 {
		return nil, c.InvalidCall()
	}
	lim, err := value.AsFloat64s(args[0])
	if err != nil || len(lim) == 0 || len(lim) > 2 {
		return nil, c.Errorf("IMIN and IMAX must be integer bounds")
	}
	lo, hi := 1.0, lim[0]
	if len(lim) == 2 {
		lo, hi = lim[0], lim[1]
	}
	if lo != math.Trunc(lo) || hi != math.Trunc(hi) {
		return nil, c.Errorf("IMIN and IMAX must be integer bounds")
	}
	if hi < lo {
		return nil, c.Errorf("require IMIN <= IMAX")
	}
	dims, err := c.DimsOf(args[1:])
	if err != nil {
		return nil, err
	}
	n := arrNumel(dims)
	rng := c.Interp.Rand()
	span := hi - lo + 1
	if err := allocN(arrNumel(dims), szFloat); err != nil {
		return nil, err
	}
	data := make([]float64, n)
	for i := range data {
		data[i] = lo + math.Floor(rng.Float64()*span)
	}
	v := value.Value(value.New(dims, data))
	if cls != value.Double {
		return oneErr(value.Convert(v, cls))
	}
	return one(v), nil
}

func biRandperm(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	n, err := c.Int(0)
	if err != nil {
		return nil, err
	}
	m := n
	if len(c.Args) == 2 {
		if m, err = c.Int(1); err != nil {
			return nil, err
		}
	}
	if n < 0 || m < 0 || m > n {
		return nil, c.Errorf("M and N must be non-negative with M <= N")
	}
	perm := c.Interp.Rand().Perm(n)
	data := make([]float64, m)
	for i := range data {
		data[i] = float64(perm[i] + 1)
	}
	return one(value.New([]int{1, m}, data)), nil
}
