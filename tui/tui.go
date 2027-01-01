// Package tui is mdsh's interactive mode: a terminal UI that shows a
// document, runs its blocks as they are picked, and saves their output
// back to the file.
package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/ctl"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/render"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/termimg"
	"github.com/gdey/markdownshell/termnotify"
	"github.com/gdey/markdownshell/termsafe"
	"github.com/gdey/markdownshell/termstatus"
	"github.com/gdey/markdownshell/trust"
	"github.com/gdey/markdownshell/writable"
)

// Options configure the TUI.
type Options struct {
	// Run are the options every run uses. Run.File must be set. The TUI
	// sets Confirm and OnEvent itself.
	Run run.Options
	// Yes runs confirm blocks, every block in step mode, and the
	// blocks depends= names, without
	// asking.
	Yes bool
	// Save writes the document's new contents to file: Run.File, or
	// the file picked by save as.
	Save func(file string, out []byte) error
	// HistoryReuse has a command typed in History that has a
	// #history-N block already run that block again, keeping its last
	// output as an earlier run, rather than add another block.
	HistoryReuse bool
	// AutoSave saves after every block that runs. Otherwise output is
	// saved when w or ctrl+s is pressed.
	AutoSave bool
	// Writable reports whether a file can be saved, with an error
	// wrapping writable.ErrReadOnly if it can't. If nil, writable.Check
	// is used.
	Writable func(file string) error
	// Images turns on image previews, drawn with colored half blocks.
	Images bool
	// Protocol is how v shows an image at full size. With termimg.None
	// it is drawn with half blocks, as large as the terminal allows.
	Protocol termimg.Protocol
	// Style is the glamour style prose is drawn in, such as "dark",
	// "light" or "notty".
	Style string
	// View is how the file is shown at first.
	View View
	// Trust remembers, for each file, whether its env.source files may
	// be read into its shells, so each file asks once. Nil remembers
	// nothing.
	Trust *trust.Store
	// Status, if set, is told what mdsh -i is doing, for the terminal
	// it runs in (OSC 7501): working, blocked on a question, done or
	// error. Tabs share one.
	Status *termstatus.Tracker
	// Notify, if set, asks the terminal for a desktop notification
	// when a card waits for an answer, or a long run ends, while the
	// user hasn't pressed a key for a while (package termnotify). Tabs
	// share one.
	Notify *termnotify.Notifier
	// Plugins draws the fences a plugin renders, as a picture in half
	// blocks, colored text or text, in place of their code. Nil draws
	// none. Tabs share one.
	Plugins *plugin.Host
	// Runs runs the blocks of the languages run plugins run, whether
	// or not Plugins draws fences. Nil runs none: such a block fails.
	Runs run.Plugins
	// Audit, if set, gets the file's audit log: run.Options.Audit for
	// its sessions, the sessions starting and ending, and saves. Tabs
	// share one.
	Audit *audit.Log
}

// Model is the TUI's state. It is a tea.Model.
type Model struct {
	d    *doc.Document
	opts Options
	sess *run.Session
	// secretVars are the session's SecretVars as of the last refresh,
	// and secretShown is the block whose secret x showed, plus one, or
	// 0; see masked.
	secretVars  []string
	secretShown int
	// httpHeaders holds the http blocks whose response shows its
	// headers instead of its body; H switches.
	httpHeaders map[*doc.Block]bool
	// earlierShown holds the blocks whose earlier runs, kept by
	// history=N, show under their output; b switches.
	earlierShown map[*doc.Block]bool
	// inSource are the results foldRuns has written into the document's
	// source, so writing it back doesn't push them down twice.
	inSource map[*run.Result]bool
	// trimmed says which blocks' earlier runs the last write dropped,
	// past their history=, or "".
	trimmed string
	// results are the latest result of each block. They are copied from
	// run events, so drawing and saving never read the session while a
	// run is going.
	results []*run.Result
	// copyAt is the block c last copied from, and which of the texts
	// its output offers c copies next.
	copyAt struct{ block, next int }
	index  map[*doc.Block]int
	nav    []int // blocks the cursor stops on: runnable and include blocks
	parts  []part

	events chan tea.Msg
	// lterm is the History pane as a terminal on the interactive shell.
	lterm  *liveTerm
	cancel context.CancelFunc
	// stopping is set once the user stopped the run going, so stopping
	// it again kills the shell of a block that won't stop.
	stopping bool
	// active is the block running now, or -1.
	active  int
	running bool
	live    map[int][]chunk
	// bg are the background blocks still running. While there are any,
	// a tick checks for those that ended.
	bg      map[int]bool
	ticking bool
	// started holds when each running block started. While there are
	// any, a clock ticks each second, so their headers count up.
	started  map[int]time.Time
	clocking bool
	// agoNext is when an output's "3 mins ago" in the view next changes,
	// or zero when none shows; the file check draws the view again then.
	agoNext time.Time
	prompt  *confirmMsg
	// envPick is the env list @ opens, to move the live History pane.
	envPick *envPicker
	// asks are the questions blocks put with mdsh ctl ask and confirm,
	// asked one at a time, the first in its block's card with askIn or
	// askPick.
	asks []*askMsg
	// runFailed says a block of the run going on failed, and runFailure
	// which, for the terminal's status.
	runFailed  bool
	runFailure string
	// runStart is when the run going on started, and notifiedWait the
	// confirm prompt or question a notification was last sent for, so
	// each is sent once.
	runStart     time.Time
	notifiedWait any
	// forwarded holds, for each pane, the ids of the records of its
	// program sent up to the terminal mdsh -i runs in as children of
	// its own, so those gone can be cleared; see status.go.
	forwarded map[*pane]map[string]bool

	// ctlRecs is what each running block said with mdsh ctl status, or
	// in a report on its pipe, as a record for its card's chip.
	ctlRecs map[int][]termstatus.Report
	askIn   textinput.Model
	askPick int
	// srcAsk is the env.source question while it is up, and src the
	// answer given, which the run's goroutine reads.
	srcAsk *srcPrompt
	srcMu  sync.Mutex
	src    *srcAnswer
	// input is the prompt for a new block, while typing is set.
	input  textinput.Model
	typing bool
	// skipSaved is the "only run blocks without saved output" answer.
	skipSaved bool

	cursor int // index into nav
	vp     viewport.Model
	width  int
	height int
	ready  bool
	tops   map[int]int // first and last content line of each block
	bots   map[int]int
	// md caches markdown drawn with glamour at the current width.
	md map[string]string
	// images caches image previews; see preview.
	images map[string]string
	// drawn are fences plugins drew, by drawKey, and drawing those
	// being drawn; see pluginDrawing.
	drawn   map[string]render.Drawn
	drawing map[string]bool

	dirty     bool
	mtime     time.Time
	status    string
	quitArmed bool
	forceArm  bool
	// reloadArmed is set after R with unsaved output: R again reloads.
	reloadArmed bool
	// changed is set when the file changed on disk since it was opened
	// or saved, until it is reloaded or kept.
	changed bool
	// saveAs is the prompt for the file to save as, while naming is set.
	saveAs    textinput.Model
	naming    bool
	overwrite string // the existing file enter again overwrites
	// afterSaveAs runs once save as saves, as the run that asked for it
	// with a read-only file and autosave on.
	afterSaveAs func()
	// roRun is the read-only file the user chose to run without
	// saving, by cancelling save as; the next run doesn't ask again.
	roRun string

	// shown is how the file is shown: the outline, code and output.
	shown View

	// pane is the terminal tty blocks run in, and termBlock the block
	// it is drawn in while one runs, or -1.
	pane      *pane
	termBlock int
	// runNote is said beside "running…" while a run goes on, such as
	// that a program in a block copied to the clipboard.
	runNote string
	// bgPanes are the terminals of background tty blocks still running,
	// by block, and bgFocus the block whose terminal has the keys, or
	// -1 (see bgterm.go).
	bgPanes map[int]*pane
	bgFocus int

	// form is the report or run options form, while one is up;
	// formKind says which: "report" or "run".
	form     *form
	formKind string
	// report is the report to write when the run going on ends.
	report *pendingReport
	// optsChanged is set when the run options changed, until the app is
	// told.
	optsChanged bool

	// undo are the moves u can take back.
	undo []moved
	// notice is what the last move broke, shown in place of the keys'
	// help until the next key.
	notice string

	// procsOpen is set while the processes panel P opens is up, procs
	// are its lines and procsAt the one picked.
	procsOpen bool
	procs     []procRow
	procsAt   int
	// helping is set while the help panel ? opens is up, and helpAt is
	// the key picked in it.
	helping bool
	helpAt  int
	// tabs is how many tabs the app has, for the help panel.
	tabs int

	// hist is the History pane h opens.
	hist hist

	// back is set when the TUI came from the start screen: q goes back
	// to it rather than quitting.
	back bool
	// done is closed by Close, so nothing waits on events after it.
	done chan struct{}
}

