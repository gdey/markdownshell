package builtin

import (
	"io"
	"strings"

	"github.com/gdey/goctave/display"
	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/value"
)

// registerCoreIO registers printing, error and warning functions.
func registerCoreIO(in *interp.Interp) {
	reg(in, biDisp, "disp")
	reg(in, biDisplay, "display")
	reg(in, biFdisp, "fdisp")
	reg(in, biPrintf, "printf")
	reg(in, biFprintf, "fprintf")
	reg(in, biSprintf, "sprintf")
	reg(in, biPuts, "puts", "fputs")
	reg(in, biError, "error")
	reg(in, biWarning, "warning")
	reg(in, biRethrow, "rethrow")
	reg(in, biLasterr, "lasterr")
	reg(in, biLastwarn, "lastwarn")
	reg(in, biPrintUsage, "print_usage")
	reg(in, biFormat, "format")
	reg(in, biMore, "more")
	reg(in, notEmbedded, "input", "keyboard")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return none(), nil }, "fflush", "beep")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return one(num(1)), nil }, "stdout")
	reg(in, func(c *interp.Call) ([]value.Value, error) { return one(num(2)), nil }, "stderr")
	in.MarkNonRetaining("disp", "display", "printf", "fprintf", "puts", "fputs", "fdisp")
}

func notEmbedded(c *interp.Call) ([]value.Value, error) {
	return nil, c.Errorf("not available in embedded mode")
}

func biDisp(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	if c.Nargout > 0 {
		var sb strings.Builder
		if err := display.Disp(&sb, c.Args[0], *c.Interp.DisplayOptions()); err != nil {
			return nil, err
		}
		return one(str(sb.String())), nil
	}
	return none(), display.Disp(c.Interp.Stdout(), c.Args[0], *c.Interp.DisplayOptions())
}

// biDisplay implements display(x): like an unsuppressed statement, it
// prints the value with the name of the variable it was passed in
// ("x = 5"); an argument that is not a plain variable prints as disp does.
func biDisplay(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	name := c.ArgName(0)
	if name == "" {
		return none(), display.Disp(c.Interp.Stdout(), c.Args[0], *c.Interp.DisplayOptions())
	}
	return none(), c.Interp.Display(name, c.Args[0])
}

// stream maps a file identifier argument to a writer (1: stdout,
// 2: stderr).
func stream(c *interp.Call, v value.Value) (io.Writer, error) {
	fid, err := value.ScalarFloat(v)
	if err != nil {
		return nil, c.Errorf("invalid stream number")
	}
	switch fid {
	case 1:
		return c.Interp.Stdout(), nil
	case 2:
		return c.Interp.Stderr(), nil
	}
	return nil, c.Errorf("invalid stream number = %v", fid)
}

func biFdisp(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(2, 2); err != nil {
		return nil, err
	}
	w, err := stream(c, c.Args[0])
	if err != nil {
		return nil, err
	}
	return none(), display.Disp(w, c.Args[1], *c.Interp.DisplayOptions())
}

// formatArgs runs the printf template in args[0] over the remaining
// arguments. A single-quoted template gets the printf family's own
// backslash-escape pass (its warnings are raised first); a double-quoted
// one was already expanded by the parser.
func formatArgs(c *interp.Call, args []value.Value) (string, error) {
	if len(args) == 0 {
		return "", c.InvalidCall()
	}
	if !value.IsString(args[0]) {
		return "", c.Errorf("format TEMPLATE must be a string")
	}
	f, err := templateString(args[0])
	if err != nil {
		return "", c.Errorf("format TEMPLATE must be a string")
	}
	if a, ok := args[0].(*value.Array); ok && a.IsDQ() {
		return display.FormatRaw(c.Name, f, args[1:])
	}
	text, warnings, err := display.Format(c.Name, f, args[1:])
	for _, w := range warnings {
		c.Interp.Warn("", "%s", w)
	}
	return text, err
}

// templateString returns a char array's text; a multi-row char matrix is
// read in column-major order as Octave does.
func templateString(v value.Value) (string, error) {
	if s, err := value.StringValue(v); err == nil {
		return s, nil
	}
	a, ok := v.(*value.Array)
	if !ok {
		return "", &value.Error{Msg: "not a string"}
	}
	b, ok := value.Data[uint8](a)
	if !ok {
		return "", &value.Error{Msg: "not a string"}
	}
	return string(b), nil
}

