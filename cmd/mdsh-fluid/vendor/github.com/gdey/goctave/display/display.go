// Package display reproduces GNU Octave's printed output: the text shown for
// an unsuppressed statement ("x = 5"), the output of disp, and the string
// conversions of the printf family, num2str and mat2str.
//
// The layouts follow GNU Octave 11.3 with the default settings
// (fixed_point_format off, print_empty_dimensions on, struct_levels_to_print
// 2) under "format short", "format long" and their "e" and "g" variants.
// They were checked against the output of a real Octave: see the two truth
// runs under testdata/ (oracle_actual_octave11.3.txt and
// oracle_actual_v2_octave11.3.txt), the conformance goldens, and the
// comments in real.go for the inferred number-layout rules.
package display

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/gdey/goctave/value"
)

// Style selects the number notation of the "format" command.
type Style int

// The notations set by "format short" / "format long" and their "e" and
// "g" variants.
const (
	// StyleFixed is the default: Octave picks integer, fixed-point or
	// e-notation per value ("format short", "format long").
	StyleFixed Style = iota
	// StyleE always uses e-notation ("format short e", "format long e").
	StyleE
	// StyleG uses C's %g notation for everything that is not printed in
	// the integer layout ("format short g", "format long g").
	StyleG
)

// Options controls output formatting.
type Options struct {
	Long    bool // format long (16 significant digits, 8 for single)
	Columns int  // terminal width; 0 means 80

	// Style is the notation variant; the zero value is plain "format
	// short" / "format long". It combines with Long: "format long e" is
	// {Long: true, Style: StyleE}.
	Style Style

	// The two hints below are normally unnecessary: a value that carries
	// the mark itself ((*value.Array).IsRange, IsDiagMatrix) is laid out
	// accordingly wherever it appears, also inside a cell or struct. They
	// exist for callers whose values do not carry the marks.
	//
	// IsRange tells Display and Disp that the value being printed is an
	// unevaluated range (the result of base:limit or base:increment:limit
	// that has not been indexed, modified or passed through an operator
	// that produces a matrix). Octave lays out ranges with their own rule:
	// a range that is not all integers gets columns one character wider
	// than the same numbers stored as a matrix. The hint applies to the
	// value itself only, never to the elements of a cell or struct, and is
	// ignored for anything but a real double row vector.
	IsRange bool

	// IsDiagonal tells Display and Disp that the value is one of Octave's
	// diagonal matrices (the result of eye(n) with n > 1 and of the
	// operations that keep it diagonal), which are announced with a
	// "Diagonal Matrix" line above the rows. It applies to the value
	// itself only and is ignored for anything but a 2-D numeric matrix.
	IsDiagonal bool

	// IsPermutation is the same hint for a permutation matrix (a row or
	// column permutation of eye(n)), announced with "Permutation Matrix".
	IsPermutation bool

	// Poll, when non-nil, is called from time to time while a large value
	// is formatted; a non-nil result stops the output and is returned by
	// Display or Disp. The interpreter sets it so that cancellation and
	// time limits also end the display of huge or deeply shared values.
	Poll func() error
}

func (o Options) width() int {
	if o.Columns <= 0 {
		return 80
	}
	return o.Columns
}

// printer produces the output of one Display/Disp call. The text is
// streamed to the destination in chunks: nothing proportional to the size
// of the value is kept in memory, and the first write error (an output
// limit, a closed pipe) stops the formatting.
type printer struct {
	sb outBuf
	o  Options
	// level counts the containers being printed around the current
	// value, for the nesting limit.
	level int
	// depth counts the structs being printed around the current value;
	// the fields of a struct nested more than structLevels deep are
	// summarised instead of printed.
	depth int
}

// structLevels is Octave's default struct_levels_to_print.
const structLevels = 2

// nested clears the hints that describe the top-level value only; it is
// called before the elements of a container are printed.
func (p *printer) nested() {
	p.o.IsRange = false
	p.o.IsDiagonal = false
	p.o.IsPermutation = false
}

// DisplayRange is Display for a value known to be a range: it is shorthand
// for setting Options.IsRange.
func DisplayRange(w io.Writer, name string, v value.Value, o Options) error {
	o.IsRange = true
	return Display(w, name, v, o)
}

