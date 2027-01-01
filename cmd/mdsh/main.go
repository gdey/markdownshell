// Command mdsh runs the code blocks in a markdown file.
//
//	mdsh [run] [flags] file.md [args...]
//
// With no subcommand, mdsh runs the file, so a file starting with
// #!/usr/bin/env mdsh is executable.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/ctl"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/live"
	"github.com/gdey/markdownshell/lsp"
	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/render"
	"github.com/gdey/markdownshell/report"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/termimg"
	"github.com/gdey/markdownshell/termnotify"
	"github.com/gdey/markdownshell/termsafe"
	"github.com/gdey/markdownshell/termstatus"
	"github.com/gdey/markdownshell/trust"
	"github.com/gdey/markdownshell/tui"
	"github.com/gdey/markdownshell/writable"
)

func main() {
	// The plugins mdsh ships with are put in place the first time a
	// run looks for plugins; the tests, which call mdsh, leave the
	// user's config folder alone.
	plugin.AutoBundle = true
	os.Exit(mdsh(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// version is set by release builds with -ldflags "-X main.version=...".
var version = ""

// versionString returns the release version, or the module version for a
// go install build, or "dev".
func versionString() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

// errFailed means a block failed; its output already says why.
var errFailed = errors.New("a block failed")

// leadingSources returns how many of args are --source flags (with their
// files) before anything else. The zsh wrapper from Settings › Shell and
// the README puts them first, ahead of a subcommand:
//
//	command mdsh --source <(alias -L; typeset -f) completion zsh
func leadingSources(args []string) int {
	i := 0
	for i < len(args) {
		switch a := args[i]; {
		case a == "--source" || a == "-source":
			if i+1 >= len(args) {
				return i
			}
			i += 2
		case strings.HasPrefix(a, "--source=") || strings.HasPrefix(a, "-source="):
			i++
		default:
			return i
		}
	}
	return i
}

func mdsh(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// A subcommand may come after --source flags; only run uses them.
	sources, cmd, rest := args, "", args
	if n := leadingSources(args); n < len(args) {
		sources, cmd, rest = args[:n], args[n], args[n+1:]
	}
	if cmd == "ctl" {
		return ctlCmd(rest, stdin, stdout, stderr)
	}
	// Inside a block mdsh runs, mdsh is the block's controller: mdsh
	// ask is mdsh ctl ask, and mdsh file.md opens the file in a new tab
	// where the front end has tabs. mdsh run file.md still runs it here.
	// The --source flags a shell's mdsh wrapper puts first don't count.
	if os.Getenv(ctl.SockVar) != "" {
		switch {
		case ctlCommands[cmd]:
			return ctlCmd(append([]string{cmd}, rest...), stdin, stdout, stderr)
		case len(rest) == 0 && isMarkdownFile(cmd):
			if code, ran := ctlOpen(cmd, stderr); ran {
				return code
			}
		}
	}
	var err error
	switch cmd {
	case "completion":
		err = completionCmd(rest, stdout)
	case "__blocks":
		err = blocksCmd(rest, stdout)
	case "lsp":
		err = lspCmd(rest, stdin, stdout, stderr)
	case "mcp":
		err = mcpCmd(rest, stderr)
	case "plugin":
		err = pluginCmd(rest, stdout, stderr)
	case "run":
		err = runCmd(append(append([]string{}, sources...), rest...), stdin, stdout, stderr)
	default:
		err = runCmd(args, stdin, stdout, stderr)
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errFailed):
		return 1
	case errors.Is(err, flag.ErrHelp):
		return 0
	default:
		fmt.Fprintln(stderr, "mdsh:", err)
		return 2
	}
}

// lspCmd serves the language server on stdin and stdout, for an editor
// to start: it completes and checks the attributes of mdsh's blocks.
func lspCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mdsh lsp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: mdsh lsp")
		fmt.Fprintln(stderr, "       serve the language server on stdin and stdout, for an editor to start")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	return lsp.Serve(stdin, stdout, "")
}

func runCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) (retErr error) {
	fs := flag.NewFlagSet("mdsh run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: mdsh [run] [flags] file.md [args...]")
		if serveBuilt {
			fmt.Fprintln(stderr, "       mdsh --serve[=host:port|=stdio] [file.md [args...] | folder]")
		}
		fmt.Fprintln(stderr, "       mdsh completion bash|zsh")
		fmt.Fprintln(stderr, "       mdsh lsp")
		fmt.Fprintln(stderr, "       mdsh plugin install|list|info|enable|disable|approve|remove ...  (mdsh plugin help)")
		fmt.Fprintln(stderr, "       mdsh ctl COMMAND ...  (from inside a block; mdsh ctl help lists them)")
		fmt.Fprintln(stderr, "       use - as the file to read markdown from stdin")
		fs.PrintDefaults()
	}
	hideCode := fs.Bool("hide-code", false, "print prose and output, not runnable code blocks")
	hideOutput := fs.Bool("hide-output", false, "print prose and code, not output (blocks still run unless --hide-code is also set)")
	history := fs.Bool("history", false, "print each block's earlier runs, kept by history=N, under its output, each under its time")
	var noRun bool
	fs.BoolVar(&noRun, "no-run", false, "print the document with the output saved in it, without running any block (-o saves the printout)")
	fs.BoolVar(&noRun, "n", false, "short for --no-run")
	write := fs.Bool("w", false, "write output back into the file instead of printing")
	outFile := fs.String("o", "", "like -w, but write to this file and leave the input alone")
	pdfFile := fs.String("pdf", "", "write what would be printed to this PDF file instead (- for stdout)")
	htmlFile := fs.String("html", "", "write what would be printed to this HTML file instead (- for stdout)")
	showSecrets := fs.Bool("show-secrets", false, "with --pdf or --html, print blocks marked secret as they are, not as (secret)")
	only := fs.String("only", "", "run only this block, plus earlier blocks in its env chain")
	stop := fs.Bool("stop-on-error", false, "stop at the first failing block")
	yes := fs.Bool("yes", false, "run blocks marked confirm, and the blocks depends= names, and read the files env.source names, without asking")
	step := fs.Bool("step", false, "ask before running each block, as if every block were marked confirm")
	color := fs.String("color", "auto", "style printed markdown: auto, always or never")
	noColor := fs.Bool("no-color", false, "same as --color=never")
	interactive := fs.Bool("i", false, "open the file in a terminal UI that runs blocks as you pick them; with no file, or a folder, pick one first")
	autosave := fs.Bool("autosave", false, "with -i, save output after every block that runs")
	historyReuse := fs.Bool("history-reuse", false, "with -i, a command typed in History again runs its #history-N block again, keeping the last run under it, rather than adding another")
	interactiveShell := fs.Bool("interactive-shell", false, "with -i, run History's shell interactively, reading your rc files, so ctrl+z, fg, bg and jobs work (experimental)")
	loginShell := fs.Bool("login-shell", false, "with --interactive-shell, start it as a login shell")
	serveOn := addServeFlag(fs)
	mcpOn := addMCPFlag(fs)
	showVersion := fs.Bool("version", false, "print the version and exit")
	allowOutside := fs.Bool("allow-outside", false, "let include blocks, out= files and report images reach outside the document's folder, or hidden files (.env, .git) in it; only for documents you trust")
	auditFile := fs.String("audit", "", "write an audit log of the run to this file, one JSON object per line")
	renderPlugins := fs.Bool("render-plugins", true, "draw fences with the plugins you enabled (see mdsh plugin help) in the printout, -i, --html and --pdf; =false shows them as code")
	// Files are read as the flag is parsed, so a pipe such as
	// <(alias -L) is read once, however many shells start.
	var sources strings.Builder
	fs.Func("source", "source this file into every shell before blocks run, such as aliases and functions (repeatable)", func(p string) error {
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sources.Write(src)
		sources.WriteString("\n")
		return nil
	})
	var expose []string
	fs.Func("expose", "let {{$VAR}} placeholders and conditions read this variable from the environment, adding to $MDSH_EXPOSE (repeatable, or comma-separated)", func(v string) error {
		for _, name := range strings.Split(v, ",") {
			if name = strings.TrimSpace(name); name != "" {
				expose = append(expose, name)
			}
		}
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Fprintln(stdout, "mdsh", versionString())
		return nil
	}
	if *noColor {
		*color = "never"
	}
	switch *color {
	case "auto", "always", "never":
	default:
		return fmt.Errorf("--color must be auto, always or never, got %q", *color)
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if serveOn.on {
		for _, name := range []string{"i", "autosave", "history-reuse", "w", "o", "pdf", "html", "show-secrets", "no-run", "n", "only", "hide-code", "hide-output", "history", "stop-on-error", "yes", "step", "audit"} {
			if set[name] {
				return fmt.Errorf("-%s can't be used with --serve", name)
			}
		}
		return serveCmd(serveOn.addr, fs.Arg(0), fs.Args()[min(1, fs.NArg()):], sources.String(), mcpOn.operator(live.FrontServe), stderr)
	}
	if fs.NArg() < 1 && !*interactive {
		fs.Usage()
		return errors.New("no file given")
	}
	if *interactive {
		for _, name := range []string{"w", "o", "pdf", "html", "show-secrets", "no-run", "n", "only", "hide-code", "hide-output", "history"} {
			if set[name] {
				return fmt.Errorf("-%s can't be used with -i", name)
			}
		}
		var args []string
		if fs.NArg() > 1 {
			args = fs.Args()[1:]
		}
		return interactiveCmd(interactiveOpts{
			file:             fs.Arg(0),
			args:             args,
			source:           sources.String(),
			expose:           expose,
			stop:             *stop,
			step:             *step,
			yes:              *yes,
			autosave:         *autosave,
			historyReuse:     *historyReuse,
			allowOutside:     *allowOutside,
			interactiveShell: *interactiveShell,
			loginShell:       *loginShell,
			audit:            *auditFile,
			plugins:          *renderPlugins,
			mcp:              mcpOn.operator(live.FrontTUI),
		}, stdin, stdout)
	}
	file, blockArgs := fs.Arg(0), fs.Args()[1:]
	target := file
	if *outFile != "" {
		*write, target = true, *outFile
	}
	if noRun && *outFile == "" && *write {
		return errors.New("--no-run can't be used with -w; use -o to save what it prints")
	}
	if *pdfFile != "" && *htmlFile != "" {
		return errors.New("--pdf and --html can't be used together")
	}
	// reportFile is the file --pdf or --html writes, in its format.
	reportFile, format := *pdfFile, report.PDF
	if *htmlFile != "" {
		reportFile, format = *htmlFile, report.HTML
	}
	// mode is $MDSH_MODE, for blocks and for conditions such as
	// show={{$MDSH_MODE}}!=report.
	mode := run.ModeRunning
	if reportFile != "" {
		mode = run.ModeReport
	}
	if target == "-" && *write {
		return errors.New("-w needs a file, not stdin; use -o to name one")
	}
	// Find out now, not after every block has run, that the output
	// can't be saved.
	if *write {
		if err := writable.Check(target); errors.Is(err, writable.ErrReadOnly) && *outFile == "" {
			return fmt.Errorf("%s is read-only, so -w can't save the output; pass -o FILE to save it to another file", target)
		} else if err != nil {
			return fmt.Errorf("-o: %w", err)
		}
	}

	var src []byte
	var err error
	if file == "-" {
		src, err = io.ReadAll(stdin)
		file = ""
	} else {
		src, err = os.ReadFile(file)
	}
	if err != nil {
		return err
	}
	// Plugins run the blocks of the languages run plugins run, and,
	// unless --render-plugins=false, draw fences in the printout and
	// reports. The languages they run are read with the file.
	host := plugin.Default(nil)
	defer host.Close()
	d, err := doc.ParseWith(src, nil, host.Runners())
	if err != nil {
		return fmt.Errorf("%s: %w", displayName(file), err)
	}
	for _, w := range d.Warnings {
		fmt.Fprintf(stderr, "mdsh: %s: warning: %s\n", displayName(file), w)
	}
	// stopped is whether the run stopped before its end, for the
	// audit log.
	var stopped bool
	var log *audit.Log
	if *auditFile != "" {
		f, err := openAudit(*auditFile)
		if err != nil {
			return err
		}
		log = audit.New(f)
		sum := sha256.Sum256(src)
		log.Event(audit.EventRunStart, audit.Fields{audit.FieldFile: displayName(file), audit.FieldSHA256: hex.EncodeToString(sum[:]), audit.FieldMode: mode, audit.FieldArgs: args, audit.FieldVersion: versionString()})
		defer func() {
			code := 0
			switch {
			case retErr == nil:
			case errors.Is(retErr, errFailed):
				code = 1
			default:
				code = 2
			}
			end := audit.Fields{audit.FieldExit: code, audit.FieldStopped: stopped}
			if retErr != nil && code == 2 {
				end[audit.FieldError] = retErr.Error()
			}
			log.Event(audit.EventRunEnd, end)
			if err := errors.Join(log.Err(), f.Close()); err != nil && retErr == nil {
				retErr = fmt.Errorf("--audit: %w", err)
			}
		}()
	}

	styled := *color == "always" || (*color == "auto" && isTerminal(stdout) && os.Getenv("NO_COLOR") == "")
	// Plugins draw fences in the printout and reports, and log to the
	// run's audit log.
	host = host.WithLog(log)
	var plugins *plugin.Host
	if *renderPlugins {
		plugins = host
	}
	// printDraw draws fences with plugins in the printout, unless
	// Settings turned that off: ANSI on a terminal, text otherwise.
	var printDraw func(*doc.Block) render.Drawn
	if plugins.Store().Printouts() {
		want := plugin.WantPlain
		if styled {
			want = plugin.WantTerminal
		}
		printDraw = plugins.Draw(context.Background(), d, want, plugin.Look{Width: termWidth(stdout)}, plugin.TerminalMarkdown(styled || isTerminal(stdout)))
	}
	// show prints the document with results, or writes it as a report
	// with image links read from linkDir.
	show := func(results []*run.Result, opts report.Options, linkDir string) error {
		if reportFile == "" {
			return print(stdout, render.Markdown(d, results, render.Options{HideCode: opts.HideCode, HideOutput: opts.HideOutput, Env: opts.Env, Terminal: true, History: opts.History, Draw: printDraw}), styled)
		}
		if linkDir == "" && file != "" {
			if abs, err := filepath.Abs(file); err == nil {
				linkDir = filepath.Dir(abs)
			}
		}
		opts.Format, opts.Dir, opts.Title, opts.File, opts.Out = format, linkDir, report.Title(file), file, reportFile
		out, err := report.Render(d, results, opts)
		if err != nil {
			return err
		}
		if reportFile == "-" {
			_, err = stdout.Write(out)
			return err
		}
		return writeFile(reportFile, out, 0o644)
	}
	reportOpts := report.Options{HideCode: *hideCode, HideOutput: *hideOutput, History: *history, ShowSecrets: *showSecrets, Env: run.WithExpose(run.WithMode(os.Environ(), mode), expose), AllowOutside: *allowOutside, Plugins: plugins}

	// Nothing to run, or nowhere to show what it printed: print the
	// document with the output already saved in it. Include blocks are
	// still filled in, since reading a file runs nothing. -o saves what
	// would be printed, unstyled.
	if noRun || (*hideCode && *hideOutput && !*write) {
		if d.FrontMatterErr != nil {
			fmt.Fprintf(stderr, "mdsh: %s: warning: %s\n", displayName(file), d.FrontMatterErr)
		}
		results := run.Includes(d, run.Options{File: file, AllowOutside: *allowOutside})
		warnIncludes(stderr, file, d, results)
		if *outFile != "" {
			out, _ := report.Render(d, results, reportOpts)
			err = writeFile(*outFile, out, 0o644)
		}
		if err == nil && (*outFile == "" || reportFile != "") {
			err = show(results, reportOpts, "")
		}
		if err != nil {
			return err
		}
		for _, r := range results {
			if r.Failed() {
				return errFailed
			}
		}
		return nil
	}

	// Settings mdsh can't read could be anything, such as on_error:
	// stop or the shell: run nothing. --no-run still prints the file.
	if d.FrontMatterErr != nil {
		return fmt.Errorf("%s: %w; mdsh runs no block until it is fixed (--no-run prints the file without running)", displayName(file), d.FrontMatterErr)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	opts := run.Options{
		Plugins:      host,
		File:         file,
		Args:         blockArgs,
		StopOnError:  *stop,
		Only:         *only,
		Step:         *step,
		Source:       sources.String(),
		Environ:      reportOpts.Env,
		Mode:         mode,
		Audit:        log,
		AllowOutside: *allowOutside,
		// A stopped or timed-out block is interrupted and its shell
		// kept; one that won't stop has its shell killed after this,
		// as nobody may be there to ask.
		KillAfter: run.KillAfter,
		// --mcp is the person's yes: an assistant attaches without a
		// question, and reads while the run goes.
		Operator: mcpOn.operator(live.FrontCLI),
	}
	if file != "" {
		if abs, err := filepath.Abs(file); err == nil {
			opts.File = abs
		}
	}
	renderOpts := render.Options{HideCode: *hideCode, HideOutput: *hideOutput, History: *history, Env: reportOpts.Env, Terminal: true, Draw: printDraw}
	// When the run stops to ask, print the document as it goes, so each
	// question comes after the prose and code it is about, and each
	// block's output shows before the next question. With -w this is
	// printed as well as written, in place of the status lines.
	var live *streamer
	if reportFile == "" && asks(d, opts) {
		live = newStreamer(d, stdout, styled, renderOpts)
		opts.OnEvent = live.event
	}
	if *write {
		// Image links are written relative to the output file.
		if abs, err := filepath.Abs(target); err == nil {
			opts.LinkDir = filepath.Dir(abs)
		}
	}
	if *write && live == nil {
		opts.OnEvent = func(e run.Event) {
			if e.Kind == run.Done {
				status := "ok"
				if e.Result.Failed() {
					status = "failed"
				}
				name := e.Block.ID
				if l := d.Label(e.Block); l != name {
					name = "block " + l
				}
				if e.Block.IsInclude() {
					name = "include " + e.Block.Attrs["file"]
				}
				fmt.Fprintf(stderr, "%s: %s\n", name, status)
				// The output goes to the file, so show why it failed
				// here too.
				if e.Result.Failed() {
					io.WriteString(stderr, render.Output(e.Result, true))
				}
			}
		}
	}

	// The terminal, if there is one, asks the questions and runs blocks
	// marked tty.
	tty, ttyErr := openTTY()
	if ttyErr == nil {
		defer tty.Close()
		opts.TTY = tty
	}
	// A dependency marked skip, or whose run= is false, is asked
	// about whenever there is a terminal, --yes or not. With none, it
	// is skipped, with a warning.
	opts.DependOff = func(dep, b *doc.Block, why string) run.Answer {
		fmt.Fprintf(stderr, "mdsh: %s depends on %s, which %s; going on without running it\n", termsafe.Visible(d.Label(b)), termsafe.Visible(d.Label(dep)), run.OffReason(dep, why))
		return run.Skip
	}
	var p *prompter
	if tty != nil {
		p = newPrompter(tty, tty)
		p.d = d
		p.tty = tty
		// The streamed document already shows the code, unless it is
		// hidden.
		p.quiet = live != nil && !*hideCode
		if live != nil {
			p.shown = live.codeShown
		}
		opts.DependOff = p.dependOff
	}
	// mdsh ctl ask and confirm are asked on the terminal. --yes
	// answers a confirm that has no --default; with nobody to ask,
	// the default answers, or the call exits 4.
	opts.Ask = func(ctx context.Context, q run.Question) (string, run.Answered) {
		switch {
		case *yes && q.Kind == run.AskCtlConfirm && q.HasDefault:
			return q.Default, run.ByDefault
		case *yes && q.Kind == run.AskCtlConfirm:
			return ctl.Yes, run.ByYes
		case p == nil:
			return "", run.ByNone
		}
		return p.ask(ctx, q)
	}
	if *yes {
		opts.Confirm = func(*doc.Block) run.Answer { return run.Go }
		opts.Depend = func(_, _ *doc.Block) run.Answer { return run.Go }
		opts.ApproveSources = func([]string) run.Answer { return run.Go }
	} else if p == nil {
		opts.ApproveSources = trust.OpenDefault().Ask(opts.File, nil)
	} else {
		opts.ApproveSources = trust.OpenDefault().Ask(opts.File, p.sources)
		opts.Confirm = p.confirm
		opts.Depend = p.depend
	}
	if live != nil && opts.Confirm != nil {
		confirm, depend := opts.Confirm, opts.Depend
		opts.Confirm = func(b *doc.Block) run.Answer {
			live.upTo(b)
			return confirm(b)
		}
		opts.Depend = func(dep, b *doc.Block) run.Answer {
			live.upTo(b)
			return depend(dep, b)
		}
	}
	if live != nil && p != nil {
		dependOff := opts.DependOff
		opts.DependOff = func(dep, b *doc.Block, why string) run.Answer {
			live.upTo(b)
			return dependOff(dep, b, why)
		}
	}

	// mdsh ctl status shows on stderr, as does an ask or confirm that
	// nobody answered. They come from the control socket while their
	// block runs.
	next := opts.OnEvent
	var statusMu sync.Mutex
	opts.OnEvent = func(e run.Event) {
		switch e.Kind {
		case run.Status:
			statusMu.Lock()
			fmt.Fprintln(stderr, progressLine(d.Label(e.Block), e.Progress))
			statusMu.Unlock()
			return
		case run.Unanswered:
			statusMu.Lock()
			fmt.Fprintf(stderr, "mdsh: block %s: %s\n", termsafe.Visible(d.Label(e.Block)), termsafe.Visible(ctl.NoAnswerError(e.Question.Text)))
			statusMu.Unlock()
			return
		}
		if next != nil {
			next(e)
		}
	}

	// The terminal is told what the run is doing (OSC 7501), and shows
	// a progress bar (OSC 9;4) where it can, gone once mdsh exits.
	var st *termstatus.Tracker
	if tty != nil {
		st = termstatus.NewTracker(tty, "mdsh").WithProgress(termstatus.ProgressTerminal(os.Getenv))
	}
	finish := trackStatus(d, &opts, st)

	results, runErr := run.Run(ctx, d, opts)
	finish(results, runErr)
	st.Exit()
	warnIncludes(stderr, file, d, results)
	if results == nil {
		return runErr
	}
	if errors.Is(runErr, run.ErrNoConfirm) {
		runErr = fmt.Errorf("%w; no terminal to ask on (use --yes to run it)", runErr)
	}
	if errors.Is(runErr, run.ErrSourcesNotApproved) && tty == nil {
		runErr = fmt.Errorf("%w; no terminal to ask on (use --yes to read them)", runErr)
	}
	// Say why the run stopped early, before the rest of the document and
	// again after it, so it is seen whether or not that scrolls by.
	note := ""
	if n := stopNote(d, results); n != "" && runErr == nil {
		note = "mdsh: " + n
	}
	stopped = note != "" || runErr != nil
	if note != "" && (live != nil || (!*write && reportFile == "")) {
		fmt.Fprintln(stderr, note)
	}

	if *write {
		// Saving the file itself names its unnamed blocks; a copy
		// saved with -o leaves them, and their files, as they are.
		if *outFile == "" {
			if _, err := run.NameBlocks(d, results, opts); err != nil {
				return err
			}
		}
		out := render.Markdown(d, results, render.Options{WriteBack: true, Env: reportOpts.Env})
		mode := os.FileMode(0o644)
		if info, err := os.Stat(file); err == nil {
			mode = info.Mode().Perm()
		}
		if err := writeFile(target, out, mode); err != nil {
			return err
		}
		if *outFile == "" {
			// Earlier runs the save dropped take their files along.
			if err := run.TidyHistoryAssets(d.Src, out, opts); err != nil {
				fmt.Fprintln(stderr, "mdsh:", err)
			}
		}
		log.Event(audit.EventWrite, audit.Fields{audit.FieldWhat: "document", audit.FieldFile: target})
	}
	if live != nil {
		if err := live.finish(results); err != nil {
			return err
		}
	} else if !*write || reportFile != "" {
		if err := show(results, reportOpts, opts.LinkDir); err != nil {
			return err
		}
	}
	if note != "" {
		fmt.Fprintln(stderr, note)
	}
	if runErr != nil {
		return runErr
	}
	for _, r := range results {
		if r.Failed() {
			return errFailed
		}
	}
	return nil
}

// stopNote says why a run stopped before its last block, or returns ""
// if it didn't.
func stopNote(d *doc.Document, results []*run.Result) string {
	for i, r := range results {
		switch {
		case r.Declined:
			return fmt.Sprintf("stopped before block %s", d.Label(r.Block))
		case !r.Ran || !unreached(results[i+1:]):
		case r.TimedOut && !r.Exited:
			return fmt.Sprintf("block %s %v, so the run stopped there", d.Label(r.Block), r.Err)
		case r.Exited && r.Err != nil:
			return fmt.Sprintf("block %s %v, which ended its shell, so the run stopped there", d.Label(r.Block), r.Err)
		case r.Exited:
			return fmt.Sprintf("block %s ended its shell (exit status %d, from exit or set -e), so the run stopped there", d.Label(r.Block), r.Status)
		case r.Failed():
			return fmt.Sprintf("block %s failed (exit status %d) and the run stops on errors (on_error: stop or --stop-on-error)", d.Label(r.Block), r.ExitStatus())
		}
	}
	return ""
}

// unreached reports whether any of results is a block the run would
// have run but never got to.
func unreached(results []*run.Result) bool {
	for _, r := range results {
		if !r.Ran && !r.Skipped && run.Runnable(r.Block) && !r.Block.Attrs.Has("skip") {
			return true
		}
	}
	return false
}

// asks reports whether a run of d may stop to ask before a block.
func asks(d *doc.Document, opts run.Options) bool {
	if opts.Step || d.Options.Step {
		return true
	}
	for _, b := range d.Blocks {
		if b.Attrs.Has("confirm") || ctlAsks.MatchString(b.Body) {
			return true
		}
	}
	return false
}

// ctlAsks finds a block that may ask with mdsh ctl ask or confirm. A
// script it calls may ask too, unseen; then the question comes before
// the block's prose, which is only harder to read.
var ctlAsks = regexp.MustCompile(`\bctl\s+(ask|confirm)\b`)

// streamer prints the rendered document as a run reaches each block:
// the prose and code before the block starts, its output once it is
// done, and the rest at the end.
type streamer struct {
	d       *doc.Document
	print   func(md []byte) error
	opts    render.Options
	index   map[*doc.Block]int
	results []*run.Result
	printed int // pieces printed so far
	err     error
}

func newStreamer(d *doc.Document, w io.Writer, styled bool, opts render.Options) *streamer {
	s := &streamer{d: d, print: newPrinter(w, styled), opts: opts, index: map[*doc.Block]int{}, results: make([]*run.Result, len(d.Blocks))}
	for i, b := range d.Blocks {
		s.index[b] = i
	}
	return s
}

func (s *streamer) event(e run.Event) {
	switch e.Kind {
	case run.Started:
		s.upTo(e.Block)
	case run.Done:
		i := s.index[e.Block]
		s.results[i] = e.Result
		if s.printed > 3*i+2 && e.Block.Attrs.Has("background") && s.err == nil {
			// A background block ends after later blocks were printed,
			// so its output goes here, under its name.
			s.err = s.print([]byte(fmt.Sprintf("*Background block %s ended:*\n\n%s", e.Block.ID, render.Output(e.Result, e.Result.Failed()))))
			return
		}
		s.flush(3*i + 3)
	}
}

// codeShown reports whether b's code is in the printed document: not
// left out by show= or an off mdsh:if section.
func (s *streamer) codeShown(b *doc.Block) bool {
	i, ok := s.index[b]
	if !ok {
		return false
	}
	pieces := render.Pieces(s.d, s.results, s.opts)
	return len(bytes.TrimSpace(pieces[3*i+1])) > 0
}

// upTo prints everything before b's output.
func (s *streamer) upTo(b *doc.Block) { s.flush(3*s.index[b] + 2) }

// flush prints the pieces before piece n that aren't printed yet.
func (s *streamer) flush(n int) {
	if n <= s.printed || s.err != nil {
		return
	}
	pieces := render.Pieces(s.d, s.results, s.opts)
	md := bytes.Join(pieces[s.printed:n], nil)
	s.printed = n
	if len(md) > 0 {
		s.err = s.print(md)
	}
}

// finish prints the rest of the document with the run's final results.
func (s *streamer) finish(results []*run.Result) error {
	s.results = results
	s.flush(3*len(s.d.Blocks) + 1)
	return s.err
}

// interactiveOpts are -i's file, its arguments and the flags it takes.
type interactiveOpts struct {
	file   string
	args   []string
	source string
	expose []string

	stop, step, yes, autosave, historyReuse, allowOutside bool
	// interactiveShell and loginShell are how History's shell runs:
	// --interactive-shell and --login-shell.
	interactiveShell, loginShell bool
	// audit is the file --audit writes the audit log to, or "".
	audit string
	// plugins is --render-plugins: whether fences are drawn with
	// plugins.
	plugins bool
	// mcp is what --mcp lets an assistant do, or nil.
	mcp *run.OperatorOptions
}

// openAudit creates the audit log file --audit names. The log can hold
// variables' values, so only you can read it.
func openAudit(file string) (*os.File, error) {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("--audit: %w", err)
	}
	return f, nil
}

// interactiveCmd opens o.file in the TUI. With no file, or a folder, the
// TUI starts with a list of the markdown files under it to pick from.
// Output is saved when asked, or with autosave after every block that
// runs.
func interactiveCmd(o interactiveOpts, stdin io.Reader, stdout io.Writer) (retErr error) {
	file := o.file
	if file == "-" {
		return errors.New("-i needs a file, not stdin")
	}
	if f, ok := stdin.(*os.File); !ok || !term.IsTerminal(int(f.Fd())) || !isTerminal(stdout) {
		return errors.New("-i needs a terminal")
	}
	c := tui.Config{Dir: "."}
	if file != "" {
		info, err := os.Stat(file)
		if err != nil {
			return err
		}
		if info.IsDir() {
			c.Dir = file
		} else {
			c.File = file
		}
	}
	if conf, err := os.UserConfigDir(); err == nil {
		c.State = filepath.Join(conf, "mdsh", "tui.json")
	}
	style := "light"
	if lipgloss.HasDarkBackground() {
		style = "dark"
	}
	if os.Getenv("NO_COLOR") != "" {
		style = "notty"
	}
	protocol := termimg.Detect(os.Getenv)
	approvals := trust.OpenDefault()
	// The terminal is told what mdsh -i is doing (OSC 7501): one
	// record for the program, whichever tab is running. The progress
	// bar (OSC 9;4, where the terminal shows one) and the window title
	// follow it. Quitting clears it and puts the terminal's title back.
	status := termstatus.NewTracker(stdout, "mdsh").WithProgress(termstatus.ProgressTerminal(os.Getenv))
	defer status.Clear()
	// And, when the user looked away, asks it for a desktop
	// notification: OSC 99, 9 or 777 by what the terminal is, or a
	// bell.
	notify := termnotify.ForTerminal(stdout)
	c.Status = status
	// With --audit, one log for the whole session, every file opened
	// in it included: each file's session.start names it.
	var log *audit.Log
	if o.audit != "" {
		f, err := openAudit(o.audit)
		if err != nil {
			return err
		}
		log = audit.New(f)
		// With no file, or a folder, the TUI starts with a list to pick
		// from; session.start names the file picked.
		start := audit.Fields{audit.FieldFile: file, audit.FieldMode: run.ModeInteractive, audit.FieldArgs: o.args, audit.FieldVersion: versionString()}
		if c.File != "" {
			if src, err := os.ReadFile(c.File); err == nil {
				sum := sha256.Sum256(src)
				start[audit.FieldSHA256] = hex.EncodeToString(sum[:])
			}
		}
		log.Event(audit.EventRunStart, start)
		defer func() {
			end := audit.Fields{audit.FieldExit: 0, audit.FieldStopped: false}
			if retErr != nil {
				end[audit.FieldExit], end[audit.FieldError] = 2, retErr.Error()
			}
			log.Event(audit.EventRunEnd, end)
			if err := errors.Join(log.Err(), f.Close()); err != nil && retErr == nil {
				retErr = fmt.Errorf("--audit: %w", err)
			}
		}()
	}
	// Plugins run the blocks of the languages run plugins run, and,
	// unless --render-plugins=false, draw fences.
	host := plugin.Default(log)
	defer host.Close()
	var plugins *plugin.Host
	if o.plugins {
		plugins = host
	}
	c.Open = func(file string) (*doc.Document, tui.Options, error) {
		abs, err := filepath.Abs(file)
		if err != nil {
			return nil, tui.Options{}, err
		}
		src, err := os.ReadFile(abs)
		if err != nil {
			return nil, tui.Options{}, err
		}
		d, err := doc.ParseWith(src, nil, host.Runners())
		if err != nil {
			return nil, tui.Options{}, fmt.Errorf("%s: %w", file, err)
		}
		return d, tui.Options{
			Run: run.Options{
				File:         abs,
				LinkDir:      filepath.Dir(abs),
				Args:         o.args,
				Environ:      run.WithExpose(run.WithMode(os.Environ(), run.ModeInteractive), o.expose),
				Source:       o.source,
				StopOnError:  o.stop,
				AllowOutside: o.allowOutside,
				Step:         o.step,
				Mode:         run.ModeInteractive,
				// Used once History is open: see tui's newSession.
				InteractiveShell: o.interactiveShell,
				LoginShell:       o.loginShell,
				// The TUI asks before an assistant attaches.
				Operator: o.mcp,
			},
			Yes:          o.yes,
			Save:         func(file string, out []byte) error { return writeFile(file, out, 0o644) },
			AutoSave:     o.autosave,
			HistoryReuse: o.historyReuse,
			Style:        style,
			Images:       style != "notty",
			Protocol:     protocol,
			Trust:        approvals,
			Status:       status,
			Notify:       notify,
			Audit:        log,
			Plugins:      plugins,
			Runs:         host,
		}, nil
	}
	return tui.Run(c)
}

// prompter asks whether to run blocks. It remembers the [o] answer,
// which skips every later block that has output saved in the file.
type prompter struct {
	in        *bufio.Reader
	out       io.Writer
	skipSaved bool
	// quiet leaves the block's code out of the question, for when it
	// has just been printed.
	quiet bool
	// d, if set, names blocks in messages; see doc.Document.Label.
	d *doc.Document
	// shown, if set, reports whether a block's code was printed, for
	// quiet.
	shown func(*doc.Block) bool
	// tty, if set, is the terminal in, so a secret answer isn't shown
	// as it is typed.
	tty *os.File

	// mu keeps one question on the terminal at a time: a block's
	// mdsh ctl ask comes from the control socket while the run may be
	// asking about the next block.
	mu sync.Mutex
	// line, if not nil, is a read of in that a withdrawn question
	// left waiting; the next question gets its line.
	line chan readResult
}

type readResult struct {
	line string
	err  error
}

// readLine reads a line from in, or gives up when ctx ends. A read it
// gives up on goes on, and the next readLine gets its line.
func (p *prompter) readLine(ctx context.Context) (string, error) {
	if p.line == nil {
		ch := make(chan readResult, 1)
		go func() {
			line, err := p.in.ReadString('\n')
			ch <- readResult{line, err}
		}()
		p.line = ch
	}
	select {
	case r := <-p.line:
		p.line = nil
		return r.line, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// ask asks q, a question a block put with mdsh ctl ask or confirm, on
// the terminal. Pressing enter takes the default, if there is one. It
// gives up, with run.ByNone, when ctx ends because the block did.
func (p *prompter) ask(ctx context.Context, q run.Question) (string, run.Answered) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.out, "\n--- block %s asks ---\n", p.label(q.Block))
	text := termsafe.Visible(q.Text)
	for {
		switch {
		case q.Kind == run.AskCtlConfirm:
			yn := "y/n"
			if q.HasDefault && q.Default == ctl.Yes {
				yn = "Y/n"
			} else if q.HasDefault {
				yn = "y/N"
			}
			fmt.Fprintf(p.out, "%s [%s]: ", text, yn)
		case len(q.Choices) > 0:
			var cs []string
			for i, c := range q.Choices {
				c = fmt.Sprintf("%d) %s", i+1, termsafe.Visible(c))
				if q.HasDefault && q.Choices[i] == q.Default {
					c += " (default)"
				}
				cs = append(cs, c)
			}
			fmt.Fprintf(p.out, "%s  %s: ", text, strings.Join(cs, "  "))
		case q.HasDefault && !q.Secret:
			fmt.Fprintf(p.out, "%s [%s]: ", text, termsafe.Visible(q.Default))
		default:
			fmt.Fprintf(p.out, "%s: ", text)
		}
		restore := func() {}
		if q.Secret {
			restore = noEcho(p.tty)
		}
		line, err := p.readLine(ctx)
		restore()
		if q.Secret {
			fmt.Fprintln(p.out)
		}
		if ctx.Err() != nil {
			fmt.Fprintf(p.out, "\n--- block %s ended; its question is withdrawn ---\n", p.label(q.Block))
			return "", run.ByNone
		}
		line = strings.TrimRight(line, "\r\n")
		if err != nil && line == "" {
			return "", run.ByNone
		}
		if line == "" && q.HasDefault {
			return q.Default, run.ByUser
		}
		switch {
		case q.Kind == run.AskCtlConfirm:
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "y", "yes":
				return ctl.Yes, run.ByUser
			case "n", "no":
				return ctl.NoValue, run.ByUser
			}
		case len(q.Choices) > 0:
			if slices.Contains(q.Choices, line) {
				return line, run.ByUser
			}
			if n, err := strconv.Atoi(strings.TrimSpace(line)); err == nil && n >= 1 && n <= len(q.Choices) {
				return q.Choices[n-1], run.ByUser
			}
		default:
			return line, run.ByUser
		}
		if err != nil {
			return "", run.ByNone
		}
	}
}

