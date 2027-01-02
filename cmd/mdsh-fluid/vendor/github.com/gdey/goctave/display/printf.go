package display

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gdey/goctave/value"
)

// fmtElem is one piece of a parsed printf template: literal text or a
// conversion specification.
type fmtElem struct {
	lit       string // literal text (conv == 0)
	conv      byte   // conversion character, 0 for literal text
	flags     string // subset of "-+ 0#"
	width     int    // -1 when absent
	prec      int    // -1 when absent
	starWidth bool
	starPrec  bool
}

// Unescape processes the backslash escapes that printf-family functions
// honour in their template: \n \t \\ \a \b \f \r \v \" \' octal \NNN and
// hex \xHH. An unknown escape yields its character (\q is q) and a
// backslash at the very end is kept; see [UnescapeWarn] for the warnings
// Octave prints in those cases.
func Unescape(s string) string {
	out, _ := UnescapeWarn(s)
	return out
}

// UnescapeWarn is Unescape that also returns the text of the warnings
// Octave issues for unrecognized and malformed escape sequences, in order
// and without the "warning: " prefix.
func UnescapeWarn(s string) (string, []string) {
	if !strings.Contains(s, "\\") {
		return s, nil
	}
	var warns []string
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			sb.WriteByte(c)
			continue
		}
		i++
		switch e := s[i]; e {
		case 'n':
			sb.WriteByte('\n')
		case 't':
			sb.WriteByte('\t')
		case 'a':
			sb.WriteByte(7)
		case 'b':
			sb.WriteByte(8)
		case 'f':
			sb.WriteByte(12)
		case 'r':
			sb.WriteByte('\r')
		case 'v':
			sb.WriteByte(11)
		case '\\', '"', '\'':
			sb.WriteByte(e)
		case 'x':
			j, v := i+1, 0
			for j < len(s) && j < i+3 && isHex(s[j]) {
				v = v*16 + hexVal(s[j])
				j++
			}
			if j == i+1 {
				warns = append(warns, `malformed hex escape sequence '\x' -- converting to '\0'`)
				sb.WriteByte(0)
			} else {
				sb.WriteByte(byte(v))
				i = j - 1
			}
		default:
			if e >= '0' && e <= '7' {
				j, v := i, 0
				for j < len(s) && j < i+3 && s[j] >= '0' && s[j] <= '7' {
					v = v*8 + int(s[j]-'0')
					j++
				}
				sb.WriteByte(byte(v))
				i = j - 1
			} else {
				warns = append(warns, `unrecognized escape sequence '\`+string(e)+`' -- converting to '`+string(e)+`'`)
				sb.WriteByte(e)
			}
		}
	}
	return sb.String(), warns
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func hexVal(c byte) int {
	switch {
	case c <= '9':
		return int(c - '0')
	case c >= 'a':
		return int(c-'a') + 10
	}
	return int(c-'A') + 10
}

// parseTemplate splits an (already unescaped) template into elements. ok
// is false for a template Octave rejects with "invalid format specified":
// a conversion character it does not know (%a, %z, %3$d), a length
// modifier on a floating-point conversion (%lf), or a lone % at the end.
func parseTemplate(s string) (out []fmtElem, ok bool) {
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			out = append(out, fmtElem{lit: lit.String()})
			lit.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			lit.WriteByte(s[i])
			continue
		}
		j := i + 1
		e := fmtElem{width: -1, prec: -1}
		for j < len(s) && strings.IndexByte("-+ 0#", s[j]) >= 0 {
			if strings.IndexByte(e.flags, s[j]) < 0 {
				e.flags += string(s[j])
			}
			j++
		}
		if j < len(s) && s[j] == '*' {
			e.starWidth = true
			j++
		} else {
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				if e.width < 0 {
					e.width = 0
				}
				if e.width < 1<<12 {
					e.width = e.width*10 + int(s[j]-'0')
				}
				j++
			}
		}
		if j < len(s) && s[j] == '.' {
			j++
			e.prec = 0
			if j < len(s) && s[j] == '*' {
				e.starPrec = true
				j++
			} else {
				for j < len(s) && s[j] >= '0' && s[j] <= '9' {
					if e.prec < 1<<12 {
						e.prec = e.prec*10 + int(s[j]-'0')
					}
					j++
				}
			}
		}
		modifier := false
		for j < len(s) && strings.IndexByte("hlL", s[j]) >= 0 {
			modifier = true
			j++
		}
		if j >= len(s) {
			return nil, false
		}
		switch c := s[j]; {
		case c == '%':
			// "%%", also with flags or a width in between ("%5%").
			lit.WriteByte('%')
		case strings.IndexByte("diuxXocs", c) >= 0, !modifier && strings.IndexByte("feEgG", c) >= 0:
			flush()
			e.conv = c
			if c == 'i' {
				e.conv = 'd'
			}
			out = append(out, e)
		default:
			return nil, false
		}
		i = j
	}
	flush()
	return out, true
}

