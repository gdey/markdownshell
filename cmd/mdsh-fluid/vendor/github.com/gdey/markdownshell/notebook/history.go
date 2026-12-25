package notebook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/history"
	"github.com/gdey/markdownshell/run"
)

// The History pane is a terminal at the bottom of the window, like a
// paper tape: a command typed there runs in the document's shell, on the
// terminal, and is added to the end of the document as a block with its
// output. A note, lines starting with #, is added as prose. A block
// typed there, from a line such as # ```bash to a line of ```, is added
// as it was typed, without running.

// ErrHistoryOff is returned by Enter while the History pane is off.
var ErrHistoryOff = errors.New("the History pane is off")

// SetHistory turns the History pane on or off. Commands typed there run
// on a terminal, so turning it on needs shells with terminals of their
// own. If the shells have none, and blocks have run in them, starting
// them again would lose what those blocks set: then it starts them
// again only if restart is set, the user having said to, and otherwise
// leaves the pane off and returns ErrRestartNeeded. It reports whether
// the shells started again. The output shown so far is kept.
func (n *Notebook) SetHistory(on, restart bool) (restarted bool, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.waitAsking()
	if n.busy() {
		return false, ErrBusy
	}
	if !on {
		n.history = false
		return false, nil
	}
	if !n.history {
		// It opens on the env it starts on, unless the live pane is
		// still on a shell from before.
		n.live.mu.Lock()
		if n.live.sh == nil {
			n.live.env = n.histEnv
		}
		n.live.mu.Unlock()
	}
	if n.sess.PTY() && (!n.opts.Run.InteractiveShell || n.sess.InteractiveShell()) {
		n.history = true
		// The shells have terminals; they only need the rc file, which
		// an interactive shell reads itself.
		if rc := rcScript(n.opts.Run.HistoryRC, n.shell()); rc != "" && !n.opts.Run.InteractiveShell {
			ctx, cancel := n.askCtx(rcWait)
			n.mu.Unlock()
			_, err := n.sess.Ask(ctx, rc)
			n.mu.Lock()
			n.running, n.cancel = false, nil
			cancel()
			return false, err
		}
		return false, nil
	}
	if n.ran() && !restart {
		return false, ErrRestartNeeded
	}
	n.waitReap()
	n.history = true
	sess, err := n.newSession(n.opts.Run)
	if err != nil {
		n.history = false
		return false, err
	}
	n.replaceSession(sess, whyHistory)
	return true, nil
}

// shellEnv is the environment the shells start with. With the History
// pane on, the shells' terminal is the pane, an xterm, so TERM says so:
// an app started from the desktop has none, and full-screen programs
// need it.
func (n *Notebook) shellEnv() []string {
	env := environ()
	if !n.history {
		return env
	}
	env = slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "TERM=") })
	return append(env, "TERM=xterm-256color")
}

// SetHistoryReuse sets whether a command typed in the History pane that
// was typed before, and so has a #history-N block, runs that block
// again, keeping its last output as an earlier run, rather than adding
// another block. It is off unless set.
func (n *Notebook) SetHistoryReuse(on bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.reuse = on
}

// SetHistoryStartEnv sets the env the History pane is on: name's shell,
// a sub-env off the top level such as "history", so what is typed there
// doesn't change the shell blocks run in, or "" for the top level. It
// takes effect the next time the pane is turned on. A command typed
// there is added with env=name, so it runs there again. The live pane
// can still move to another env.
func (n *Notebook) SetHistoryStartEnv(name string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.histEnv = strings.Trim(strings.TrimSpace(name), "/")
}

// paneEnv is the env the History pane is on, with n.mu held: the live
// pane's, which can move, or the one it starts on.
func (n *Notebook) paneEnv() string {
	if n.opts.Run.InteractiveShell {
		n.live.mu.Lock()
		defer n.live.mu.Unlock()
		return n.live.env
	}
	return n.histEnv
}

// SetHistoryRC sets the file the shells read while the History pane is
// on, from the next time it is turned on.
func (n *Notebook) SetHistoryRC(path string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.opts.Run.HistoryRC = path
}

// SetInteractiveShell sets whether the top-level shell runs
// interactively while the History pane is on, and as a login shell,
// from the next time the pane is turned on.
func (n *Notebook) SetInteractiveShell(on, login bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.opts.Run.InteractiveShell, n.opts.Run.LoginShell = on, login
}