// label names b in a message.
func (p *prompter) label(b *doc.Block) string {
	if p.d == nil {
		return termsafe.Visible(b.ID)
	}
	return termsafe.Visible(p.d.Label(b))
}

// printed reports whether b's code was printed above the question, so
// the question can leave it out. Code hidden by show=, an off mdsh:if
// section or --hide-code is shown in the question, as is code with
// control characters, which the printed document can't be trusted to
// show as it is.
func (p *prompter) printed(b *doc.Block) bool {
	if termsafe.HasControl(b.Body) {
		return false
	}
	return p.shown == nil || p.shown(b)
}

// warnControl says when b's code has control characters, which the
// question shows as ^[ and the like.
func (p *prompter) warnControl(b *doc.Block) {
	if termsafe.HasControl(b.Body) {
		fmt.Fprintf(p.out, "warning: block %s has control characters in its code, shown above as ^X or <U+XXXX>\n", p.label(b))
	}
}

// openTTY opens the terminal, which asks the questions. Tests replace
// it, so a run under test never waits on the terminal it was started
// from.
var openTTY = func() (*os.File, error) { return os.OpenFile("/dev/tty", os.O_RDWR, 0) }

// commonShells are the shells a question doesn't name: what a reader
// expects a sh or zsh block to run in.
var commonShells = []string{"", "sh", "bash", "zsh", "/bin/sh", "/bin/bash", "/bin/zsh", "/usr/bin/bash", "/usr/bin/zsh"}

