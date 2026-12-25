package builtin

import (
	"fmt"
	"io"
	"math"
	"path"
	"sort"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/token"
	"github.com/gdey/goctave/value"
)

// registerCoreEval registers evaluation, function-handle and workspace
// functions.
func registerCoreEval(in *interp.Interp) {
	reg(in, biFeval, "feval")
	reg(in, biEval, "eval")
	reg(in, biEvalc, "evalc")
	reg(in, biFunc2str, "func2str")
	reg(in, biStr2func, "str2func")
	reg(in, biExist, "exist")
	reg(in, biIsvarname, "isvarname")
	reg(in, biIsargout, "isargout")
	reg(in, biNarginchk, "narginchk", "nargoutchk")
	reg(in, biNargchk, "nargchk")
	reg(in, biClear, "clear", "clearvars")
	reg(in, biWho, "who")
	reg(in, biWhos, "whos")
	reg(in, biDeal, "deal")
	reg(in, biQuit, "exit", "quit")
	reg(in, func(c *interp.Call) ([]value.Value, error) {
		if err := c.NArgs(1, 1); err != nil {
			return nil, err
		}
		name, err := c.String(0)
		if err != nil {
			return nil, err
		}
		return one(boolVal(c.Interp.IsGlobalVar(name))), nil
	}, "isglobal")
	in.MarkNonRetaining("exist", "isvarname", "isargout", "narginchk", "nargoutchk", "nargchk")
}

func init() {
	// Library functions that are function files in GNU Octave answer
	// nargin ("name") / nargout ("name"); compiled built-ins do not.
	interp.SetNargin("strsplit", -3)
	interp.SetNargin("fliplr", 1)
	interp.SetNargout("fliplr", 1)
}

func biFeval(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	if c.IsString(0) {
		if name, _ := c.String(0); c.Interp.FunctionKind(name) == "" {
			return nil, c.Errorf("function '%s' not found", name)
		}
	}
	return c.Interp.CallFunction(c.Interp.Context(), c.Args[0], c.Args[1:], c.Nargout)
}

func evalCode(c *interp.Call, code string) ([]value.Value, error) {
	in := c.Interp
	if c.Nargout > 0 {
		return in.EvalValues(in.Context(), code, c.Nargout)
	}
	return nil, in.EvalString(in.Context(), "eval", code)
}

func biEval(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	code, err := c.String(0)
	if err != nil {
		return nil, c.Errorf("TRY must be a string")
	}
	out, err := evalCode(c, code)
	if err != nil && len(c.Args) == 2 {
		e := interp.AsError(err)
		if !e.Catchable() {
			return nil, e
		}
		c.Interp.SetLastError(e)
		catch, cerr := c.String(1)
		if cerr != nil {
			return nil, c.Errorf("CATCH must be a string")
		}
		return evalCode(c, catch)
	}
	return out, err
}

func biEvalc(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	// [S, V1, ...] = evalc (...) evaluates with the remaining outputs and
	// returns them after the captured text.
	sub := *c
	sub.Nargout = max(c.Nargout-1, 0)
	sub.Name = "eval"
	var vals []value.Value
	text, err := c.Interp.CaptureOutput(func() error {
		var err error
		vals, err = biEval(&sub)
		return err
	})
	if err != nil {
		return nil, err
	}
	return append([]value.Value{str(text)}, vals...), nil
}

func biFunc2str(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	fh, ok := c.Args[0].(*value.FuncHandle)
	if !ok {
		return nil, c.Errorf("FCN_HANDLE argument must be a function handle object")
	}
	if fh.Name != "" {
		return one(str(fh.Name)), nil
	}
	return one(str(fh.Text)), nil
}

func biStr2func(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	s, err := c.String(0)
	if err != nil {
		return nil, c.Errorf("FCN_NAME must be a string")
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, c.Errorf("invalid function name")
	}
	if strings.HasPrefix(s, "@") {
		vals, err := c.Interp.EvalValues(c.Interp.Context(), s, 1)
		if err != nil {
			return nil, err
		}
		if len(vals) != 1 {
			return nil, c.Errorf("invalid function string")
		}
		return vals, nil
	}
	return one(c.Interp.FuncHandle(s)), nil
}