func biPrintf(c *interp.Call) ([]value.Value, error) {
	s, err := formatArgs(c, c.Args)
	if err != nil {
		return nil, err
	}
	n, err := io.WriteString(c.Interp.Stdout(), s)
	if c.Nargout > 0 {
		return one(num(float64(n))), err
	}
	return none(), err
}

func biFprintf(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	w := c.Interp.Stdout()
	args := c.Args
	if !value.IsString(args[0]) {
		if len(args) == 1 {
			return nil, c.InvalidCall()
		}
		var err error
		if w, err = stream(c, args[0]); err != nil {
			return nil, err
		}
		args = args[1:]
	}
	s, err := formatArgs(c, args)
	if err != nil {
		return nil, err
	}
	n, err := io.WriteString(w, s)
	if c.Nargout > 0 {
		return one(num(float64(n))), err
	}
	return none(), err
}

func biSprintf(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	s, err := formatArgs(c, c.Args)
	if err != nil {
		return nil, err
	}
	if s == "" {
		// sprintf always returns a row: an empty result is 1x0.
		return one(value.NewChar([]int{1, 0}, nil)), nil
	}
	return one(value.Str(s)), nil
}

func biPuts(c *interp.Call) ([]value.Value, error) {
	w := c.Interp.Stdout()
	args := c.Args
	if c.Name == "fputs" {
		if err := c.NArgs(2, 2); err != nil {
			return nil, err
		}
		var err error
		if w, err = stream(c, args[0]); err != nil {
			return nil, err
		}
		args = args[1:]
	} else if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	s, err := templateString(args[0])
	if err != nil {
		return nil, c.Errorf("argument must be a string")
	}
	// puts and fputs always return their status.
	_, err = io.WriteString(w, s)
	return one(num(0)), err
}

// isMessageID reports whether the first argument of error / warning is a
// message identifier: it contains a colon, no white space and no format
// character, and neither starts nor ends with a colon.
func isMessageID(s string) bool {
	if s == "" || !strings.Contains(s, ":") || strings.ContainsAny(s, " \t\n\r\f\v%") {
		return false
	}
	return s[0] != ':' && s[len(s)-1] != ':'
}

// messageArgs implements the argument convention shared by error and
// warning: ([ID,] TEMPLATE, ...). A single argument is the message itself,
// taken verbatim; with more arguments the template is formatted. idOnly
// reports a lone identifier (which is not a message). who names the
// function in the error for a non-string message.
func messageArgs(c *interp.Call, args []value.Value) (id, msg string, idOnly bool, err error) {
	if !value.IsString(args[0]) {
		return "", "", false, c.Errorf("MESSAGE must be a string")
	}
	first, serr := templateString(args[0])
	if serr != nil {
		return "", "", false, c.Errorf("MESSAGE must be a string")
	}
	if len(args) == 1 {
		if isMessageID(first) {
			return first, "", true, nil
		}
		return "", first, false, nil
	}
	rest := args
	if isMessageID(first) {
		id, rest = first, args[1:]
	}
	fc := *c
	fc.Name = "sprintf"
	msg, err = formatArgs(&fc, rest)
	if err != nil {
		return "", "", false, err
	}
	return id, msg, false, nil
}

func biError(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, -1); err != nil {
		return nil, err
	}
	if st, ok := c.Args[0].(*value.Struct); ok {
		if st.NumFields() == 0 {
			return none(), nil
		}
		for _, f := range []string{"message", "identifier"} {
			if !st.Has(f) {
				return nil, c.ErrorID("Octave:invalid-input-arg", "ERRSTRUCT must have field '%s'", f)
			}
		}
		e, ok := interp.ErrorFromValue(st)
		if !ok {
			return nil, c.ErrorID("Octave:invalid-input-arg", "ERRSTRUCT must have field 'message'")
		}
		if e.Message == "" {
			return none(), nil
		}
		e.Stack = nil
		return nil, e
	}
	id, msg, idOnly, err := messageArgs(c, c.Args)
	if err != nil {
		return nil, err
	}
	if idOnly {
		return nil, interp.Errorf("", "call to error with message identifier '%s' requires message", id)
	}
	if msg == "" {
		return none(), nil
	}
	e := interp.NewError(id, msg)
	// A trailing newline only suppresses Octave's traceback.
	if strings.HasSuffix(msg, "\n") {
		e.Message = strings.TrimSuffix(msg, "\n")
		e.NoTrace = true
	}
	return nil, e
}