// context prints what else decides what b does when it runs, besides
// its code: the shell the front matter names, when it isn't a common
// one, and the attributes that pick its env, the variables it gets,
// where its output is written and how it runs. A question that showed
// only the code would let `out=screenshot:../../.zshrc` or `shell:
// ./evil` pass as harmless (finding 10 of the v1.4.0 security review).
func (p *prompter) context(b *doc.Block) {
	if p.d != nil {
		if sh := run.Shell(p.d); !slices.Contains(commonShells, sh) {
			fmt.Fprintf(p.out, "runs in: %s (the front matter's shell)\n", termsafe.Visible(sh))
		}
	}
	var with []string
	for _, k := range []string{"env", "share", "out", "background", "tty"} {
		if !b.Attrs.Has(k) {
			continue
		}
		if v := b.Attrs[k]; v != "" {
			with = append(with, k+"="+termsafe.Visible(v))
		} else {
			with = append(with, k)
		}
	}
	if len(with) > 0 {
		fmt.Fprintf(p.out, "with: %s\n", strings.Join(with, " "))
	}
}

func newPrompter(in io.Reader, out io.Writer) *prompter {
	return &prompter{in: bufio.NewReader(in), out: out}
}

// sources asks whether to read the files env.source names, paths, into
// the shells. Pressing enter stops, so it is the safe choice. The answer
// is remembered for the file (see package trust), so say so.
func (p *prompter) sources(paths []string) run.Answer {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.out, "\n--- this document reads these files into its shell before any block runs ---\n")
	for _, path := range paths {
		fmt.Fprintf(p.out, "  %s\n", termsafe.Visible(path))
	}
	fmt.Fprintf(p.out, "---\nmdsh remembers the answer for this document, until the list changes.\n")
	for {
		fmt.Fprintf(p.out, "Read them in? [y]es / [n]o, run without them / [s]top: ")
		line, err := p.readLine(context.Background())
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return run.Go
		case "n", "no":
			return run.Skip
		case "s", "stop", "":
			return run.Stop
		}
		if err != nil {
			return run.Stop
		}
	}
}