// mFileFunctions lists functions that are implemented as .m files in GNU
// Octave, for which exist() reports 2 rather than 5.
var mFileFunctions = map[string]bool{
	"num2str":        true,
	"strsplit":       true,
	"strjoin":        true,
	"repmat":         true,
	"fliplr":         true,
	"flipud":         true,
	"mean":           true,
	"median":         true,
	"std":            true,
	"var":            true,
	"trapz":          true,
	"strtrim":        true,
	"int2str":        true,
	"mat2str":        true,
	"print_usage":    true,
	"deal":           true,
	"factorial":      true,
	"primes":         true,
	"isprime":        true,
	"meshgrid":       true,
	"trace":          true,
	"rank":           true,
	"null":           true,
	"orth":           true,
	"cross":          true,
	"mode":           true,
	"polyfit":        true,
	"polyval":        true,
	"interp1":        true,
	"strcat":         true,
	"fieldnames":     true,
	"inputname":      true,
	"circshift":      true,
	"idivide":        true,
	"nchoosek":       true,
	"perms":          true,
	"magic":          true,
	"hilb":           true,
	"vander":         true,
	"rot90":          true,
	"cumtrapz":       true,
	"blanks":         true,
	"deblank":        true,
	"validatestring": true,
	"narginchk":      true,
	"nargoutchk":     true,
	"nargchk":        true,
	"isequal":        true,
	"union":          true,
	"intersect":      true,
	"setdiff":        true,
	"unique":         true,
	"ismember":       true,
	"linspace":       true,
	"isrow":          true,
	"iscolumn":       true,
	"isvector":       true,
	"isscalar":       true,
	"ismatrix":       true,
	"issquare":       true,
}

func biExist(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 2); err != nil {
		return nil, err
	}
	name, err := c.String(0)
	if err != nil {
		return nil, c.Errorf("NAME must be a string")
	}
	kind := ""
	if len(c.Args) == 2 {
		if kind, err = c.String(1); err != nil {
			return nil, c.Errorf("TYPE must be a string")
		}
	}
	in := c.Interp
	fk := in.FunctionKind(name)
	res := 0.0
	switch kind {
	case "var":
		if in.HasVar(name) {
			res = 1
		}
	case "builtin":
		if fk == "built-in" && !mFileFunctions[name] {
			res = 5
		}
	case "file":
		if fk == "file" || (fk == "built-in" && mFileFunctions[name]) {
			res = 2
		}
	case "dir", "class":
	case "":
		switch {
		case in.HasVar(name):
			res = 1
		case fk == "command-line":
			res = 103
		case fk == "file":
			res = 2
		case fk == "built-in":
			res = 5
			if mFileFunctions[name] {
				res = 2
			}
		}
	default:
		return nil, c.Errorf("unrecognized type argument \"%s\"", kind)
	}
	return one(num(res)), nil
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		ok := ch == '_' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (i > 0 && ch >= '0' && ch <= '9')
		if !ok {
			return false
		}
	}
	return true
}

func biIsvarname(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	if !c.IsString(0) {
		return one(boolVal(false)), nil
	}
	s, err := c.String(0)
	if err != nil {
		return one(boolVal(false)), nil
	}
	return one(boolVal(isIdent(s) && !token.Lookup(s).IsKeyword())), nil
}

func biIsargout(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	ks, err := c.Floats(0)
	if err != nil {
		return nil, err
	}
	out := make([]bool, len(ks))
	for i, k := range ks {
		out[i] = c.Interp.IsArgOut(int(k))
	}
	return one(value.New(c.Args[0].Dims(), out)), nil
}

func biNarginchk(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	lo, err := c.Float(0)
	if err != nil {
		return nil, err
	}
	hi, err := c.Float(1)
	if err != nil {
		return nil, err
	}
	var n int
	var ok bool
	if c.Name == "narginchk" {
		n, ok = c.Interp.Nargin()
	} else {
		n, ok = c.Interp.Nargout()
	}
	if !ok {
		return nil, c.Errorf("only valid inside functions")
	}
	if c.Name == "nargoutchk" {
		if float64(n) < lo {
			return nil, c.Errorf("Not enough output arguments")
		}
		if float64(n) > hi {
			return nil, c.Errorf("Too many output arguments")
		}
		return none(), nil
	}
	if float64(n) < lo {
		return nil, c.Errorf("not enough input arguments")
	}
	if float64(n) > hi {
		return nil, c.Errorf("too many input arguments")
	}
	return none(), nil
}

