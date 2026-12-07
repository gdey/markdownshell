package builtin

import (
	"strings"

	"github.com/gdey/goctave/interp"
)

// usageForms is the single table of call forms shown after "Invalid call
// to NAME.  Correct usage is:". It is package data that is never modified
// after initialisation, so interpreters cannot influence each other
// through it. Entries marked UNVERIFIED in NAMES.md follow the function
// reference of the Octave manual; the others occur in the conformance
// goldens.
var usageForms = map[string][]string{
	"strncmpi":           {"TF = strncmpi (STR1, STR2, N)"},
	"strcmpi":            {"TF = strcmpi (STR1, STR2)"},
	"abs":                {"Z = abs (X)"},
	"and":                {"TF = and (X, Y)", "TF = and (X1, X2, ...)"},
	"atan2":              {"ANGLE = atan2 (Y, X)"},
	"base2dec":           {"D = base2dec (STR, BASE)"},
	"bin2dec":            {"D = bin2dec (STR)"},
	"bitshift":           {"B = bitshift (A, K)", "B = bitshift (A, K, N)"},
	"blanks":             {"STR = blanks (N)"},
	"cell2mat":           {"M = cell2mat (C)"},
	"cell2struct":        {"S = cell2struct (CELL, FIELDS)", "S = cell2struct (CELL, FIELDS, DIM)"},
	"cellfun":            {"A = cellfun (@FCN, C)", "A = cellfun (\"FCN\", C)", "A = cellfun (FCN, C)", "A = cellfun (FCN, C1, C2, ...)", "[A1, A2, ...] = cellfun (...)", "A = cellfun (..., \"UniformOutput\", VAL)", "A = cellfun (..., \"ErrorHandler\", ERRFCN)", "A = cellfun ('isempty', C)", "A = cellfun ('islogical', C)", "A = cellfun ('isnumeric', C)", "A = cellfun ('isreal', C)", "A = cellfun ('length', C)", "A = cellfun ('numel', C)", "A = cellfun ('prodofsize', C)", "A = cellfun ('size', C, DIM)", "A = cellfun ('isclass', C, CLASS)"},
	"cstrcat":            {"STR = cstrcat (S1, S2, ...)"},
	"deal":               {"[R1, R2, ..., RN] = deal (A)", "[R1, R2, ..., RN] = deal (A1, A2, ..., AN)"},
	"deblank":            {"S = deblank (S)"},
	"dec2base":           {"STR = dec2base (D, BASE)", "STR = dec2base (D, BASE, LEN)"},
	"dec2bin":            {"BSTR = dec2bin (D)", "BSTR = dec2bin (D, LEN)"},
	"dec2hex":            {"HSTR = dec2hex (D)", "HSTR = dec2hex (D, LEN)"},
	"disp":               {"disp (X)", "STR = disp (X)"},
	"error":              {"error (MSG)", "error (TEMPLATE, ...)", "error (ID, TEMPLATE, ...)", "error (ERRSTRUCT)"},
	"eval":               {"eval (TRY)", "eval (TRY, CATCH)", "[VAR1, ...] = eval (...)"},
	"evalc":              {"S = evalc (TRY)", "S = evalc (TRY, CATCH)", "[~, VAR1, ...] = evalc (...)"},
	"exist":              {"C = exist (NAME)", "C = exist (NAME, TYPE)"},
	"eye":                {"I = eye ()", "I = eye (N)", "I = eye (M, N)", "I = eye ([M, N])", "I = eye (..., CLASS)"},
	"fdisp":              {"fdisp (FID, X)"},
	"feval":              {"[Y1, Y2, ...] = feval ('FCN', X1, X2, ...)", "[Y1, Y2, ...] = feval (@FCN, X1, X2, ...)"},
	"fprintf":            {"fprintf (FID, TEMPLATE, ...)", "fprintf (TEMPLATE, ...)", "NUMBYTES = fprintf (...)"},
	"fputs":              {"STATUS = fputs (FID, STRING)"},
	"func2str":           {"STR = func2str (FCN_HANDLE)"},
	"gcd":                {"G = gcd (A1, A2, ...)", "[G, V1, ...] = gcd (A1, A2, ...)"},
	"getfield":           {"VAL = getfield (S, FIELD)", "VAL = getfield (S, SIDX1, FIELD1, FIDX1, ...)"},
	"hex2dec":            {"D = hex2dec (STR)"},
	"index":              {"N = index (S, T)", "N = index (S, T, DIRECTION)"},
	"int2str":            {"STR = int2str (N)"},
	"is_function_handle": {"TF = is_function_handle (X)"},
	"isa":                {"TF = isa (OBJ, CLASSNAME)"},
	"iscellstr":          {"TF = iscellstr (CELL)"},
	"isempty":            {"TF = isempty (A)"},
	"isequal":            {"TF = isequal (X1, X2, ...)"},
	"isfield":            {"TF = isfield (X, \"NAME\")", "TF = isfield (X, NAME)"},
	"isrow":              {"TF = isrow (X)"},
	"isscalar":           {"TF = isscalar (X)"},
	"lastwarn":           {"[MSG, MSGID] = lastwarn ()", "lastwarn (MSG)", "lastwarn (MSG, MSGID)"},
	"lcm":                {"L = lcm (X, Y)", "L = lcm (X, Y, ...)"},
	"length":             {"N = length (A)"},
	"lower":              {"Y = lower (S)", "Y = tolower (S)"},
	"mat2str":            {"S = mat2str (X)", "S = mat2str (X, N)", "S = mat2str (X, [N1, N2])", "S = mat2str (..., \"class\")"},
	"max":                {"M = max (X)", "M = max (X, [], DIM)", "M = max (X, [], VECDIM)", "M = max (X, [], \"all\")", "M = max (X, [], NANFLAG)", "[M, IM] = max (...)", "[M, IM] = max (..., \"linear\")", "M = max (X, Y)", "M = max (X, Y, NANFLAG)", "... = max (..., \"ComparisonMethod\", METHOD)"},
	"mean":               {"M = mean (X)", "M = mean (X, DIM)", "M = mean (X, VECDIM)", "M = mean (X, \"all\")", "M = mean (..., NANFLAG)", "M = mean (..., OUTTYPE)", "M = mean (..., 'Weights', W)"},
	"meshgrid":           {"[XX, YY] = meshgrid (X, Y)", "[XX, YY, ZZ] = meshgrid (X, Y, Z)", "[XX, YY] = meshgrid (X)", "[XX, YY, ZZ] = meshgrid (X)"},
	"mod":                {"M = mod (X, Y)"},
	"narginchk":          {"narginchk (MINARGS, MAXARGS)"},
	"nnz":                {"N = nnz (A)"},
	"not":                {"Z = not (X)"},
	"nthargout":          {"ARG = nthargout (N, FCN, ...)", "ARG = nthargout (N, NTOT, FCN, ...)"},
	"num2cell":           {"C = num2cell (A)", "C = num2cell (A, DIM)"},
	"num2str":            {"STR = num2str (X)", "STR = num2str (X, PRECISION)", "STR = num2str (X, FORMAT)"},
	"numel":              {"N = numel (A)", "N = numel (A, IDX1, IDX2, ...)"},
	"numfields":          {"N = numfields (S)"},
	"orderfields":        {"SOUT = orderfields (S1)", "SOUT = orderfields (S1, S2)", "[SOUT, P] = orderfields (...)"},
	"ostrsplit":          {"[CSTR] = ostrsplit (S, SEP)", "[CSTR] = ostrsplit (S, SEP, STRIP_EMPTY)"},
	"permute":            {"B = permute (A, PERM)"},
	"printf":             {"printf (TEMPLATE, ...)", "NUMBYTES = printf (...)"},
	"puts":               {"STATUS = puts (STRING)"},
	"regexprep":          {"OUTSTR = regexprep (STRING, PAT, REPSTR)", "OUTSTR = regexprep (STRING, PAT, REPSTR, \"OPT1\", ...)"},
	"rethrow":            {"rethrow (ERR)"},
	"rindex":             {"N = rindex (S, T)"},
	"round":              {"Y = round (X)"},
	"setfield":           {"SOUT = setfield (S, FIELD, VAL)", "SOUT = setfield (S, SIDX1, FIELD1, FIDX1, SIDX2, FIELD2, FIDX2, ..., VAL)"},
	"sin":                {"Y = sin (X)"},
	"size":               {"SZ = size (A)", "DIM_SZ = size (A, DIM)", "DIM_SZ = size (A, D1, D2, ...)", "[ROWS, COLS, ..., DIM_N_SZ] = size (...)"},
	"sprintf":            {"STR = sprintf (TEMPLATE, ...)"},
	"str2double":         {"D = str2double (STR)"},
	"str2num":            {"M = str2num (STR)", "[M, STATE] = str2num (STR)"},
	"strcat":             {"STR = strcat (S1, S2, ...)"},
	"strcmp":             {"TF = strcmp (STR1, STR2)"},
	"strfind":            {"IDX = strfind (STR, PATTERN)", "IDX = strfind (CELLSTR, PATTERN)", "IDX = strfind (..., \"overlaps\", VAL)"},
	"strjoin":            {"STR = strjoin (CSTR)", "STR = strjoin (CSTR, DELIMITER)"},
	"strjust":            {"STR = strjust (S)", "STR = strjust (S, POS)"},
	"strncmp":            {"TF = strncmp (STR1, STR2, N)"},
	"strrep":             {"NEWSTR = strrep (STR, PTN, REP)", "NEWSTR = strrep (CELLSTR, PTN, REP)", "NEWSTR = strrep (..., \"overlaps\", VAL)"},
	"strsplit":           {"[CSTR] = strsplit (STR)", "[CSTR] = strsplit (STR, DEL)", "[CSTR] = strsplit (..., NAME, VALUE)", "[CSTR, MATCHES] = strsplit (...)"},
	"strtok":             {"[TOK, REM] = strtok (STR)", "[TOK, REM] = strtok (STR, DELIM)"},
	"strtrim":            {"S = strtrim (S)"},
	"struct2cell":        {"C = struct2cell (S)"},
	"substr":             {"T = substr (S, OFFSET)", "T = substr (S, OFFSET, LEN)"},
	"tolower":            {"Y = lower (S)", "Y = tolower (S)"},
	"toupper":            {"Y = upper (S)", "Y = toupper (S)"},
	"typecast":           {"Y = typecast (X, \"CLASS\")"},
	"upper":              {"Y = upper (S)", "Y = toupper (S)"},
	"xor":                {"Z = xor (X, Y)", "Z = xor (X1, X2, ...)"},
}