// confirm shows block b and asks whether to run it, skip it or stop.
// Pressing enter stops, so it is the safe choice.
// depend asks whether to run dep, which b depends on, first.
func (p *prompter) depend(dep, b *doc.Block) run.Answer {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.out, "\n--- block %s depends on %s, which hasn't run ---\n", p.label(b), p.label(dep))
	if !p.quiet || dep.Span.Start > b.Span.Start || !p.printed(dep) {
		// A later block hasn't been printed yet.
		fmt.Fprintf(p.out, "%s---\n", termsafe.Visible(dep.Body))
	}
	p.warnControl(dep)
	p.context(dep)
	// Run answers dep's own confirm too, so its question is asked here.
	q := "Run " + p.label(dep) + " first?"
	if c := dep.Attrs["confirm"]; c != "" {
		q = fmt.Sprintf("%s asks: %s Run it first?", p.label(dep), termsafe.Visible(c))
	}
	for {
		fmt.Fprintf(p.out, "%s [r]un / s[k]ip / [s]top: ", q)
		line, err := p.readLine(context.Background())
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "r", "run", "y", "yes":
			return run.Go
		case "k", "skip":
			return run.Skip
		case "s", "stop", "n", "no", "":
			return run.Stop
		}
		if err != nil {
			return run.Stop
		}
	}
}