// part is a piece of the screen: prose between blocks, or a block.
type part struct {
	block    int // index into d.Blocks, or -1 for prose
	from, to int // prose: the range of render.Pieces it is made of
}

type chunk struct {
	stderr bool
	data   string
}

type eventMsg run.Event

type confirmMsg struct {
	block *doc.Block
	// of, for a dependency's question, is the block that depends on
	// block.
	of *doc.Block
	// why, for a dependency that is switched off where it stands, says
	// why: see run.Options.DependOff.
	why   string
	reply chan run.Answer
}

type runDoneMsg struct {
	err error
	// hist, for a command typed in the History pane, is how it ended.
	hist *histDone
}

// reapMsg is the tick that checks for background blocks that ended.
// Ticks name their model, so a model that replaced it ignores them.
type reapMsg struct{ m *Model }

// reapEvery is how often the TUI checks on background blocks while
// nothing else runs.
const reapEvery = 250 * time.Millisecond

// clockMsg is the tick that counts up a running block's time.
type clockMsg struct{ m *Model }

// clockEvery is how often a running block's time is drawn again.
const clockEvery = time.Second

type ttyBackMsg struct{}

// viewer shows an image full screen, with the terminal released, until
// enter is pressed.
type viewer struct {
	img      image.Image
	protocol termimg.Protocol
	in       io.Reader
	out      io.Writer
}

func (v *viewer) Run() error {
	cols, rows := 80, 24
	if f, ok := v.out.(*os.File); ok {
		if w, h, err := term.GetSize(int(f.Fd())); err == nil {
			cols, rows = w, h
		}
	}
	io.WriteString(v.out, "\x1b[2J\x1b[H")
	if v.protocol == termimg.None || termimg.Show(v.out, v.protocol, v.img, cols) != nil {
		io.WriteString(v.out, strings.ReplaceAll(termimg.HalfBlocks(v.img, cols, rows-2), "\n", "\r\n")+"\r\n")
	}
	io.WriteString(v.out, "press enter to go back")
	bufio.NewReader(v.in).ReadString('\n')
	if v.protocol == termimg.Kitty {
		io.WriteString(v.out, "\x1b_Ga=d\x1b\\")
	}
	io.WriteString(v.out, "\x1b[2J\x1b[H")
	return nil
}

func (v *viewer) SetStdin(r io.Reader)  { v.in = r }
func (v *viewer) SetStdout(w io.Writer) { v.out = w }
func (v *viewer) SetStderr(io.Writer)   {}

// New sets up the TUI for d. Close the model when done with it.
func New(d *doc.Document, opts Options) (*Model, error) {
	if opts.Run.File == "" {
		return nil, errors.New("interactive mode needs a file")
	}
	if opts.Style == "" {
		opts.Style = "dark"
	}
	m := &Model{
		d:         d,
		opts:      opts,
		index:     map[*doc.Block]int{},
		events:    make(chan tea.Msg, 64),
		done:      make(chan struct{}),
		shown:     opts.View,
		active:    -1,
		pane:      newPane(),
		lterm:     newLiveTerm(),
		forwarded: map[*pane]map[string]bool{},
		ctlRecs:   map[int][]termstatus.Report{},
		termBlock: -1,
		bgPanes:   map[int]*pane{},
		bgFocus:   -1,
		live:      map[int][]chunk{},
		bg:        map[int]bool{},
		started:   map[int]time.Time{},
		md:        map[string]string{},
		images:    map[string]string{},
		drawn:     map[string]render.Drawn{},
		drawing:   map[string]bool{},
	}
	if info, err := os.Stat(opts.Run.File); err == nil {
		m.mtime = info.ModTime()
	}
	// A program in a tty block copies through the pane's terminal.
	m.pane.copy = func(text string) {
		m.pane.mu.Lock()
		i := m.pane.block
		m.pane.mu.Unlock()
		m.send(programCopyMsg{text: text, block: i})
	}
	sess, err := m.newSession(opts.Run)
	if err != nil {
		return nil, err
	}
	m.sess = sess
	m.logSession(whyOpen)
	m.results = append([]*run.Result(nil), sess.Results()...)
	m.pane.notify = func() { m.send(statusMsg{m.pane}) }
	m.lterm.p.notify = func() { m.send(statusMsg{m.lterm.p}) }

	m.layout()
	m.input = textinput.New()
	m.input.Prompt = "$ "
	m.input.Placeholder = "a command to add to the document as a new block"
	m.saveAs = textinput.New()
	m.saveAs.Prompt = "save as: "
	m.hist.input = textinput.New()
	m.hist.noteEnd = -1
	return m, nil
}

// newSession starts a session that runs d with ro, reporting to m.
func (m *Model) newSession(ro run.Options) (*run.Session, error) {
	ro.OnEvent = func(e run.Event) { m.send(eventMsg(e)) }
	ro.Confirm = m.confirm
	ro.Depend = m.depend
	ro.DependOff = m.dependOff
	ro.Ask = m.ask
	// A block's mdsh open opens the file in a new tab.
	ro.Open = func(path string) error {
		if !m.send(openTabMsg{path}) {
			return errors.New("the file's tab has closed")
		}
		return nil
	}
	ro.Audit = m.opts.Audit
	// Run plugins run their blocks, logging to the run's audit log.
	if m.opts.Runs != nil {
		ro.Plugins = m.opts.Runs
	}
	m.operator(&ro)
	ro.ApproveSources = m.approveSources
	// tty blocks run in a terminal drawn in their card.
	ro.TTY, ro.Terminal, ro.TakeTTY = nil, m.pane.env(), m.takeTTY
	// Background tty blocks run in terminals of their own, in their
	// cards too.
	ro.BackgroundTerminal = m.backgroundTerminal
	// Commands typed in the History pane run on a terminal.
	if m.hist.open {
		ro.PTY, ro.Environ = true, historyEnv(ro.Environ)
	}
	return run.NewSession(m.d, ro)
}

// layout splits the document into prose and the blocks the cursor
// stops on. Prose is drawn from render.Pieces: for block i, piece 3i is
// the prose before it. Blocks the cursor skips are drawn with the prose.
func (m *Model) layout() {
	m.parts, m.nav = nil, nil
	last := 0
	for i, b := range m.d.Blocks {
		m.index[b] = i
		if !run.Runnable(b) && !b.IsInclude() {
			continue
		}
		m.parts = append(m.parts, part{block: -1, from: last, to: 3*i + 1})
		m.parts = append(m.parts, part{block: i})
		m.nav = append(m.nav, i)
		last = 3*i + 3
	}
	m.parts = append(m.parts, part{block: -1, from: last, to: 3*len(m.d.Blocks) + 1})
}