// source is what the shells read as they start: ro.Source, and the rc
// file while the History pane is on.
func (n *Notebook) source(ro RunOptions) string {
	rc := rcScript(ro.HistoryRC, n.shellFor(ro))
	if !n.history || rc == "" || ro.InteractiveShell {
		// An interactive shell reads the user's rc files itself.
		return ro.Source
	}
	return ro.Source + "\n" + rc
}

// askWait is how long the shell has to answer what the History pane
// asks it, its prompt or completions, and rcWait to read the rc file,
// before it is interrupted, and killed should that not stop it (see
// run.Session.Ask). Stop interrupts it sooner.
const (
	askWait = 10 * time.Second
	rcWait  = 30 * time.Second
)

// askCtx marks, with n.mu held, that the notebook asks its shell
// something, as running, and returns the context to ask with, which
// ends after wait or on Stop. The caller clears running and cancel.
func (n *Notebook) askCtx(wait time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	n.running, n.cancel = true, cancel
	return ctx, cancel
}

// rcScript reads the file at path, if there is one, in the shell, as an
// interactive shell reads its rc file. A leading ~/ is the home folder.
// What it prints is dropped, along with any errors, since an rc file
// often does things only an interactive shell can. It is empty when
// there is no file, or the file is for another shell than sh: a .zshrc
// read by /bin/sh defines functions, such as zoxide's cd, in zsh's
// syntax, which fail when they are called.
func rcScript(path, sh string) string {
	if path == "" {
		return ""
	}
	if want := rcShell(path); want != "" && want != filepath.Base(sh) {
		return ""
	}
	p := quote(path)
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		p = `"$HOME"/` + quote(rest)
	}
	return "if [ -r " + p + " ]; then . " + p + " </dev/null >/dev/null 2>&1; fi\n"
}

// rcShell is the shell an rc file is for, from its name: zsh for
// .zshrc, .zshenv, .zprofile and .zlogin, bash for .bashrc and
// .bash_profile. Empty is any shell.
func rcShell(path string) string {
	name := strings.TrimPrefix(filepath.Base(path), ".")
	switch {
	case strings.HasPrefix(name, "zsh"), name == "zprofile", name == "zlogin":
		return "zsh"
	case strings.HasPrefix(name, "bash"):
		return "bash"
	}
	return ""
}

// Prompt is the shell's prompts, PS1 and PS2, expanded as the shell
// would show them, with their colors as ANSI escapes. Empty means the
// shell has none.
type Prompt struct {
	PS1 string `json:"ps1"`
	PS2 string `json:"ps2"`
	// Dir is the shell's working directory, with the home folder as ~,
	// shown on the pane's separator.
	Dir string `json:"dir"`
}

// promptMark divides PS1 from PS2 in what promptScript prints, and
// dirMark PS2 from the working directory, as history.ParsePrompt reads
// them.
const (
	promptMark = "\n--mdsh-ps2--\n"
	dirMark    = "\n--mdsh-dir--\n"
)

// promptScript prints PS1 and PS2, expanded. zsh runs its precmd hooks
// first, as many prompt themes need, and expands % escapes, and $(…)
// too with promptsubst; bash expands its \ escapes; other shells, as
// dash does, expand the variables in them. COLUMNS and LINES are the
// pane's, so a prompt drawn to fit the width fits the pane.
func promptScript(zsh bool, cols, rows int) string {
	size := fmt.Sprintf("export COLUMNS=%d LINES=%d\n", cols, rows)
	if zsh {
		return `(` + size + `for f in precmd $precmd_functions; do (( $+functions[$f] )) && $f >/dev/null 2>&1 </dev/null; done
p1=$PS1 p2=$PS2
if [[ -o promptsubst ]]; then p1=${(e)p1} p2=${(e)p2}; fi 2>/dev/null
print -rn -- "${(%)p1}"$'` + strings.ReplaceAll(promptMark, "\n", `\n`) + `'"${(%)p2}"$'` + strings.ReplaceAll(dirMark, "\n", `\n`) + `'"$PWD")`
	}
	// ${PS1@P} needs bash 4.4; macOS's sh is bash 3.2, where it is an
	// error that ends the subshell, so older shells expand only the
	// variables, each in a subshell of its own in case that fails too.
	return `(` + size + `p1=${PS1-} p2=${PS2-}
case ${BASH_VERSION-} in
''|[123].*|4.[0-3]*)
	x=$(eval "printf '%s' \"$p1\"" 2>/dev/null) && p1=$x
	x=$(eval "printf '%s' \"$p2\"" 2>/dev/null) && p2=$x ;;
*) eval 'p1=${PS1@P} p2=${PS2@P}' ;;
esac
printf '%s\n%s\n%s\n%s\n%s' "$p1" '--mdsh-ps2--' "$p2" '--mdsh-dir--' "${PWD:-$(pwd)}")`
}

