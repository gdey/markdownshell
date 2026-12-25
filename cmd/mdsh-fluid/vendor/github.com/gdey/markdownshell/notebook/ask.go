package notebook

import (
	"context"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/run"
)

// Question is a question a running block put with mdsh ctl ask or mdsh
// ctl confirm, for the page to ask in the block's card.
type Question struct {
	// ID is the session's id for the question, q1, q2 and so on, as the
	// audit log's ask event records it. Answers name it.
	ID string `json:"id"`
	// Kind is "ask" for mdsh ctl ask and "confirm" for mdsh ctl
	// confirm, which is answered yes or no.
	Kind string `json:"kind"`
	// Block is the index of the block that asked.
	Block int `json:"block"`
	// Text is the question as the block wrote it.
	Text string `json:"text"`
	// Choices, if not empty, are the only answers an ask takes.
	Choices []string `json:"choices,omitempty"`
	// Default, if HasDefault, is the answer enter gives on an empty
	// field, and the one used when nobody answers.
	Default    string `json:"default,omitempty"`
	HasDefault bool   `json:"hasDefault,omitempty"`
	// Secret hides what is typed.
	Secret bool `json:"secret,omitempty"`
}

// Kinds of Question.
const (
	QuestionAsk     = "ask"
	QuestionConfirm = "confirm"
)

// ask passes q, from the control socket's goroutine, to Options.Ask
// with its block as an index.
func (n *Notebook) ask(ctx context.Context, q run.Question) (string, run.Answered) {
	return n.opts.Ask(ctx, n.question(q))
}

// question is q as the page shows it.
func (n *Notebook) question(q run.Question) Question {
	out := Question{ID: q.ID, Kind: QuestionAsk, Block: -1, Text: q.Text, Choices: q.Choices, Default: q.Default, HasDefault: q.HasDefault, Secret: q.Secret}
	if q.Kind == run.AskCtlConfirm {
		out.Kind = QuestionConfirm
	}
	if q.Block != nil {
		out.Block = n.blockIndex(q.Block)
	}
	return out
}

// blockIndex is b's index in the document, or -1.
func (n *Notebook) blockIndex(b *doc.Block) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	if i, ok := n.index[b]; ok {
		return i
	}
	return -1
}

// askFunc is run.Options.Ask: nil, so nobody is asked, when
// Options.Ask is.
func (n *Notebook) askFunc() func(context.Context, run.Question) (string, run.Answered) {
	if n.opts.Ask == nil {
		return nil
	}
	return n.ask
}
