package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/nvim"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/writable"
)

// watchEvery is how often a tab checks its file for changes on disk.
const watchEvery = 2 * time.Second

// docTab is one tab and the file open in it, if any. Each tab has its own
// notebook and shells, which go with it when it moves to another window.
type docTab struct {
	app *App
	id  int
	// page is the page the tab shows in place of a document's, such as
	// changelogPage or settingsPage, or "". It is set before the tab goes in a window
	// and never changes. A tab with a page has no file and opens none.
	page string
	// at is the part of page a new tab opens at, such as Settings'
	// "about", or "". It too is set before the tab goes in a window.
	at      string
	answers chan run.Answer
	done    chan struct{} // closed when the tab closes

	mu      sync.Mutex
	n       *notebook.Notebook // nil while the start screen shows
	nDone   chan struct{}      // closed when n is replaced or closed
	closing bool               // the user chose to close it
	warned  bool               // file-changed was sent for the file on disk
	fresh   bool               // a file opened and its page hasn't asked about it
	// openHistory is set when a session opened in the tab and its page
	// hasn't asked about it.
	openHistory bool
	view        View         // what the tab shows, for the View menu
	running     bool         // a run started from the tab hasn't returned
	waiting     bool         // a block's program waits for someone (see notebook.Waiting)
	live        []liveEvent  // what the running run has sent so far
	nvim        *nvim.Editor // the source pane's Neovim, if running
	roRun       string       // the read-only file to run without saving
	// events is the event log of the file open in the tab, which
	// reloading keeps and opening another file starts afresh; auditQ
	// takes its new events to sendAudit.
	events *notebook.EventLog
	auditQ chan notebook.AuditEvent
	// asks are the questions running blocks put with mdsh ctl ask and
	// confirm that wait in their cards, by id. mu guards it.
	asks map[string]*pendingAsk
}

// newEvents starts an event log for a file opening in the tab.
func (t *docTab) newEvents() *notebook.EventLog {
	return notebook.NewEventLog(func(e notebook.AuditEvent) {
		select {
		case t.auditQ <- e:
		default:
			// The page sees the gap in Seq and reads the log again.
		}
	})
}

// sendAudit sends the tab's page each new event, as an "audit" event,
// until the tab closes. It runs on its own goroutine, since events are
// logged with the notebook's lock held.
func (t *docTab) sendAudit() {
	for {
		select {
		case <-t.done:
			return
		case e := <-t.auditQ:
			t.emit(EmitAudit, e)
		}
	}
}

// eventLog is the event log of the tab's file, or nil.
func (t *docTab) eventLog() *notebook.EventLog {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.events
}

// askReadOnly reports whether a run of file should first ask for a copy
// to save to: file is read-only and the user hasn't chosen to run it
// without saving.
func (t *docTab) askReadOnly(file string) bool {
	t.mu.Lock()
	skip := t.roRun == file
	t.mu.Unlock()
	return !skip && errors.Is(checkWritable(file), writable.ErrReadOnly)
}

// runReadOnly notes that runs of file go ahead without asking.
func (t *docTab) runReadOnly(file string) {
	t.mu.Lock()
	t.roRun = file
	t.mu.Unlock()
}

// liveEvent is an event sent while a run is going, kept so a tab drawn
// again partway through, as after moving to another window, can catch
// up.
type liveEvent struct {
	Name string `json:"name"`
	Data any    `json:"data"`
}

// tabEvent is an event for one tab. The window passes Data on to that
// tab's page only.
type tabEvent struct {
	Tab  int `json:"mdshTab"`
	Data any `json:"data"`
}

// emit sends an event to this tab's page, in whichever window holds it.
func (t *docTab) emit(name string, data any) {
	t.mu.Lock()
	// A block's questions are kept apart, in asks, since one can wait
	// while no run started from the tab is going.
	if t.running && name != EmitMenu && name != EmitAudit && name != EmitViewImage && name != EmitAsk && name != EmitAskGone && name != EmitMCP && !liveShell(data) {
		t.live = append(t.live, liveEvent{name, data})
	}
	t.mu.Unlock()
	if w := t.window(); w != nil {
		w.win.Emit(name, tabEvent{t.id, data})
	}
}