// Prompt asks the shell blocks run in for its prompts, so the History
// pane can show them, at the terminal's size. It returns ErrBusy while a
// block runs.
func (n *Notebook) Prompt() (Prompt, error) {
	return n.PromptAt(n.term.size())
}

// PromptAt is Prompt at cols by rows, the History pane's size, which can
// differ from the terminal's: a block's card sizes that too.
func (n *Notebook) PromptAt(cols, rows int) (Prompt, error) {
	if cols <= 0 || rows <= 0 {
		cols, rows = n.term.size()
	}
	n.mu.Lock()
	if n.running {
		n.mu.Unlock()
		return Prompt{}, ErrBusy
	}
	n.waitReap()
	ctx, cancel := n.askCtx(askWait)
	n.asking = true
	sess, zsh, at := n.sess, n.lang() == "zsh", n.paneEnv()
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		n.running, n.asking, n.cancel = false, false, nil
		n.idle.Broadcast()
		n.mu.Unlock()
		cancel()
	}()
	// An interactive shell draws its own prompt, and running its prompt
	// hooks from a script would confuse the marks they print; the pane
	// shows a plain one in the directory the shell reported.
	if st, ok, err := sess.StateIn(ctx, at); err != nil {
		return Prompt{}, err
	} else if ok {
		ps1 := "$ "
		if zsh {
			ps1 = "% "
		}
		return Prompt{PS1: ps1, PS2: "> ", Dir: history.Tilde(st.PWD)}, nil
	}
	out, err := sess.AskIn(ctx, at, promptScript(zsh, cols, rows), cols, rows)
	if err != nil {
		return Prompt{}, err
	}
	p := history.ParsePrompt(out)
	return Prompt{PS1: p.PS1, PS2: p.PS2, Dir: p.Dir}, nil
}

// History reports whether the History pane is on.
func (n *Notebook) History() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.history
}

// Enter takes what was typed in the History pane. A note, where every
// line starts with #, is added to the end of the document as prose with
// the # taken off, joining the paragraph of the note before it if
// nothing came between. Anything else is a command: it is added as a
// block, #history-N, and run on the terminal pane, waiting for it to
// finish; one ending in a lone & is added as a background block instead,
// without the &, and left running. A command that took over the screen, as vim does, is marked
// tty, so its output is a recording. A command that fails is kept, with
// its exit status. A block, from a line such as # ```bash to a line of
// ```, is added to the end of the document as it was typed, without
// running.
func (n *Notebook) Enter(input string) error { return n.enter(input, true, false) }

// EnterUnrecorded is Enter with recording off: a command runs on the
// terminal pane, in the shell blocks run in, but isn't added to the
// document, so nothing it does there is kept but what it changed in the
// shell. A command ending in a lone & runs in the shell's background,
// as a shell would run it. A note or a block is still added, since it
// is typed to be.
func (n *Notebook) EnterUnrecorded(input string) error { return n.enter(input, false, false) }

// EnterHere is Enter for a command that should always run where it was
// typed: its block gets wd= of the shell's directory now, so running it
// again later, from wherever the shell has gone, runs it there and then
// goes back. A command typed again this way reuses only a block with the
// same wd=. A note or a block is added as Enter adds it.
func (n *Notebook) EnterHere(input string) error { return n.enter(input, true, true) }

