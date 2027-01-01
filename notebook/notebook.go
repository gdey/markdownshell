// Package notebook is the part of mdsh-gui that doesn't need a window:
// it opens a document, runs its blocks in a run.Session and lays the
// document out as cells for the frontend to draw.
package notebook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/env"
	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/rawhtml"
	"github.com/gdey/markdownshell/render"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/termstatus"
)

// Cell is one piece of the document as the frontend draws it: a
// top-level block of prose, or a block the user can run.
type Cell struct {
	// Block is the block's index in the document, or -1 for prose.
	Block int `json:"block"`
	// HTML is the prose, rendered. Empty for a block.
	HTML string `json:"html,omitempty"`
	// Tasks number the task list checkboxes in HTML, in order, for
	// SetTask.
	Tasks []int `json:"tasks,omitempty"`
	// Control is set for a control a plugin draws: a textbox or a
	// choice, which the bundled controls plugin draws in the page, or
	// another plugin's, in its frame.
	Control *ControlCell `json:"control,omitempty"`
	// ID, Lang and Body describe a block.
	ID string `json:"id,omitempty"`
	// Name is how the block is shown: its id, or "line N" when mdsh
	// made the id up; see doc.Document.Label.
	Name string `json:"name,omitempty"`
	Lang string `json:"lang,omitempty"`
	Body string `json:"body,omitempty"`
	// Attrs are the block's attributes other than its id, as written,
	// such as confirm timeout=5m.
	Attrs string `json:"attrs,omitempty"`
	// Depends are the ids of the blocks the block's depends= names, in
	// order, for the lines the rendered view draws between them.
	Depends []string `json:"depends,omitempty"`
	// Output is the block's output, saved or from this session, rendered.
	Output string `json:"output,omitempty"`
	// Spill is set for a block with out=file: the file its output went
	// to, which Output shows a window of.
	Spill *SpillCell `json:"spill,omitempty"`
	// At is when the run that made Output started (RFC 3339, in UTC):
	// this session's run, or the at= saved with the output. Empty when
	// there is no output or it was saved without a time.
	At string `json:"at,omitempty"`
	// Earlier are the block's earlier runs, kept by history=N, newest
	// first.
	Earlier []EarlierRun `json:"earlier,omitempty"`
	// OutputTasks number the task list checkboxes in Output, as Tasks
	// does for HTML.
	OutputTasks []int `json:"outputTasks,omitempty"`
	// Links is true when the block has the links attribute, so the web
	// addresses in Output are made clickable.
	Links bool `json:"links,omitempty"`
	// Secret is set when the block's output may hold a secret: it is
	// marked secret, or its code names a variable mdsh ctl set --secret
	// made. The view masks the output until asked to show it, and with
	// SecretCode, set for the secret attribute, the code too, since only
	// there may the code itself hold one. Copying still works.
	Secret     bool `json:"secret,omitempty"`
	SecretCode bool `json:"secretCode,omitempty"`
	// Ran is true when the block ran this session; Status and Failed say
	// how it went.
	Ran    bool `json:"ran"`
	Status int  `json:"status"`
	Failed bool `json:"failed"`
	// Stale is true when the block ran, but a block its depends= names
	// has run again since, had its run cleared, or is stale itself.
	Stale bool `json:"stale,omitempty"`
	// NoSave is true for a block marked nosave: its output lives in
	// the session, and saving keeps what the file holds after it.
	NoSave bool `json:"nosave,omitempty"`
	// Running is true while a background block is still going; its
	// output and status come in when it ends.
	Running bool `json:"running"`
	// Terminal is true while the block runs in the background on a
	// terminal of its own, which its card shows and keys typed there go
	// to (see TypeBackground).
	Terminal bool `json:"terminal,omitempty"`
	// Program is what the program on the block's terminal reports it is
	// doing, while the block runs on one (see ProgramStatus).
	Program *ProgramStatus `json:"program,omitempty"`
	// Ms is how long the block's last run this session took, in
	// milliseconds, and TimedOut is true when its timeout= ended it.
	Ms       int64 `json:"ms,omitempty"`
	TimedOut bool  `json:"timedOut,omitempty"`
	// Timeout is the block's timeout=, in milliseconds, or 0 when it has
	// none, so a running block can show how close it is.
	Timeout int64 `json:"timeout,omitempty"`
	// Heading is the level of a prose cell that is a heading, 1 to 6;
	// its section runs to the next heading of the same or a higher level.
	Heading int `json:"heading,omitempty"`
	// Title is a heading's text, as it reads.
	Title string `json:"title,omitempty"`
	// SectionFrom and SectionTo are the blocks a heading's section
	// holds, its subsections' included: Blocks[SectionFrom:SectionTo],
	// for RunRange. They are both 0 when no block in it runs.
	SectionFrom int `json:"sectionFrom,omitempty"`
	SectionTo   int `json:"sectionTo,omitempty"`
	// Collapsed is true when the view should open with a block's code, or
	// a heading's section, folded: collapse= holds, or an mdsh:collapse
	// line in the section does. CollapsedOutput is collapse-output='s,
	// else whether the output is longer than the front matter's
	// fold_output, as longOutput says.
	Collapsed       bool `json:"collapsed,omitempty"`
	CollapsedOutput bool `json:"collapsedOutput,omitempty"`
	longOutput      bool
	// OutputLine is the line a block's saved output starts on, counting
	// from 1, or 0 when it has none, for folding it in the source.
	OutputLine int `json:"outputLine,omitempty"`
	// HTTP is set for an http block with a response to show, from this
	// session's run or saved in the file.
	HTTP *HTTPCell `json:"http,omitempty"`
	// Include is set for an include block, whose lines come from a
	// file: the view can drag its range, and show the whole file.
	Include *IncludeCell `json:"include,omitempty"`
	// FirstLine is set on the cell of an include whose lines start past
	// the first, by from=, match= or symbol=: the line in its file the
	// included lines start on, where the code's line
	// numbers count from, so they are the file's.
	FirstLine int `json:"firstLine,omitempty"`
	// From and To are the cell's bytes in the file, output included.
	From int `json:"from"`
	To   int `json:"to"`
	// Line is the line From is on, counting from 1.
	Line int `json:"line"`
	// Movable is set on a top-level block, which can move up and down
	// the document (see MoveBlock), and LastLine is the last line of the
	// block with its output and tape.
	Movable  bool `json:"movable,omitempty"`
	LastLine int  `json:"lastLine,omitempty"`
	// Hidden says why a block, or a tape, that printing leaves out is
	// drawn anyway: show= is false or its mdsh:if section is off, but
	// Run all still runs it. Its code is never drawn folded.
	Hidden string `json:"hidden,omitempty"`
	// Undeletable says why a top-level block can't be deleted: what else
	// in the document uses it, such as another block's depends=. Empty
	// when it can.
	Undeletable string `json:"undeletable,omitempty"`
	// History is set on a top-level block the History pane added,
	// #history-N, which deletes without asking.
	History bool `json:"history,omitempty"`
	// Drop is set when a block or section can be moved to just before
	// the cell, with MoveTo at From.
	Drop bool `json:"drop,omitempty"`
	// DropAfter and DropBefore limit where a movable block, or a
	// heading's section, can be dragged, so no block goes above one its
	// depends= names: only to a cell whose From is above DropAfter and
	// at or above DropBefore. DropAfter is -1 when nothing holds the
	// move up, and DropBefore -1 when nothing holds it down, so the end
	// is fine.
	DropAfter  int `json:"dropAfter"`
	DropBefore int `json:"dropBefore"`
	// Hash is a hash of what the cell's body is drawn from, its prose,
	// or its code, output, earlier runs and HTTP response: two cells with
	// the same hash draw those the same.
	Hash string `json:"hash,omitempty"`
	// CodeLines and OutputLines are how many lines a block's code and
	// output have, for guessing its card's height before its body is
	// drawn.
	CodeLines   int `json:"codeLines,omitempty"`
	OutputLines int `json:"outputLines,omitempty"`
}