// DispRange is Disp for a value known to be a range: it is shorthand for
// setting Options.IsRange.
func DispRange(w io.Writer, v value.Value, o Options) error {
	o.IsRange = true
	return Disp(w, v, o)
}

// Display writes what Octave prints for an unsuppressed statement, e.g.
// "x = 5\n" or "x =\n\n   1   2\n\n".
func Display(w io.Writer, name string, v value.Value, o Options) error {
	if v == nil {
		return fmt.Errorf("display: nil value")
	}
	p := newPrinter(w, o)
	p.named(name, v, 0)
	return p.sb.finish()
}

// Disp writes what disp(v) prints.
func Disp(w io.Writer, v value.Value, o Options) error {
	if v == nil {
		return fmt.Errorf("disp: nil value")
	}
	p := newPrinter(w, o)
	p.unnamed(v, 0)
	return p.sb.finish()
}

// String returns the text Display would write for v under the given name.
func String(name string, v value.Value, o Options) string {
	var sb strings.Builder
	_ = Display(&sb, name, v, o)
	return sb.String()
}

// DispString returns the text Disp would write for v.
func DispString(v value.Value, o Options) string {
	var sb strings.Builder
	_ = Disp(&sb, v, o)
	return sb.String()
}

func pad(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(" ", n)
}

func emptyDims(open string, dims []int) string {
	return open + "(" + value.DimsString(dims) + ")"
}

// named prints "name = value" in the layout appropriate for v, indented by
// indent spaces.
func (p *printer) named(name string, v value.Value, indent int) {
	if !p.enter() {
		return
	}
	defer p.leave()
	in := pad(indent)
	switch t := v.(type) {
	case *value.Array:
		p.namedArray(name, t, indent)
	case *value.Cell:
		// An N-d cell array is only summarised, empty or not.
		if len(t.Dims()) > 2 {
			p.sb.WriteString(in + name + " = {" + value.DimsString(t.Dims()) + " Cell Array}\n")
			return
		}
		if t.IsEmpty() {
			p.sb.WriteString(in + name + " = " + emptyDims("{}", t.Dims()) + "\n")
			return
		}
		p.sb.WriteString(in + name + " =\n")
		p.cellBody(t, indent)
		p.sb.WriteString("\n")
	case *value.Struct:
		dims := t.Dims()
		if len(dims) == 2 && dims[0] == 1 && dims[1] == 1 {
			p.sb.WriteString(in + name + " =\n\n")
			p.sb.WriteString(in + "  scalar structure containing the fields:\n\n")
			p.structFields(t, indent+4)
			p.sb.WriteString("\n")
			return
		}
		// Struct arrays, empty ones included, list their field names.
		p.sb.WriteString(in + name + " =\n\n")
		p.structArrayBody(t, indent)
		p.sb.WriteString("\n")
	case *value.FuncHandle:
		if t.Name != "" {
			p.sb.WriteString(in + name + " = " + t.String() + "\n")
			return
		}
		p.sb.WriteString(in + name + " =\n\n" + t.String() + "\n\n")
	case *value.Map:
		p.sb.WriteString(in + name + " =\n\n")
		p.mapBody(t, indent)
		p.sb.WriteString("\n")
	default:
		p.sb.WriteString(in + name + " = <" + v.Class().String() + ">\n")
	}
}

// unnamed prints v the way disp does.
func (p *printer) unnamed(v value.Value, indent int) {
	if !p.enter() {
		return
	}
	defer p.leave()
	in := pad(indent)
	switch t := v.(type) {
	case *value.Array:
		p.dispArray(t, indent)
	case *value.Cell:
		if len(t.Dims()) > 2 {
			p.sb.WriteString(in + "{" + value.DimsString(t.Dims()) + " Cell Array}\n")
			return
		}
		if t.IsEmpty() {
			p.sb.WriteString(in + emptyDims("{}", t.Dims()) + "\n")
			return
		}
		p.cellBody(t, indent)
	case *value.Struct:
		dims := t.Dims()
		if len(dims) == 2 && dims[0] == 1 && dims[1] == 1 {
			p.structFields(t, indent+4)
			return
		}
		p.structArrayBody(t, indent)
	case *value.FuncHandle:
		p.sb.WriteString(in + t.String() + "\n")
	case *value.Map:
		p.mapBody(t, indent)
	default:
		p.sb.WriteString(in + "<" + v.Class().String() + ">\n")
	}
}

