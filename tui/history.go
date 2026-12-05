package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/history"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/termsafe"
)

// The History pane, as in mdsh-gui, is a terminal along the bottom of the
// screen, like a paper tape: a command typed there runs in the file's
// shell, on a terminal, and is added to the end of the file as a block,
// #history-N, with its output. A full-screen command, such as vi, is kept
// as a tty block with its recording. A line starting with # is added as
// prose. A line such as # ```bash starts a block, which takes the lines
// typed after it, without running them, until a line of ``` ends it and
// adds it to the end of the file.

// hist is the History pane's state.
type hist struct {
	open bool
	// full is set while the pane fills the screen, over the file, as Z
	// has it.
	full bool
	// focus is set while keys go to the pane.
	focus bool
	input textinput.Model
	// lines are the lines typed so far of a command that goes on.
	lines []string
	// log is what the pane has shown, oldest first.
	log    []string
	prompt history.Prompt
	// recall are the commands that up and down bring back, and recallAt
	// the one shown, len(recall) for none.
	recall   []string
	recallAt int
	// running is set while a command typed in the pane runs on the
	// terminal, which the pane then shows.
	running bool
	// noteEnd is where the last note added ended the file, so the next
	// note carries on its paragraph; -1 for none.
	noteEnd int
	// killed is what the last of ctrl+w, ctrl+u, ctrl+k and alt+d took,
	// for ctrl+y; killing is set when the last key killed, so the next
	// kill adds to it, as in readline.
	killed  string
	killing bool
	// sel, when set, is the lines selected in log, to copy.
	sel *histSel
	// unrecorded is set while recording is off, as ctrl+o sets it: a
	// command typed runs, but isn't added to the file. Closing the pane
	// clears it.
	unrecorded bool
}

// maxLog is the most lines the pane keeps.
const maxLog = 1000

// histDone is how a command typed in the pane ended.
type histDone struct {
	block      *doc.Block
	result     *run.Result
	fullScreen bool
}

// histHeight is the height of the History pane, its rule included, or 0
// while it is closed.
func (m *Model) histHeight() int {
	if !m.hist.open {
		return 0
	}
	if m.hist.full {
		return max(m.height-footerLines-m.bannerLines(), 2)
	}
	return min(max(m.height/3, minPaneRows+3), max(m.height-footerLines-3, 2))
}

// histRows is how many rows of the pane show the terminal.
func (m *Model) histRows() int { return max(m.histHeight()-1, 1) }

// shellPath is the shell blocks run in.
func (m *Model) shellPath() string { return history.Shell(m.d, m.opts.Run.Shell) }

func (m *Model) zsh() bool { return history.Lang(m.shellPath()) == "zsh" }

// historyEnv is the environment the shells start with while the pane is
// open. Their terminal is the pane, which draws as an xterm does.
func historyEnv(environ []string) []string {
	if environ == nil {
		environ = os.Environ()
	}
	environ = slices.DeleteFunc(slices.Clone(environ), func(kv string) bool { return strings.HasPrefix(kv, "TERM=") })
	return append(environ, "TERM=xterm-256color")
}

// openHistory opens the History pane, with the keys going to it.
// Commands typed there run on a terminal, so the shells start again,
// with terminals of their own, unless they have them already.
func (m *Model) openHistory() tea.Cmd {
	if m.hist.open {
		m.hist.focus = true
		if m.isLive() {
			return nil
		}
		return m.hist.input.Focus()
	}
	if m.running {
		m.status = "a block is running; ctrl+c stops it"
		return nil
	}
	// Opening History starts the shell, to ask for its prompt.
	if m.askSources(m.openHistory) {
		return nil
	}
	m.hist.open = true
	if !m.sess.PTY() || (m.opts.Run.InteractiveShell && !m.sess.InteractiveShell()) {
		sess, err := m.newSession(m.opts.Run)
		if err != nil {
			m.hist.open = false
			m.status = "can't open History: " + err.Error()
			return nil
		}
		m.sess.Close()
		m.sess = sess
		m.logSession(whyHistory)
		for i, r := range m.results {
			if r.Ran && run.UsesShell(m.d.Blocks[i]) {
				m.histLog(helpStyle.Render("(The shells started again, on a terminal, so variables that blocks set are gone.)"))
				break
			}
		}
	}
	m.hist.focus = true
	m.hist.noteEnd = -1
	m.hist.recall = nil
	for _, b := range m.d.Blocks {
		if strings.HasPrefix(b.ID, "history-") {
			m.hist.recall = append(m.hist.recall, strings.TrimSuffix(b.Body, "\n"))
		}
	}
	m.hist.recallAt = len(m.hist.recall)
	if m.isLive() {
		if m.ready {
			m.resize(m.width, m.height)
		}
		if err := m.attachLive(); err != nil {
			m.histLog(stderrStyle.Render("can't start the shell: " + err.Error()))
		}
		return nil
	}
	m.askPrompt()
	if m.ready {
		m.resize(m.width, m.height)
	}
	return m.hist.input.Focus()
}