func (n *Notebook) enter(input string, record, here bool) error {
	input = strings.TrimRight(input, "\n")
	if strings.TrimSpace(input) == "" {
		return nil
	}
	if text, ok := note(input); ok {
		return n.addNote(text)
	}
	if info, body, ok := history.Block(input); ok {
		return n.addBlock(info, body)
	}
	n.mu.Lock()
	on := n.history
	n.mu.Unlock()
	if !on {
		return ErrHistoryOff
	}
	if !record {
		return n.runUnrecorded(input)
	}
	body, bg := backgrounded(input)
	dir := ""
	if here {
		var err error
		if dir, err = n.shellDir(); err != nil {
			return fmt.Errorf("can't tell which directory the shell is in: %w", err)
		}
	}
	return n.start(func(ctx context.Context) error {
		n.mu.Lock()
		wd := ""
		if dir != "" {
			wd = history.WorkDir(dir, filepath.Dir(n.file))
		}
		var b *doc.Block
		var err error
		if n.reuse {
			// The command typed before runs again, keeping its last run.
			if b = history.ReuseAt(n.d, n.lang(), body, bg, n.histEnv, wd); b != nil {
				err = history.KeepRuns(n.d, b)
				n.dirty = true
			}
		}
		if b == nil {
			info := history.InfoIn(n.lang(), n.nextHistoryID(), bg, n.histEnv)
			if wd != "" {
				info = doc.SetAttr(info, "wd", wd)
			}
			b, err = n.d.AppendBlock(info, body)
		}
		if err == nil {
			err = n.sync()
		}
		if err != nil {
			n.mu.Unlock()
			return fmt.Errorf("can't add the command to the document: %w", err)
		}
		n.noteEnd = -1
		i := n.index[b]
		if bg {
			// It runs as any background block does, apart from the
			// terminal, and its output goes to the block when it ends.
			n.mu.Unlock()
			_, err := n.sess.RunBlock(ctx, i)
			return err
		}
		n.term.mu.Lock()
		n.term.history = true
		n.term.mu.Unlock()
		n.mu.Unlock()
		defer func() {
			n.term.mu.Lock()
			n.term.history = false
			n.term.mu.Unlock()
		}()

		_, full, err := n.sess.RunTyped(ctx, i)
		if !full {
			return err
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		if b.Attrs.Has("tty") {
			return err
		}
		text := b.Fence + strings.TrimSuffix(b.Info, "}") + " tty}\n" + b.Body + b.Fence + "\n"
		if serr := n.d.SetBlock(b, text); serr != nil {
			return errors.Join(err, serr)
		}
		return errors.Join(err, n.sync())
	})
}

// shellDir is the directory of the shell History runs in, as its
// prompt reports it.
func (n *Notebook) shellDir() (string, error) {
	p, err := n.Prompt()
	if err != nil {
		return "", err
	}
	if p.Dir == "" {
		return "", errors.New("it didn't say")
	}
	return history.Untilde(p.Dir), nil
}

// runUnrecorded runs input on the terminal pane, as Enter runs a
// command, without adding it to the document.
func (n *Notebook) runUnrecorded(input string) error {
	return n.start(func(ctx context.Context) error {
		n.mu.Lock()
		lang, at := n.lang(), n.histEnv
		n.noteEnd = -1
		n.term.mu.Lock()
		n.term.history = true
		n.term.mu.Unlock()
		n.mu.Unlock()
		defer func() {
			n.term.mu.Lock()
			n.term.history = false
			n.term.mu.Unlock()
		}()
		r, _, err := n.sess.RunUnrecordedIn(ctx, at, lang, input)
		if err == nil && r != nil {
			err = r.Err
		}
		return err
	})
}

// backgrounded reports whether input ends in a lone &, as a command
// run in the background does, and returns it without the &.
func backgrounded(input string) (string, bool) {
	s := strings.TrimRight(input, " \t\n")
	if !strings.HasSuffix(s, "&") || strings.HasSuffix(s, "&&") || escaped(s, len(s)-1) {
		return input, false
	}
	// >& and <& redirect; |& pipes stderr too.
	if prev := strings.TrimSuffix(s, "&"); strings.HasSuffix(prev, ">") || strings.HasSuffix(prev, "<") || strings.HasSuffix(prev, "|") {
		return input, false
	}
	return strings.TrimRight(strings.TrimSuffix(s, "&"), " \t"), true
}

// note returns the text of input if it is a note: every line starts
// with #, which is taken off along with a space after it.
func note(input string) (string, bool) {
	lines := strings.Split(input, "\n")
	for i, l := range lines {
		l = strings.TrimLeft(l, " \t")
		if !strings.HasPrefix(l, "#") {
			return "", false
		}
		l = strings.TrimPrefix(l[1:], " ")
		lines[i] = l
	}
	return strings.Join(lines, "\n"), true
}

func (n *Notebook) addNote(text string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.busy() {
		return ErrBusy
	}
	if strings.TrimSpace(text) == "" {
		return nil
	}
	src := n.d.Src
	var out []byte
	if n.noteEnd == len(src) {
		// The note before this one ends the document: carry on its
		// paragraph.
		out = append(append([]byte(nil), src...), text+"\n"...)
	} else {
		out = append(bytes.TrimRight(src, "\n"), "\n\n"+text+"\n"...)
		if len(bytes.TrimSpace(src)) == 0 {
			out = []byte(text + "\n")
		}
	}
	// The note must be prose: the blocks stay as they are.
	type same struct {
		info, body string
		span       doc.Span
	}
	var before []same
	for _, b := range n.d.Blocks {
		before = append(before, same{b.Info, b.Body, b.Span})
	}
	old := n.d.Src
	if err := n.d.SetSource(out); err != nil {
		return err
	}
	changed := len(n.d.Blocks) != len(before)
	for i, b := range n.d.Blocks {
		changed = changed || same{b.Info, b.Body, b.Span} != before[i]
	}
	if changed {
		if err := n.d.SetSource(old); err != nil {
			return err
		}
		return errors.New("the note would change the document's blocks; is a fence left open?")
	}
	if err := n.sync(); err != nil {
		return err
	}
	n.noteEnd = len(n.d.Src)
	n.dirty = true
	return nil
}

// addBlock adds a block typed in the History pane to the end of the
// document, without running it.
func (n *Notebook) addBlock(info, body string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.busy() {
		return ErrBusy
	}
	if _, err := history.AddBlock(n.d, info, body); err != nil {
		return err
	}
	if err := n.sync(); err != nil {
		return err
	}
	n.noteEnd = -1
	n.dirty = true
	return nil
}

// nextHistoryID is the id for the next command, with n.mu held.
func (n *Notebook) nextHistoryID() string { return history.NextID(n.d) }

// shell is the shell blocks run in, with n.mu held.
func (n *Notebook) shell() string { return n.shellFor(n.opts.Run) }

// shellFor is the shell blocks run in with ro.
func (n *Notebook) shellFor(ro RunOptions) string {
	if ro.Shell != "" {
		return ro.Shell
	}
	if sh := run.Shell(n.d); sh != "" {
		return sh
	}
	return "/bin/sh"
}

// lang is the language commands are added as: zsh if the blocks run in
// zsh, else sh.
func (n *Notebook) lang() string {
	if filepath.Base(n.shell()) == "zsh" {
		return "zsh"
	}
	return "sh"
}

// incomplete matches what sh, bash and zsh say about input that ends
// partway through a command.
var incomplete = regexp.MustCompile("end of file|EOF|[Uu]nterminated|unmatched|near `\\\\n'")

// Complete reports whether input is a whole command, a note or a
// block, so pressing enter in the History pane runs or adds it rather
// than starting another line. Input ending in \, |, && or ||, inside a
// quote, an if, a loop or a here-document, or inside a block it opens,
// isn't.
func (n *Notebook) Complete(input string) bool {
	input = strings.TrimRight(input, "\n")
	if _, ok := history.InBlock(input); ok {
		return false
	}
	if _, _, ok := history.Block(input); ok {
		return true
	}
	if _, ok := note(input); ok || strings.TrimSpace(input) == "" {
		return true
	}
	end := strings.TrimRight(input, " \t")
	trailing := len(end) - len(strings.TrimRight(end, `\`))
	if trailing%2 == 1 {
		return false
	}
	for _, op := range []string{"|", "&&", "||"} {
		if strings.HasSuffix(end, op) && !strings.HasSuffix(end, `\`+op) {
			return false
		}
	}
	if openHeredoc(input) {
		return false
	}
	n.mu.Lock()
	sh := n.shell()
	n.mu.Unlock()
	cmd := exec.Command(sh, "-n")
	cmd.Stdin = strings.NewReader(input + "\n")
	out, err := cmd.CombinedOutput()
	if err == nil {
		return true
	}
	var ee *exec.ExitError
	return !errors.As(err, &ee) || !incomplete.Match(out)
}

var heredoc = regexp.MustCompile(`<<-?\s*['"]?([A-Za-z_][A-Za-z0-9_]*)['"]?`)

// openHeredoc reports whether input starts a here-document it doesn't
// end.
func openHeredoc(input string) bool {
	lines := strings.Split(input, "\n")
	for i := 0; i < len(lines); i++ {
		for _, m := range heredoc.FindAllStringSubmatch(lines[i], -1) {
			word, found := m[1], false
			for i+1 < len(lines) {
				i++
				if strings.TrimLeft(lines[i], "\t") == word {
					found = true
					break
				}
			}
			if !found {
				return true
			}
		}
	}
	return false
}