// dependOff asks about dep, a block b depends on that is switched off
// where it stands (see run.Options.DependOff). Skip goes on as if it
// had run.
func (p *prompter) dependOff(dep, b *doc.Block, why string) run.Answer {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.out, "\n--- block %s depends on %s, which %s ---\n", p.label(b), p.label(dep), run.OffReason(dep, why))
	if !p.quiet || dep.Span.Start > b.Span.Start || !p.printed(dep) {
		fmt.Fprintf(p.out, "%s---\n", termsafe.Visible(dep.Body))
	}
	p.warnControl(dep)
	for {
		fmt.Fprintf(p.out, "Run %s anyway? [r]un / s[k]ip, going on as if it ran / [s]top: ", p.label(dep))
		line, err := p.readLine(context.Background())
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "r", "run", "y", "yes":
			return run.Go
		case "k", "skip":
			return run.Skip
		case "s", "stop", "n", "no", "":
			return run.Stop
		}
		if err != nil {
			return run.Stop
		}
	}
}

func (p *prompter) confirm(b *doc.Block) run.Answer {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.skipSaved && b.HasOutput() {
		fmt.Fprintf(p.out, "--- block %s: skipped, keeping its saved output ---\n", p.label(b))
		return run.Skip
	}
	q := b.Attrs["confirm"]
	if q == "" {
		q = "Run this block?"
	}
	saved := ""
	if b.HasOutput() {
		saved = " (has saved output)"
	}
	if p.quiet && p.printed(b) {
		fmt.Fprintf(p.out, "\n--- block %s%s ---\n", p.label(b), saved)
	} else {
		fmt.Fprintf(p.out, "\n--- block %s%s ---\n%s---\n", p.label(b), saved, termsafe.Visible(b.Body))
	}
	p.warnControl(b)
	p.context(b)
	for {
		fmt.Fprintf(p.out, "%s [r]un / s[k]ip / [o]nly run blocks without saved output / [s]top: ", termsafe.Visible(q))
		line, err := p.readLine(context.Background())
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "r", "run", "y", "yes":
			return run.Go
		case "k", "skip":
			return run.Skip
		case "o", "only":
			p.skipSaved = true
			if b.HasOutput() {
				return run.Skip
			}
			return run.Go
		case "s", "stop", "n", "no", "":
			return run.Stop
		}
		if err != nil {
			return run.Stop
		}
	}
}