func biNargchk(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(3, 4); err != nil {
		return nil, err
	}
	lo, err := c.Float(0)
	if err != nil {
		return nil, err
	}
	hi, err := c.Float(1)
	if err != nil {
		return nil, err
	}
	n, err := c.Float(2)
	if err != nil {
		return nil, err
	}
	msg := ""
	switch {
	case n < lo:
		msg = "not enough input arguments"
	case n > hi:
		msg = "too many input arguments"
	}
	if msg == "" {
		return one(value.Empty()), nil
	}
	return one(str(msg)), nil
}

func biClear(c *interp.Call) ([]value.Value, error) {
	in := c.Interp
	var pats []string
	mode := "vars"
	exclusive := false
	for i := range c.Args {
		s, err := c.String(i)
		if err != nil {
			return nil, err
		}
		switch s {
		case "-all", "-a", "all":
			if len(pats) == 0 {
				mode = "all"
				continue
			}
		case "-variables", "-v", "variables":
			mode = "vars"
			continue
		case "-global", "-g", "global":
			mode = "global"
			continue
		case "-functions", "-f", "functions":
			mode = "functions"
			continue
		case "-exclusive", "-x":
			exclusive = true
			continue
		case "-regexp", "-r", "-classes", "-c":
			continue
		}
		pats = append(pats, s)
	}
	match := func(name string) bool {
		for _, p := range pats {
			if ok, err := path.Match(p, name); (err == nil && ok) || p == name {
				return true
			}
		}
		return false
	}
	switch {
	case mode == "all" && len(pats) == 0:
		// Functions defined by evaluated source are deliberately kept: a
		// script that starts with "clear all" and defines its helper
		// functions further down must keep working.
		in.ClearVars()
		in.ClearGlobals()
		in.ClearFunctionCache()
	case mode == "functions":
		if len(pats) == 0 {
			in.ClearFunctionCache()
		}
	case len(pats) == 0:
		if mode == "global" {
			in.ClearGlobals()
		} else {
			in.ClearVars()
		}
	case mode == "global":
		for _, name := range in.GlobalNames() {
			if match(name) != exclusive {
				in.ClearGlobal(name)
			}
		}
	default:
		for _, name := range in.Vars() {
			if match(name) != exclusive {
				in.ClearVar(name)
			}
		}
	}
	return none(), nil
}

func biWho(c *interp.Call) ([]value.Value, error) {
	in := c.Interp
	names := in.Vars()
	if c.Nargout > 0 {
		elems := make([]value.Value, len(names))
		for i, n := range names {
			elems[i] = str(n)
		}
		return one(value.CellFrom([]int{len(names), 1}, elems)), nil
	}
	if len(names) == 0 {
		return none(), nil
	}
	w := 0
	for _, n := range names {
		w = max(w, len(n))
	}
	var sb strings.Builder
	sb.WriteString("Variables visible from the current scope:\n\n")
	perLine := max(1, 80/(w+2))
	for i, n := range names {
		if i > 0 && i%perLine == 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(n)
		if (i+1)%perLine != 0 && i != len(names)-1 {
			sb.WriteString(strings.Repeat(" ", w-len(n)+2))
		}
	}
	sb.WriteString("\n\n")
	_, err := io.WriteString(in.Stdout(), sb.String())
	return none(), err
}

// elemBytes is the storage size Octave reports per element of a class.
func elemBytes(v value.Value) int {
	switch v.Class() {
	case value.Double:
		if value.IsComplex(v) {
			return 16
		}
		return 8
	case value.Single:
		if value.IsComplex(v) {
			return 8
		}
		return 4
	case value.Int8, value.UInt8, value.Logical, value.Char:
		return 1
	case value.Int16, value.UInt16:
		return 2
	case value.Int32, value.UInt32:
		return 4
	case value.Int64, value.UInt64:
		return 8
	}
	return 0
}