// warningStateValue builds the struct array warning() returns for a set
// of states: fields identifier and state.
func warningStateValue(states []interp.WarningState) value.Value {
	st := value.NewStructArray([]int{len(states), 1}, "identifier", "state")
	for i, ws := range states {
		state := "off"
		if ws.On {
			state = "on"
		}
		st.SetAt(i, "identifier", str(ws.ID))
		st.SetAt(i, "state", str(state))
	}
	return st
}

func biWarning(c *interp.Call) ([]value.Value, error) {
	in := c.Interp
	if len(c.Args) == 0 {
		if c.Nargout > 0 {
			return one(warningStateValue(in.WarningStates())), nil
		}
		return none(), nil
	}
	if st, ok := c.Args[0].(*value.Struct); ok {
		// Restore a saved state.
		if !st.Has("identifier") || !st.Has("state") {
			return nil, c.Errorf("STATE structure must have fields 'identifier' and 'state'")
		}
		old := warningStateValue(in.WarningStates())
		for i := 0; i < st.Numel(); i++ {
			idv, _ := st.GetAt(i, "identifier")
			sv, _ := st.GetAt(i, "state")
			id, _ := value.StringValue(idv)
			state, _ := value.StringValue(sv)
			in.SetWarningState(id, state != "off")
		}
		if c.Nargout > 0 {
			return one(old), nil
		}
		return none(), nil
	}
	if c.IsString(0) {
		first, _ := c.String(0)
		switch first {
		case "on", "off", "error", "query":
			id := "all"
			if len(c.Args) >= 2 {
				var err error
				if id, err = c.String(1); err != nil {
					return nil, err
				}
			}
			var old value.Value
			if id == "all" {
				old = warningStateValue(in.WarningStates())
			} else {
				old = warningStateValue([]interp.WarningState{{ID: id, On: in.WarningEnabled(id)}})
			}
			switch first {
			case "on", "off":
				switch id {
				case "backtrace":
					in.SetWarningBacktrace(first == "on")
				case "verbose", "debug", "quiet":
				default:
					in.SetWarningState(id, first == "on")
				}
			case "query":
				st := value.NewStruct()
				st.Set("identifier", str(id))
				state := "off"
				if (id == "backtrace" && in.WarningBacktrace()) || (id != "backtrace" && in.WarningEnabled(id)) {
					state = "on"
				}
				st.Set("state", str(state))
				if c.Nargout > 0 {
					return one(st), nil
				}
				_, err := io.WriteString(in.Stdout(), "\""+id+"\" warning state is \""+state+"\"\n")
				return none(), err
			}
			if c.Nargout > 0 {
				return one(old), nil
			}
			return none(), nil
		}
	}
	id, msg, idOnly, err := messageArgs(c, c.Args)
	if err != nil {
		return nil, err
	}
	if idOnly {
		in.Warn("", "call to warning with message identifier '%s' requires message", id)
		return none(), nil
	}
	if strings.HasSuffix(msg, "\n") {
		in.WarnMessage(id, strings.TrimSuffix(msg, "\n"), false)
	} else {
		in.WarnMessage(id, msg, true)
	}
	return none(), nil
}

func biRethrow(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(1, 1); err != nil {
		return nil, err
	}
	st, ok := c.Args[0].(*value.Struct)
	if !ok {
		return nil, interp.Errorf("", "octave_base_value::map_value(): wrong type argument '%s'", value.TypeName(c.Args[0]))
	}
	if !st.Has("message") || !st.Has("identifier") {
		return nil, c.Errorf("ERR struct must contain the fields 'message' and 'identifier'")
	}
	e, ok := interp.ErrorFromValue(st)
	if !ok {
		return nil, c.Errorf("ERR struct must contain the fields 'message' and 'identifier'")
	}
	return nil, e
}