// Close ends the shells blocks ran in.
func (m *Model) Close() {
	m.sess.Close()
	select {
	case <-m.done:
	default:
		close(m.done)
		m.opts.Audit.Event(audit.EventSessionEnd, audit.Fields{audit.FieldReason: whyClose, audit.FieldFile: m.opts.Run.File})
	}
}

// Why a file's shells start or end, for the audit log's session.start
// and session.end, as mdsh-gui logs them.
const (
	whyOpen        = "open"
	whyRunOptions  = "run options"
	whyHistory     = "history pane"
	whyFrontMatter = "front matter"
	whyClose       = "close"
)

// logSession logs that m.sess is ready, and why there is a new one:
// lost says whether blocks had run in the shells it replaced.
func (m *Model) logSession(why string) {
	if m.opts.Audit == nil {
		return
	}
	lost := false
	for _, r := range m.results {
		lost = lost || (why != whyOpen && r != nil && r.Ran)
	}
	m.opts.Audit.Event(audit.EventSessionStart, audit.Fields{audit.FieldReason: why, audit.FieldFile: m.opts.Run.File, audit.FieldTerminal: m.sess.PTY(), audit.FieldLost: lost})
}

// send passes msg to Update, unless the model is closed.
func (m *Model) send(msg tea.Msg) bool {
	select {
	case m.events <- msg:
		return true
	case <-m.done:
		return false
	}
}

// confirm asks the user from the run's goroutine and waits for the answer.
func (m *Model) confirm(b *doc.Block) run.Answer {
	if m.opts.Yes {
		return run.Go
	}
	reply := make(chan run.Answer)
	if !m.send(confirmMsg{block: b, reply: reply}) {
		return run.Stop
	}
	select {
	case a := <-reply:
		return a
	case <-m.done:
		return run.Stop
	}
}

// depend asks whether to run dep, which b depends on, first.
func (m *Model) depend(dep, b *doc.Block) run.Answer {
	if m.opts.Yes {
		return run.Go
	}
	reply := make(chan run.Answer)
	m.events <- confirmMsg{block: dep, of: b, reply: reply}
	return <-reply
}

// dependOff asks about dep, a block b depends on that is marked skip
// or whose run= is false. It asks even with --yes, as skip reads as
// "this won't run"; skip goes on as if it had run.
func (m *Model) dependOff(dep, b *doc.Block, why string) run.Answer {
	reply := make(chan run.Answer)
	m.events <- confirmMsg{block: dep, of: b, why: why, reply: reply}
	return <-reply
}

func (m *Model) wait() tea.Msg {
	select {
	case msg := <-m.events:
		return msg
	case <-m.done:
		return nil
	}
}

// checkMsg is the tick that checks whether the file changed on disk.
type checkMsg struct{ m *Model }

// checkEvery is how often the TUI looks at the file's modification time.
const checkEvery = time.Second

func (m *Model) check() tea.Cmd {
	return tea.Tick(checkEvery, func(time.Time) tea.Msg { return checkMsg{m} })
}

// diskChanged reports whether the file changed on disk since it was
// opened or saved.
func (m *Model) diskChanged() bool {
	info, err := os.Stat(m.opts.Run.File)
	return err == nil && !info.ModTime().Equal(m.mtime)
}

// tick schedules a check on background blocks, if any are running and
// none is scheduled.
func (m *Model) tick() tea.Cmd {
	if len(m.bg) == 0 || m.ticking {
		return nil
	}
	m.ticking = true
	return tea.Tick(reapEvery, func(time.Time) tea.Msg { return reapMsg{m} })
}

// clock schedules a tick of the running blocks' times, if any are
// running and none is scheduled.
func (m *Model) clock() tea.Cmd {
	if len(m.started) == 0 || m.clocking {
		return nil
	}
	m.clocking = true
	return tea.Tick(clockEvery, func(time.Time) tea.Msg { return clockMsg{m} })
}

// Init starts listening for run events, and watching the file.
func (m *Model) Init() tea.Cmd { return tea.Batch(m.wait, m.check(), m.watchPane, m.watchLive) }

// Update handles a key, a window size or a run event.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		return m, nil
	case tea.KeyMsg:
		m.statusSeen()
		m.opts.Notify.Seen()
		return m.key(msg)
	case eventMsg:
		m.statusEvent(run.Event(msg))
		m.event(run.Event(msg))
		return m, tea.Batch(m.wait, m.tick(), m.clock())
	case checkMsg:
		if msg.m != m {
			return m, nil
		}
		if !m.changed && m.diskChanged() {
			m.changed = true
			m.refresh()
		} else if !m.agoNext.IsZero() && !time.Now().Before(m.agoNext) {
			// An output's "3 mins ago" is due to change.
			m.refresh()
		}
		return m, m.check()
	case procsMsg:
		if msg.m != m || !m.procsOpen {
			return m, nil
		}
		m.readProcs()
		m.refresh()
		return m, m.procsTick()
	case clockMsg:
		if msg.m != m {
			return m, nil
		}
		m.clocking = false
		if len(m.started) > 0 {
			m.refresh()
		}
		return m, m.clock()
	case reapMsg:
		if msg.m != m {
			return m, nil
		}
		m.ticking = false
		// A run checks on them itself, before each block; the session
		// runs one thing at a time.
		if !m.running {
			m.sess.Reap()
		}
		return m, m.tick()
	case opViewMsg:
		msg.f(m.d, m.results)
		close(msg.done)
		return m, m.wait
	case askMsg:
		cmd := m.askAdd(msg)
		m.refresh()
		return m, tea.Batch(m.wait, cmd)
	case askGoneMsg:
		cmd := m.askGone(msg.id)
		m.refresh()
		return m, tea.Batch(m.wait, cmd)
	case confirmMsg:
		i := m.index[msg.block]
		if m.skipSaved && m.hasOutput(i) && msg.of == nil {
			msg.reply <- run.Skip
		} else {
			m.prompt = &msg
			m.helping, m.procsOpen = false, false
			m.moveTo(i)
			m.statusAsking()
		}
		m.refresh()
		return m, m.wait
	case paneTurnMsg:
		i, inFile := m.index[msg.block]
		if !inFile {
			// A command typed in History while it doesn't record: it
			// has no card.
			i = unrecordedBlock
		}
		if msg.end {
			m.termBlock = -1
			m.refresh()
			return m, m.wait
		}
		m.pane.take(i)
		m.termBlock = i
		m.helping, m.procsOpen = false, false
		close(msg.reply)
		if inFile {
			m.moveTo(i)
			m.follow(i)
		}
		return m, m.wait
	case paneMsg:
		if msg.m != m {
			return m, nil
		}
		if m.termBlock != -1 {
			m.refresh()
		}
		if m.termBlock >= 0 {
			m.follow(m.termBlock)
		}
		return m, m.watchPane
	case liveMsg:
		return m, tea.Batch(m.watchLive, m.onLive(msg))
	case liveDrawnMsg:
		if msg.m != m {
			return m, nil
		}
		if m.hist.open {
			m.refresh()
		}
		return m, m.watchLive
	case statusMsg:
		m.onStatus(msg.p)
		m.refresh()
		return m, m.wait
	case bgPaneMsg:
		return m, tea.Batch(m.wait, m.bgPane(msg))
	case bgDrawnMsg:
		if msg.m != m {
			return m, nil
		}
		return m, m.bgDrawn(msg)
	case editedMsg:
		// Back from the editor, where keys went to it.
		m.opts.Notify.Seen()
		m.edited(msg)
		m.refresh()
		return m, nil
	case programCopyMsg:
		return m, tea.Batch(m.wait, m.programCopy(msg))
	case drawnMsg:
		m.drawn[msg.key] = msg.d
		delete(m.drawing, msg.key)
		m.refresh()
		return m, m.wait
	case copiedMsg:
		m.copied(msg)
		m.refresh()
		return m, nil
	case ttyBackMsg:
		// Back from a full-screen viewer, where keys went to it.
		m.opts.Notify.Seen()
		m.refresh()
		return m, nil
	case runDoneMsg:
		m.running, m.active, m.stopping = false, -1, false
		m.runNote = ""
		m.cancel()
		m.notifyEnded(msg.err)
		m.statusEnded(msg.err)
		if msg.hist != nil {
			m.typedDone(msg.hist)
		}
		// Commands typed at the live pane's prompt that ended meanwhile.
		m.finishLiveEnds()
		switch {
		case errors.Is(msg.err, context.Canceled):
			m.status = "stopped"
		case msg.err != nil:
			m.status = msg.err.Error()
		}
		if r := m.report; r != nil {
			m.report = nil
			if errors.Is(msg.err, context.Canceled) {
				m.status = "stopped; the report wasn't saved"
			} else {
				was := m.status
				m.writeReport(*r)
				if was != "" {
					m.status = was + " · " + m.status
				}
			}
		}
		// A block with a history keeps this run under the next one.
		m.foldRuns()
		// What ran may have changed the prompt, as cd does.
		if m.hist.open && !m.isLive() {
			m.askPrompt()
		}
		m.refresh()
		return m, m.wait
	}
	return m, nil
}

