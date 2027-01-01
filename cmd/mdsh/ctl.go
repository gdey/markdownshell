package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gdey/markdownshell/ctl"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/termstatus"
)

const ctlUsage = `usage: mdsh ctl COMMAND [flags] ARGS
commands, for blocks that mdsh runs:
  set [--secret] NAME VALUE   set $MDSH_VAR_NAME for later blocks (- reads VALUE from stdin)
  unset NAME                  remove a variable that set made
  get NAME                    print $MDSH_VAR_NAME as it is now
  ask [--choice a,b,c] [--default V] [--secret] QUESTION
                              ask the user for text and print the answer
  confirm [--default yes|no] QUESTION
                              ask the user yes or no; the exit code is the answer
  status [--step N --of M] [--state S [--kind K]] TEXT
                              show progress for this block; --state working|blocked|done|error
                              says what it is up to, --kind permission|question|auth what it waits for
  open FILE.md                open FILE.md in a new tab of the mdsh running this block
inside a block, ctl may be left out: mdsh ask QUESTION is mdsh ctl ask QUESTION,
and mdsh FILE.md opens FILE.md in a new tab (mdsh run FILE.md runs it in the block)
exit codes: 0 done or yes, 1 no, 2 refused, 3 not running under mdsh,
4 no answer (nobody to ask and no --default), 6 no tabs to open a file in`

// ctlCmd is mdsh ctl: a block talking back to the run that started it,
// over the socket in $MDSH_SOCK. It returns the exit code.
func ctlCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return ctlCall(args, os.Getenv(ctl.SockVar), os.Getenv(ctl.TokenVar), stdin, stdout, stderr)
}

func ctlCall(args []string, sock, token string, stdin io.Reader, stdout, stderr io.Writer) int {
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stderr, "mdsh ctl: "+format+"\n", a...)
		return code
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stderr, ctlUsage)
		if len(args) == 0 {
			return ctl.Refused
		}
		return ctl.OK
	}
	cmd := args[0]
	fs := flag.NewFlagSet("mdsh ctl "+cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var call any
	var nargs int
	var def *string
	switch cmd {
	case "set":
		fs.Bool("secret", false, "")
		call, nargs = &ctl.SetArgs{}, 2
	case "unset", "get":
		call, nargs = &ctl.NameArgs{}, 1
	case "ask", "confirm":
		if cmd == "ask" {
			fs.String("choice", "", "")
			fs.Bool("secret", false, "")
		}
		fs.Func("default", "", func(v string) error {
			def = &v
			return nil
		})
		call, nargs = &ctl.AskArgs{}, -1
	case "open":
		call, nargs = &ctl.OpenArgs{}, 1
	case "status":
		a := &ctl.StatusArgs{}
		fs.IntVar(&a.Step, "step", 0, "")
		fs.IntVar(&a.Of, "of", 0, "")
		fs.StringVar(&a.State, "state", "", "")
		fs.StringVar(&a.Kind, "kind", "", "")
		call, nargs = a, -1
	default:
		return fail(ctl.Refused, "unknown command %q\n%s", cmd, ctlUsage)
	}
	if err := fs.Parse(args[1:]); err != nil {
		return fail(ctl.Refused, "%s: %v", cmd, err)
	}
	rest := fs.Args()
	if nargs > 0 && len(rest) != nargs || nargs < 0 && len(rest) == 0 {
		return fail(ctl.Refused, "%s: wrong number of arguments\n%s", cmd, ctlUsage)
	}
	switch a := call.(type) {
	case *ctl.SetArgs:
		a.Name, a.Value = rest[0], rest[1]
		if a.Value == "-" {
			data, err := io.ReadAll(stdin)
			if err != nil {
				return fail(ctl.Refused, "set: reading stdin: %v", err)
			}
			a.Value = strings.TrimSuffix(string(data), "\n")
		}
		a.Secret = fs.Lookup("secret").Value.String() == "true"
	case *ctl.NameArgs:
		a.Name = rest[0]
	case *ctl.AskArgs:
		a.Question = strings.Join(rest, " ")
		a.Default = def
		if f := fs.Lookup("choice"); f != nil && f.Value.String() != "" {
			a.Choices = strings.Split(f.Value.String(), ",")
		}
		a.Secret = fs.Lookup("secret") != nil && fs.Lookup("secret").Value.String() == "true"
		if cmd == "confirm" && def != nil {
			switch strings.ToLower(*def) {
			case "y", "yes":
				*def = ctl.Yes
			case "n", "no":
				*def = ctl.NoValue
			default:
				return fail(ctl.Refused, "confirm: --default is yes or no, not %q", *def)
			}
		}
	case *ctl.OpenArgs:
		p, err := filepath.Abs(rest[0])
		if err != nil {
			return fail(ctl.Refused, "open: %v", err)
		}
		fi, err := os.Stat(p)
		if err != nil {
			return fail(ctl.Refused, "open: %v", err)
		}
		if !fi.Mode().IsRegular() {
			return fail(ctl.Refused, "open: %s is not a file", rest[0])
		}
		a.Path = p
	case *ctl.StatusArgs:
		a.Text = strings.Join(rest, " ")
		if (a.Step == 0) != (a.Of == 0) {
			return fail(ctl.Refused, "status: --step and --of go together")
		}
		a.State, a.Kind = strings.ToLower(a.State), strings.ToLower(a.Kind)
		switch a.State {
		case "", "working", "blocked", "done", "error":
		default:
			return fail(ctl.Refused, "status: --state is working, blocked, done or error, not %q", a.State)
		}
		switch a.Kind {
		case "", "permission", "question", "auth":
		default:
			return fail(ctl.Refused, "status: --kind is permission, question or auth, not %q", a.Kind)
		}
		if a.Kind != "" && a.State != "blocked" {
			return fail(ctl.Refused, "status: --kind goes with --state blocked")
		}
	}
	resp, err := ctl.Call(sock, token, cmd, call)
	switch {
	case errors.Is(err, ctl.ErrNotRunning) && cmd == "status":
		// A script that reports progress still runs on its own.
		return ctl.OK
	case errors.Is(err, ctl.ErrNotRunning):
		return fail(ctl.NotRunning, "not running under mdsh ($%s is unset or nothing is listening on it)", ctl.SockVar)
	case err != nil:
		return fail(ctl.Refused, "%s: %v", cmd, err)
	case cmd == "confirm" && resp.Code == ctl.No:
		return ctl.No
	case !resp.OK:
		return fail(resp.Code, "%s", resp.Error)
	}
	if cmd == "get" || cmd == "ask" {
		fmt.Fprintln(stdout, resp.Value)
	}
	return ctl.OK
}

