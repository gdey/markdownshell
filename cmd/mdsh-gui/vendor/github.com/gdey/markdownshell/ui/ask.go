package ui

import (
	"context"
	"fmt"
	"slices"

	"github.com/gdey/markdownshell/ctl"
	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/run"
)

// pendingAsk is a question a running block put with mdsh ctl ask or
// confirm, waiting in its card for an answer.
type pendingAsk struct {
	q     notebook.Question
	reply chan askReply // buffered, so a late answer never blocks
}

type askReply struct {
	answer string
	by     run.Answered
}

// askGone is the "ask-gone" event: question ID was withdrawn, because
// its block ended or the run stopped, or was answered in another page.
type askGone struct {
	ID string `json:"id"`
}

// askCtl asks q in its block's card, from the control socket's
// goroutine, and waits for AnswerAsk or NoAnswer. It gives no answer
// once ctx ends with the block, stale closes because the notebook was
// replaced, or the tab closes; the card's question is then taken away.
// There may be one of these at a time with a confirm, which waits on
// the tab's answers; the two are told apart by the question's id.
func (t *docTab) askCtl(ctx context.Context, stale <-chan struct{}, q notebook.Question) (string, run.Answered) {
	p := &pendingAsk{q: q, reply: make(chan askReply, 1)}
	t.mu.Lock()
	if t.asks == nil {
		t.asks = map[string]*pendingAsk{}
	}
	t.asks[q.ID] = p
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.asks, q.ID)
		t.mu.Unlock()
	}()
	t.emit(EmitAsk, q)
	select {
	case r := <-p.reply:
		return r.answer, r.by
	case <-ctx.Done():
	case <-stale:
	case <-t.done:
	}
	t.emit(EmitAskGone, askGone{q.ID})
	return "", run.ByNone
}

// answerAsk answers question id, if it is still waiting.
func (t *docTab) answerAsk(id, answer string, by run.Answered) error {
	t.mu.Lock()
	p := t.asks[id]
	delete(t.asks, id)
	t.mu.Unlock()
	if p == nil {
		return fmt.Errorf("question %s isn't waiting for an answer", id)
	}
	p.reply <- askReply{answer, by}
	// Another page showing the tab takes the question away too.
	t.emit(EmitAskGone, askGone{id})
	return nil
}

// dropAsks gives every waiting question no answer, as stopping the run
// does.
func (t *docTab) dropAsks() {
	t.mu.Lock()
	ids := make([]string, 0, len(t.asks))
	for id := range t.asks {
		ids = append(ids, id)
	}
	t.mu.Unlock()
	for _, id := range ids {
		t.answerAsk(id, "", run.ByNone)
	}
}

// waitingAsks are the questions waiting in cards, as "ask" events, for
// a page drawn partway through, in the order asked.
func (t *docTab) waitingAsks() []liveEvent {
	t.mu.Lock()
	defer t.mu.Unlock()
	qs := make([]notebook.Question, 0, len(t.asks))
	for _, p := range t.asks {
		qs = append(qs, p.q)
	}
	slices.SortFunc(qs, func(a, b notebook.Question) int {
		if len(a.ID) != len(b.ID) {
			return len(a.ID) - len(b.ID)
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	out := make([]liveEvent, len(qs))
	for i, q := range qs {
		out[i] = liveEvent{EmitAsk, q}
	}
	return out
}

// AnswerAsk answers question id, which a running block asked with mdsh
// ctl ask or confirm and which an "ask" event put in its card. A
// confirm takes "yes" or "no"; an ask with choices, one of them.
func (a *App) AnswerAsk(ctx context.Context, id, answer string) error {
	t, err := a.tab(ctx)
	if err != nil {
		return err
	}
	t.mu.Lock()
	p := t.asks[id]
	t.mu.Unlock()
	if p == nil {
		return fmt.Errorf("question %s isn't waiting for an answer", id)
	}
	switch {
	case p.q.Kind == notebook.QuestionConfirm && answer != ctl.Yes && answer != ctl.NoValue:
		return fmt.Errorf("%q isn't yes or no", answer)
	case len(p.q.Choices) > 0 && !slices.Contains(p.q.Choices, answer):
		return fmt.Errorf("%q isn't one of the choices", answer)
	}
	return t.answerAsk(id, answer, run.ByUser)
}

// NoAnswer gives question id no answer, as escape does: the call's
// --default answers, or mdsh ctl exits 4.
func (a *App) NoAnswer(ctx context.Context, id string) error {
	t, err := a.tab(ctx)
	if err != nil {
		return err
	}
	return t.answerAsk(id, "", run.ByNone)
}