// sizeBytes is the storage size of v as whos reports it. It walks nested
// cells and structs with an explicit work list (no recursion), polls for
// cancellation and saturates instead of overflowing.
func sizeBytes(c *interp.Call, v value.Value) (int, error) {
	total := 0
	stack := []value.Value{v}
	tk := ticker{c: c}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if err := tk.tick(); err != nil {
			return 0, err
		}
		if x == nil {
			continue
		}
		switch t := x.(type) {
		case *value.Cell:
			for i := 0; i < t.Numel(); i++ {
				stack = append(stack, t.Peek(i))
			}
		case *value.Struct:
			for _, f := range t.Fields() {
				for i := 0; i < t.Numel(); i++ {
					stack = append(stack, t.Peek(i, f))
				}
			}
		default:
			n := mulInt(x.Numel(), elemBytes(x))
			if n == overflowed || total > math.MaxInt-n {
				total = math.MaxInt
			} else {
				total += n
			}
		}
	}
	return total, nil
}

func biWhos(c *interp.Call) ([]value.Value, error) {
	in := c.Interp
	names := in.Vars()
	if len(names) == 0 {
		return none(), nil
	}
	sort.Strings(names)
	type row struct {
		attr, name, size, class string
		bytes, elems            int
	}
	rows := make([]row, 0, len(names))
	wName, wSize, wClass := 4, 4, 5
	totalBytes, totalElems := 0, 0
	for _, n := range names {
		v, ok := in.GetVar(n)
		if !ok {
			continue
		}
		nb, err := sizeBytes(c, v)
		if err != nil {
			return nil, err
		}
		r := row{name: n, size: value.DimsString(v.Dims()), class: v.Class().String(),
			bytes: nb, elems: v.Numel()}
		if in.IsGlobalVar(n) {
			r.attr = "g"
		} else if value.IsComplex(v) {
			r.attr = "c"
		}
		rows = append(rows, r)
		wName, wSize, wClass = max(wName, len(n)), max(wSize, len(r.size)), max(wClass, len(r.class))
		totalBytes += r.bytes
		totalElems += r.elems
	}
	var sb strings.Builder
	sb.WriteString("Variables visible from the current scope:\n\n")
	sb.WriteString("variables in scope: top scope\n\n")
	fmt.Fprintf(&sb, "  Attr   %-*s  %*s  %11s  %s\n", wName, "Name", wSize+7, "Size", "Bytes", "Class")
	fmt.Fprintf(&sb, "  ====   %-*s  %*s  %11s  %s\n", wName, "====", wSize+7, "====", "=====", "=====")
	for _, r := range rows {
		fmt.Fprintf(&sb, "  %-4s   %-*s  %*s  %11d  %s\n", r.attr, wName, r.name, wSize+7, r.size, r.bytes, r.class)
	}
	plural := "s"
	if totalElems == 1 {
		plural = ""
	}
	bp := "s"
	if totalBytes == 1 {
		bp = ""
	}
	fmt.Fprintf(&sb, "\nTotal is %d element%s using %d byte%s\n\n", totalElems, plural, totalBytes, bp)
	_, err := io.WriteString(in.Stdout(), sb.String())
	return none(), err
}

func biDeal(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	n := max(c.Nargout, 1)
	if len(c.Args) == 1 {
		out := make([]value.Value, n)
		for i := range out {
			out[i] = value.Share(c.Args[0])
		}
		return out, nil
	}
	if len(c.Args) != n {
		return nil, c.Errorf("nargin > 1 and nargin != nargout")
	}
	out := make([]value.Value, n)
	for i := range out {
		out[i] = value.Share(c.Args[i])
	}
	return out, nil
}

func biQuit(c *interp.Call) ([]value.Value, error) {
	status := 0
	if len(c.Args) > 0 && !c.IsString(0) {
		if n, err := c.Int(0); err == nil {
			status = n
		}
	}
	return nil, interp.Fatal(&interp.QuitError{Status: status}, "quit")
}
