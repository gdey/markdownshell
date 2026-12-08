package builtin

import (
	"math"
	"strconv"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// strRegisterScan registers sscanf and the placeholders for strread and
// textscan.
func strRegisterScan(in *interp.Interp) {
	reg(in, strBiSscanf, "sscanf")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		return nil, c.Errorf("not implemented")
	}, "strread", "textscan")
}

// strScanItem is one directive of a scanf template.
type strScanItem struct {
	kind    byte // ' ' whitespace, 'L' literal, or the conversion letter
	lit     byte
	skip    bool // %*: do not store
	width   int  // 0: none
	set     [256]bool
	isConv  bool
	charish bool // %s %c %[
}

// strScanParse splits a scanf template into directives.
func strScanParse(tmpl string) ([]strScanItem, error) {
	var items []strScanItem
	for i := 0; i < len(tmpl); i++ {
		ch := tmpl[i]
		if strings.IndexByte(strSpace, ch) >= 0 {
			if n := len(items); n == 0 || items[n-1].kind != ' ' {
				items = append(items, strScanItem{kind: ' '})
			}
			continue
		}
		if ch != '%' {
			items = append(items, strScanItem{kind: 'L', lit: ch})
			continue
		}
		i++
		if i >= len(tmpl) {
			return nil, &interp.Error{Message: "sscanf: invalid format specified"}
		}
		if tmpl[i] == '%' {
			items = append(items, strScanItem{kind: 'L', lit: '%'})
			continue
		}
		it := strScanItem{isConv: true}
		if tmpl[i] == '*' {
			it.skip = true
			i++
		}
		for i < len(tmpl) && tmpl[i] >= '0' && tmpl[i] <= '9' {
			it.width = it.width*10 + int(tmpl[i]-'0')
			i++
		}
		for i < len(tmpl) && strings.IndexByte("lhL", tmpl[i]) >= 0 {
			i++
		}
		if i >= len(tmpl) {
			return nil, &interp.Error{Message: "sscanf: invalid format specified"}
		}
		it.kind = tmpl[i]
		switch it.kind {
		case 'd', 'i', 'u', 'f', 'e', 'g', 'E', 'G', 'x', 'X', 'o':
		case 's', 'c':
			it.charish = true
		case '[':
			it.charish = true
			i++
			neg := false
			if i < len(tmpl) && tmpl[i] == '^' {
				neg = true
				i++
			}
			first := true
			for ; ; i++ {
				if i >= len(tmpl) {
					return nil, &interp.Error{Message: "sscanf: invalid format specified"}
				}
				if tmpl[i] == ']' && !first {
					break
				}
				first = false
				if i+2 < len(tmpl) && tmpl[i+1] == '-' && tmpl[i+2] != ']' {
					for b := int(tmpl[i]); b <= int(tmpl[i+2]); b++ {
						it.set[b] = true
					}
					i += 2
					continue
				}
				it.set[tmpl[i]] = true
			}
			if neg {
				for b := range it.set {
					it.set[b] = !it.set[b]
				}
			}
		default:
			return nil, &interp.Error{Message: "sscanf: invalid format specified"}
		}
		items = append(items, it)
	}
	return items, nil
}

