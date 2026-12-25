package builtin

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// strRegisterDate registers datestr.
func strRegisterDate(in *interp.Interp) {
	reg(in, strBiDatestr, "datestr")
}

// strDateFormats are datestr's numbered standard formats.
var strDateFormats = []string{
	"dd-mmm-yyyy HH:MM:SS", "dd-mmm-yyyy", "mm/dd/yy", "mmm", "m", "mm", "mm/dd", "dd", "ddd", "d",
	"yyyy", "yy", "mmmyy", "HH:MM:SS", "HH:MM:SS PM", "HH:MM", "HH:MM PM", "QQ-YY", "QQ", "dd/mm",
	"dd/mm/yy", "mmm.dd,yyyy HH:MM:SS", "mmm.dd,yyyy", "mm/dd/yyyy", "dd/mm/yyyy", "yy/mm/dd",
	"yyyy/mm/dd", "QQ-YYYY", "mmmyyyy", "yyyy-mm-dd", "yyyymmddTHHMMSS", "yyyy-mm-dd HH:MM:SS",
}

// strDateFromNum converts an Octave serial date number (days from year 0,
// with datenum(0, 1, 1) == 1) to a time rounded to milliseconds.
func strDateFromNum(n float64) time.Time {
	day := math.Floor(n)
	ms := math.Round((n - day) * 86400e3)
	t := time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(day)-1)
	return t.Add(time.Duration(ms) * time.Millisecond)
}

// strDateFormat renders t with a datestr format string.
func strDateFormat(t time.Time, format string) string {
	pm := strings.Contains(format, "AM") || strings.Contains(format, "PM")
	var b strings.Builder
	for i := 0; i < len(format); {
		rest := format[i:]
		has := func(tok string) bool { return strings.HasPrefix(rest, tok) }
		switch {
		case has("yyyy"), has("YYYY"):
			fmt.Fprintf(&b, "%04d", t.Year())
			i += 4
		case has("yy"), has("YY"):
			fmt.Fprintf(&b, "%02d", ((t.Year()%100)+100)%100)
			i += 2
		case has("mmmm"):
			b.WriteString(t.Month().String())
			i += 4
		case has("mmm"):
			b.WriteString(t.Month().String()[:3])
			i += 3
		case has("mm"):
			fmt.Fprintf(&b, "%02d", int(t.Month()))
			i += 2
		case has("m"):
			b.WriteString(t.Month().String()[:1])
			i++
		case has("dddd"):
			b.WriteString(t.Weekday().String())
			i += 4
		case has("ddd"):
			b.WriteString(t.Weekday().String()[:3])
			i += 3
		case has("dd"), has("DD"):
			fmt.Fprintf(&b, "%02d", t.Day())
			i += 2
		case has("d"):
			b.WriteString(t.Weekday().String()[:1])
			i++
		case has("HH"):
			h := t.Hour()
			if pm {
				if h = h % 12; h == 0 {
					h = 12
				}
				fmt.Fprintf(&b, "%2d", h)
			} else {
				fmt.Fprintf(&b, "%02d", h)
			}
			i += 2
		case has("MM"):
			fmt.Fprintf(&b, "%02d", t.Minute())
			i += 2
		case has("SS"):
			fmt.Fprintf(&b, "%02d", t.Second())
			i += 2
		case has("FFF"):
			fmt.Fprintf(&b, "%03d", t.Nanosecond()/1e6)
			i += 3
		case has("AM"), has("PM"):
			if t.Hour() < 12 {
				b.WriteString("AM")
			} else {
				b.WriteString("PM")
			}
			i += 2
		case has("QQ"):
			fmt.Fprintf(&b, "Q%d", (int(t.Month())-1)/3+1)
			i += 2
		default:
			b.WriteByte(format[i])
			i++
		}
	}
	return b.String()
}

// strBiDatestr implements datestr(date [, format]) for serial date
// numbers and date vectors.
func strBiDatestr(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 3); err != nil {
		return nil, err
	}
	a, ok := c.Args[0].(*value.Array)
	if !ok || a.IsComplex() {
		return nil, c.Errorf("DATE must be a serial date number or a date vector")
	}
	if a.Class() == value.Char {
		return nil, c.Errorf("date strings are not supported yet")
	}
	d := a.Dims()
	xs := a.Float64s()
	var times []time.Time
	m := d[0]
	ncol := 0
	if m > 0 {
		ncol = len(xs) / m
	}
	isVec := len(d) == 2 && (ncol == 6 || ncol == 3)
	if isVec {
		for i := 0; i < m && isVec; i++ {
			mo, day := xs[i+m], xs[i+2*m]
			isVec = xs[i] == math.Trunc(xs[i]) && mo >= 1 && mo <= 12 && mo == math.Trunc(mo) && day >= 1 && day <= 31
		}
	}
	if isVec {
		for i := 0; i < m; i++ {
			var h, mi, s float64
			if ncol == 6 {
				h, mi, s = xs[i+3*m], xs[i+4*m], xs[i+5*m]
			}
			t := time.Date(int(xs[i]), time.Month(int(xs[i+m])), int(xs[i+2*m]), 0, 0, 0, 0, time.UTC)
			ms := math.Round((h*3600 + mi*60 + s) * 1000)
			times = append(times, t.Add(time.Duration(ms)*time.Millisecond))
		}
	} else {
		for _, x := range xs {
			if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > 5e6 {
				return nil, c.Errorf("DATE is out of range")
			}
			times = append(times, strDateFromNum(x))
		}
	}
	format := ""
	if len(c.Args) >= 2 {
		switch f := c.Args[1].(type) {
		case *value.Array:
			if f.Class() == value.Char {
				format, _ = strText(f)
			} else if f.Numel() == 1 {
				k := f.Float(0)
				if k != math.Trunc(k) || k < 0 || int(k) >= len(strDateFormats) {
					return nil, c.Errorf("invalid format number F")
				}
				format = strDateFormats[int(k)]
			} else if f.Numel() != 0 {
				return nil, c.Errorf("F must be a format string or number")
			}
		default:
			return nil, c.Errorf("F must be a format string or number")
		}
	}
	if format == "" {
		format = strDateFormats[1]
		for _, t := range times {
			if t.Hour() != 0 || t.Minute() != 0 || t.Second() != 0 || t.Nanosecond() != 0 {
				format = strDateFormats[0]
			}
		}
	}
	rows := make([]string, len(times))
	for i, t := range times {
		rows[i] = strDateFormat(t, format)
	}
	switch len(rows) {
	case 0:
		return one(value.Str("")), nil
	case 1:
		return one(value.Str(rows[0])), nil
	}
	return one(value.CharMatrix(rows)), nil
}