// Kinds of printf data elements.
const (
	elFloat  = iota // a double, single, logical or small integer value
	elInt64         // an int64 value, kept exactly
	elUint64        // a uint64 value, kept exactly
)

// elem is one data element handed to a conversion.
type elem struct {
	x       float64
	i       int64
	u       uint64
	kind    int
	isChar  bool
	complex bool // the real part of a complex value
}

// argData is one flattened printf argument.
type argData struct {
	vals    []float64
	i64     []int64
	u64     []uint64
	isChar  bool
	complex bool
	handle  bool // a function handle (it behaves like an empty argument)
}

func (a *argData) empty() bool { return len(a.vals) == 0 }

func (a *argData) at(k int) elem {
	e := elem{x: a.vals[k], isChar: a.isChar, complex: a.complex}
	switch {
	case a.i64 != nil:
		e.kind, e.i = elInt64, a.i64[k]
	case a.u64 != nil:
		e.kind, e.u = elUint64, a.u64[k]
	}
	return e
}

// valueCache hands out argument elements in order.
type valueCache struct {
	args []argData
	ai   int // current argument
	ei   int // current element in it
}

func (c *valueCache) exhausted() bool { return c.ai >= len(c.args) }

// takeEmpty consumes the current argument when it is empty and reports
// whether it did; handle tells whether it was a function handle.
func (c *valueCache) takeEmpty() (took, handle bool) {
	if c.ai < len(c.args) && c.args[c.ai].empty() {
		handle = c.args[c.ai].handle
		c.ai++
		c.ei = 0
		return true, handle
	}
	return false, false
}

func (c *valueCache) advance() {
	c.ei++
	if c.ei >= len(c.args[c.ai].vals) {
		c.ai++
		c.ei = 0
	}
}

// next returns the next single element of the current (non-empty) argument.
func (c *valueCache) next() elem {
	e := c.args[c.ai].at(c.ei)
	c.advance()
	return e
}

// restOfString returns what is left of the current argument when it is a
// char array: %s takes all of it, also after %d or %c used up its first
// characters (sprintf('%d%s', 'abc') is "97bc").
func (c *valueCache) restOfString() (string, bool) {
	a := &c.args[c.ai]
	if !a.isChar {
		return "", false
	}
	b := make([]byte, 0, len(a.vals)-c.ei)
	for _, v := range a.vals[c.ei:] {
		b = append(b, byte(v))
	}
	c.ai++
	c.ei = 0
	return string(b), true
}