// strScanNumber reads the text of one numeric conversion at the start of
// s (at most width bytes when width > 0) and returns its value and
// length; n is 0 when nothing matches.
func strScanNumber(s string, kind byte, width int) (x float64, n int) {
	if width > 0 && len(s) > width {
		s = s[:width]
	}
	i := 0
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	digitsOf := func(base int) (float64, int) {
		v, k := 0.0, 0
		for i+k < len(s) {
			d := strHexVal(s[i+k])
			if d < 0 || d >= base {
				break
			}
			v = v*float64(base) + float64(d)
			k++
		}
		return v, k
	}
	var v float64
	var k int
	switch kind {
	case 'd', 'u':
		v, k = digitsOf(10)
	case 'o':
		v, k = digitsOf(8)
	case 'x', 'X', 'i':
		hexPrefix := i+2 < len(s) && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X') && strHexVal(s[i+2]) >= 0
		switch {
		case hexPrefix:
			i += 2
			v, k = digitsOf(16)
		case kind != 'i':
			v, k = digitsOf(16)
		case i < len(s) && s[i] == '0':
			v, k = digitsOf(8)
		default:
			v, k = digitsOf(10)
		}
	default: // floating point
		low := strLower(s[i:min(len(s), i+3)])
		switch {
		case low == "inf":
			v, k = math.Inf(1), 3
		case low == "nan":
			v, k = math.NaN(), 3
		case strings.HasPrefix(s[i:], "NA"):
			v, k = math.NaN(), 2
		default:
			j := i
			digits := 0
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
				digits++
			}
			if j < len(s) && s[j] == '.' {
				j++
				for j < len(s) && s[j] >= '0' && s[j] <= '9' {
					j++
					digits++
				}
			}
			if digits == 0 {
				return 0, 0
			}
			if j < len(s) && (s[j] == 'e' || s[j] == 'E') {
				e := j + 1
				if e < len(s) && (s[e] == '+' || s[e] == '-') {
					e++
				}
				e0 := e
				for e < len(s) && s[e] >= '0' && s[e] <= '9' {
					e++
				}
				if e > e0 {
					j = e
				}
			}
			v, _ = strconv.ParseFloat(s[i:j], 64)
			k = j - i
		}
	}
	if k == 0 {
		return 0, 0
	}
	if neg {
		v = -v
	}
	return v, i + k
}

// strScanResult is the outcome of running a template over a string.
type strScanResult struct {
	vals     []float64
	perConv  []value.Value // "C" mode: one value per conversion
	allChar  bool
	count    int // successful stored conversions
	pos      int // bytes consumed
	failed   bool
	nonEmpty bool
}

// strScan runs the template over s. limit bounds the number of stored
// elements (negative: unlimited); single stops after one pass ("C" mode).
func strScan(s string, items []strScanItem, limit int, single bool) strScanResult {
	res := strScanResult{allChar: true}
	skipWS := func(p int) int {
		for p < len(s) && strings.IndexByte(strSpace, s[p]) >= 0 {
			p++
		}
		return p
	}
	nconv := 0
	for _, it := range items {
		if it.isConv {
			nconv++
		}
	}
	pos := 0
	for pass := 0; ; pass++ {
		startPos, startCount := pos, res.count
		for _, it := range items {
			if limit >= 0 && len(res.vals) >= limit {
				res.pos = pos
				return res
			}
			switch {
			case it.kind == ' ':
				pos = skipWS(pos)
				continue
			case it.kind == 'L':
				if pos >= len(s) || s[pos] != it.lit {
					res.failed = pos < len(s)
					res.pos = pos
					return res
				}
				pos++
				continue
			}
			// A conversion.
			var chars string
			var x float64
			p := pos
			switch it.kind {
			case 'c':
				w := max(it.width, 1)
				if p+w > len(s) {
					w = len(s) - p
				}
				if w <= 0 {
					res.pos = pos
					return res
				}
				chars = s[p : p+w]
				p += w
			case 's':
				p = skipWS(p)
				q := p
				for q < len(s) && strings.IndexByte(strSpace, s[q]) < 0 && (it.width == 0 || q-p < it.width) {
					q++
				}
				if q == p {
					res.pos = pos
					return res
				}
				chars, p = s[p:q], q
			case '[':
				q := p
				for q < len(s) && it.set[s[q]] && (it.width == 0 || q-p < it.width) {
					q++
				}
				if q == p {
					res.failed = p < len(s)
					res.pos = pos
					return res
				}
				chars, p = s[p:q], q
			default:
				p = skipWS(p)
				v, n := strScanNumber(s[p:], it.kind, it.width)
				if n == 0 {
					res.failed = p < len(s)
					res.pos = pos
					return res
				}
				x, p = v, p+n
			}
			pos = p
			if it.skip {
				continue
			}
			res.count++
			if it.charish {
				for i := 0; i < len(chars); i++ {
					res.vals = append(res.vals, float64(chars[i]))
				}
				if single {
					res.perConv = append(res.perConv, value.Str(chars))
				}
			} else {
				res.allChar = false
				res.vals = append(res.vals, x)
				if single {
					res.perConv = append(res.perConv, num(x))
				}
			}
		}
		res.pos = pos
		if single || nconv == 0 || pos >= len(s) || (pos == startPos && res.count == startCount) {
			return res
		}
	}
}

