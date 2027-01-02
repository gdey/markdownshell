package goctave

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gdey/goctave/value"
)

// MDOption configures MarkdownTable.
type MDOption func(*mdConfig)

type mdConfig struct {
	colNames   []string
	hasCols    bool
	rowNames   []string
	hasRows    bool
	rowNumbers bool
	maxRows    int
	maxCols    int
	long       bool
}

// Default size caps of MarkdownTable.
const (
	// MDDefaultMaxRows is the default row cap of MarkdownTable.
	MDDefaultMaxRows = 1000
	// MDDefaultMaxCols is the default column cap of MarkdownTable.
	MDDefaultMaxCols = 50
	// mdMaxCellRunes cuts very long cell texts.
	mdMaxCellRunes = 2000
)

// MDColumnNames sets the header cells. Without it the header holds the
// column numbers 1, 2, ... for matrices and cell arrays, the field names
// for struct arrays, "field" and "value" for a scalar struct and "key" and
// "value" for a containers.Map. The number of names must equal the number
// of columns of the value.
func MDColumnNames(names ...string) MDOption {
	return func(c *mdConfig) { c.colNames, c.hasCols = names, true }
}

// MDRowNames adds a leading column with one name per row. The number of
// names must equal the number of rows of the value.
func MDRowNames(names ...string) MDOption {
	return func(c *mdConfig) { c.rowNames, c.hasRows = names, true }
}

// MDRowNumbers adds a leading column with the row numbers 1, 2, ...
func MDRowNumbers() MDOption { return func(c *mdConfig) { c.rowNumbers = true } }

// MDMaxRows caps the number of data rows (default MDDefaultMaxRows). The
// rows beyond the cap are replaced by a note such as "… 1000 more rows"
// under the table. n <= 0 selects the default.
func MDMaxRows(n int) MDOption { return func(c *mdConfig) { c.maxRows = n } }

// MDMaxCols caps the number of data columns (default MDDefaultMaxCols);
// further columns are replaced by one "…" column and a note. n <= 0
// selects the default.
func MDMaxCols(n int) MDOption { return func(c *mdConfig) { c.maxCols = n } }

// MDFormatLong formats non-integer numbers with 16 significant digits
// (like Octave's "format long") instead of the short format.
func MDFormatLong() MDOption { return func(c *mdConfig) { c.long = true } }

// mdTable is a table before rendering; all cells are already escaped.
type mdTable struct {
	header []string
	right  []bool // column is right-aligned
	rows   [][]string
	// moreRows and moreCols count what the caps cut off.
	moreRows, moreCols int
}

// MarkdownTable renders an Octave value as a GitHub-flavoured Markdown
// table:
//
//   - a numeric or logical matrix: one table row per matrix row. Each
//     column is formatted on its own in the style of Octave's short format
//     (integers as integers, otherwise four decimals, or exponent notation
//     when the column's magnitudes need it), right-aligned; complex
//     numbers as "1.5000 + 2.0000i"; integer classes exactly.
//   - a char matrix: one row per line of text.
//   - a cell array: strings as text, scalars as numbers, anything else
//     summarised the way Octave does inside cells: [1x3 double],
//     {2x2 cell}, [1x1 struct].
//   - a struct array: one row per element, one column per field.
//   - a scalar struct: one row per field (columns "field", "value").
//   - a containers.Map: one row per key in key order ("key", "value").
//
// Text is escaped so that it cannot break out of its cell or be read as
// Markdown or HTML: |, backslashes and Markdown punctuation get a
// backslash, line breaks become <br>, control characters are dropped.
// The table is compact (cells are not padded), so a changed value changes
// one line of a stored document. The result ends with a newline.
//
// Arrays with more than two dimensions and function handles are errors.
// Large values are cut at MDMaxRows x MDMaxCols with a note under the
// table ("… 1000 more rows").
func MarkdownTable(v Value, opts ...MDOption) (string, error) {
	var c mdConfig
	for _, o := range opts {
		if o != nil {
			o(&c)
		}
	}
	if c.maxRows <= 0 {
		c.maxRows = MDDefaultMaxRows
	}
	if c.maxCols <= 0 {
		c.maxCols = MDDefaultMaxCols
	}
	t, err := buildTable(v, &c)
	if err != nil {
		return "", err
	}
	return t.render(), nil
}