// Event is what OnEvent reports while a block runs.
type Event struct {
	// Kind is started, stdout, stderr or done; background when a
	// background block starts, which goes on while other blocks run,
	// with done when it ends; or, for a tty block, terminal (it takes
	// the terminal pane), tty (it showed Bytes there), status (what the
	// program on it reports it is doing: Data is a ProgramStatus as
	// JSON, or "" once the records are gone) and terminal-end.
	// The live History pane (see Live) has Block -1 and kinds shell
	// (its shell showed Bytes), shell-exit, jobs (Data is a JSON list
	// of ShellJob), live (Data is "running" while a command typed at
	// its prompt runs, "" once it ends), status (what the program at
	// its prompt reports, as for a tty block) and changed (what was
	// typed changed the document). KindDrawn, with Block -1, says a
	// plugin finished drawing a fence after the page was laid out.
	Kind  string `json:"kind"`
	Block int    `json:"block"`
	Data  string `json:"data,omitempty"`
	Bytes []byte `json:"bytes,omitempty"`
}

// RunOptions are the per-file choices mdsh takes as flags.
type RunOptions struct {
	// Args are the positional parameters, $1 and on.
	Args []string `json:"args"`
	// Only runs the named block and the earlier blocks in its env chain,
	// like --only.
	Only string `json:"only"`
	// Step asks before every block, like --step.
	Step bool `json:"step"`
	// StopOnError stops at the first failing block, like --stop-on-error.
	StopOnError bool `json:"stopOnError"`
	// Shell overrides the front matter's shell, like --shell.
	Shell string `json:"shell"`
	// Source runs in every shell as it starts, like the files given to
	// mdsh --source. It isn't sent to the window.
	Source string `json:"-"`
	// HistoryRC is a file, such as ~/.zshrc, the shells read as they
	// start while the History pane is on, so the pane can be used as an
	// everyday shell. It isn't sent to the window.
	HistoryRC string `json:"-"`
	// InteractiveShell runs the top-level shell interactively while the
	// History pane is on, so job control works: see
	// run.Options.InteractiveShell. Experimental. It isn't sent to the
	// window.
	InteractiveShell bool `json:"-"`
	// LoginShell, with InteractiveShell, starts it as a login shell.
	LoginShell bool `json:"-"`
}