func (m *Model) event(e run.Event) {
	i := m.index[e.Block]
	switch e.Kind {
	case run.Started:
		m.started[i] = time.Now()
		if e.Block.Attrs.Has("background") {
			// The run goes straight on; Done comes when the block ends.
			m.bg[i] = true
			delete(m.live, i)
			break
		}
		m.active = i
		m.live[i] = nil
		m.moveTo(i)
	case run.Stdout, run.Stderr:
		m.live[i] = append(m.live[i], chunk{stderr: e.Kind == run.Stderr, data: string(e.Data)})
	case run.Unanswered:
		m.status = termsafe.Visible(m.d.Label(e.Block) + ": " + ctl.NoAnswerError(e.Question.Text))
	case run.Done:
		delete(m.started, i)
		delete(m.live, i)
		delete(m.bg, i)
		m.results[i] = e.Result
		// The block is done even while the run goes on, such as while a
		// later block waits for an answer.
		if m.active == i {
			m.active = -1
			if m.cur() == i {
				defer m.follow(i)
			}
		}
		if e.Result.Ran {
			m.dirty = true
			if m.opts.AutoSave {
				m.save(false)
			}
		}
	}
	m.refresh()
	if m.active == i && m.cur() == i {
		m.follow(i)
	}
}

// stop stops the run going. A block stopped is interrupted, as ctrl+c
// would, and its shell, with what blocks set there, stays. Stopping
// again kills the shell of a block that won't stop: the user asked
// twice, so it is theirs to lose.
func (m *Model) stop() {
	if !m.stopping {
		m.stopping = true
		m.cancel()
		m.status = "stopping; if the block won't stop, stop again to kill its shell, losing what blocks set there"
		return
	}
	if m.sess.Kill() {
		m.status = "killed the block's shell; the next block there starts a new one"
	}
}

// stopBackground kills background block i. Its result comes in as
// any background block's does, marked stopped.
func (m *Model) stopBackground(i int) {
	if m.sess.StopBackground(m.d.Blocks[i]) {
		m.status = "stopped " + termsafe.Visible(m.d.Label(m.d.Blocks[i]))
	}
}

func (m *Model) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	// While a tty block runs in its card, or a command in History, keys
	// are for it.
	if m.termBlock != -1 {
		if k.String() == "ctrl+]" {
			m.stop()
		} else {
			m.pane.typeKey(k)
		}
		return m, nil
	}
	// Keys in the live History pane are the shell's.
	if m.hist.focus && m.isLive() {
		return m, m.liveKey(k)
	}
	// So are they for a background tty block's terminal with the focus.
	if m.bgKey(k) {
		return m, nil
	}
	// Keys typed quickly can arrive together; take them one at a time.
	if k.Type == tea.KeyRunes && len(k.Runes) > 1 && !k.Paste {
		var cmds []tea.Cmd
		for _, r := range k.Runes {
			_, cmd := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: k.Alt})
			cmds = append(cmds, cmd)
		}
		return m, tea.Sequence(cmds...)
	}
	if m.helping {
		return m.helped(k)
	}
	if m.procsOpen {
		return m.procsKey(k)
	}
	if m.typing {
		return m, m.typed(k)
	}
	if m.naming {
		return m, m.named(k)
	}
	if m.form != nil {
		return m, m.formed(k)
	}
	if m.srcAsk != nil {
		cmd := m.answerSources(k.String())
		m.refresh()
		return m, cmd
	}
	if m.prompt != nil {
		m.answer(k.String())
		m.refresh()
		return m, nil
	}
	if m.envPick != nil {
		return m, m.envKey(k)
	}
	if m.asking() != nil {
		cmd := m.askKey(k)
		m.refresh()
		return m, cmd
	}
	if m.hist.sel != nil {
		cmd := m.selKey(k)
		m.refresh()
		return m, cmd
	}
	if m.hist.focus {
		cmd := m.histKey(k)
		m.refresh()
		return m, cmd
	}
	quitArmed, forceArm, reloadArmed := m.quitArmed, m.forceArm, m.reloadArmed
	m.notice = ""
	m.quitArmed, m.forceArm, m.reloadArmed = false, false, false
	switch k.String() {
	case "ctrl+c":
		if m.running {
			m.stop()
			return m, nil
		}
		return m, tea.Quit
	case "q", "ctrl+w":
		// q goes back to the start screen, if the file came from it;
		// ctrl+w closes the tab. Closing the last tab quits.
		key := k.String()
		switch {
		case m.running:
			m.status = "a block is running; ctrl+c stops it"
		case m.dirty && !quitArmed:
			m.status = "output is not saved; " + key + " again " + m.quitWord(key) + "s anyway, w saves"
			m.quitArmed = true
		case m.back && key == "q":
			return m, func() tea.Msg { return backMsg{} }
		default:
			return m, func() tea.Msg { return closeTabMsg{} }
		}
	case "]":
		return m, func() tea.Msg { return nextTabMsg{1} }
	case "[":
		return m, func() tea.Msg { return nextTabMsg{-1} }
	case "j", "down", "tab":
		m.moveTo(m.navAt(m.cursor + 1))
	case "k", "up", "shift+tab":
		m.moveTo(m.navAt(m.cursor - 1))
	case "alt+up", "K":
		m.moveBlock(-1)
	case "alt+down", "J":
		m.moveBlock(1)
	case "u":
		m.undoMove()
	case "g", "home":
		m.moveTo(m.navAt(0))
	case "G", "end":
		m.moveTo(m.navAt(len(m.nav) - 1))
	case "pgdown", "ctrl+f", " ":
		m.vp.PageDown()
	case "pgup", "ctrl+b":
		m.vp.PageUp()
	case "ctrl+d":
		m.vp.HalfPageDown()
	case "ctrl+u":
		m.vp.HalfPageUp()
	case "enter", "r":
		// On a block running in the background they stop it, as its
		// card's play button does in mdsh-gui: ctrl+c can't, once the
		// run that started it is over.
		if len(m.nav) > 0 && m.bg[m.cur()] {
			m.stopBackground(m.cur())
			break
		}
		m.start(false)
	case "t":
		m.focusBg()
	case "a":
		m.start(true)
	case "s":
		m.startSection()
	case "e":
		if cmd := m.edit(); cmd != nil {
			return m, cmd
		}
	case "E":
		if cmd := m.editAll(); cmd != nil {
			return m, cmd
		}
	case "F":
		m.fixFrontMatter()
	case "y":
		if cmd := m.copyBlock(); cmd != nil {
			return m, cmd
		}
	case "c":
		if cmd := m.copyOffered(); cmd != nil {
			return m, cmd
		}
	case "Y":
		if cmd := m.copyCurl(); cmd != nil {
			return m, cmd
		}
	case "H":
		m.toggleHeaders()
	case "Z":
		cmd := m.fillHistory()
		m.refresh()
		return m, cmd
	case "b":
		m.toggleEarlier()
	case "v":
		if cmd := m.view(); cmd != nil {
			return m, cmd
		}
	case "w", "ctrl+s":
		if m.readOnly() && m.opts.Save != nil && !m.running {
			m.status = filepath.Base(m.opts.Run.File) + " is read-only; save as another file"
			return m, m.askSaveAs(nil)
		}
		m.save(forceArm)
	case "W":
		if m.running {
			m.status = "a block is running; ctrl+c stops it"
			break
		}
		return m, m.askSaveAs(nil)
	case "@":
		m.openEnvPicker()
	case "R":
		switch {
		case m.running:
			m.status = "a block is running; ctrl+c stops it"
		case m.dirty && !reloadArmed:
			m.status = "output is not saved; R again reloads anyway"
			m.reloadArmed = true
		default:
			file := m.opts.Run.File
			return m, func() tea.Msg { return openMsg{file: file} }
		}
	case "M":
		if m.changed {
			m.keepMine()
		}
	case "p":
		if cmd := m.reportForm(); cmd != nil {
			return m, cmd
		}
	case ",":
		if cmd := m.runOptionsForm(); cmd != nil {
			return m, cmd
		}
	case "o":
		return m, m.toggle(&m.shown.Outline)
	case "x":
		m.toggleSecret()
	case "C":
		return m, m.toggle(&m.shown.HideCode)
	case "O":
		return m, m.toggle(&m.shown.HideOutput)
	case "?":
		m.openHelp()
	case "P":
		cmd := m.openProcs()
		m.refresh()
		return m, cmd
	case "V":
		if why := m.selectHistory(); why != "" {
			m.status = why
		}
	case "h":
		cmd := m.openHistory()
		m.refresh()
		return m, cmd
	case "i", ":":
		if m.running {
			m.status = "a block is running; ctrl+c stops it"
			break
		}
		m.typing = true
		m.refresh()
		return m, m.input.Focus()
	}
	m.refresh()
	if m.naming {
		// A run opened save as.
		return m, textinput.Blink
	}
	return m, nil
}