// usageLookup returns the call forms of name, or nil. The result must not
// be modified.
func usageLookup(name string) []string { return usageForms[name] }

// usageText renders the block Octave's print_usage appends to "Invalid
// call to NAME": the documented call forms, one per line.
func usageText(forms []string) string {
	var b strings.Builder
	b.WriteString(".  Correct usage is:\n")
	for _, f := range forms {
		b.WriteString("\n -- ")
		b.WriteString(f)
	}
	return b.String()
}

// usageError is the "Invalid call to NAME" error with the call forms of
// name, when the table has them.
func usageError(name string) *interp.Error {
	msg := "Invalid call to " + name
	if forms := usageForms[name]; len(forms) > 0 {
		msg += usageText(forms)
	}
	return &interp.Error{Identifier: "Octave:invalid-fun-call", Message: msg}
}

// applyUsage wraps every registered built-in that has an entry in
// usageForms so that its bare "Invalid call to NAME" error carries the
// call forms. RegisterAll calls it once, after all families registered.
// It also offers the table to the interpreter for the functions the
// interpreter implements itself.
func applyUsage(in *interp.Interp) {
	for name, forms := range usageForms {
		if fn, ok := in.Builtin(name); ok {
			in.RegisterWrapper(name, withUsage(fn, forms...))
		}
	}
	if s, ok := any(in).(interface {
		SetUsageLookup(func(name string) []string)
	}); ok {
		s.SetUsageLookup(usageLookup)
	}
}