// Options configure a Notebook.
type Options struct {
	Run RunOptions
	// MCP, if set, lets an assistant attach to the notebook's session
	// through mdsh mcp, with its level, front end and version; the
	// notebook fills in its View, and Attach below as its Attach.
	MCP *run.OperatorOptions
	// Attach is asked, from the control socket's goroutine, whether the
	// assistant client may attach. If it is nil, none may.
	Attach func(client run.Client) bool
	// OnMCP, if set, is called, from the control socket's goroutines,
	// when an assistant attaches or goes (see MCPClients). It must not
	// wait on the notebook.
	OnMCP func()
	// OnEvent, if set, is called as blocks start, write and finish.
	OnEvent func(Event)
	// Confirm is asked before a block marked confirm runs. If it is nil
	// such blocks don't run.
	Confirm func(block int, question string) run.Answer
	// Depend is asked before running block, which block of depends on
	// and which hasn't run in this session. If it is nil, block of
	// doesn't run.
	Depend func(block, of int, question string) run.Answer
	// Ask is asked the questions a running block puts with mdsh ctl
	// ask and mdsh ctl confirm, from the control socket's goroutine,
	// so it may be asked while Confirm or Depend waits. It returns the
	// answer and who gave it, or run.ByNone for no answer; for a
	// confirm the answer is ctl.Yes or ctl.NoValue. ctx ends when the
	// block does, and the question is then withdrawn. If Ask is nil,
	// nobody answers, so the call's --default does, or it exits 4.
	Ask func(ctx context.Context, q Question) (answer string, by run.Answered)
	// Open, if set, opens a markdown file in a new tab, for a block's
	// mdsh ctl open (see run.Options.Open). If it is nil, open exits 6.
	Open func(path string) error
	// Events, if set, gets the audit log of what the notebook's shells
	// and blocks do, and why; see EventLog.
	Events *EventLog
	// Sources is asked before the first shell starts, whether a run's
	// or one started to ask the shell something, as the History pane's
	// prompt is, whether to read in the files the front matter's
	// env.source names (see run.Options.ApproveSources). If it is nil,
	// no shell starts for a document that names any.
	Sources func(paths []string) run.Answer
	// Outside says whether the document may reach the files run.Outside
	// lists, outside its folder, or hidden in it, as the user last
	// answered. It is asked as each session starts, and only the files
	// listed then are let out, so one an edit adds stays in until it is
	// asked about. If it is nil, nothing reaches outside.
	Outside func(paths []string) bool
	// Plugins draws the fences a plugin renders, as pictures, HTML,
	// markdown or text. Nil draws none. The notebook logs its renders
	// to Events.
	Plugins *plugin.Host
	// Resolved, if set, is told of each warning logged for the console
	// that the document no longer has, as logged, after an edit fixes
	// it.
	Resolved func(file, warning string)
}

// Notebook is an open document.
type Notebook struct {
	file string
	opts Options
	// pluginHost is opts.Plugins logging to opts.Events; see plugins.
	pluginOnce sync.Once
	pluginHost *plugin.Host
	draws      pluginDraws
	md         goldmark.Markdown
	term       *terminal
	// live is the History pane as a terminal, on an interactive shell.
	live *live
	// liveCmd is set while a command typed at the live pane's prompt
	// holds the shell; liveCancel stops it, as ctrl+c does. liveEnds
	// are the typed commands that ended while a played block had the
	// session, whose results wait for it.
	liveCmd    bool
	liveCancel func()
	// playing is set while a run start began has the session.
	playing  bool
	liveEnds []liveEnded

	mu sync.Mutex // guards the fields below
	// ctlStatus is what each running block said with mdsh ctl status,
	// or in a report on its pipe, as a record for its card's chip.
	ctlStatus map[int][]termstatus.Report
	// bgTerms are the terminals of the background blocks marked tty
	// still running, by block.
	bgTerms map[int]*terminal
	// bgCols and bgRows are the size SetBackgroundTerminalSize set, or 0.
	bgCols, bgRows int
	d              *doc.Document
	// warned are the document's warnings already logged, without their
	// line numbers, so a warning is logged once, not on every edit.
	warned  map[string]bool
	sess    *run.Session
	results []*run.Result
	// inSource are the results fold has written into d's source, which
	// a later fold rewrites in place rather than pushing them down as
	// earlier runs (see render.Options.InSource).
	inSource map[*run.Result]bool
	index    map[*doc.Block]int
	cancel   context.CancelFunc
	running  bool
	clicked  *doc.Block // the block RunBlock runs, which needs no confirm
	dirty    bool       // output changed since the last save
	stamp    fileStamp  // the file as last read or written
	// bg are the background blocks still running. While nothing else
	// runs, reaper checks on them every reapEvery; reaping is set while
	// it does, and idle tells those waiting for it that it is done.
	bg      map[*doc.Block]bool
	reaping bool
	// asking is set while Prompt asks the shell for its prompt, which
	// takes a moment; idle tells those waiting for it that it is done.
	// Turning the History pane on or running waits for it, rather than
	// failing as a block running would.
	asking bool
	// stops counts calls to Stop, so a run waiting while Prompt asks
	// can tell it was stopped.
	stops int
	// history is set while the History pane is on, and noteEnd is the
	// length of the source when the last note added there ended it, or
	// -1.
	history bool
	noteEnd int
	// reuse is History's reuse setting: see SetHistoryReuse.
	reuse bool
	// histEnv is the env History starts on: see SetHistoryStartEnv.
	histEnv string
	idle    *sync.Cond
	quit    chan struct{}
	// undo and redo are the rendered view's edits, for Undo and Redo.
	undo, redo []change
	// lines is the text's changes as line events, for Edit.
	lines lineLog
	// lay is the layout of the cells the page last attached to, and
	// prose the prose rendered for it by hash, for the file proseFile.
	lay       *cellLayout
	prose     map[string]string
	proseFile string
	// parses are the prose parses of the layout being made, and
	// oldParses those of the one before; see parseProse.
	parses, oldParses map[[16]byte]*proseParse
}

// reapEvery is how often a notebook checks on background blocks while
// nothing else runs.
const reapEvery = 250 * time.Millisecond

// fileStamp is what Changed compares to notice the file changing on
// disk.
type fileStamp struct {
	mod  time.Time
	size int64
}

func stampOf(file string) fileStamp {
	fi, err := os.Stat(file)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{fi.ModTime(), fi.Size()}
}

