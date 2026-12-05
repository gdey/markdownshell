package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/termsafe"
	"github.com/gdey/markdownshell/termstatus"
)

// The terminal mdsh -i runs in is told what it is doing, with the
// Program Status Protocol (OSC 7501, package termstatus): working while
// a block runs, blocked while a card asks a question, done or error once
// the run ends, and idle again at the next key, since the result has
// been seen then. Options.Status is the tracker, shared by every tab.

// statusAsking tells the terminal what the file waits on: the confirm
// prompt, else the question being asked, else nothing, so the run is
// working again.
func (m *Model) statusAsking() {
	kind, msg, on := m.waitingOn()
	m.notifyWaiting(msg, on)
	st := m.opts.Status
	if st == nil {
		return
	}
	if on == nil {
		st.Unblocked()
		return
	}
	st.Blocked(kind, msg)
}

// waitingOn is what the file waits on, as statusAsking reports it: the
// kind of answer, what is asked, and the prompt or question itself; on
// is nil when nothing is asked.
func (m *Model) waitingOn() (kind termstatus.Kind, msg string, on any) {
	if p := m.prompt; p != nil {
		switch {
		case p.of != nil && p.why != "":
			msg = "Run " + m.d.Label(p.block) + " first, for " + m.d.Label(p.of) + "? It is switched off"
		case p.of != nil:
			msg = "Run " + m.d.Label(p.block) + " first, for " + m.d.Label(p.of) + "?"
		default:
			msg = "Run " + m.d.Label(p.block) + "?"
		}
		return termstatus.Permission, msg, p
	}
	if a := m.asking(); a != nil {
		kind = termstatus.Question
		if a.q.Secret {
			kind = termstatus.Auth
		}
		if a.q.Block == nil {
			return termstatus.Permission, a.q.Text, a
		}
		return kind, m.d.Label(a.q.Block) + ": " + a.q.Text, a
	}
	return "", "", nil
}

// statusStarted tells the terminal a run started, before its first
// block does.
func (m *Model) statusStarted() {
	m.runFailed = false
	m.runStart = time.Now()
	m.opts.Status.Working(termstatus.NoProgress, "")
}

// statusEvent follows the run's events: each block starting, and what
// a block says with mdsh ctl status.
func (m *Model) statusEvent(e run.Event) {
	i, label := m.index[e.Block], m.d.Label(e.Block)
	// What a block says with mdsh ctl status, or in a report on its
	// pipe, is its card's chip while it runs.
	switch e.Kind {
	case run.Status:
		m.ctlRecs[i] = []termstatus.Report{e.Progress.Report()}
	case run.Done:
		delete(m.ctlRecs, i)
		if e.Result.Failed() {
			// For the notification too, so kept without a tracker.
			m.runFailed = true
			m.runFailure = fmt.Sprintf("%s failed, exit %d", label, e.Result.ExitStatus())
		}
	}
	st := m.opts.Status
	if st == nil {
		return
	}
	switch e.Kind {
	case run.Started:
		st.Working(termstatus.NoProgress, label)
	case run.Status:
		if e.Progress.Said() {
			// The block's own state goes up under its name, as a tty
			// block's program's does.
			st.Child(termstatus.Name(label), e.Progress.Report())
			break
		}
		st.Working(e.Progress.Report().Progress, label+": "+e.Progress.Text)
	case run.Done:
		st.ClearChild(termstatus.Name(label))
	}
}

// statusEnded tells the terminal how the run ended.
func (m *Model) statusEnded(err error) {
	st := m.opts.Status
	if st == nil {
		return
	}
	switch {
	case errors.Is(err, context.Canceled):
		// Stopped by the user, who is here.
		st.Idle()
	case err != nil:
		st.Error(err.Error())
	case m.runFailed:
		st.Error(m.runFailure)
	default:
		st.Done("")
	}
}

// statusSeen notes a sign of life from the user: a result on show has
// been seen.
func (m *Model) statusSeen() {
	if st := m.opts.Status; st.Settled() {
		st.Idle()
	}
}

// The programs blocks run report what they are doing too, on the
// terminals mdsh -i draws for them: a tty block's pane, a background tty
// block's, the History pane's shell (env.Terminal.Status, and the
// shell's "status" events). Their records show on the block's card, the
// History bar and the Processes panel, and go up to the terminal mdsh -i
// runs in as children of its own record, so an inbox there reads
// "mdsh › terraform: blocked".

// statusMsg says what the program in p reports changed.
type statusMsg struct{ p *pane }

// onStatus takes a change in what the program in p reports: the records
// are drawn with the block, and sent up under the block's name.
func (m *Model) onStatus(p *pane) {
	key := "tty"
	if i := p.running(); i >= 0 && i < len(m.d.Blocks) {
		key = termstatus.Name(m.d.Label(m.d.Blocks[i]))
	}
	m.forwardStatus(p, key, p.records())
}

// liveStatusKey names the History shell's records for the terminal
// mdsh -i runs in: the History block of the command running, else the
// shell.
func (m *Model) liveStatusKey() string {
	lt := m.lterm
	if lt.cur >= 0 && lt.cur < len(m.d.Blocks) {
		return termstatus.Name(m.d.Label(m.d.Blocks[lt.cur]))
	}
	return "history"
}

// forwardStatus sends recs, what the program in p reports, up to the
// terminal mdsh -i runs in as records under key, and clears those that
// went since last time. nil recs says the program ended.
func (m *Model) forwardStatus(p *pane, key string, recs []termstatus.Report) {
	st := m.opts.Status
	if st == nil {
		return
	}
	had := m.forwarded[p]
	now := map[string]bool{}
	for _, r := range recs {
		id := key
		if r.ID != "" {
			id += "/" + r.ID
		}
		now[id] = true
		st.Child(key, r)
	}
	for id := range had {
		if !now[id] {
			st.ClearChild(id)
		}
	}
	if len(now) == 0 {
		delete(m.forwarded, p)
	} else {
		m.forwarded[p] = now
	}
}

// blockRecords is what the program running in block i's terminal
// reports about itself, or nil.
func (m *Model) blockRecords(i int) []termstatus.Report {
	if m.pane.running() == i {
		return m.pane.records()
	}
	if p := m.bgPanes[i]; p != nil {
		return p.records()
	}
	return m.ctlRecs[i]
}

// blockRecordsByLabel is blockRecords for the block labelled label, as
// the Processes panel names blocks.
func (m *Model) blockRecordsByLabel(label string) []termstatus.Report {
	for i, b := range m.d.Blocks {
		if m.d.Label(b) == label {
			return m.blockRecords(i)
		}
	}
	return nil
}

// statusChip is block i's program status for its header, after the
// running badge: " · working 42% building", " · waiting: permission
// Apply?", or "" with nothing reported.
func (m *Model) statusChip(i int) string {
	recs := m.blockRecords(i)
	words := statusWords(recs)
	if words == "" {
		return ""
	}
	col := runningCol
	switch termstatus.Root(recs).State {
	case termstatus.Error:
		col = failCol
	case termstatus.Done:
		col = okCol
	}
	return tagStyle.Render(" · ") + lipgloss.NewStyle().Foreground(col).Render(words)
}

// statusWords says what a program reports, in words (see
// termstatus.Summary), safe to draw.
func statusWords(recs []termstatus.Report) string {
	return termsafe.Visible(termstatus.Summary(recs))
}