// mapBody prints the property summary of a containers.Map. A named map is
// followed by one more blank line (conformance golden
// builtins2/containers_map_forms).
//
// UNVERIFIED: the output of disp for a map and of a map nested in a cell.
func (p *printer) mapBody(m *value.Map, indent int) {
	in := pad(indent)
	p.sb.WriteString(in + "  containers.Map object with properties:\n\n")
	p.sb.WriteString(in + "    Count     : " + strconv.Itoa(m.Count()) + "\n")
	p.sb.WriteString(in + "    KeyType   : " + m.KeyType() + "\n")
	p.sb.WriteString(in + "    ValueType : " + m.ValueType() + "\n\n")
}

// cellBody prints "{", the elements and "}".
func (p *printer) cellBody(c *value.Cell, indent int) {
	in := pad(indent)
	p.sb.WriteString(in + "{\n")
	p.nested()
	dims := c.Dims()
	n := c.Numel()
	sub := make([]int, len(dims))
	for k := 0; k < n; k++ {
		if p.sb.stopped() {
			return
		}
		var nb strings.Builder
		nb.WriteByte('[')
		for d := range sub {
			if d > 0 {
				nb.WriteByte(',')
			}
			nb.WriteString(strconv.Itoa(sub[d] + 1))
		}
		nb.WriteByte(']')
		p.named(nb.String(), c.Peek(k), indent+2)
		for d := range sub {
			sub[d]++
			if sub[d] < dims[d] {
				break
			}
			sub[d] = 0
		}
	}
	p.sb.WriteString(in + "}\n")
}

func (p *printer) structFields(s *value.Struct, indent int) {
	p.nested()
	p.depth++
	defer func() { p.depth-- }()
	for _, f := range s.Fields() {
		if p.sb.stopped() {
			return
		}
		v := s.Peek(0, f)
		if v == nil {
			v = value.Empty()
		}
		if p.depth > structLevels {
			p.sb.WriteString(pad(indent) + f + ": " + value.DimsString(v.Dims()) + " " + typeName(v) + "\n")
			continue
		}
		p.named(f, v, indent)
	}
}

// typeName returns Octave's internal type name of v, as used in the
// one-line summaries of deeply nested struct fields ("c: 1x1 scalar").
//
// UNVERIFIED beyond "scalar", "matrix" and "scalar struct": the names of
// the other types.
func typeName(v value.Value) string {
	switch t := v.(type) {
	case *value.Cell:
		return "cell"
	case *value.Struct:
		if t.Numel() == 1 && len(t.Dims()) == 2 {
			return "scalar struct"
		}
		return "struct"
	case *value.FuncHandle:
		return "function handle"
	case *value.Map:
		return "object"
	case *value.Array:
		scalar := t.Numel() == 1
		c := t.Class()
		switch {
		case c == value.Char:
			if t.IsDQ() {
				return "string"
			}
			return "sq_string"
		case c == value.Logical:
			if scalar {
				return "bool"
			}
			return "bool matrix"
		case c.IsInteger():
			if scalar {
				return c.String() + " scalar"
			}
			return c.String() + " matrix"
		}
		name := ""
		if c == value.Single {
			name = "float "
		}
		if t.IsComplex() {
			name += "complex "
		}
		switch {
		case scalar:
			return name + "scalar"
		case t.IsRange() && name == "":
			return "double_range"
		case t.IsDiagMatrix():
			return name + "diagonal matrix"
		}
		return name + "matrix"
	}
	return v.Class().String()
}

// structArrayBody prints "  RxC struct array containing the fields:", a
// blank line and the field names (none for a struct without fields).
func (p *printer) structArrayBody(s *value.Struct, indent int) {
	in := pad(indent)
	p.sb.WriteString(in + "  " + value.DimsString(s.Dims()) + " struct array containing the fields:\n\n")
	for _, f := range s.Fields() {
		p.sb.WriteString(in + "    " + f + "\n")
	}
}