// Open reads and parses file and readies its envs.
func Open(file string, opts Options) (*Notebook, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	src, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	d, err := doc.ParseWith(src, opts.Plugins.Controls(), opts.Plugins.Runners())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	n := &Notebook{
		file:      abs,
		opts:      opts,
		d:         d,
		index:     map[*doc.Block]int{},
		term:      newTerminal(),
		live:      newLive(),
		bgTerms:   map[int]*terminal{},
		ctlStatus: map[int][]termstatus.Report{},
		bg:        map[*doc.Block]bool{},
		quit:      make(chan struct{}),
		noteEnd:   -1,
		lines:     newLineLog(d.Src),
	}
	n.idle = sync.NewCond(&n.mu)
	n.md = goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParserOptions(n.imageTransformer(), tableTaskTransformer(), n.diagramTransformer()), goldmark.WithRendererOptions(n.diagramRendererOption(), rawhtml.Option(rawhtml.Options{Image: n.rawImage})))
	for i, b := range d.Blocks {
		n.index[b] = i
	}
	n.stamp = stampOf(abs)
	n.logWarnings()
	sess, err := n.newSession(opts.Run)
	if err != nil {
		return nil, err
	}
	n.sess = sess
	n.logStart(whyOpen)
	n.results = append([]*run.Result(nil), sess.Results()...)
	// Copies of an input that disagree, as the warnings logged above
	// say, all take the first's value: a change Undo can take back.
	if src, ok := d.MatchMirrors(); ok {
		if err := n.change("match copies", "", src, nil); err != nil {
			return nil, err
		}
	}
	go n.reaper()
	go n.liveLoop()
	return n, nil
}

func (n *Notebook) newSession(ro RunOptions) (*run.Session, error) {
	return run.NewSession(n.d, run.Options{
		File:        n.file,
		LinkDir:     filepath.Dir(n.file),
		Args:        ro.Args,
		Only:        ro.Only,
		Step:        ro.Step,
		StopOnError: ro.StopOnError,
		Shell:       ro.Shell,
		Source:      n.source(ro),
		Environ:     n.shellEnv(),
		OnEvent:     n.event,
		Confirm:     n.confirm,
		Depend:      n.depend,
		DependOff:   n.dependOff,
		Ask:         n.askFunc(),
		Open:        n.opts.Open,
		Terminal:    n.term.env(n.emit),
		TakeTTY:     n.takeTTY,
		// A background tty block runs in its card while other
		// blocks run.
		BackgroundTerminal: n.backgroundTerminal,
		Mode:               run.ModeInteractive,
		PTY:                n.history,
		Audit:              n.opts.Events.Audit(),
		// Run plugins run their blocks, logging to the file's Events.
		Plugins: n.plugins(),
		// The shell reads the user's rc files itself, so HistoryRC
		// isn't sourced into it (see SetHistory).
		InteractiveShell: ro.InteractiveShell,
		LoginShell:       ro.LoginShell,
		// Nil stays nil: run treats that as nobody to ask.
		ApproveSources: n.opts.Sources,
		AllowedOutside: n.allowedOutside(n.d),
		Operator:       n.operator(),
	})
}

// operator is run.Options.Operator: nil unless Options.MCP lets an
// assistant attach.
func (n *Notebook) operator() *run.OperatorOptions {
	if n.opts.MCP == nil {
		return nil
	}
	o := *n.opts.MCP
	o.Attach, o.OnChange = n.opts.Attach, n.opts.OnMCP
	if o.Attach == nil {
		o.Attach = func(run.Client) bool { return false }
	}
	// Under n.mu, where the document and results change.
	o.View = func(f func(*doc.Document, []*run.Result)) {
		n.mu.Lock()
		defer n.mu.Unlock()
		f(n.d, n.results)
	}
	return &o
}

// SetMCP lets assistants attach to the notebook's session through mdsh
// mcp, with o's level, front end and version, from now on and in the
// sessions that replace it; nil stops, ending those attached. The
// shells keep running either way.
func (n *Notebook) SetMCP(o *run.OperatorOptions) {
	n.mu.Lock()
	n.opts.MCP = o
	sess, op := n.sess, n.operator()
	n.mu.Unlock()
	sess.SetOperator(op)
}

// MCP is the options SetMCP last set, or nil when no assistant may
// attach.
func (n *Notebook) MCP() *run.OperatorOptions {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.opts.MCP
}

// MCPClients are the assistants attached now.
func (n *Notebook) MCPClients() []run.Client {
	n.mu.Lock()
	sess := n.sess
	n.mu.Unlock()
	return sess.Operators()
}

// DisconnectMCP ends the attached assistants. The notebook stays live,
// so one may attach again, after asking.
func (n *Notebook) DisconnectMCP() {
	n.mu.Lock()
	sess := n.sess
	n.mu.Unlock()
	sess.DisconnectOperators()
}

// LiveID is the session's id in its live record, which mdsh mcp finds
// it by, or "" when no assistant may attach.
func (n *Notebook) LiveID() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.sess.LiveID()
}

// Outside lists the files the document's includes and out= name
// outside its folder, or hidden in it: see run.Outside.
func (n *Notebook) Outside() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return run.Outside(n.d, run.Options{File: n.file})
}

// allowedOutside is the files outside the root d, this document or its
// saved copy, may reach, as Options.Outside answers for its list now.
func (n *Notebook) allowedOutside(d *doc.Document) []string {
	if n.opts.Outside == nil {
		return nil
	}
	paths := run.Outside(d, run.Options{File: n.file})
	if len(paths) == 0 || !n.opts.Outside(paths) {
		return nil
	}
	return paths
}

