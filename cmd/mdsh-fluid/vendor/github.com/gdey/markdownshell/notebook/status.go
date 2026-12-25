package notebook

import (
	"encoding/json"

	"github.com/gdey/markdownshell/termstatus"
)

// ProgramStatus is what the program on a block's terminal reports it is
// doing (the OSC 7501 program status protocol; see termstatus), as the
// block's card shows it in a chip. It comes in "status" events, whose
// Data is its JSON, or "" when the program's records are gone, and with
// the block's Cell while the block runs on a terminal of its own.
type ProgramStatus struct {
	// State is working, blocked, done, error or idle.
	State string `json:"state"`
	// Kind says what a blocked program waits for: permission, question
	// or auth, when it says.
	Kind string `json:"kind,omitempty"`
	// Progress is how far a working program is, 0 to 100, or -1 when
	// it doesn't say.
	Progress int `json:"progress"`
	// Text is the status in words: "terraform waiting: permission
	// Apply?", "working 42% building", "✓ done".
	Text string `json:"text"`
}

// programStatus is recs as a card shows them, or nil with nothing to
// show.
func programStatus(recs []termstatus.Report) *ProgramStatus {
	text := termstatus.Summary(recs)
	if text == "" {
		return nil
	}
	r := termstatus.Root(recs)
	return &ProgramStatus{State: string(r.State), Kind: string(r.Kind), Progress: r.Progress, Text: text}
}

// statusData is a "status" event's Data for recs.
func statusData(recs []termstatus.Report) string {
	p := programStatus(recs)
	if p == nil {
		return ""
	}
	b, _ := json.Marshal(p)
	return string(b)
}

// waiting reports whether the program recs describe waits for someone.
func waiting(recs []termstatus.Report) bool {
	return termstatus.Root(recs).State == termstatus.Blocked
}

// program, with n.mu held, is what the program on block i's terminal
// reports, or nil: the block runs on no terminal, or its program says
// nothing.
func (n *Notebook) program(i int) *ProgramStatus {
	t := n.bgTerms[i]
	if t == nil {
		t = n.term
	}
	if recs := t.records(i); recs != nil {
		return programStatus(recs)
	}
	return programStatus(n.ctlStatus[i])
}

// ctlRecords is what block i said with mdsh ctl status, or in a report
// on its pipe, while it runs.
func (n *Notebook) ctlRecords(i int) []termstatus.Report {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ctlStatus[i]
}

// Waiting reports whether a program on one of the notebook's terminals,
// a block's or the History pane's, waits for someone: a permission, an
// answer or a sign-in. The window title and tab say so.
func (n *Notebook) Waiting() bool {
	n.mu.Lock()
	terms := make([]*terminal, 0, len(n.bgTerms)+1)
	terms = append(terms, n.term)
	for _, t := range n.bgTerms {
		terms = append(terms, t)
	}
	lv := n.live
	for _, recs := range n.ctlStatus {
		if waiting(recs) {
			n.mu.Unlock()
			return true
		}
	}
	n.mu.Unlock()
	for _, t := range terms {
		t.mu.Lock()
		w := t.block != -1 && waiting(t.recs)
		t.mu.Unlock()
		if w {
			return true
		}
	}
	if lv != nil {
		lv.mu.Lock()
		defer lv.mu.Unlock()
		return waiting(lv.status)
	}
	return false
}