func biLasterr(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 2); err != nil {
		return nil, err
	}
	in := c.Interp
	msg, id := "", ""
	if e := in.LastError(); e != nil {
		msg, id = e.Message, e.Identifier
	}
	if len(c.Args) > 0 {
		nm, err := c.String(0)
		if err != nil {
			return nil, err
		}
		nid := ""
		if len(c.Args) > 1 {
			if nid, err = c.String(1); err != nil {
				return nil, err
			}
		}
		in.SetLastError(interp.NewError(nid, nm))
		if c.Nargout == 0 {
			return none(), nil
		}
	}
	return []value.Value{str(msg), str(id)}, nil
}

func biLastwarn(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 2); err != nil {
		return nil, err
	}
	msg, id := c.Interp.LastWarning()
	if len(c.Args) > 0 {
		for i := range c.Args {
			if !c.IsString(i) {
				return nil, c.Errorf("all arguments must be strings")
			}
		}
		nm, _ := c.String(0)
		nid := ""
		if len(c.Args) > 1 {
			nid, _ = c.String(1)
		}
		c.Interp.SetLastWarning(nm, nid)
		if c.Nargout == 0 {
			return none(), nil
		}
	}
	return []value.Value{str(msg), str(id)}, nil
}

// usageTrailer is the text print_usage appends to the usage of a function
// that has its own help text.
const usageTrailer = "\nAdditional help for built-in functions and operators is\n" +
	"available in the online version of the manual.  Use the command\n" +
	"'doc <topic>' to search the manual index.\n\n" +
	"Help and information about Octave is also available on the WWW\n" +
	"at https://www.octave.org and https://octave.discourse.group/c/help/"

func biPrintUsage(c *interp.Call) ([]value.Value, error) {
	if len(c.Args) > 0 && c.IsString(0) {
		name, _ := c.String(0)
		return nil, usageError(name)
	}
	name, help, isFunc := c.Interp.CallerHelp()
	if name == "" {
		return nil, c.Errorf("only valid inside functions")
	}
	if help == "" {
		if isFunc {
			return nil, c.Errorf("'%s' not found", name)
		}
		return nil, usageError(name)
	}
	return nil, interp.Errorf("Octave:invalid-fun-call", "Invalid call to %s.  Correct usage is:\n\n%s\n%s", name, help, usageTrailer)
}

func biFormat(c *interp.Call) ([]value.Value, error) {
	opts := c.Interp.DisplayOptions()
	if c.Nargout > 0 {
		// fmt = format: the current precision name, nothing changes.
		if opts.Long {
			return one(str("long")), nil
		}
		return one(str("short")), nil
	}
	// Every format command starts from the defaults and applies its words.
	long, style := false, display.StyleFixed
	for i := range c.Args {
		s, err := c.String(i)
		if err != nil {
			return nil, err
		}
		switch strings.ToLower(s) {
		case "long":
			long = true
		case "short":
			long = false
		case "e":
			style = display.StyleE
		case "g":
			style = display.StyleG
		case "longe":
			long, style = true, display.StyleE
		case "longg":
			long, style = true, display.StyleG
		case "shorte":
			long, style = false, display.StyleE
		case "shortg":
			long, style = false, display.StyleG
		case "eng", "loose", "compact", "default":
			// accepted; no effect on the supported layouts
		default:
			return nil, c.Errorf("unrecognized format state '%s'", s)
		}
	}
	opts.Long, opts.Style = long, style
	return none(), nil
}

func biMore(c *interp.Call) ([]value.Value, error) {
	if err := c.NArgs(0, 1); err != nil {
		return nil, err
	}
	if len(c.Args) == 0 {
		c.Interp.SetMore(!c.Interp.More())
		return none(), nil
	}
	s, err := c.String(0)
	if err != nil {
		return nil, err
	}
	switch s {
	case "on":
		c.Interp.SetMore(true)
	case "off":
		c.Interp.SetMore(false)
	default:
		return nil, c.Errorf("argument must be string \"on\" or \"off\"")
	}
	return none(), nil
}