// ErrRestartNeeded is the answer when doing what was asked needs the
// shells to start again, which would lose what blocks set in them, and
// the user hasn't said that's fine.
var ErrRestartNeeded = errors.New("the shells need to start again, which loses the variables, functions and aliases blocks set in them")

// replaceSession, with n.mu held, puts sess in place of n.sess, whose
// shells end, and logs why.
func (n *Notebook) replaceSession(sess *run.Session, why string) {
	n.opts.Events.Event(audit.EventSessionEnd, audit.Fields{audit.FieldReason: why})
	n.closeSession()
	n.sess = sess
	n.logStart(why)
}

// logStart logs that n.sess is ready, and why there is a new one.
func (n *Notebook) logStart(why string) {
	n.opts.Events.Event(audit.EventSessionStart, audit.Fields{audit.FieldReason: why, audit.FieldFile: n.file, audit.FieldShell: n.shell(), audit.FieldTerminal: n.sess.PTY(), audit.FieldLost: why != whyOpen && n.ran()})
}

// environ is the environment blocks run in, and conditions and
// placeholders read: the app's, with $MDSH_MODE interactive.
func environ() []string { return run.WithMode(os.Environ(), run.ModeInteractive) }

// File is the document's absolute path.
func (n *Notebook) File() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.file
}

// RunOptions are the options blocks run with.
func (n *Notebook) RunOptions() RunOptions {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.opts.Run
}

// SetRunOptions changes the options blocks run with. It never starts
// the shells again: new arguments are set in the shells as they are,
// with set --, and --only, step mode and stop on error apply to the
// next run. A new shell, or new files to source, wait for Restart
// Shells, which is up to the user; it reports whether such a change is
// waiting. The output shown so far is kept.
func (n *Notebook) SetRunOptions(ro RunOptions) (waiting bool, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.busy() {
		return false, ErrBusy
	}
	n.waitReap()
	was := n.opts.Run
	if err := n.sess.SetChoices(ro.Only, ro.Step, ro.StopOnError); err != nil {
		return false, err
	}
	if !slices.Equal(ro.Args, was.Args) {
		if err := n.sess.SetArgs(context.Background(), ro.Args); err != nil {
			return false, err
		}
		n.opts.Events.Event(audit.EventArgs, audit.Fields{audit.FieldArgs: ro.Args})
	}
	n.opts.Run = ro
	if ro.Shell != was.Shell || ro.Source != was.Source || ro.HistoryRC != was.HistoryRC || ro.InteractiveShell != was.InteractiveShell || ro.LoginShell != was.LoginShell {
		n.opts.Events.Event(audit.EventRestartNeeded, audit.Fields{audit.FieldReason: whyRunOptions})
		return true, nil
	}
	return false, nil
}

// Dirty reports whether output changed since the file was last saved.
func (n *Notebook) Dirty() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.dirty
}

// Busy reports whether a run is going, so that another run, a save or
// a reload would fail with ErrBusy.
func (n *Notebook) Busy() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.running
}

// Changed reports whether the file changed on disk since it was read or
// last saved.
func (n *Notebook) Changed() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return stampOf(n.file) != n.stamp
}

// Close ends the shells blocks ran in, stopping any block that runs,
// background blocks included.
func (n *Notebook) Close() {
	n.opts.Events.Event(audit.EventSessionEnd, audit.Fields{audit.FieldReason: whyClose})
	n.Stop()
	n.mu.Lock()
	select {
	case <-n.quit:
	default:
		close(n.quit)
	}
	n.waitReap()
	sess := n.sess
	n.mu.Unlock()
	sess.Close()
}

// closeSession ends n.sess, with n.mu held, before it is replaced. A
// background block still running in it is killed and reported through
// event, which takes n.mu, so the session closes on its own goroutine.
func (n *Notebook) closeSession() {
	go n.sess.Close()
}

// reaper checks on background blocks until the notebook closes.
func (n *Notebook) reaper() {
	t := time.NewTicker(reapEvery)
	defer t.Stop()
	for {
		select {
		case <-n.quit:
			return
		case <-t.C:
			n.reap()
		}
	}
}

// reap fills in the results of background blocks that ended, unless a
// run is going, which does that itself before each block.
func (n *Notebook) reap() {
	n.mu.Lock()
	if n.running || n.reaping || len(n.bg) == 0 {
		n.mu.Unlock()
		return
	}
	n.reaping = true
	sess := n.sess
	n.mu.Unlock()

	sess.Reap()

	n.mu.Lock()
	n.reaping = false
	n.idle.Broadcast()
	n.fold()
	n.mu.Unlock()
}

// waitReap waits, with n.mu held, until reap isn't using the session.
func (n *Notebook) waitReap() {
	for n.reaping {
		n.idle.Wait()
	}
}

// waitAsking waits, with n.mu held, while Prompt asks the shell.
func (n *Notebook) waitAsking() {
	for n.asking {
		n.idle.Wait()
	}
}

// busy reports, with n.mu held, whether a block is running, after
// waiting for Prompt to finish asking the shell: that takes a moment
// and isn't a run, so an edit or a save made meanwhile, as right after
// a command typed in the History pane ends, goes through rather than
// failing with ErrBusy.
func (n *Notebook) busy() bool {
	n.waitAsking()
	return n.running
}

func attrsText(info string) string {
	in := doc.SplitInfo(info)
	in.Del("#")
	return strings.Join(in.Tokens, " ")
}

func (n *Notebook) html(md []byte) string {
	var buf bytes.Buffer
	if err := n.md.Convert(md, &buf); err != nil {
		return ""
	}
	return buf.String()
}

// ErrBusy is returned when a run is asked for while one is going.
var ErrBusy = errors.New("a block is running")