func buildTable(v Value, c *mdConfig) (*mdTable, error) {
	var (
		t     *mdTable
		nrows int
		err   error
	)
	switch x := v.(type) {
	case nil:
		return nil, errors.New("goctave: MarkdownTable: nil value")
	case *value.Array:
		t, nrows, err = arrayTable(x, c)
	case *value.Cell:
		t, nrows, err = cellTable(x, c)
	case *value.Struct:
		t, nrows, err = structTable(x, c)
	case *value.Map:
		t, nrows, err = mapTable(x, c)
	default:
		return nil, fmt.Errorf("goctave: MarkdownTable: cannot render a %s as a table", v.Class())
	}
	if err != nil {
		return nil, err
	}
	// Leading row-label column.
	if c.hasRows && len(c.rowNames) != nrows {
		return nil, fmt.Errorf("goctave: MarkdownTable: %d row names for %d rows", len(c.rowNames), nrows)
	}
	if c.hasRows || c.rowNumbers {
		t.header = append([]string{" "}, t.header...)
		t.right = append([]bool{!c.hasRows}, t.right...)
		for i, row := range t.rows {
			label := strconv.Itoa(i + 1)
			if c.hasRows {
				label = mdEscape(c.rowNames[i])
			}
			t.rows[i] = append([]string{label}, row...)
		}
	}
	return t, nil
}

// colHeader returns the header cells for ncols data columns, cut to shown.
func colHeader(c *mdConfig, ncols, shown int, def func(j int) string) ([]string, error) {
	if c.hasCols && len(c.colNames) != ncols {
		return nil, fmt.Errorf("goctave: MarkdownTable: %d column names for %d columns", len(c.colNames), ncols)
	}
	h := make([]string, shown)
	for j := range h {
		if c.hasCols {
			h[j] = mdEscape(c.colNames[j])
		} else {
			h[j] = mdEscape(def(j))
		}
	}
	return h, nil
}

func colNumber(j int) string { return strconv.Itoa(j + 1) }

// capped returns how many of n rows or columns are shown under limit.
func capped(n, limit int) (shown, more int) {
	if n > limit {
		return limit, n - limit
	}
	return n, 0
}

func arrayTable(a *value.Array, c *mdConfig) (*mdTable, int, error) {
	d := a.Dims()
	if len(d) != 2 {
		return nil, 0, fmt.Errorf("goctave: MarkdownTable: array has %d dimensions, want 2", len(d))
	}
	rows, cols := d[0], d[1]
	if a.Class() == value.Char {
		lines, err := value.CharRows(a)
		if err != nil {
			return nil, 0, err
		}
		shown, more := capped(len(lines), c.maxRows)
		h, err := colHeader(c, 1, 1, func(int) string { return "" })
		if err != nil {
			return nil, 0, err
		}
		t := &mdTable{header: h, right: []bool{false}, moreRows: more}
		for _, ln := range lines[:shown] {
			t.rows = append(t.rows, []string{mdEscape(ln)})
		}
		return t, len(lines), nil
	}
	if cols == 0 {
		return nil, 0, fmt.Errorf("goctave: MarkdownTable: %dx0 array has no columns", rows)
	}
	shownR, moreR := capped(rows, c.maxRows)
	shownC, moreC := capped(cols, c.maxCols)
	h, err := colHeader(c, cols, shownC, colNumber)
	if err != nil {
		return nil, 0, err
	}
	t := &mdTable{header: h, right: make([]bool, shownC), moreRows: moreR, moreCols: moreC}
	t.rows = make([][]string, shownR)
	for i := range t.rows {
		t.rows[i] = make([]string, shownC)
	}
	for j := 0; j < shownC; j++ {
		t.right[j] = true
		col := formatColumn(a, j*rows, shownR, c.long)
		for i := 0; i < shownR; i++ {
			t.rows[i][j] = col[i]
		}
	}
	return t, rows, nil
}

// formatColumn formats n consecutive elements of a starting at off.
func formatColumn(a *value.Array, off, n int, long bool) []string {
	out := make([]string, n)
	switch raw := a.Raw().(type) {
	case []int64:
		for i := range out {
			out[i] = strconv.FormatInt(raw[off+i], 10)
		}
		return out
	case []uint64:
		for i := range out {
			out[i] = strconv.FormatUint(raw[off+i], 10)
		}
		return out
	case []bool:
		for i := range out {
			out[i] = "0"
			if raw[off+i] {
				out[i] = "1"
			}
		}
		return out
	}
	if a.IsComplex() {
		re := make([]float64, n)
		im := make([]float64, n)
		for i := 0; i < n; i++ {
			z := a.ComplexAt(off + i)
			re[i], im[i] = real(z), imag(z)
		}
		f := chooseFormat(append(append([]float64{}, re...), im...), long)
		for i := range out {
			sign := "+"
			y := im[i]
			if y < 0 || (y == 0 && math.Signbit(y)) {
				sign, y = "-", -y
			}
			out[i] = f.format(re[i]) + " " + sign + " " + f.format(y) + "i"
		}
		return out
	}
	xs := make([]float64, n)
	for i := range xs {
		xs[i] = a.Float(off + i)
	}
	f := chooseFormat(xs, long)
	for i := range out {
		out[i] = f.format(xs[i])
	}
	return out
}

