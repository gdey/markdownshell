package tui

import (
	"github.com/gdey/markdownshell/ctl"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/run"
)

// opViewMsg runs f on the model's loop, where the document and results
// hold still, for an assistant reading the session (see
// run.OperatorOptions.View).
type opViewMsg struct {
	f    func(*doc.Document, []*run.Result)
	done chan struct{}
}

// opView is run.OperatorOptions.View: it runs f on the model's loop and
// waits for it.
func (m *Model) opView(f func(*doc.Document, []*run.Result)) {
	done := make(chan struct{})
	if !m.send(opViewMsg{f: f, done: done}) {
		return
	}
	select {
	case <-done:
	case <-m.done:
	}
}

// attach is run.OperatorOptions.Attach: it asks, on the help line, as a
// block's mdsh ctl confirm is asked, whether c may attach. --yes doesn't
// answer it: only the person can.
func (m *Model) attach(c run.Client) bool {
	// The help line is one line, so the TUI's question is short.
	q := run.Question{ID: "attach", Kind: run.AskCtlConfirm, Text: c.String() + " wants to read this session"}
	reply := make(chan askReply, 1)
	if !m.send(askMsg{q: q, reply: reply}) {
		return false
	}
	select {
	case r := <-reply:
		return r.by == run.ByUser && r.answer == ctl.Yes
	case <-m.done:
		return false
	}
}

// operator readies ro.Operator, if the session lets assistants attach,
// with the TUI's question and view.
func (m *Model) operator(ro *run.Options) {
	if ro.Operator == nil {
		return
	}
	o := *ro.Operator
	o.Attach, o.View = m.attach, m.opView
	ro.Operator = &o
}