// RunBlock runs block i alone, waiting for it to finish. Asking for the
// block to run answers its confirm, so it isn't asked again.
func (n *Notebook) RunBlock(i int) error {
	return n.start(func(ctx context.Context) error {
		n.mu.Lock()
		if i >= 0 && i < len(n.d.Blocks) {
			n.clicked = n.d.Blocks[i]
		}
		n.mu.Unlock()
		defer func() {
			n.mu.Lock()
			n.clicked = nil
			n.mu.Unlock()
		}()
		_, err := n.sess.RunBlock(ctx, i)
		return err
	})
}

// RunFrom runs block i and every block after it, as mdsh does.
func (n *Notebook) RunFrom(i int) error {
	return n.start(func(ctx context.Context) error { return n.sess.RunFrom(ctx, i) })
}

// RunRange runs blocks from up to but not including to, as RunFrom
// runs them; a heading's SectionFrom and SectionTo run its section.
func (n *Notebook) RunRange(from, to int) error {
	return n.start(func(ctx context.Context) error { return n.sess.RunRange(ctx, from, to) })
}

func (n *Notebook) start(f func(context.Context) error) error {
	return n.startRun(f, false)
}

// startRun is start; side says the run doesn't need the shell a command
// typed at the live pane's prompt holds, as a block run in a side shell
// doesn't, so it leaves that command running.
func (n *Notebook) startRun(f func(context.Context) error, side bool) error {
	n.mu.Lock()
	// A Stop while the run waits for the shell to answer a question,
	// such as its prompt, stops the run too, before it starts.
	stops := n.stops
	n.waitAsking()
	if n.stops != stops {
		n.mu.Unlock()
		return nil
	}
	if n.playing || (n.running && !n.liveCmd) {
		n.mu.Unlock()
		return ErrBusy
	}
	if !side {
		// A command typed at the live pane's prompt holds the shell:
		// the run takes over, and the shell stops the command, as
		// ctrl+z would, to run the block, and brings it back after.
		n.liveCmd = false
	}
	// Nothing runs, not even a typed command, with settings mdsh can't
	// read.
	if err := n.d.FrontMatterErr; err != nil {
		n.mu.Unlock()
		return &run.FrontMatterError{Err: err}
	}
	n.waitReap()
	ctx, cancel := context.WithCancel(context.Background())
	n.running, n.cancel, n.playing = true, cancel, true
	n.mu.Unlock()

	err := f(ctx)

	// Typed commands that ended meanwhile get their results now that
	// the session is free.
	n.mu.Lock()
	var sent []func()
	for _, e := range n.liveEnds {
		sent = append(sent, n.finishLive(e))
	}
	n.liveEnds = nil
	n.mu.Unlock()
	for _, done := range sent {
		done()
	}

	n.mu.Lock()
	n.running, n.cancel, n.playing = false, nil, false
	if n.liveCmd {
		// The command the run stopped is back, and holds the shell.
		n.running, n.cancel = true, n.liveCancel
	}
	n.readIncludes()
	if ferr := n.fold(); err == nil {
		err = ferr
	}
	n.mu.Unlock()
	cancel()
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// Stop stops the running block, if any.
func (n *Notebook) Stop() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.stops++
	if n.cancel != nil {
		n.cancel()
	}
}

// StopBackground kills block i if it is running in the background,
// and reports whether it was. Its result comes in as it would have had
// it ended, marked stopped.
func (n *Notebook) StopBackground(i int) bool {
	n.mu.Lock()
	if i < 0 || i >= len(n.d.Blocks) {
		n.mu.Unlock()
		return false
	}
	b, sess := n.d.Blocks[i], n.sess
	n.mu.Unlock()
	return sess.StopBackground(b)
}

// Processes lists the notebook's shells, each with the processes under
// it: blocks running, background blocks, and whatever blocks or the
// History pane left running.
func (n *Notebook) Processes() []env.ShellProcs {
	n.mu.Lock()
	sess := n.sess
	status := map[string]string{}
	for i, recs := range n.ctlStatus {
		if i >= 0 && i < len(n.d.Blocks) {
			status[n.d.Label(n.d.Blocks[i])] = termstatus.Summary(recs)
		}
	}
	for i, t := range n.bgTerms {
		if i >= 0 && i < len(n.d.Blocks) {
			status[n.d.Label(n.d.Blocks[i])] = termstatus.Summary(t.records(i))
		}
	}
	n.mu.Unlock()
	all := sess.Processes()
	var mark func(ps []*env.Proc)
	mark = func(ps []*env.Proc) {
		for _, p := range ps {
			if p.Block != "" {
				p.Status = status[p.Block]
			}
			mark(p.Children)
		}
	}
	for _, sh := range all {
		mark(sh.Children)
	}
	return all
}

// KillProcess kills process pid and what it started, if it runs under
// one of the notebook's shells, and reports whether it did.
func (n *Notebook) KillProcess(pid int) bool {
	n.mu.Lock()
	sess := n.sess
	n.mu.Unlock()
	return sess.KillProcess(pid)
}

// HasOutput reports whether ClearOutputs would take anything out of the
// document: any run's output, a filled output copy or a stored value.
// Once outputs are cleared it is false until a block's output comes in.
func (n *Notebook) HasOutput() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return !bytes.Equal(render.Clear(n.d), n.d.Src)
}

// ClearOutputs takes every run's output out of the document, as
// render.Clear does, and forgets what ran, so the notebook shows no
// output and no statuses, and depends= runs what a block needs again.
// The shells stay as they are, with what blocks set in them: only
// Restart Shells starts them again. Like an edit, it isn't saved until
// Save.
func (n *Notebook) ClearOutputs() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.busy() {
		return ErrBusy
	}
	n.waitReap()
	if err := n.setSource(render.Clear(n.d)); err != nil {
		return err
	}
	n.forgetRuns()
	n.opts.Events.Event(audit.EventOutputsClear, nil)
	return nil
}