// ctlCommands are mdsh ctl's commands, which a block may give without
// ctl in front.
var ctlCommands = map[string]bool{
	"set": true, "unset": true, "get": true, "ask": true, "confirm": true, "status": true, "open": true,
}

// isMarkdownFile reports whether arg names a markdown file that exists,
// by its extension.
func isMarkdownFile(arg string) bool {
	switch strings.ToLower(filepath.Ext(arg)) {
	case ".md", ".markdown", ".mdown", ".mkd":
	default:
		return false
	}
	fi, err := os.Stat(arg)
	return err == nil && fi.Mode().IsRegular()
}

// ctlOpen is mdsh file.md inside a block: it opens file in a new tab of
// the mdsh running the block. ran is false when there is no such mdsh,
// or it has no tabs, as when mdsh runs a file in the terminal: then the
// file runs in the block, as it would anywhere else.
func ctlOpen(file string, stderr io.Writer) (code int, ran bool) {
	var quiet strings.Builder
	code = ctlCall([]string{"open", file}, os.Getenv(ctl.SockVar), os.Getenv(ctl.TokenVar), nil, io.Discard, &quiet)
	if code == ctl.NotRunning || code == ctl.NoTabs {
		return 0, false
	}
	io.WriteString(stderr, quiet.String())
	return code, true
}

// progressLine is how the CLI shows a block's status on stderr.
func progressLine(label string, p *run.Progress) string {
	if p.Said() {
		return label + ": " + termstatus.Summary([]termstatus.Report{p.Report()})
	}
	if p.Of > 0 {
		return fmt.Sprintf("%s: [%d/%d] %s", label, p.Step, p.Of, p.Text)
	}
	return fmt.Sprintf("%s: %s", label, p.Text)
}