// liveShell reports whether data is a notebook event of the live History
// pane's shell, which a page drawn again doesn't replay: the shell draws
// its screen again on the next key.
func liveShell(data any) bool {
	e, ok := data.(notebook.Event)
	return ok && e.Block == -1 && (e.Kind == notebook.KindShell || e.Kind == notebook.KindJobs || e.Kind == notebook.KindShellEnv)
}

// window is the window holding the tab, or nil once it has closed.
func (t *docTab) window() *docWindow {
	t.app.mu.Lock()
	defer t.app.mu.Unlock()
	return t.app.tabWindow[t]
}

func (t *docTab) notebook() (*notebook.Notebook, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.n == nil {
		return nil, errNoFile
	}
	return t.n, nil
}

// file is the open file's path, or "".
func (t *docTab) file() string {
	if n, err := t.notebook(); err == nil {
		return n.File()
	}
	return ""
}

// open opens file in this tab, closing the file open in it.
func (t *docTab) open(file string, ro notebook.RunOptions) error {
	// A run of the notebook this one replaces may still be going, or
	// waiting on a question. Once done closes, its questions are answered
	// stop and what it sends no longer reaches the page, which now shows
	// the new notebook.
	done := make(chan struct{})
	abs, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	events := t.eventLog()
	if events == nil || abs != t.file() {
		events = t.newEvents()
	}
	n, err := notebook.Open(file, notebook.Options{
		Run:     ro,
		Events:  events,
		Plugins: t.app.plugins,
		OnEvent: func(e notebook.Event) {
			select {
			case <-done:
			default:
				t.emit(EmitBlock, e)
				// A command typed at the live History pane's prompt
				// changes the file outside a run of the page's: the
				// title shows it, and autosave saves when it ends.
				switch {
				case e.Kind == notebook.KindLive && e.Data == "":
					go t.app.afterLive(t)
				case e.Kind == notebook.KindChanged:
					t.changed()
				case e.Kind == notebook.KindStatus:
					// The title and tab mark a block whose program
					// waits for someone, so only that change redraws
					// them.
					if nb, err := t.notebook(); err == nil {
						if w := nb.Waiting(); w != t.setWaiting(w) {
							t.changed()
						}
					}
				}
			}
		},
		Confirm: func(block int, question string) run.Answer {
			return t.confirm(done, block, question)
		},
		Depend: func(block, of int, question string) run.Answer {
			return t.depend(done, block, of, question)
		},
		// A block's mdsh ctl ask and confirm are asked in its card.
		Ask: func(ctx context.Context, q notebook.Question) (string, run.Answered) {
			return t.askCtl(ctx, done, q)
		},
		// A block's mdsh open (mdsh ctl open) opens the file in a new
		// tab beside this one, or brings forward the tab it is open in.
		Open: func(path string) error {
			return t.app.openBeside(t, path)
		},
		// Asked once per file, and again when its list changes: the
		// answer is remembered, in the same file mdsh and mdsh -i use.
		Sources: t.app.trust.Ask(abs, func(paths []string) run.Answer {
			return t.ask(done, "sources", map[string]any{"files": paths})
		}),
		// The files outside the document's root it may reach, as
		// last answered for this list (see App.AnswerOutside).
		Outside: func(paths []string) bool {
			allow, ok := t.app.outside.Lookup(abs, paths)
			return ok && allow
		},
		// A warning an edit fixed goes stale in the console.
		Resolved: func(file, warning string) { t.app.console.resolve(file, warning) },
		MCP:      t.app.mcpFor(abs),
		Attach: func(c run.Client) bool {
			return t.attach(done, abs, c)
		},
		// Who is attached shows on the tab and in the toolbar.
		OnMCP: func() { go t.mcpChanged() },
	})
	if err != nil {
		return err
	}
	t.mu.Lock()
	old, oldDone, oldEvents := t.n, t.nDone, t.events
	t.n, t.nDone, t.warned, t.events = n, done, false, events
	t.fresh = old == nil || old.File() != n.File()
	t.mu.Unlock()
	if oldDone != nil {
		close(oldDone)
	}
	if old != nil {
		old.Close()
	}
	// The old file's log is done once its shells have ended.
	if oldEvents != events {
		oldEvents.Close()
	}
	t.app.recordEvents(t)
	t.changed()
	t.app.opened(n.File())
	t.emit(EmitOpened, n.File())
	return nil
}