// forgetRuns, with n.mu held, drops every block's result from this
// session, as if none had run; include blocks show their files as they
// are now.
func (n *Notebook) forgetRuns() {
	n.sess.ReadIncludes()
	for i, r := range n.sess.Results() {
		if !r.Block.IsInclude() {
			r = &run.Result{Block: r.Block}
			n.sess.SetResult(i, r)
		}
		n.results[i] = r
	}
}

// Restart ends the shells, and any background block still running, and
// starts them again, as if nothing had run, keeping the document as it
// is.
func (n *Notebook) Restart() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.busy() {
		return ErrBusy
	}
	n.waitReap()
	sess, err := n.newSession(n.opts.Run)
	if err != nil {
		return err
	}
	n.replaceSession(sess, whyRestart)
	n.results = append([]*run.Result(nil), sess.Results()...)
	// The new session read the includes again, which may now reach
	// outside the root, or no longer: their fences show what it read.
	return n.fold()
}

// Save writes the output of every block that ran into the file.
func (n *Notebook) Save() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.busy() {
		return ErrBusy
	}
	return n.write(n.file)
}

// SaveAs writes the document with its output to file, which becomes the
// notebook's file. If file is in another folder the shells start again
// there, as they would for a file opened from that folder.
func (n *Notebook) SaveAs(file string) error {
	abs, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.busy() {
		return ErrBusy
	}
	n.waitReap()
	if abs != n.file {
		if err := n.moveAssets(abs); err != nil {
			return err
		}
	}
	if err := n.write(abs); err != nil {
		return err
	}
	moved := filepath.Dir(abs) != filepath.Dir(n.file)
	n.file = abs
	if !moved || n.ran() {
		// The shells stay, in the folder they are in, with what blocks
		// set in them.
		n.sess.SetFile(abs)
		return nil
	}
	// No block has run, so new shells, in the new folder, lose nothing.
	sess, err := n.newSession(n.opts.Run)
	if err != nil {
		return err
	}
	n.replaceSession(sess, whySaveAs)
	return nil
}

// moveAssets readies the output for its new home at file: it copies the
// files in n.file's assets folder (<doc>.assets) to file's, and points
// the output's links into the old folder at the new one. The old folder
// stays, since the old file still links to it.
func (n *Notebook) moveAssets(file string) error {
	from, to := n.file+".assets", file+".assets"
	if err := copyDir(from, to); err != nil {
		return fmt.Errorf("copying %s: %w", filepath.Base(from), err)
	}
	oldLink := filepath.Base(n.file) + ".assets/"
	newLink := filepath.Base(file) + ".assets/"
	for _, r := range n.results {
		if r != nil && strings.HasPrefix(r.Image, oldLink) {
			r.Image = newLink + strings.TrimPrefix(r.Image, oldLink)
		}
	}
	if err := n.fold(); err != nil {
		return err
	}
	// Output saved before this session has no result to change.
	src := n.d.Src
	var out []byte
	last := 0
	for _, b := range n.d.Blocks {
		if !b.HasOutput() {
			continue
		}
		out = append(out, src[last:b.Output.Start]...)
		out = append(out, bytes.ReplaceAll(src[b.Output.Start:b.Output.End], []byte("]("+oldLink), []byte("]("+newLink))...)
		last = b.Output.End
	}
	out = append(out, src[last:]...)
	if bytes.Equal(out, src) {
		return nil
	}
	if err := n.d.SetSource(out); err != nil {
		return err
	}
	return n.sync()
}

// copyDir copies the files in from, and in its folders, to to. It does
// nothing if from doesn't exist.
func copyDir(from, to string) error {
	if _, err := os.Stat(from); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
}

func (n *Notebook) write(file string) error {
	renames, err := run.NameBlocks(n.d, n.results, run.Options{File: n.file})
	if err != nil {
		return err
	}
	if len(renames) > 0 {
		if err := n.sync(); err != nil {
			return err
		}
	}
	if err := n.fold(); err != nil {
		return err
	}
	var before []byte
	if file == n.file {
		before, _ = os.ReadFile(file)
	}
	if err := os.WriteFile(file, n.d.Src, 0o644); err != nil {
		return err
	}
	// Earlier runs cleared since the last save take their files along.
	if before != nil {
		run.TidyHistoryAssets(before, n.d.Src, run.Options{File: n.file})
	}
	n.dirty = false
	n.stamp = stampOf(file)
	return nil
}

// fold writes the results into the document's source, as saving will, so
// the source pane shows the output as soon as a run ends. No block
// changes, so every result stays.
// readIncludes reads the include blocks' files again, since the run may
// have written them, as a block saving an image an include shows.
func (n *Notebook) readIncludes() {
	n.sess.ReadIncludes()
	for i, r := range n.sess.Results() {
		if r.Block.IsInclude() {
			n.results[i] = r
		}
	}
}

func (n *Notebook) fold() error {
	n.warnTrims()
	out := render.Markdown(n.d, n.results, render.Options{WriteBack: true, Env: environ(), InSource: func(r *run.Result) bool { return n.inSource[r] }})
	n.inSource = map[*run.Result]bool{}
	for _, r := range n.results {
		if r != nil && r.Ran {
			n.inSource[r] = true
		}
	}
	if bytes.Equal(out, n.d.Src) {
		return nil
	}
	// Earlier runs that fell past their block's cap take their files
	// along.
	run.TidyHistoryAssets(n.d.Src, out, run.Options{File: n.file})
	if err := n.d.SetSource(out); err != nil {
		return err
	}
	return n.sync()
}