// numFormat is the number format chosen for one column.
type numFormat struct {
	kind byte // 'd' integers, 'f' fixed, 'e' exponent, 'g' long
}

// chooseFormat picks the format of a column in the style of Octave's
// short format: integers print as integers; other columns print with four
// decimals, or in exponent notation with four decimals when the largest
// magnitude has more than five integer digits or the smallest non-zero
// one is below 1e-5.
func chooseFormat(xs []float64, long bool) numFormat {
	allInt := true
	maxAbs, minAbs := 0.0, math.Inf(1)
	for _, x := range xs {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			continue
		}
		ax := math.Abs(x)
		if ax != math.Trunc(ax) {
			allInt = false
		}
		if ax > maxAbs {
			maxAbs = ax
		}
		if ax != 0 && ax < minAbs {
			minAbs = ax
		}
	}
	switch {
	case allInt && maxAbs < 1e15:
		return numFormat{'d'}
	case long:
		return numFormat{'g'}
	case maxAbs < 1e5 && minAbs >= 1e-5:
		return numFormat{'f'}
	}
	return numFormat{'e'}
}

func (f numFormat) format(x float64) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "Inf"
	case math.IsInf(x, -1):
		return "-Inf"
	}
	switch f.kind {
	case 'd':
		if x == 0 {
			return "0"
		}
		return strconv.FormatFloat(x, 'f', 0, 64)
	case 'f':
		return strconv.FormatFloat(x, 'f', 4, 64)
	case 'g':
		return strconv.FormatFloat(x, 'g', 16, 64)
	}
	return strconv.FormatFloat(x, 'e', 4, 64)
}

// formatScalar formats one real number on its own.
func formatScalar(x float64, long bool) string {
	return chooseFormat([]float64{x}, long).format(x)
}

func dimString(d []int) string {
	parts := make([]string, len(d))
	for i, n := range d {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, "x")
}

// cellText is the (unescaped) text of one value inside a table cell and
// whether it is a number.
func cellText(v Value, long bool) (text string, numeric bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case *value.Array:
		d := x.Dims()
		n := x.Numel()
		if x.Class() == value.Char {
			if n == 0 {
				return "", false
			}
			if len(d) == 2 && d[0] == 1 {
				if s, err := value.StringValue(x); err == nil {
					return s, false
				}
			}
			return "[" + dimString(d) + " char]", false
		}
		if n == 1 {
			return formatColumn(x, 0, 1, long)[0], true
		}
		if n == 0 {
			return "[](" + dimString(d) + ")", false
		}
		return "[" + dimString(d) + " " + x.Class().String() + "]", false
	case *value.Cell:
		if x.Numel() == 0 {
			return "{}(" + dimString(x.Dims()) + ")", false
		}
		return "{" + dimString(x.Dims()) + " cell}", false
	case *value.Struct:
		return "[" + dimString(x.Dims()) + " struct]", false
	case *value.FuncHandle:
		return x.String(), false
	case *value.Map:
		return fmt.Sprintf("[containers.Map with %d keys]", x.Count()), false
	}
	return "[" + v.Class().String() + "]", false
}

func cellTable(x *value.Cell, c *mdConfig) (*mdTable, int, error) {
	d := x.Dims()
	if len(d) != 2 {
		return nil, 0, fmt.Errorf("goctave: MarkdownTable: cell array has %d dimensions, want 2", len(d))
	}
	rows, cols := d[0], d[1]
	if cols == 0 {
		return nil, 0, fmt.Errorf("goctave: MarkdownTable: %dx0 cell array has no columns", rows)
	}
	shownR, moreR := capped(rows, c.maxRows)
	shownC, moreC := capped(cols, c.maxCols)
	h, err := colHeader(c, cols, shownC, colNumber)
	if err != nil {
		return nil, 0, err
	}
	t := &mdTable{header: h, right: make([]bool, shownC), moreRows: moreR, moreCols: moreC}
	t.rows = make([][]string, shownR)
	for i := range t.rows {
		t.rows[i] = make([]string, shownC)
	}
	for j := 0; j < shownC; j++ {
		allNum := shownR > 0
		for i := 0; i < shownR; i++ {
			text, num := cellText(x.Peek(i+j*rows), c.long)
			t.rows[i][j] = mdEscape(text)
			allNum = allNum && num
		}
		t.right[j] = allNum
	}
	return t, rows, nil
}