// editedMsg reports that the editor opened by edit or editAll has
// exited.
type editedMsg struct {
	block int // -1 for the whole file
	file  string
	// text is what the editor was given, for the whole file.
	text string
	err  error
}

// edit opens the block under the cursor, fences and all, in $VISUAL,
// $EDITOR or vi.
func (m *Model) edit() tea.Cmd {
	i := m.cur()
	switch {
	case i < 0:
		return nil
	case m.running:
		m.status = "a block is running; ctrl+c stops it"
		return nil
	case m.d.Blocks[i].IsInclude():
		m.status = "an include block's lines come from its file; edit that instead"
		return nil
	}
	f, err := os.CreateTemp("", "mdsh-*.md")
	if err == nil {
		_, err = f.WriteString(m.d.BlockText(m.d.Blocks[i]))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		m.status = "edit: " + err.Error()
		return nil
	}
	editor := strings.Fields(m.editor())
	cmd := exec.Command(editor[0], append(editor[1:], f.Name())...)
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return editedMsg{block: i, file: f.Name(), err: err} })
}

// editor is the command that edits a file: $VISUAL, $EDITOR or vi.
func (m *Model) editor() string {
	for _, v := range []string{"VISUAL", "EDITOR"} {
		if e := strings.TrimSpace(m.getenv(v)); e != "" {
			return e
		}
	}
	return "vi"
}

// getenv looks name up in the run's environment.
func (m *Model) getenv(name string) string {
	for _, kv := range m.opts.Run.Environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v
		}
	}
	if m.opts.Run.Environ == nil {
		return os.Getenv(name)
	}
	return ""
}

// editAll opens the whole file in $VISUAL, $EDITOR or vi, as it would
// be saved, so output not saved yet is in it, with the cursor on the
// block under the TUI's cursor where the editor takes a +line argument.
// This is the TUI's source view: mdsh-gui edits the whole file too.
func (m *Model) editAll() tea.Cmd {
	switch {
	case m.running:
		m.status = "a block is running; ctrl+c stops it"
		return nil
	case len(m.bg) > 0:
		m.status = "a block is running in the background; wait for it to end"
		return nil
	}
	text, line := m.fileText()
	f, err := os.CreateTemp("", "mdsh-*.md")
	if err == nil {
		_, err = f.WriteString(text)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		m.status = "edit: " + err.Error()
		return nil
	}
	editor := strings.Fields(m.editor())
	args := editor[1:]
	if takesLine(editor[0]) {
		args = append(args, fmt.Sprintf("+%d", line))
	}
	cmd := exec.Command(editor[0], append(args, f.Name())...)
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return editedMsg{block: -1, file: f.Name(), text: text, err: err} })
}

// fileText is the file as it would be saved, and the line the block
// under the cursor starts on in it.
func (m *Model) fileText() (string, int) {
	text := string(render.Markdown(m.d, m.results, render.Options{WriteBack: true, Env: m.opts.Run.Environ}))
	line := 1
	if d, err := doc.Parse([]byte(text)); err == nil && m.cur() >= 0 && len(d.Blocks) == len(m.d.Blocks) {
		line = 1 + strings.Count(text[:d.Blocks[m.cur()].Span.Start], "\n")
	}
	return text, line
}

// takesLine reports whether editor opens a file at a line given as +N.
func takesLine(editor string) bool {
	switch filepath.Base(editor) {
	case "vi", "vim", "nvim", "gvim", "view", "nano", "pico", "emacs", "emacsclient", "micro", "kak", "joe", "ne", "mg", "jed", "mcedit":
		return true
	}
	return false
}

// editedAll puts the edited file into the document. Blocks whose code
// didn't change keep their output, wherever they moved; edited and new
// blocks start with none, as in mdsh-gui.
func (m *Model) editedAll(text string, was string) {
	if text == was {
		return
	}
	var b *doc.Block // the block under the cursor
	if i := m.cur(); i >= 0 {
		b = m.d.Blocks[i]
	}
	// The front matter's banner may come or go, which moves the view.
	if banner := m.fmBanner() != nil; m.ready {
		defer func() {
			if (m.fmBanner() != nil) != banner {
				m.resize(m.width, m.height)
			}
		}()
	}
	if err := m.d.SetSource([]byte(text)); err != nil {
		m.status = "edit: " + err.Error()
		return
	}
	if err := m.syncSession(); err != nil {
		m.status = "edited; " + err.Error()
	} else {
		m.status = "edited"
	}
	m.results = append([]*run.Result(nil), m.sess.Results()...)
	m.index = map[*doc.Block]int{}
	m.layout()
	m.cursor = min(m.cursor, max(len(m.nav)-1, 0))
	// The cursor stays on its block, or one with its id if it was edited.
	if i, ok := m.index[b]; ok && b != nil {
		m.moveTo(i)
	} else if b != nil {
		for _, i := range m.nav {
			if m.d.Blocks[i].ID == b.ID {
				m.moveTo(i)
				break
			}
		}
	}
	m.md = map[string]string{}
	m.dirty = true
	if m.opts.AutoSave {
		m.save(false)
	}
}