// charInline reports whether a char array is printed on the line of its
// name: a single row, or an empty array without rows to show (a 3x0 char
// array prints three empty rows instead).
func charInline(a *value.Array) bool {
	dims := a.Dims()
	return len(dims) == 2 && (dims[0] == 1 || a.IsEmpty() && dims[0] == 0)
}

// namedArray prints a numeric, logical or char array with its name.
func (p *printer) namedArray(name string, a *value.Array, indent int) {
	in := pad(indent)
	dims := a.Dims()
	isChar := a.Class() == value.Char
	if isChar && charInline(a) {
		p.sb.WriteString(in + name + " = " + string(charBytes(a)) + "\n")
		return
	}
	if a.IsEmpty() && !(isChar && len(dims) == 2) {
		p.sb.WriteString(in + name + " = " + emptyDims("[]", dims) + "\n")
		return
	}
	if a.Numel() == 1 && !isChar {
		p.sb.WriteString(in + name + " = " + scalarText(a, p.o) + "\n")
		return
	}
	p.sb.WriteString(in + name + " =\n\n")
	p.specialHeading(a)
	p.arrayBody(a, indent)
	p.sb.WriteString("\n")
}

// dispArray prints an array without a name.
func (p *printer) dispArray(a *value.Array, indent int) {
	in := pad(indent)
	dims := a.Dims()
	isChar := a.Class() == value.Char
	if isChar && charInline(a) {
		p.sb.WriteString(in + string(charBytes(a)) + "\n")
		return
	}
	if a.IsEmpty() && !(isChar && len(dims) == 2) {
		p.sb.WriteString(in + emptyDims("[]", dims) + "\n")
		return
	}
	if a.Numel() == 1 && !isChar {
		p.sb.WriteString(in + scalarText(a, p.o) + "\n")
		return
	}
	p.specialHeading(a)
	p.arrayBody(a, indent)
}

// specialHeading prints the "Diagonal Matrix" or "Permutation Matrix" line
// of a matrix that carries the mark. The heading is never indented, not
// even inside a cell or struct.
func (p *printer) specialHeading(a *value.Array) {
	if len(a.Dims()) != 2 || a.Numel() < 2 {
		return
	}
	if c := a.Class(); c != value.Double && c != value.Single {
		return
	}
	var v any = a
	if pm, ok := v.(interface{ IsPermMatrix() bool }); p.o.IsPermutation || ok && pm.IsPermMatrix() {
		p.sb.WriteString("Permutation Matrix\n\n")
		return
	}
	if p.o.IsDiagonal || a.IsDiagMatrix() {
		p.sb.WriteString("Diagonal Matrix\n\n")
	}
}

// rangeOperands returns the base, limit and increment that decide the
// layout of a (rule 6 in real.go), or nil when a is not printed as a range.
func rangeOperands(a *value.Array, o Options) []float64 {
	dims := a.Dims()
	if a.Class() != value.Double || a.IsComplex() || len(dims) != 2 || dims[0] != 1 || dims[1] < 2 {
		return nil
	}
	if base, inc, limit, ok := a.RangeParams(); ok {
		return []float64{base, limit, inc}
	}
	if o.IsRange {
		// Only the hint: reconstruct the operands from the elements.
		f := a.Float64s()
		return []float64{f[0], f[len(f)-1], f[1] - f[0]}
	}
	return nil
}

func charBytes(a *value.Array) []byte {
	d, _ := value.Data[uint8](a)
	return d
}