func strBiSscanf(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 3); err != nil {
		return nil, err
	}
	if !strIsRowText(c.Args[0]) {
		return nil, c.Errorf("STRING must be a string")
	}
	if !strIsRowText(c.Args[1]) {
		return nil, c.Errorf("format TEMPLATE must be a string")
	}
	s, _ := strText(c.Args[0])
	tmpl, _ := strText(c.Args[1])
	items, err := strScanParse(tmpl)
	if err != nil {
		return nil, err
	}
	errmsg := func(r strScanResult) value.Value {
		if r.failed {
			return value.Str("sscanf: format failed to match")
		}
		return value.Str("")
	}
	if len(c.Args) == 3 {
		if opt, ok := strText(c.Args[2]); ok {
			if opt != "C" {
				return nil, c.Errorf("invalid SIZE specification")
			}
			r := strScan(s, items, -1, true)
			var out []value.Value
			for _, it := range items {
				if !it.isConv || it.skip {
					continue
				}
				if len(out) < len(r.perConv) {
					out = append(out, r.perConv[len(out)])
				} else {
					out = append(out, value.Empty())
				}
			}
			out = append(out, num(float64(r.count)), errmsg(r))
			return out[:max(1, min(len(out), c.Nargout))], nil
		}
	}
	rowsWanted, colsWanted, limit := -1, -1, -1
	if len(c.Args) == 3 {
		sz, err := c.Floats(2)
		if err != nil || len(sz) < 1 || len(sz) > 2 {
			return nil, c.Errorf("invalid SIZE specification")
		}
		for _, x := range sz {
			if math.IsNaN(x) || x < 0 || (x != math.Trunc(x) && !math.IsInf(x, 1)) {
				return nil, c.Errorf("invalid SIZE specification")
			}
		}
		switch {
		case len(sz) == 1 && !math.IsInf(sz[0], 1):
			limit = int(sz[0])
		case len(sz) == 2:
			if math.IsInf(sz[0], 1) {
				return nil, c.Errorf("invalid SIZE specification")
			}
			rowsWanted = int(sz[0])
			if !math.IsInf(sz[1], 1) {
				colsWanted = int(sz[1])
				limit = rowsWanted * colsWanted
			}
		}
	}
	r := strScan(s, items, limit, false)
	vals := r.vals
	var dims []int
	switch {
	case rowsWanted >= 0:
		cols := colsWanted
		if rowsWanted == 0 {
			vals, cols = nil, max(cols, 0)
		} else {
			need := (len(vals) + rowsWanted - 1) / rowsWanted
			if cols < 0 || need < cols {
				cols = need
			}
			for len(vals) < rowsWanted*cols {
				vals = append(vals, 0)
			}
		}
		dims = []int{rowsWanted, cols}
	case r.allChar && len(vals) > 0:
		dims = []int{1, len(vals)}
	case len(vals) == 0:
		dims = []int{0, 0}
	default:
		dims = []int{len(vals), 1}
	}
	var v value.Value
	if r.allChar && r.count > 0 {
		b := make([]byte, len(vals))
		for i, x := range vals {
			b[i] = byte(x)
		}
		v = value.NewChar(dims, b)
	} else {
		v = value.New(dims, append([]float64(nil), vals...))
	}
	out := []value.Value{v, num(float64(r.count)), errmsg(r), num(float64(r.pos + 1))}
	return out[:max(1, min(4, c.Nargout))], nil
}