// fillHistory has the pane fill the screen, over the file, opening it
// first if need be, or gives the file its place back.
func (m *Model) fillHistory() tea.Cmd {
	if m.hist.open && m.hist.full {
		m.hist.full = false
		m.resize(m.width, m.height)
		return nil
	}
	cmd := m.openHistory()
	if !m.hist.open {
		return cmd
	}
	m.hist.full = true
	m.resize(m.width, m.height)
	return cmd
}

// closeHistory closes the pane. The shells keep their terminals.
func (m *Model) closeHistory() {
	m.hist.sel = nil
	m.hist.open, m.hist.focus, m.hist.full = false, false, false
	// Closing it records again.
	m.hist.unrecorded = false
	m.hist.lines = nil
	m.hist.input.Reset()
	m.hist.input.Blur()
	if m.ready {
		m.resize(m.width, m.height)
	}
}

// askPrompt asks the shell for its prompts.
func (m *Model) askPrompt() {
	m.hist.prompt = history.Prompt{}
	if m.running {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if p, err := history.AskPrompt(ctx, m.sess, m.zsh()); err == nil {
		m.hist.prompt = p
	}
	m.setPrompt()
}

// ps1 and ps2 are the shell's prompts, or $ and > for a shell with none.
// A block can export PS1, so only its color escapes reach the terminal;
// the rest, such as shell-integration marks, are dropped.
func (m *Model) ps1() string {
	if m.hist.prompt.PS1 == "" {
		return "$ "
	}
	return termsafe.SGROnly(m.hist.prompt.PS1)
}

func (m *Model) ps2() string {
	if m.hist.prompt.PS2 == "" {
		return "> "
	}
	return termsafe.SGROnly(m.hist.prompt.PS2)
}

// blockPromptStyle marks the lines of a block being typed, which are
// kept rather than run.
var blockPromptStyle = lipgloss.NewStyle().Bold(true).Foreground(accent)

// more is the prompt on a line after the first of what is typed, lines:
// PS2, or, inside a block they open, the block's prompt.
func (m *Model) more(lines []string) string {
	if info, ok := history.InBlock(strings.Join(lines, "\n")); ok {
		return blockPromptStyle.Render(history.BlockPrompt(info))
	}
	return m.ps2()
}

// inBlock reports whether the lines typed so far open a block.
func (m *Model) inBlock() bool {
	_, ok := history.InBlock(strings.Join(m.hist.lines, "\n"))
	return len(m.hist.lines) > 0 && ok
}

// setPrompt puts the prompt before what is typed: PS1, or PS2 on a line
// that carries on a command, or the block's prompt on a line of a block.
// Only the last line of a prompt of several lines goes there; the
// others show above it.
func (m *Model) setPrompt() {
	p := m.ps1()
	if len(m.hist.lines) > 0 {
		p = m.more(m.hist.lines)
	}
	m.hist.input.Prompt = lastLine(p)
}

func lastLine(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// histLog adds lines to what the pane shows.
func (m *Model) histLog(lines ...string) {
	for _, l := range lines {
		m.hist.log = append(m.hist.log, strings.Split(strings.ReplaceAll(l, "\t", "    "), "\n")...)
	}
	if n := len(m.hist.log) - maxLog; n > 0 {
		m.hist.log = slices.Delete(m.hist.log, 0, n)
		if s := m.hist.sel; s != nil {
			s.anchor, s.cur = max(s.anchor-n, 0), max(s.cur-n, 0)
		}
	}
}

// histKey handles a key while the pane has the keys.
func (m *Model) histKey(k tea.KeyMsg) tea.Cmd {
	h := &m.hist
	appending := h.killing
	h.killing = false
	switch k.String() {
	case "esc":
		h.focus = false
		h.input.Blur()
		// Filling the screen, it gives the file its place back too.
		if h.full {
			h.full = false
			m.resize(m.width, m.height)
		}
		return nil
	case "ctrl+d":
		// With nothing typed it closes the pane, as it ends a shell;
		// otherwise it deletes the character under the cursor.
		if h.input.Value() == "" && len(h.lines) == 0 {
			m.closeHistory()
			return nil
		}
	case "ctrl+y":
		if h.killed != "" {
			v, at := []rune(h.input.Value()), h.input.Position()
			h.input.SetValue(string(v[:at]) + h.killed + string(v[at:]))
			h.input.SetCursor(at + len([]rune(h.killed)))
		}
		return nil
	case "ctrl+o":
		// Recording on or off, as the pane's rule shows.
		h.unrecorded = !h.unrecorded
		return nil
	case "ctrl+l":
		// It clears the pane, as it clears a terminal.
		h.log = nil
		return nil
	case "ctrl+c":
		if h.input.Value() != "" || len(h.lines) > 0 {
			m.echo(h.input.Value() + "^C")
			h.lines = nil
			h.input.Reset()
			m.setPrompt()
		}
		return nil
	case "up", "down", "ctrl+p", "ctrl+n":
		by := -1
		if k.String() == "down" || k.String() == "ctrl+n" {
			by = 1
		}
		if at := h.recallAt + by; at >= 0 && at <= len(h.recall) {
			h.recallAt = at
			v := ""
			if at < len(h.recall) {
				v = h.recall[at]
			}
			// A command of several lines comes back with its last line
			// to edit.
			lines := strings.Split(v, "\n")
			h.lines = lines[:len(lines)-1]
			m.setPrompt()
			h.input.SetValue(lines[len(lines)-1])
			h.input.CursorEnd()
		}
		return nil
	case "tab":
		m.complete()
		return nil
	case "shift+up":
		if why := m.selectHistory(); why != "" {
			m.status = why
		}
		return nil
	case "enter":
		m.entered(false)
		return nil
	case "alt+enter":
		// It keeps the command with the shell's directory, as wd=, so
		// running it again runs it there, as alt+enter does in mdsh-gui.
		m.entered(true)
		return nil
	}
	before, at := []rune(h.input.Value()), h.input.Position()
	var cmd tea.Cmd
	h.input, cmd = h.input.Update(k)
	switch k.String() {
	case "ctrl+w", "alt+backspace", "ctrl+u", "ctrl+k", "alt+d", "alt+delete":
		h.kill(before, at, appending)
	}
	return cmd
}

// kill keeps what the key just took out of the input, which held before
// with the cursor at at, for ctrl+y. A kill after a kill adds to what
// it took: at the end for a kill forward, at the start for one back.
func (h *hist) kill(before []rune, at int, appending bool) {
	gone := len(before) - len([]rune(h.input.Value()))
	if gone <= 0 {
		h.killing = appending
		return
	}
	var text string
	backward := h.input.Position() < at
	if backward {
		text = string(before[at-gone : at])
	} else {
		text = string(before[at : at+gone])
	}
	switch {
	case !appending:
		h.killed = text
	case backward:
		h.killed = text + h.killed
	default:
		h.killed += text
	}
	h.killing = true
}

// echo adds what is typed, the lines before line and line, to the log,
// after their prompts.
func (m *Model) echo(line string) {
	p := m.ps1()
	lines := append(slices.Clone(m.hist.lines), line)
	for i, l := range lines {
		m.histLog(p + l)
		p = m.more(lines[:i+1])
	}
}

// entered takes enter: a whole command runs, and one that goes on gets
// another line. here, as alt+enter sets, keeps a command with the
// directory the shell is in.
func (m *Model) entered(here bool) {
	h := &m.hist
	line := h.input.Value()
	text := strings.Join(append(slices.Clone(h.lines), line), "\n")
	if !history.Whole(m.shellPath(), text) {
		h.lines = append(h.lines, line)
		h.input.Reset()
		m.setPrompt()
		return
	}
	if m.running {
		m.status = "a block is running; ctrl+c stops it"
		return
	}
	m.echo(line)
	h.lines = nil
	h.input.Reset()
	m.setPrompt()
	if strings.TrimSpace(text) == "" {
		return
	}
	if note, ok := history.Note(text); ok {
		m.addNote(note)
		return
	}
	h.recall = append(h.recall, text)
	h.recallAt = len(h.recall)
	if info, body, ok := history.Block(text); ok {
		m.addBlock(info, body)
		return
	}
	if h.unrecorded {
		m.runUnrecorded(text)
		return
	}
	wd := ""
	if here && h.prompt.Dir != "" {
		wd = history.WorkDir(history.Untilde(h.prompt.Dir), filepath.Dir(m.opts.Run.File))
	}
	m.runTyped(text, wd)
}

// runUnrecorded runs text on the terminal the pane shows, in the file's
// shell, as runTyped does, but doesn't add it to the file: recording is
// off. A lone & at its end runs it in the shell's background.
func (m *Model) runUnrecorded(text string) {
	if m.askSources(func() tea.Cmd { m.runUnrecorded(text); return nil }) {
		return
	}
	lang := history.Lang(m.shellPath())
	ctx, cancel := context.WithCancel(context.Background())
	m.running, m.cancel, m.status = true, cancel, ""
	m.hist.running = true
	m.statusStarted()
	m.fit()
	go func() {
		r, full, err := m.sess.RunUnrecorded(ctx, lang, text)
		if err == nil && r != nil {
			err = r.Err
		}
		m.events <- runDoneMsg{err: err, hist: &histDone{result: r, fullScreen: full}}
	}()
}

// addBlock adds a block typed in the pane to the end of the file, as it
// was typed, without running it, and moves to it, or to the end for a
// block the cursor doesn't stop on, such as one of Python.
func (m *Model) addBlock(info, body string) {
	b, err := history.AddBlock(m.d, info, body)
	if err == nil {
		err = m.sess.Sync()
	}
	if err != nil {
		m.histLog(stderrStyle.Render(err.Error()))
		return
	}
	m.hist.noteEnd = -1
	m.results = append(m.results, m.sess.Results()[len(m.results):]...)
	m.layout()
	m.dirty = true
	m.md = map[string]string{}
	m.refresh()
	if i := m.index[b]; slices.Contains(m.nav, i) {
		m.moveTo(i)
	} else {
		m.vp.GotoBottom()
	}
	m.histLog(helpStyle.Render("(added to the end of the file; it hasn't run)"))
}

// addNote adds a note to the end of the file as prose.
func (m *Model) addNote(text string) {
	carry := m.hist.noteEnd == len(m.d.Src)
	if err := history.AddNote(m.d, text, carry); err != nil {
		m.histLog(stderrStyle.Render(err.Error()))
		return
	}
	m.sess.Sync()
	m.hist.noteEnd = len(m.d.Src)
	m.layout()
	m.dirty = true
	m.md = map[string]string{}
	m.refresh()
	m.vp.GotoBottom()
}

// runTyped adds text to the end of the file as a #history-N block and
// runs it on the terminal the pane shows, or, ending in a lone &, in the
// background.
func (m *Model) runTyped(text, wd string) {
	if m.askBeforeRun(func() { m.runTyped(text, wd) }) || m.askSources(func() tea.Cmd { m.runTyped(text, wd); return nil }) {
		return
	}
	body, bg := history.Background(text)
	lang := history.Lang(m.shellPath())
	var b *doc.Block
	var err error
	if m.opts.HistoryReuse {
		// The command typed before runs again, keeping its last run.
		if b = history.ReuseAt(m.d, lang, body, bg, "", wd); b != nil {
			id := b.ID
			if err = history.KeepRuns(m.d, b); err == nil {
				err = m.syncSession()
			}
			if err == nil {
				// Its run this session, not in the file yet, goes in as
				// the output the next run keeps.
				m.foldRuns()
				b = m.d.Block(id)
			}
		}
	}
	if b == nil {
		info := history.Info(lang, history.NextID(m.d), bg)
		if wd != "" {
			info = doc.SetAttr(info, "wd", wd)
		}
		b, err = m.d.AppendBlock(info, body)
	}
	if err == nil {
		err = m.sess.Sync()
	}
	if err != nil {
		m.histLog(stderrStyle.Render("can't add the command to the file: " + err.Error()))
		return
	}
	m.hist.noteEnd = -1
	m.results = append(m.results, m.sess.Results()[len(m.results):]...)
	m.layout()
	m.dirty = true
	i := m.index[b]
	m.moveTo(i)
	ctx, cancel := context.WithCancel(context.Background())
	m.running, m.cancel, m.status = true, cancel, ""
	m.skipSaved = false
	m.statusStarted()
	if bg {
		go func() {
			_, err := m.sess.RunBlock(ctx, i)
			m.events <- runDoneMsg{err: err}
		}()
		return
	}
	m.hist.running = true
	m.fit()
	go func() {
		r, full, err := m.sess.RunTyped(ctx, i)
		m.events <- runDoneMsg{err: err, hist: &histDone{block: b, result: r, fullScreen: full}}
	}()
}

// typedDone ends a command typed in the pane: one that took the screen
// is marked tty, so its output is a recording, and what it showed goes
// in the pane's log.
func (m *Model) typedDone(d *histDone) {
	m.hist.running = false
	m.fit()
	b, r := d.block, d.result
	if b == nil {
		// Not recorded: what it showed goes in the log, and nothing in
		// the file.
		if d.fullScreen {
			m.histLog(helpStyle.Render("(full screen; not recorded)"))
		} else if r != nil {
			if out := strings.TrimRight(clean(string(r.Stdout)), "\n"); out != "" {
				m.histLog(out)
			}
		}
		if r != nil && r.Status != 0 {
			m.histLog(stderrStyle.Render(fmt.Sprintf("[exit %d]", r.Status)))
		}
		return
	}
	if d.fullScreen && !b.Attrs.Has("tty") {
		text := b.Fence + strings.TrimSuffix(b.Info, "}") + " tty}\n" + b.Body + b.Fence + "\n"
		if err := m.d.SetBlock(b, text); err != nil {
			m.histLog(stderrStyle.Render(err.Error()))
		}
		m.sess.Sync()
		m.layout()
		m.dirty = true
		if m.opts.AutoSave {
			m.save(false)
		}
		m.histLog(helpStyle.Render("(full screen: kept as a recording)"))
	} else if r != nil {
		if out := strings.TrimRight(clean(string(r.Stdout)), "\n"); out != "" {
			m.histLog(links(b, out))
		}
	}
	if r != nil && r.Err != nil {
		m.histLog(stderrStyle.Render(r.Err.Error()))
	}
}

// complete completes the word before the cursor, asking the shell. One
// match takes the word's place; more fill in what they share, or show
// below.
func (m *Model) complete() {
	if m.running {
		return
	}
	h := &m.hist
	line := h.input.Value()
	pos := min(h.input.Position(), len(line))
	before := strings.Join(append(slices.Clone(h.lines), line[:pos]), "\n")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c := history.Complete(ctx, m.sess, before, m.zsh())
	if len(c.Items) == 0 || len(c.Word) > pos {
		return
	}
	put := ""
	switch {
	case len(c.Items) == 1:
		put = c.Items[0]
		if !strings.HasSuffix(put, "/") {
			put += " "
		}
	default:
		put = shared(c.Items)
		if len(put) <= len(c.Word) {
			m.echo(line)
			m.histLog(columns(c.Items, max(m.width, 20)))
			return
		}
	}
	start := pos - len(c.Word)
	h.input.SetValue(line[:start] + put + line[pos:])
	h.input.SetCursor(start + len(put))
}

// shared is the start all of items share.
func shared(items []string) string {
	p := items[0]
	for _, s := range items[1:] {
		for !strings.HasPrefix(s, p) {
			p = p[:len(p)-1]
		}
	}
	return p
}

// columns lays items out in rows w wide.
func columns(items []string, w int) string {
	wide := 0
	for _, s := range items {
		wide = max(wide, lipgloss.Width(s))
	}
	wide += 2
	per := max(w/wide, 1)
	var out strings.Builder
	for i, s := range items {
		if i > 0 && i%per == 0 {
			out.WriteByte('\n')
		}
		out.WriteString(s)
		if i%per != per-1 && i != len(items)-1 {
			out.WriteString(strings.Repeat(" ", wide-lipgloss.Width(s)))
		}
	}
	return out.String()
}

var (
	histRule = lipgloss.NewStyle().Foreground(dimCol)
	histDir  = lipgloss.NewStyle().Bold(true)
)

// histView draws the pane: a rule, then the terminal while a command
// typed there runs, else the end of the log and the prompt.
func (m *Model) histView() string {
	rows := m.histRows()
	title := " History "
	off := ""
	if m.hist.unrecorded {
		off = stderrStyle.Render("not recording") + " "
	}
	hint := " esc back to the file · ctrl+o recording · ctrl+d close "
	if !m.hist.focus {
		hint = " h type here "
	}
	if m.hist.focus && m.inBlock() {
		hint = " typing a block · ``` ends it · ctrl+c drops it "
	}
	if m.hist.running {
		hint = " keys go to the command · ctrl+] stops it "
	}
	live := m.isLive()
	if live {
		hint = " keys go to the shell · ctrl+g back to the file "
		if !m.hist.focus {
			hint = " h type here "
			if len(m.sess.Envs()) > 1 {
				hint = " h type here · @ another env "
			}
		}
	}
	if m.hist.sel != nil {
		hint = " ↑/↓ select · y copy · esc cancel "
	}
	// The shell's directory follows the title; a long one loses its
	// start.
	dir := ""
	where := m.hist.prompt.Dir
	if live {
		// The shell's jobs, where the line editor shows its directory.
		where = ""
		if m.lterm.env != "" {
			// On a sub-env's shell, which typed commands run in.
			where = envName(m.lterm.env)
		}
		if j := m.lterm.jobsText(); j != "" {
			where = strings.TrimPrefix(where+" · jobs: "+j, " · ")
		}
		if s := statusWords(m.lterm.recs); s != "" {
			where = strings.TrimPrefix(where+" · "+s, " · ")
		}
	}
	if d := termsafe.Visible(where); d != "" {
		room := m.width - lipgloss.Width(title) - lipgloss.Width(off) - lipgloss.Width(hint) - 6
		if r := []rune(d); len(r) > room {
			d = ""
			switch {
			case room <= 1:
			case live:
				// The first jobs matter most.
				d = string(r[:room-1]) + "…"
			default:
				d = "…" + string(r[len(r)-room+1:])
			}
		}
		if d != "" {
			dir = histDir.Render(d) + " "
		}
	}
	fill := max(m.width-lipgloss.Width(title)-lipgloss.Width(off)-lipgloss.Width(dir)-lipgloss.Width(hint)-2, 1)
	rule := histRule.Render("──"+title) + off + dir + histRule.Render(strings.Repeat("─", fill)) + helpStyle.Render(hint)
	var lines []string
	if m.hist.sel != nil {
		lines = m.selView(rows)
	} else if m.hist.running {
		lines = strings.Split(m.pane.screen(), "\n")
	} else if live && m.lterm.sh != nil {
		lines = strings.Split(m.lterm.p.screen(), "\n")
	} else if live {
		lines = slices.Clone(m.hist.log)
	} else {
		lines = slices.Clone(m.hist.log)
		// The prompt's lines before its last show above what is typed.
		p := m.ps1()
		for i, l := range m.hist.lines {
			lines = append(lines, strings.Split(p+l, "\n")...)
			p = m.more(m.hist.lines[:i+1])
		}
		if i := strings.LastIndexByte(p, '\n'); i >= 0 {
			lines = append(lines, strings.Split(p[:i], "\n")...)
		}
		lines = append(lines, m.hist.input.View())
	}
	if len(lines) > rows {
		lines = lines[len(lines)-rows:]
	}
	for i, l := range lines {
		lines[i] = truncate(l, m.width)
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	return truncate(rule, m.width) + "\n" + strings.Join(lines, "\n")
}