// arrayBody prints the rows of a non-empty array (all pages for N-d arrays)
// without the trailing blank line. Every page of an N-d array is laid out
// on its own, as if it were a separate matrix; a page that is a scalar is
// printed on the line of its heading.
func (p *printer) arrayBody(a *value.Array, indent int) {
	dims := a.Dims()
	nr, nc := dims[0], dims[1]
	isChar := a.Class() == value.Char
	if len(dims) == 2 {
		cells, colw := arrayCells(a, p.o, &p.sb)
		p.page(cells, nr, nc, colw, indent, isChar)
		return
	}
	page := nr * nc
	npages := a.Numel() / page
	sub := make([]int, len(dims)-2)
	// Integer classes share one column width over all pages; the pages
	// of a floating-point array are laid out one by one.
	sharedw := 0
	if c := a.Class(); c.IsInteger() || c == value.Logical {
		_, sharedw = arrayCells(a, p.o, &p.sb)
	}
	for k := 0; k < npages; k++ {
		if p.sb.stopped() {
			return
		}
		var nb strings.Builder
		nb.WriteString("ans(:,:")
		for _, s := range sub {
			nb.WriteByte(',')
			nb.WriteString(strconv.Itoa(s + 1))
		}
		nb.WriteString(") =")
		p.sb.WriteString(pad(indent) + nb.String())
		pg := pageOf(a, k)
		if page == 1 && !isChar {
			p.sb.WriteString(" " + scalarText(pg, p.o) + "\n")
		} else {
			p.sb.WriteString("\n\n")
			cells, colw := arrayCells(pg, p.o, &p.sb)
			if sharedw > 0 {
				colw = sharedw
			}
			p.page(cells, nr, nc, colw, indent, isChar)
			if k < npages-1 {
				p.sb.WriteString("\n")
			}
		}
		for d := range sub {
			sub[d]++
			if sub[d] < dims[d+2] {
				break
			}
			sub[d] = 0
		}
	}
}

// pageOf returns the k-th (zero-based) 2-D page of an N-d array.
func pageOf(a *value.Array, k int) *value.Array {
	v, err := value.Index(a, []value.Idx{value.Colon(), value.Colon(), value.IdxInt(k + 1)})
	if pg, ok := v.(*value.Array); err == nil && ok {
		return pg
	}
	return a
}

// page prints one nr x nc page of pre-formatted column-major cells, each
// right-aligned in colw columns, splitting into column chunks when the rows
// are wider than the terminal (the indentation inside a cell or struct does
// not count). The rows of a char matrix are never indented.
func (p *printer) page(cells cellSrc, nr, nc, colw, indent int, isChar bool) {
	in := pad(indent)
	if isChar {
		for i := 0; i < nr; i++ {
			if p.sb.stopped() {
				return
			}
			for j := 0; j < nc; j++ {
				p.sb.WriteString(cells(i + j*nr))
			}
			p.sb.WriteString("\n")
		}
		return
	}
	maxw := p.o.width()
	per := nc
	if nc*colw > maxw {
		per = maxw / colw
		if per < 1 {
			per = 1
		}
	}
	for c0 := 0; c0 < nc; c0 += per {
		c1 := c0 + per
		if c1 > nc {
			c1 = nc
		}
		if per < nc {
			switch c1 - c0 {
			case 1:
				fmt.Fprintf(&p.sb, "%s Column %d:\n\n", in, c0+1)
			case 2:
				fmt.Fprintf(&p.sb, "%s Columns %d and %d:\n\n", in, c0+1, c1)
			default:
				fmt.Fprintf(&p.sb, "%s Columns %d through %d:\n\n", in, c0+1, c1)
			}
		}
		for i := 0; i < nr; i++ {
			if p.sb.stopped() {
				return
			}
			p.sb.WriteString(in)
			for j := c0; j < c1; j++ {
				// Two separator blanks, then the element right-aligned
				// in its field; an element wider than the field (which
				// happens for [NaN -1000]) keeps the separator.
				s := cells(i + j*nr)
				p.sb.WriteString("  ")
				p.sb.WriteString(pad(colw - 2 - len(s)))
				p.sb.WriteString(s)
			}
			p.sb.WriteString("\n")
		}
		if c1 < nc {
			p.sb.WriteString("\n")
		}
	}
}

// scalarText formats a 1x1 non-char array. A complex scalar keeps the sign
// column of its real part ("z =  3 + 4i").
func scalarText(a *value.Array, o Options) string {
	c := a.Class()
	switch {
	case c.IsInteger() || c == value.Logical:
		return intStrings(a)[0]
	case a.IsComplex():
		cells, _ := complexCells(a.Complex128s(), ctxFor(c, o), false)
		return cells[0]
	}
	return realScalar(floats(a)[0], ctxFor(c, o))
}