func print(w io.Writer, md []byte, styled bool) error { return newPrinter(w, styled)(md) }

// newPrinter returns a func that prints markdown to w, styled if asked.
// It sets the style up once, so it can print a document in pieces.
//
// When the markdown goes to a terminal (styled, or w is one), control
// characters in it other than color escapes are shown as text, ^[]52;...,
// first: prose and saved output come from the file, and a sequence in
// them would otherwise write the clipboard (OSC 52), set the title, make
// a link or move the cursor with no block run (see termsafe.Styled).
// Printed to a file or a pipe, the markdown is left as it is.
func newPrinter(w io.Writer, styled bool) func(md []byte) error {
	var r *glamour.TermRenderer
	if styled {
		r, _ = glamour.NewTermRenderer(glamour.WithAutoStyle(), glamour.WithWordWrap(termWidth(w)))
	}
	safe := styled || isTerminal(w)
	return func(md []byte) error {
		if safe {
			md = []byte(termsafe.Styled(string(md)))
		}
		if r != nil {
			if out, err := r.RenderBytes(md); err == nil {
				md = out
			}
		}
		_, err := w.Write(md)
		return err
	}
}

// writeFile atomically replaces path's contents. An existing file keeps
// its mode; a new one gets mode.
func writeFile(path string, data []byte, mode os.FileMode) error {
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mdsh-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func termWidth(w io.Writer) int {
	if f, ok := w.(*os.File); ok {
		if width, _, err := term.GetSize(int(f.Fd())); err == nil && width > 0 {
			return width
		}
	}
	return 80
}

func displayName(file string) string {
	if file == "" {
		return "stdin"
	}
	return file
}

// warnIncludes prints the warnings of d's include blocks, such as a
// match= that matched no line, which don't fail the run.
func warnIncludes(stderr io.Writer, file string, d *doc.Document, results []*run.Result) {
	for _, r := range results {
		if r != nil && r.Warning != "" {
			fmt.Fprintf(stderr, "mdsh: %s: warning: line %d: %s\n", displayName(file), bytes.Count(d.Src[:r.Block.Span.Start], []byte("\n"))+1, r.Warning)
		}
	}
}