func structTable(s *value.Struct, c *mdConfig) (*mdTable, int, error) {
	fields := s.Fields()
	if s.Numel() == 1 {
		shown, more := capped(len(fields), c.maxRows)
		h, err := colHeader(c, 2, 2, func(j int) string { return [2]string{"field", "value"}[j] })
		if err != nil {
			return nil, 0, err
		}
		t := &mdTable{header: h, right: []bool{false, false}, moreRows: more}
		for _, f := range fields[:shown] {
			text, _ := cellText(s.Peek(0, f), c.long)
			t.rows = append(t.rows, []string{mdEscape(f), mdEscape(text)})
		}
		return t, len(fields), nil
	}
	if len(fields) == 0 {
		return nil, 0, errors.New("goctave: MarkdownTable: struct array has no fields")
	}
	n := s.Numel()
	shownR, moreR := capped(n, c.maxRows)
	shownC, moreC := capped(len(fields), c.maxCols)
	h, err := colHeader(c, len(fields), shownC, func(j int) string { return fields[j] })
	if err != nil {
		return nil, 0, err
	}
	t := &mdTable{header: h, right: make([]bool, shownC), moreRows: moreR, moreCols: moreC}
	t.rows = make([][]string, shownR)
	for i := range t.rows {
		t.rows[i] = make([]string, shownC)
	}
	for j := 0; j < shownC; j++ {
		allNum := shownR > 0
		for i := 0; i < shownR; i++ {
			text, num := cellText(s.Peek(i, fields[j]), c.long)
			t.rows[i][j] = mdEscape(text)
			allNum = allNum && num
		}
		t.right[j] = allNum
	}
	return t, n, nil
}

func mapTable(m *value.Map, c *mdConfig) (*mdTable, int, error) {
	n := m.Count()
	shown, more := capped(n, c.maxRows)
	h, err := colHeader(c, 2, 2, func(j int) string { return [2]string{"key", "value"}[j] })
	if err != nil {
		return nil, 0, err
	}
	vals := m.Values()
	t := &mdTable{header: h, right: []bool{m.NumericKeys(), shown > 0}, moreRows: more}
	for i := 0; i < shown; i++ {
		key, _ := cellText(m.Key(i), c.long)
		text, num := cellText(vals.Peek(i), c.long)
		t.right[1] = t.right[1] && num
		t.rows = append(t.rows, []string{mdEscape(key), mdEscape(text)})
	}
	return t, n, nil
}

func (t *mdTable) render() string {
	var sb strings.Builder
	line := func(cells []string, more string) {
		sb.WriteByte('|')
		for _, c := range cells {
			if c == "" {
				c = " "
			}
			sb.WriteByte(' ')
			sb.WriteString(c)
			sb.WriteString(" |")
		}
		if t.moreCols > 0 {
			sb.WriteString(more)
		}
		sb.WriteByte('\n')
	}
	line(t.header, " … |")
	sb.WriteByte('|')
	for _, r := range t.right {
		if r {
			sb.WriteString("--:|")
		} else {
			sb.WriteString(":--|")
		}
	}
	if t.moreCols > 0 {
		sb.WriteString(":--|")
	}
	sb.WriteByte('\n')
	for _, row := range t.rows {
		line(row, " … |")
	}
	if t.moreRows > 0 || t.moreCols > 0 {
		var parts []string
		if t.moreRows > 0 {
			parts = append(parts, plural(t.moreRows, "row"))
		}
		if t.moreCols > 0 {
			parts = append(parts, plural(t.moreCols, "column"))
		}
		sb.WriteString("\n… " + strings.Join(parts, ", ") + "\n")
	}
	return sb.String()
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 more " + what
	}
	return strconv.Itoa(n) + " more " + what + "s"
}

// mdEscape makes s safe as the content of a Markdown table cell.
func mdEscape(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	var sb strings.Builder
	runes := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if runes++; runes > mdMaxCellRunes {
			sb.WriteString("…")
			break
		}
		switch r {
		case '\r':
			if i < len(s) && s[i] == '\n' {
				i++
			}
			sb.WriteString("<br>")
		case '\n':
			sb.WriteString("<br>")
		case '\t':
			sb.WriteByte(' ')
		case '\\', '|', '`', '*', '_', '[', ']', '<', '>', '~', '&', '$', '#':
			sb.WriteByte('\\')
			sb.WriteRune(r)
		default:
			if r < 0x20 || r == 0x7f {
				continue
			}
			sb.WriteRune(r)
		}
	}
	return sb.String()
}