// syncSession catches the session up with an edited document. Front
// matter that parses now, and didn't, means new shells with what it
// says: nothing ran in the old ones, since nothing can run until then.
func (m *Model) syncSession() error {
	err := m.sess.Sync()
	if !errors.Is(err, run.ErrFrontMatterFixed) {
		return err
	}
	sess, err := m.newSession(m.opts.Run)
	if err != nil {
		return err
	}
	m.sess.Close()
	m.sess = sess
	m.logSession(whyFrontMatter)
	return nil
}

// frontMatterFix is the fix mdsh offers for front matter that doesn't
// parse, if it has one.
func (m *Model) frontMatterFix() (doc.Fix, bool) {
	if m.d == nil || m.d.FrontMatterErr == nil {
		return doc.Fix{}, false
	}
	for _, f := range m.d.Fixes() {
		if f.Warning == m.d.FrontMatterErr.Error() {
			return f, true
		}
	}
	return doc.Fix{}, false
}

// fixFrontMatter makes the front matter's fix, as an edit of the file.
func (m *Model) fixFrontMatter() {
	if m.running {
		m.status = "a block is running; ctrl+c stops it"
		return
	}
	f, ok := m.frontMatterFix()
	if !ok {
		if m.d.FrontMatterErr != nil {
			m.status = "mdsh can't fix this front matter; E edits the file"
		}
		return
	}
	m.editedAll(string(f.Src), string(m.d.Src))
	if m.d.FrontMatterErr == nil {
		m.status = "front matter fixed: " + strings.ToLower(f.Label[:1]) + f.Label[1:] + "; w saves"
	}
}

// fmBanner is the lines over the document while its front matter
// doesn't parse: the error, then what to do. It is nil when it parses.
func (m *Model) fmBanner() []string {
	if m.d == nil || m.d.FrontMatterErr == nil {
		return nil
	}
	todo := "Blocks can't run until it is fixed · "
	if f, ok := m.frontMatterFix(); ok {
		todo += "F " + strings.ToLower(f.Label) + " · "
	}
	return []string{termsafe.Visible(m.d.FrontMatterErr.Error()), todo + "E edit the file"}
}

// edited puts the edited block, or file, into the document.
func (m *Model) edited(msg editedMsg) {
	defer os.Remove(msg.file)
	if msg.err != nil {
		m.status = "editor: " + msg.err.Error()
		return
	}
	text, err := os.ReadFile(msg.file)
	if err != nil {
		m.status = "edit: " + err.Error()
		return
	}
	if msg.block < 0 {
		m.editedAll(string(text), msg.text)
		return
	}
	b := m.d.Blocks[msg.block]
	if strings.TrimRight(string(text), "\n") == strings.TrimRight(m.d.BlockText(b), "\n") {
		return
	}
	if err := m.d.SetBlock(b, string(text)); err != nil {
		m.status = "edit: " + err.Error()
		return
	}
	m.md = map[string]string{}
	m.dirty = true
	m.status = "edited; enter runs it"
	if err := m.sess.Sync(); err != nil {
		m.status = "edited; " + err.Error()
	}
	if m.opts.AutoSave {
		m.save(false)
	}
}

// view shows the image of the block under the cursor full screen.
func (m *Model) view() tea.Cmd {
	i := m.cur()
	if i < 0 {
		return nil
	}
	link := m.imageOf(i)
	if link == "" {
		m.status = "this block has no image"
		return nil
	}
	img, err := termimg.Load(m.imageRoot(), m.imagePath(link))
	if err != nil {
		m.status = "can't show " + link + ": " + err.Error()
		return nil
	}
	return tea.Exec(&viewer{img: img, protocol: m.opts.Protocol}, func(error) tea.Msg { return ttyBackMsg{} })
}

// imageOf is the image block i made, or saved in the file, or "".
func (m *Model) imageOf(i int) string {
	if b := m.d.Blocks[i]; !m.results[i].Ran && b.HasOutput() {
		cur := b.CurrentOutput()
		return imageLink(saved(m.d.Src[cur.Start:cur.End]))
	}
	if r := m.results[i]; r.Image == "" && run.OutKind(r.Block) == "markdown" {
		// The first image of a Markdown output, such as an octave
		// block's plot.
		return imageLink(string(r.Stdout))
	}
	return m.results[i].Image
}

// typed handles a key while a new block is being typed. Enter appends
// the command to the document as an sh block and runs it; esc cancels.
func (m *Model) typed(k tea.KeyMsg) tea.Cmd {
	switch k.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.typing = false
		m.input.Blur()
		m.input.Reset()
		m.refresh()
		return nil
	case tea.KeyEnter:
		cmd := strings.TrimSpace(m.input.Value())
		m.typing = false
		m.input.Blur()
		m.input.Reset()
		if cmd != "" {
			m.add(cmd)
		}
		m.refresh()
		return nil
	}
	var c tea.Cmd
	m.input, c = m.input.Update(k)
	return c
}

// add appends cmd to the document as an sh block and runs it.
func (m *Model) add(cmd string) {
	b, err := m.d.AppendBlock("sh", cmd)
	if err != nil {
		m.status = "can't add a block: " + err.Error()
		return
	}
	m.sess.Sync()
	m.results = append(m.results, m.sess.Results()[len(m.results):]...)
	m.layout()
	m.dirty = true
	m.moveTo(m.index[b])
	m.start(false)
}

// answer handles a key while a confirm prompt is up. Enter stops, as on
// the command line, since it is the safe choice.
func (m *Model) answer(key string) {
	var a run.Answer
	switch key {
	case "r", "y":
		a = run.Go
	case "k":
		a = run.Skip
	case "o":
		if m.prompt.of != nil {
			return
		}
		m.skipSaved = true
		a = run.Go
		if m.hasOutput(m.index[m.prompt.block]) {
			a = run.Skip
		}
	case "s", "n", "enter", "esc", "ctrl+c", "q":
		a = run.Stop
	default:
		return
	}
	m.prompt.reply <- a
	m.prompt = nil
	m.statusAsking()
}

// start runs the block under the cursor, or with all, it and every
// block after it.
func (m *Model) start(all bool) {
	if m.running {
		m.status = "a block is running; ctrl+c stops it"
		return
	}
	if len(m.nav) == 0 || m.askBeforeRun(func() { m.start(all) }) || m.askSources(func() tea.Cmd { m.start(all); return nil }) {
		return
	}
	i := m.cur()
	ctx, cancel := context.WithCancel(context.Background())
	m.running, m.cancel, m.status = true, cancel, ""
	m.skipSaved = false
	m.statusStarted()
	go func() {
		var err error
		if all {
			err = m.sess.RunFrom(ctx, i)
		} else {
			_, err = m.sess.RunBlock(ctx, i)
		}
		m.events <- runDoneMsg{err: err}
	}()
}

// startSection runs the blocks of the section the block under the
// cursor is in, its subsections included, as a would: the innermost
// heading above the block, down to the next heading of the same or a
// higher level.
func (m *Model) startSection() {
	if m.running {
		m.status = "a block is running; ctrl+c stops it"
		return
	}
	i := m.cur()
	if i < 0 || m.askBeforeRun(m.startSection) || m.askSources(func() tea.Cmd { m.startSection(); return nil }) {
		return
	}
	h, ok := doc.SectionAt(m.d.Headings(), m.d.Blocks[i].Span.Start)
	if !ok {
		m.status = "the block isn't under a heading"
		return
	}
	from, to := m.d.BlocksIn(h.Span)
	ctx, cancel := context.WithCancel(context.Background())
	m.running, m.cancel, m.status = true, cancel, ""
	m.skipSaved = false
	m.statusStarted()
	go func() {
		m.events <- runDoneMsg{err: m.sess.RunRange(ctx, from, to)}
	}()
}