// naBits32 is the bit pattern of the single-precision NA.
const naBits32 = 0x7FC207A2

// floats returns the elements of a real double or single array as
// float64, keeping a single-precision NA recognisable as NA.
func floats(a *value.Array) []float64 {
	f := a.Float64s()
	raw, ok := a.Raw().([]float32)
	if !ok {
		return f
	}
	var out []float64
	for i, x := range raw {
		if math.Float32bits(x) == naBits32 {
			if out == nil {
				out = append([]float64(nil), f...)
			}
			out[i] = math.Float64frombits(0x7FF8000000000000 | naBits)
		}
	}
	if out != nil {
		return out
	}
	return f
}

// arrayCells formats every element of a matrix (column-major) and returns
// the strings together with the column width (field width plus the
// two-space separator).
func arrayCells(a *value.Array, o Options, t ticker) (cellSrc, int) {
	c := a.Class()
	switch {
	case c == value.Char:
		d := charBytes(a)
		return func(i int) string { return string(d[i : i+1]) }, 1
	case c.IsInteger() || c == value.Logical:
		// Integer classes: the field is as wide as the longest run of
		// digits, plus one sign column when any element is negative
		// (int32([-1 20 300]) has a field of 4), plus the separator.
		out := intText(a)
		fw, neg := 0, 0
		for i, cnt := 0, a.Numel(); i < cnt; i++ {
			if i&0xfff == 0xfff && t.tick() {
				break
			}
			s := out(i)
			n := len(s)
			if strings.HasPrefix(s, "-") {
				n--
				// Octave 11.3 prints int8([-128 127]) as "  -128  127"
				// but keeps the sign column when another element is
				// negative too: the most negative int8 alone does not
				// reserve it. UNVERIFIED for int16 (the minima of int32
				// and int64 do reserve the column).
				if !(c == value.Int8 && s == "-128") {
					neg = 1
				}
			}
			if n > fw {
				fw = n
			}
		}
		return out, fw + neg + 2
	}
	if a.IsComplex() {
		return complexCellSrc(a.Complex128s(), ctxFor(c, o), true, t)
	}
	return realCellSrc(floats(a), ctxFor(c, o), rangeOperands(a, o), t)
}

// ctxFor returns the precision and notation for class c under o.
func ctxFor(c value.Class, o Options) numCtx {
	return numCtx{prec: precisionFor(c, o.Long), style: o.Style}
}

func precisionFor(c value.Class, long bool) int {
	switch {
	case !long:
		return 5
	case c == value.Single:
		return 8
	}
	return 16
}

// intStrings returns the decimal text of every element of an integer-class
// or logical array.
func intStrings(a *value.Array) []string {
	text := intText(a)
	out := make([]string, a.Numel())
	for i := range out {
		out[i] = text(i)
	}
	return out
}

// intText returns a function giving the decimal text of element i of an
// integer-class or logical array.
func intText(a *value.Array) cellSrc {
	switch d := a.Raw().(type) {
	case []int8:
		return signedText(d)
	case []int16:
		return signedText(d)
	case []int32:
		return signedText(d)
	case []int64:
		return signedText(d)
	case []uint8:
		return unsignedText(d)
	case []uint16:
		return unsignedText(d)
	case []uint32:
		return unsignedText(d)
	case []uint64:
		return unsignedText(d)
	case []bool:
		return func(i int) string {
			if d[i] {
				return "1"
			}
			return "0"
		}
	}
	f := a.Float64s()
	return func(i int) string { return strconv.FormatFloat(f[i], 'f', -1, 64) }
}

func signedText[T int8 | int16 | int32 | int64](d []T) cellSrc {
	return func(i int) string { return strconv.FormatInt(int64(d[i]), 10) }
}

func unsignedText[T uint8 | uint16 | uint32 | uint64](d []T) cellSrc {
	return func(i int) string { return strconv.FormatUint(uint64(d[i]), 10) }
}