// event runs on the run's goroutine.
func (n *Notebook) event(e run.Event) {
	n.mu.Lock()
	i, ok := n.index[e.Block]
	if !ok {
		// A block edited away, whose background run a closing session
		// reports as killed.
		delete(n.bg, e.Block)
		n.mu.Unlock()
		return
	}
	background := e.Block.Attrs.Has("background")
	var said, ended bool
	switch {
	case e.Kind == run.Done:
		n.results[i] = e.Result
		if !e.Block.NoSave() {
			n.dirty = true
		}
		delete(n.bg, e.Block)
		_, ended = n.ctlStatus[i]
		delete(n.ctlStatus, i)
	case e.Kind == run.Started && background:
		n.bg[e.Block] = true
	case e.Kind == run.Status:
		// What the block says with mdsh ctl status, or in a report on
		// its pipe, is its card's chip while it runs.
		n.ctlStatus[i] = []termstatus.Report{e.Progress.Report()}
		said = true
	}
	n.mu.Unlock()
	if n.opts.OnEvent == nil {
		return
	}
	if said {
		n.opts.OnEvent(Event{Kind: KindStatus, Block: i, Data: statusData(n.ctlRecords(i))})
		return
	}
	if ended {
		n.opts.OnEvent(Event{Kind: KindStatus, Block: i})
	}
	kind := map[run.EventKind]string{run.Started: KindStarted, run.Stdout: KindStdout, run.Stderr: KindStderr, run.Done: KindDone}[e.Kind]
	if e.Kind == run.Started && background {
		kind = KindBackground
	}
	if kind == "" {
		return
	}
	n.opts.OnEvent(Event{Kind: kind, Block: i, Data: string(e.Data)})
}

func (n *Notebook) depend(dep, b *doc.Block) run.Answer {
	if n.opts.Depend == nil {
		return run.Stop
	}
	n.mu.Lock()
	i, of := n.index[dep], n.index[b]
	n.mu.Unlock()
	q := fmt.Sprintf("%s depends on this block, which hasn't run yet. Run it first?", n.d.Label(b))
	if c := dep.Attrs["confirm"]; c != "" {
		// Run answers dep's own confirm too, so its question is asked
		// here, not a milder one.
		q = fmt.Sprintf("%s depends on this block, which hasn't run yet. It asks: %s Run it first?", n.d.Label(b), c)
	}
	return n.opts.Depend(i, of, q)
}

// dependOff asks about dep, a block b depends on that is marked skip
// or whose run= is false, with Depend and a question that says so.
// Skip goes on as if it had run.
func (n *Notebook) dependOff(dep, b *doc.Block, why string) run.Answer {
	if n.opts.Depend == nil {
		return run.Skip
	}
	n.mu.Lock()
	i, of := n.index[dep], n.index[b]
	n.mu.Unlock()
	q := fmt.Sprintf("%s depends on this block, which %s. Run it anyway? Skip goes on as if it had run.", n.d.Label(b), run.OffReason(dep, why))
	return n.opts.Depend(i, of, q)
}

func (n *Notebook) confirm(b *doc.Block) run.Answer {
	n.mu.Lock()
	clicked := n.clicked == b
	n.mu.Unlock()
	if clicked {
		return run.Go
	}
	if n.opts.Confirm == nil {
		return run.Stop
	}
	q := b.Attrs["confirm"]
	if q == "" {
		q = "Run this block?"
	}
	n.mu.Lock()
	i := n.index[b]
	n.mu.Unlock()
	return n.opts.Confirm(i, q)
}

// Reload reads the file from disk again, dropping output not saved and
// the edits Undo would take back. The shells stay as they are, with what
// blocks set in them. A change to the front matter's shell, or to what
// the shells share or source, which are fixed when they start, waits
// for Restart Shells; Reload reports whether one is waiting.
func (n *Notebook) Reload() (waiting bool, err error) {
	src, err := os.ReadFile(n.File())
	if err != nil {
		return false, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.busy() {
		return false, ErrBusy
	}
	n.waitReap()
	n.waitAsking()
	shell, env := n.shell(), n.d.Options.Env
	if err := n.d.SetSource(src); err != nil {
		return false, fmt.Errorf("%s: %w", n.file, err)
	}
	n.opts.Events.Event(audit.EventFileReload, audit.Fields{audit.FieldFile: n.file})
	n.undo, n.redo, n.noteEnd = nil, nil, -1
	if err := n.sync(); err != nil {
		return false, err
	}
	// What ran this session goes, as when the file is opened.
	n.forgetRuns()
	n.dirty = false
	n.stamp = stampOf(n.file)
	if shell != n.shell() || !reflect.DeepEqual(env, n.d.Options.Env) {
		n.opts.Events.Event(audit.EventRestartNeeded, audit.Fields{audit.FieldReason: whyReload})
		return true, nil
	}
	return false, nil
}

// Kill ends the shell the running block runs in, at once, as when a
// stopped block won't stop and the user says to. What blocks set there
// is gone; the next block in that env starts a new shell. It reports
// whether a block was running.
func (n *Notebook) Kill() bool {
	n.mu.Lock()
	sess := n.sess
	n.mu.Unlock()
	return sess.Kill()
}

// ran reports, with n.mu held, whether a block has run in the shells,
// so starting them again would lose what it set.
func (n *Notebook) ran() bool {
	for _, r := range n.results {
		if r != nil && r.Ran && run.UsesShell(r.Block) {
			return true
		}
	}
	return false
}