// Tab is a tab as the tab bar draws it.
type Tab struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	File  string `json:"file"`
	// URL is the address of a document the app carries inside it, such
	// as the changelog, for a tab that shows one and has no File. A tab
	// dragged out to another app gives it File, or else URL.
	URL   string `json:"url,omitempty"`
	Dirty bool   `json:"dirty"`
	// Waiting is true while a program on one of the file's terminals
	// waits for someone (see notebook.Waiting): the tab marks it, as
	// the title does.
	Waiting bool `json:"waiting,omitempty"`
	// Page is the page the tab shows, if not a document's.
	Page string `json:"page,omitempty"`
	// ReadOnly is set for a page that can't be edited, such as the
	// changelog.
	ReadOnly bool `json:"readOnly,omitempty"`
	// MCP is set while an assistant may attach to the file through mdsh
	// mcp (Run › Start MCP Server…): the tab shows a plug. MCPClients
	// name the assistants attached now, for the toolbar.
	MCP        bool     `json:"mcp,omitempty"`
	MCPClients []string `json:"mcpClients,omitempty"`
}

func (t *docTab) info() Tab {
	switch t.page {
	case changelogPage:
		return Tab{ID: t.id, Title: "Changelog", URL: changelogURL, Page: t.page, ReadOnly: true}
	case settingsPage:
		return Tab{ID: t.id, Title: "Settings", Page: settingsURL(t.at)}
	case cheatsheetPage:
		return Tab{ID: t.id, Title: "Cheat sheet", URL: cheatsheetURL, Page: t.page, ReadOnly: true}
	}
	n, err := t.notebook()
	if err != nil {
		return Tab{ID: t.id, Title: "Start"}
	}
	tab := Tab{ID: t.id, Title: filepath.Base(n.File()), File: n.File(), Dirty: n.Dirty(), Waiting: n.Waiting(), MCP: n.MCP() != nil}
	for _, c := range n.MCPClients() {
		tab.MCPClients = append(tab.MCPClients, c.Name)
	}
	return tab
}

// setWaiting records whether the tab's file has a program waiting for
// someone, and returns what it was.
func (t *docTab) setWaiting(w bool) (was bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	was, t.waiting = t.waiting, w
	return was
}

// changed redraws the tab's window's tab bar and title, after the tab's
// file or its dirty mark changed.
func (t *docTab) changed() {
	if w := t.window(); w != nil {
		w.changed()
	}
}

// confirm asks the frontend, from the run's goroutine, and waits for
// Answer, or for stale to close: the notebook asking was replaced.
func (t *docTab) confirm(stale <-chan struct{}, block int, question string) run.Answer {
	return t.ask(stale, "confirm", map[string]any{"block": block, "question": question})
}

// depend asks the frontend whether to run block, which block of
// depends on, first, as confirm does.
func (t *docTab) depend(stale <-chan struct{}, block, of int, question string) run.Answer {
	return t.ask(stale, "confirm", map[string]any{"block": block, "of": of, "question": question})
}