// save writes the results into the file. It won't overwrite changes made
// to the file since it was opened unless force is set.
func (m *Model) save(force bool) {
	if m.opts.Save == nil {
		return
	}
	if m.readOnly() {
		m.status = filepath.Base(m.opts.Run.File) + " is read-only; not saved, W saves as another file"
		return
	}
	if m.diskChanged() && !force {
		m.changed = true
		m.status = "the file changed on disk; press w twice to overwrite it"
		m.forceArm = true
		return
	}
	// Saving the file itself names its unnamed blocks.
	renames, err := run.NameBlocks(m.d, m.results, m.opts.Run)
	if err == nil && len(renames) > 0 {
		err = m.sess.Sync()
	}
	if err == nil {
		err = m.write(m.opts.Run.File)
	}
	if err != nil {
		m.status = "save: " + err.Error()
		return
	}
	if !m.opts.AutoSave {
		m.status = "saved"
	}
	// Earlier runs a lowered or dropped history= let go are worth a
	// word, even when saving says nothing else.
	if m.trimmed != "" {
		m.status = strings.TrimPrefix(m.status+"; "+m.trimmed, "; ")
	}
}

// write saves the document with its results to file, which then is the
// file the TUI watches.
func (m *Model) write(file string) error {
	trimmed := trims(m.d)
	out := render.Markdown(m.d, m.results, m.writeOptions())
	if err := m.opts.Save(file, out); err != nil {
		return err
	}
	m.opts.Audit.Event(audit.EventWrite, audit.Fields{audit.FieldWhat: "document", audit.FieldFile: file})
	if file == m.opts.Run.File {
		// Earlier runs the save dropped take their files along.
		run.TidyHistoryAssets(m.d.Src, out, m.opts.Run)
	}
	if info, err := os.Stat(file); err == nil {
		m.mtime = info.ModTime()
	}
	m.dirty, m.changed = false, false
	m.trimmed = trimmed
	return nil
}

// keepMine answers the file-changed notice by keeping what is shown: the
// next save overwrites the file.
func (m *Model) keepMine() {
	if info, err := os.Stat(m.opts.Run.File); err == nil {
		m.mtime = info.ModTime()
	}
	m.changed = false
	m.dirty = true
	m.status = "kept yours; saving overwrites the file"
}

// named handles a key while the save as prompt is up. Enter saves to the
// file typed, asking again if it is another file that exists, and the
// TUI then follows the new file; esc cancels.
func (m *Model) named(k tea.KeyMsg) tea.Cmd {
	switch k.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.naming = false
		m.saveAs.Blur()
		if m.afterSaveAs != nil {
			m.afterSaveAs, m.roRun = nil, m.opts.Run.File
			m.status = "not run; " + filepath.Base(m.opts.Run.File) + " is read-only, so run again to run without saving"
		}
		m.refresh()
		return nil
	case tea.KeyEnter:
		name := strings.TrimSpace(m.saveAs.Value())
		if name == "" {
			return nil
		}
		name = m.path(name)
		if _, err := os.Stat(name); err == nil && name != m.opts.Run.File && name != m.overwrite {
			m.overwrite = name
			m.status = filepath.Base(name) + " exists; enter again overwrites it"
			m.refresh()
			return nil
		}
		m.naming = false
		m.saveAs.Blur()
		return m.saveTo(name)
	}
	m.overwrite = ""
	var c tea.Cmd
	m.saveAs, c = m.saveAs.Update(k)
	return c
}

// saveTo saves to file and follows it. In another folder, blocks run
// there, so the file is opened again with fresh shells, as mdsh-gui does.
// A run waiting on save as starts once saved, unless the file is opened
// again: then it is left for the user to start.
func (m *Model) saveTo(file string) tea.Cmd {
	defer m.refresh()
	then := m.afterSaveAs
	m.afterSaveAs = nil
	if err := m.write(file); err != nil {
		m.status = "save: " + err.Error()
		return nil
	}
	moved := filepath.Dir(file) != filepath.Dir(m.opts.Run.File)
	m.opts.Run.File = file
	m.status = "saved as " + file
	if moved {
		return func() tea.Msg { return openMsg{file: file} }
	}
	if then != nil {
		then()
	}
	return func() tea.Msg { return savedAsMsg{file: file} }
}

// askSaveAs opens the save as prompt with the file's name in it. then,
// if set, runs once it saves.
func (m *Model) askSaveAs(then func()) tea.Cmd {
	m.naming, m.overwrite, m.afterSaveAs = true, "", then
	m.saveAs.SetValue(m.opts.Run.File)
	m.saveAs.CursorEnd()
	m.refresh()
	return m.saveAs.Focus()
}

// readOnly reports whether the file can't be saved.
func (m *Model) readOnly() bool {
	check := m.opts.Writable
	if check == nil {
		check = writable.Check
	}
	return errors.Is(check(m.opts.Run.File), writable.ErrReadOnly)
}

// askBeforeRun opens save as before a run when autosave would save to a
// read-only file, and reports whether it did; run starts once saved.
// While the front matter doesn't parse it says so and runs nothing.
// Cancelling it means the next run goes ahead without saving.
func (m *Model) askBeforeRun(run func()) bool {
	if m.d.FrontMatterErr != nil {
		m.status = "not run: fix the front matter first"
		if _, ok := m.frontMatterFix(); ok {
			m.status += " (F fixes it)"
		}
		return true
	}
	if !m.opts.AutoSave || m.opts.Save == nil || m.roRun == m.opts.Run.File || !m.readOnly() {
		return false
	}
	m.status = filepath.Base(m.opts.Run.File) + " is read-only; save as another file to run with autosave, esc to not run"
	m.askSaveAs(run)
	return true
}

// hasOutput reports whether block i has output saved, or ran this session.
func (m *Model) hasOutput(i int) bool {
	return m.d.Blocks[i].HasOutput() || m.results[i].Ran
}

// cur is the block index under the cursor, or -1 if there are none.
func (m *Model) cur() int {
	if len(m.nav) == 0 {
		return -1
	}
	return m.nav[m.cursor]
}

func (m *Model) navAt(n int) int {
	if len(m.nav) == 0 {
		return -1
	}
	return m.nav[min(max(n, 0), len(m.nav)-1)]
}

// moveTo puts the cursor on block i and scrolls it into view.
func (m *Model) moveTo(i int) {
	if m.secretShown != i+1 {
		m.secretShown = 0
	}
	for n, b := range m.nav {
		if b == i {
			m.cursor = n
		}
	}
	m.refresh()
	top, bot := m.tops[i], m.bots[i]
	switch {
	case top < m.vp.YOffset:
		m.vp.SetYOffset(top)
	case bot > m.vp.YOffset+m.vp.Height:
		m.vp.SetYOffset(min(top, bot-m.vp.Height))
	}
}

// follow keeps the end of a running block's output in view.
func (m *Model) follow(i int) {
	if bot := m.bots[i]; bot > m.vp.YOffset+m.vp.Height {
		m.vp.SetYOffset(bot - m.vp.Height)
	}
}

func (m *Model) resize(w, h int) {
	if w != m.width {
		m.md = map[string]string{}
	}
	m.width, m.height = w, h
	m.fit()
	if !m.ready {
		m.vp = viewport.New(m.docWidth(), m.vpHeight())
		m.ready = true
	} else {
		m.vp.Width, m.vp.Height = m.docWidth(), m.vpHeight()
	}
	m.refresh()
}

// vpHeight is the height left for the document, under the banner, if
// one shows, and over the footer.
func (m *Model) vpHeight() int {
	return max(m.height-footerLines-m.histHeight()-m.bannerLines(), 1)
}