// flattenArgs converts the arguments to element lists. An empty argument
// of any class stays in the list: it uses up one conversion and prints as
// an empty string (Octave 11.3: sprintf('[%d]', 1, [], 2) is "[1][][2]").
func flattenArgs(who string, args []value.Value) ([]argData, error) {
	out := make([]argData, 0, len(args))
	for _, v := range args {
		a, ok := v.(*value.Array)
		if !ok {
			if _, isHandle := v.(*value.FuncHandle); isHandle {
				out = append(out, argData{handle: true})
				continue
			}
			name := "value"
			switch t := v.(type) {
			case *value.Cell:
				name = "cell"
			case *value.Struct:
				name = "struct"
				if t.Numel() == 1 && len(t.Dims()) == 2 {
					name = "scalar struct"
				}
			case *value.Map:
				name = "object"
			}
			return nil, &value.Error{Msg: who + ": wrong type argument '" + name + "'"}
		}
		d := argData{isChar: a.Class() == value.Char}
		switch {
		case a.IsEmpty():
		case a.IsComplex():
			d.complex = true
			for _, z := range a.Complex128s() {
				d.vals = append(d.vals, real(z))
			}
		default:
			d.vals = a.Float64s()
			switch raw := a.Raw().(type) {
			case []int64:
				d.i64 = raw
			case []uint64:
				d.u64 = raw
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// Sprintf implements Octave's printf-family template semantics: escape
// sequences in the template are expanded, all elements of all arguments are
// consumed in column-major order, the template is reused until the data is
// exhausted, and output stops at the first conversion for which no data is
// left (so with no arguments at all only the text before the first
// conversion is printed). An empty argument uses up one conversion and
// prints as "". Errors are worded for sprintf; see [Format].
func Sprintf(format string, args []value.Value) (string, error) {
	s, _, err := Format("sprintf", format, args)
	return s, err
}

// Format is [Sprintf] for a named caller: who is the function name that
// starts the error messages ("sprintf", "printf", "fprintf", ...). It also
// returns the warnings Octave prints for bad escape sequences in the
// template (without the "warning: " prefix); they are issued before any
// error is raised.
func Format(who, format string, args []value.Value) (text string, warnings []string, err error) {
	tmpl, warnings := UnescapeWarn(format)
	text, err = FormatRaw(who, tmpl, args)
	return text, warnings, err
}

// FormatRaw is [Format] without the escape processing: the template is
// used as it is. Octave expands backslash escapes only in a single-quoted
// template; in a double-quoted one the parser has done it already, so
// sprintf("a\\nb") is the four characters a, \, n, b. Callers that know
// the template was double-quoted ((*value.Array).IsDQ) use FormatRaw.
func FormatRaw(who, tmpl string, args []value.Value) (string, error) {
	text, _, err := formatParsed(who, tmpl, args)
	return text, err
}

func formatParsed(who, tmpl string, args []value.Value) (text string, warnings []string, err error) {
	data, err := flattenArgs(who, args)
	if err != nil {
		return "", nil, err
	}
	elems, ok := parseTemplate(tmpl)
	if !ok {
		return "", warnings, &value.Error{Msg: who + ": invalid format specified"}
	}
	var sb strings.Builder
	nconv := 0
	for _, e := range elems {
		if e.conv != 0 {
			nconv++
		}
	}
	cache := &valueCache{args: data}
	accounted := 0
	for {
		for _, e := range elems {
			if e.conv == 0 {
				sb.WriteString(e.lit)
				continue
			}
			if e.starWidth {
				if took, _ := cache.takeEmpty(); took {
					continue
				}
				if cache.exhausted() {
					return sb.String(), warnings, nil
				}
				e.width = starInt(cache.next().x)
				if e.width < 0 {
					e.width = -e.width
					if !strings.Contains(e.flags, "-") {
						e.flags += "-"
					}
				}
			}
			if e.starPrec {
				if took, _ := cache.takeEmpty(); took {
					continue
				}
				if cache.exhausted() {
					return sb.String(), warnings, nil
				}
				e.prec = starInt(cache.next().x)
			}
			if took, handle := cache.takeEmpty(); took {
				if handle && e.conv == 's' {
					return "", warnings, &value.Error{Msg: "octave_base_value::array_value(): wrong type argument 'function handle'"}
				}
				// The empty value is padded like an empty string,
				// whatever the conversion.
				sb.WriteString(padField("", e.width, strings.Contains(e.flags, "-")))
				continue
			}
			if cache.exhausted() {
				return sb.String(), warnings, nil
			}
			if e.conv == 's' {
				if s, ok := cache.restOfString(); ok {
					sb.WriteString(formatString(e, s))
					continue
				}
			}
			s, err := formatOne(e, cache.next())
			if err != nil {
				return "", warnings, err
			}
			sb.WriteString(s)
			if accounted, err = growCheck(sb.Len(), accounted); err != nil {
				return "", warnings, err
			}
		}
		if nconv == 0 || cache.exhausted() {
			return sb.String(), warnings, nil
		}
	}
}

func starInt(x float64) int {
	if math.IsNaN(x) || x > MaxFieldWidth || x < -MaxFieldWidth {
		return -1
	}
	return int(x)
}

// MaxFieldWidth is the largest field width or precision a printf-family
// template (or a "*" argument) may ask for; larger requests are ignored.
const MaxFieldWidth = 1 << 15

// MaxPrecision is the largest number of significant digits Num2Str,
// Mat2Str and FormatG produce: a double has at most 767 significant
// decimal digits, so nothing is lost by the clamp.
const MaxPrecision = 1024

// ClampPrecision limits a requested number of significant digits to
// MaxPrecision. Built-ins that take a precision or length argument from a
// script (num2str, mat2str, disp formats, ...) use it before formatting.
func ClampPrecision(p int) int {
	if p > MaxPrecision {
		return MaxPrecision
	}
	return p
}

// growCheck charges the growth of a text under construction to the memory
// budget of the running evaluation and polls for a stop request; done is
// the length already accounted for. It returns the new accounted length.
func growCheck(n, done int) (int, error) {
	if n-done < 1<<20 {
		return done, nil
	}
	if err := value.CheckAlloc(int64(n-done), 1); err != nil {
		return done, err
	}
	if err := value.PollNow(); err != nil {
		return done, err
	}
	return n, nil
}

// formatString applies width, precision and the '-' flag to a string.
func formatString(e fmtElem, s string) string {
	if e.prec >= 0 && e.prec < len(s) {
		s = s[:e.prec]
	}
	return padField(s, e.width, strings.Contains(e.flags, "-"))
}

func padField(s string, width int, left bool) string {
	n := width - utf8.RuneCountInString(s)
	if n <= 0 {
		return s
	}
	if left {
		return s + pad(n)
	}
	return pad(n) + s
}

func charText(x float64) string {
	if x < 0 || x > 0x10FFFF {
		return ""
	}
	if x < 256 {
		return string([]byte{byte(x)})
	}
	return string(rune(x))
}

func isIntVal(x float64) bool {
	return !math.IsInf(x, 0) && !math.IsNaN(x) && x == math.Trunc(x)
}

// formatOne formats a single data element for conversion e.
func formatOne(e fmtElem, v elem) (string, error) {
	left := strings.Contains(e.flags, "-")
	x := v.x
	if v.complex && strings.IndexByte("duxXoc", e.conv) >= 0 {
		return "", &value.Error{Msg: "octave_base_value::int64_scalar_value(): wrong type argument 'complex scalar'"}
	}
	switch e.conv {
	case 's':
		switch {
		case v.isChar, isIntVal(x) && x >= 0 && x < 256:
			return formatString(e, charText(x)), nil
		case math.IsNaN(x) || math.IsInf(x, 0):
			return nonFinite(e, x), nil
		}
		// Octave 11.3 prints nothing for any other number under %s
		// (sprintf('%s', pi), sprintf('%s', -1) and sprintf('%s', 1000)
		// are all empty).
		// UNVERIFIED: whether a field width still pads it.
		return padField("", e.width, left), nil
	case 'c':
		if v.isChar || isIntVal(x) && x >= 0 {
			return padField(charText(x), e.width, left), nil
		}
		return formatSwitched(e, x), nil
	case 'd':
		switch {
		case v.kind == elInt64:
			return fmt.Sprintf(goSpec(e, 'd'), v.i), nil
		case v.kind == elUint64 && v.u <= math.MaxInt64:
			return fmt.Sprintf(goSpec(e, 'd'), int64(v.u)), nil
		case v.kind == elFloat && isIntVal(x) && math.Abs(x) < 1<<63:
			return fmt.Sprintf(goSpec(e, 'd'), int64(x)), nil
		}
		return formatSwitched(e, x), nil
	case 'u', 'x', 'X', 'o':
		c := e.conv
		if c == 'u' {
			c = 'd'
		}
		switch {
		case v.kind == elUint64:
			return fmt.Sprintf(goSpec(e, c), v.u), nil
		case v.kind == elInt64 && v.i >= 0:
			return fmt.Sprintf(goSpec(e, c), v.i), nil
		case v.kind == elFloat && isIntVal(x) && x >= 0 && x < 1<<64:
			return fmt.Sprintf(goSpec(e, c), uint64(x)), nil
		}
		return formatSwitched(e, x), nil
	}
	// f e E g G
	return formatNumber(e, e.conv, x), nil
}

// goSpec builds a Go fmt verb from a parsed conversion.
func goSpec(e fmtElem, conv byte) string {
	var sb strings.Builder
	sb.WriteByte('%')
	sb.WriteString(e.flags)
	if e.width >= 0 {
		sb.WriteString(strconv.Itoa(e.width))
	}
	if e.prec >= 0 {
		sb.WriteByte('.')
		sb.WriteString(strconv.Itoa(e.prec))
	}
	sb.WriteByte(conv)
	return sb.String()
}

// nonFinite formats Inf, -Inf, NaN and NA under any conversion: the text
// takes the '+' flag, and the '0' flag pads it with zeros on the left
// ("%05d" prints Inf as "00Inf" and "%08.3f" prints -Inf as "0000-Inf").
func nonFinite(e fmtElem, x float64) string {
	s := "NaN"
	switch {
	case isNA(x):
		s = "NA"
	case math.IsInf(x, 1):
		s = "Inf"
	case math.IsInf(x, -1):
		s = "-Inf"
	}
	if strings.Contains(e.flags, "+") && s[0] != '-' && s != "NA" {
		s = "+" + s
	}
	n := e.width - len(s)
	switch {
	case n <= 0:
		return s
	case strings.Contains(e.flags, "-"):
		return s + pad(n)
	case strings.Contains(e.flags, "0"):
		return strings.Repeat("0", n) + s
	}
	return pad(n) + s
}

// formatNumber formats x with a floating-point conversion.
func formatNumber(e fmtElem, conv byte, x float64) string {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return nonFinite(e, x)
	}
	f := e
	if (conv == 'g' || conv == 'G') && f.prec < 0 {
		f.prec = 6
	}
	return fmt.Sprintf(goSpec(f, conv), x)
}

// formatSwitched formats a value that an integer or character conversion
// cannot represent (a non-integer, a negative number under %u or %x, an
// integer beyond 64 bits): Octave switches the conversion to %g, keeping
// the flags, the width and the precision, so sprintf("%d", 1.5) is "1.5",
// sprintf("%d", 1e10+0.5) is "1e+10" and sprintf("%5.1d", 1.5) is "    2".
func formatSwitched(e fmtElem, x float64) string {
	f := e
	f.flags = strings.ReplaceAll(f.flags, "#", "")
	return formatNumber(f, 'g', x)
}

// FormatG formats x like C's printf("%.{prec}g") and spells non-finite
// values the Octave way (Inf, -Inf, NaN, NA). prec <= 0 means 6.
func FormatG(x float64, prec int) string {
	switch {
	case isNA(x):
		return "NA"
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "Inf"
	case math.IsInf(x, -1):
		return "-Inf"
	}
	if prec <= 0 {
		prec = 6
	}
	return strconv.FormatFloat(x, 'g', ClampPrecision(prec), 64)
}

// Int2Str rounds x to the nearest integer (halves away from zero, as
// Octave's round does) and returns its decimal text, the way int2str
// prints it: a value that rounds to zero from below keeps its sign
// ("-0"), and non-finite values give Inf, -Inf or NaN.
func Int2Str(x float64) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "Inf"
	case math.IsInf(x, -1):
		return "-Inf"
	}
	return strconv.FormatFloat(math.Round(x), 'f', 0, 64)
}

// Int2StrArray implements int2str for a real numeric array: every element
// is rounded like [Int2Str] and the columns are laid out like those of
// num2str for integers (two blanks plus the longest run of digits). Rows
// are joined by "\n".
func Int2StrArray(v value.Value) (string, error) {
	a, ok := v.(*value.Array)
	if !ok || a.Class() == value.Char {
		return "", &value.Error{Msg: "int2str: N must be a numeric, logical, or character array"}
	}
	if a.IsEmpty() {
		return "", nil
	}
	var vals []float64
	if a.IsComplex() {
		// Only the real part is printed.
		for _, z := range a.Complex128s() {
			vals = append(vals, real(z))
		}
	} else {
		vals = a.Float64s()
	}
	if len(vals) == 1 {
		return Int2Str(vals[0]), nil
	}
	nr := a.Dims()[0]
	nc := len(vals) / nr
	el := make([]string, len(vals))
	w := 0
	for i, x := range vals {
		el[i] = Int2Str(x)
		if n := len(strings.TrimPrefix(el[i], "-")); n > w {
			w = n
		}
	}
	rows := make([]string, nr)
	for i := range rows {
		var sb strings.Builder
		for j := 0; j < nc; j++ {
			sb.WriteString(padField(el[i+j*nr], w+2, false))
		}
		rows[i] = sb.String()
	}
	return strings.Join(trimColumns(rows), "\n"), nil
}