// ask sends the frontend a question, as a confirm or sources event
// called name, and waits for Answer. It answers stop itself once the tab
// closes or stale closes.
func (t *docTab) ask(stale <-chan struct{}, name string, q map[string]any) run.Answer {
	select {
	case <-stale:
		return run.Stop
	default:
	}
	t.emit(name, q)
	select {
	case <-stale:
		return run.Stop
	case a := <-t.answers:
		t.mu.Lock()
		live := t.live[:0]
		for _, e := range t.live {
			if e.Name != name {
				live = append(live, e)
			}
		}
		t.live = live
		t.mu.Unlock()
		return a
	case <-t.done:
		return run.Stop
	}
}

// run runs f, a run of the tab's notebook, keeping what it sends for
// Live, and says when it is over with a "ran" event.
func (t *docTab) run(f func() error) error {
	t.mu.Lock()
	t.running, t.live = true, nil
	t.mu.Unlock()
	err := f()
	t.mu.Lock()
	t.running, t.live = false, nil
	t.mu.Unlock()
	t.emit(EmitRan, nil)
	return err
}

// watch tells the frontend once when the file changes on disk, until
// the file is saved or opened again.
func (t *docTab) watch() {
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	for {
		select {
		case <-t.done:
			return
		case <-tick.C:
		}
		t.mu.Lock()
		n, warned := t.n, t.warned
		t.mu.Unlock()
		if n == nil || warned || !n.Changed() {
			continue
		}
		t.mu.Lock()
		t.warned = true
		events := t.events
		t.mu.Unlock()
		events.Event(audit.EventFileChanged, audit.Fields{audit.FieldFile: n.File()})
		t.emit(EmitFileChanged, n.File())
	}
}

// saved notes a save: the file on disk is ours again.
func (t *docTab) saved() {
	t.mu.Lock()
	t.warned = false
	t.mu.Unlock()
	t.changed()
	t.emit(EmitSaved, t.file())
}

// unsaved is the notebook if it has output that isn't saved and the
// user hasn't said to close the tab anyway.
func (t *docTab) unsaved() *notebook.Notebook {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closing || t.n == nil || !t.n.Dirty() {
		return nil
	}
	return t.n
}

// askToSave asks what to do with the tab's unsaved output before it
// closes, and calls then if it may close.
func (t *docTab) askToSave(n *notebook.Notebook, then func()) {
	w := t.window()
	if w == nil {
		return
	}
	t.app.host.Ask(w.win, Question{
		Title:   "Unsaved output",
		Message: fmt.Sprintf("Save the output in %s before closing?", filepath.Base(n.File())),
		Buttons: []Button{
			{Label: "Save", Default: true, Do: func() {
				if err := n.Save(); err != nil {
					t.app.host.ShowError(w.win, err)
					return
				}
				t.letClose()
				then()
			}},
			{Label: "Don't Save", Do: func() {
				t.letClose()
				then()
			}},
			{Label: "Cancel", Cancel: true},
		},
	})
}

// attach asks, in the tab's window, whether the assistant c may attach
// to file, and waits for the answer, or for stale to close or the tab
// to: then the answer is no.
func (t *docTab) attach(stale <-chan struct{}, file string, c run.Client) bool {
	w := t.window()
	if w == nil {
		return false
	}
	answer := make(chan bool, 1)
	t.app.host.Ask(w.win, Question{
		Title:   "Let an assistant attach?",
		Message: run.AttachQuestion(c, filepath.Base(file)),
		Buttons: []Button{
			{Label: "Allow", Do: func() { answer <- true }},
			{Label: "Don't Allow", Default: true, Cancel: true, Do: func() { answer <- false }},
		},
	})
	select {
	case a := <-answer:
		return a
	case <-stale:
	case <-t.done:
	}
	return false
}

func (t *docTab) letClose() {
	t.mu.Lock()
	t.closing = true
	t.mu.Unlock()
}

// shutdown ends the tab's shells once it closes.
func (t *docTab) shutdown() {
	t.mu.Lock()
	n := t.n
	t.n = nil
	select {
	case <-t.done:
	default:
		close(t.done)
	}
	t.mu.Unlock()
	t.stopNvim()
	if n != nil {
		n.Close()
	}
	// After the shells' session.end.
	t.eventLog().Close()
}