// bannerLines is how many lines the banners over the document take.
func (m *Model) bannerLines() int {
	n := len(m.fmBanner()) + len(m.srcBanner())
	if m.changed {
		n++
	}
	if m.envBanner() != "" {
		n++
	}
	return n
}

// View draws the document above a status line and a key help line.
func (m *Model) View() string {
	if !m.ready {
		return "loading…"
	}
	view := m.vp.View()
	if m.form != nil {
		view = m.form.view(m.docWidth(), m.vp.Height)
	}
	if m.helping {
		view = m.helpView(m.width, m.vp.Height)
	} else if m.procsOpen {
		view = m.procsView(m.width, m.vp.Height)
	} else if m.showOutline() {
		sep := lipgloss.NewStyle().Foreground(dimCol).Render(strings.TrimSuffix(strings.Repeat("│\n", m.vp.Height), "\n"))
		view = lipgloss.JoinHorizontal(lipgloss.Top, m.outline(m.vp.Height), sep, view)
	}
	if m.hist.open && m.hist.full {
		// History fills the screen, over the file.
		view = m.histView()
	} else if m.hist.open {
		view += "\n" + m.histView()
	}
	view += "\n" + m.footer()
	if b := m.envBanner(); b != "" {
		// One line, cut short to fit: the names it leaves out are in the
		// front matter.
		view = envBannerStyle.Width(m.width).Render(ansi.Truncate(b, m.width-2, "…")) + "\n" + view
	}
	if lines := m.fmBanner(); lines != nil {
		for i := range lines {
			lines[i] = bannerStyle.Width(m.width).Render(ansi.Truncate(lines[i], m.width-2, "…"))
		}
		view = strings.Join(lines, "\n") + "\n" + view
	}
	if lines := m.srcBanner(); lines != nil {
		for i := range lines {
			lines[i] = envBannerStyle.Width(m.width).Render(ansi.Truncate(lines[i], m.width-2, "…"))
		}
		view = strings.Join(lines, "\n") + "\n" + view
	}
	if m.changed {
		view = bannerStyle.Width(m.width).Render("The file changed on disk.  R reload it · M keep yours") + "\n" + view
	}
	return view
}

func (m *Model) footer() string {
	name := m.tilde(m.opts.Run.File)
	state := ""
	if m.dirty {
		state = " " + dirtyStyle.Render("• not saved")
	}
	status := m.status
	if m.running {
		status = "running…"
		if m.runNote != "" {
			status += " · " + m.runNote
		}
	}
	if n := len(m.bg); n > 0 {
		if status != "" {
			status += " · "
		}
		status += fmt.Sprintf("%d in background", n)
	}
	rest := state
	if status != "" {
		rest += "  " + statusStyle.Render(status)
	}
	// A long path gives way to the status: it loses its start.
	if room := max(m.width-lipgloss.Width(rest), 12); len([]rune(name)) > room {
		r := []rune(name)
		name = "…" + string(r[len(r)-room+1:])
	}
	line1 := titleStyle.Render(name) + rest
	var help string
	switch {
	case m.helping:
		help = helpStyle.Render("↑/↓ pick · enter do it · esc close")
	case m.procsOpen:
		help = helpStyle.Render("↑/↓ pick · x kill it and what it started · esc close")
	case m.termBlock != -1 && m.hist.running:
		help = promptStyle.Render("The command runs in History:") + helpStyle.Render(" keys go to it · ctrl+] stops it")
	case m.termBlock >= 0:
		help = promptStyle.Render(m.name(m.d.Blocks[m.termBlock])+" runs in its card:") + helpStyle.Render(" keys go to it · ctrl+] stops it")
	case m.bgFocus >= 0:
		help = promptStyle.Render(m.name(m.d.Blocks[m.bgFocus])+" runs in the background, in its card:") + helpStyle.Render(" keys go to it · ctrl+g leaves it running")
	case m.typing:
		help = m.input.View()
	case m.naming:
		help = m.saveAs.View()
	case m.form != nil && m.formKind == "report":
		help = helpStyle.Render(formHelp + "save · esc cancel")
	case m.form != nil:
		help = helpStyle.Render(formHelp + "apply · esc cancel")
	case m.srcAsk != nil:
		help = promptStyle.Render("Read them in? Remembered for this file.") + helpStyle.Render(" y yes · n run without them · s stop")
	case m.prompt != nil && m.prompt.of != nil && m.prompt.why != "":
		help = promptStyle.Render(fmt.Sprintf("%s depends on %s, which %s. Run it anyway?  [r]un  s[k]ip  [s]top", termsafe.Visible(m.d.Label(m.prompt.of)), termsafe.Visible(m.d.Label(m.prompt.block)), termsafe.Visible(run.OffReason(m.prompt.block, m.prompt.why))))
	case m.prompt != nil && m.prompt.of != nil:
		help = promptStyle.Render(fmt.Sprintf("%s depends on %s, which hasn't run. Run it first?  [r]un  s[k]ip  [s]top", termsafe.Visible(m.d.Label(m.prompt.of)), termsafe.Visible(m.d.Label(m.prompt.block))))
	case m.prompt != nil:
		help = promptStyle.Render(m.name(m.prompt.block)+" is waiting for an answer:") + helpStyle.Render(" r run · k skip · o only blocks without saved output · s stop")
	case m.asking() != nil:
		help = m.askHelp()
	case m.hist.sel != nil:
		help = helpStyle.Render("↑/↓ j/k move the end · g/G first/last · o other end · y enter copy · esc cancel")
	case m.envPick != nil:
		help = m.envHelp()
	case m.hist.focus && m.isLive():
		whose := "the file's shell"
		if m.lterm.env != "" {
			whose = termsafe.Visible(envName(m.lterm.env)) + "'s shell"
		}
		help = helpStyle.Render(whose + ": what runs there goes into the file · ctrl+z, fg, jobs work · ctrl+g back to the file, @ there for another env")
	case m.hist.focus:
		help = helpStyle.Render("shift+↑ select lines · enter run · tab complete · ↑/↓ earlier commands · # adds a note · esc back to the file · ctrl+d close")
	case len(m.nav) > 0 && m.bg[m.cur()]:
		help = helpStyle.Render("? keys · j/k move · enter stop this background block · P processes")
		if m.running {
			help = helpStyle.Render("? keys · j/k move · enter stop this background block · ctrl+c stop the run")
		}
	case m.running:
		help = helpStyle.Render("? keys · j/k move · ctrl+c stop")
	case m.notice != "":
		help = promptStyle.Render(m.notice)
	default:
		help = helpStyle.Render("? keys · j/k move · J/K reorder · u undo · enter run · a from here · s section · i new · h history · P processes · e edit · E edit file · v view · p report · , run options · o outline · C code · O output · w save · W save as · ]/[ tabs · ctrl+t new tab · q " + m.quitWord("q"))
	}
	return truncate(line1, m.width) + "\n" + truncate(help, m.width)
}

const footerLines = 2

// quitWord is what key, q or ctrl+w, does.
func (m *Model) quitWord(key string) string {
	if m.back || key == "ctrl+w" {
		return "close"
	}
	return "quit"
}

// envBanner is the line shown over the document when its front matter
// brings in more than the base set from the environment mdsh started in
// (env.share with ..., or naming variables), or "" when it doesn't.
func (m *Model) envBanner() string {
	if m.d == nil {
		return ""
	}
	return m.d.Options.ShareBanner()
}

// toggleSecret shows the selected block's masked code and output, or
// masks them again.
func (m *Model) toggleSecret() {
	i := m.cur()
	if i < 0 {
		return
	}
	if code, output := m.secret(i); !code && !output {
		m.status = "this block isn't secret"
		return
	}
	if m.secretShown == i+1 {
		m.secretShown = 0
		return
	}
	m.secretShown = i + 1
}
