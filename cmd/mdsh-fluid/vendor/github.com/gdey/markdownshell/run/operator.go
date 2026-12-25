package run

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gdey/markdownshell/ctl"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/env"
	"github.com/gdey/markdownshell/live"
)

// Level is the most a session lets an operator do: an assistant
// attached through mdsh mcp. See docs/mcp/design.md.
type Level string

const (
	// LevelRead lets an operator read the document, outputs, envs,
	// variables and status. It is the default.
	LevelRead Level = "read"
	// LevelRun adds running and stopping blocks.
	LevelRun Level = "run"
	// LevelAnswer adds answering the session's questions.
	LevelAnswer Level = "answer"
)

// ParseLevel reads a level as --mcp and the settings take it. "" is
// LevelRead.
func ParseLevel(s string) (Level, error) {
	switch Level(s) {
	case "", LevelRead:
		return LevelRead, nil
	case LevelRun, LevelAnswer:
		return "", fmt.Errorf("level %q is not built yet; only read is", s)
	}
	return "", fmt.Errorf("level %q is not one of read, run or answer", s)
}

// Client is who asked to attach: the name the assistant's program
// gave and the bridge's pid.
type Client struct {
	Name string
	PID  int
}

// String is how a question names the client: its name and pid.
func (c Client) String() string {
	name := strings.TrimSpace(c.Name)
	if name == "" {
		name = "An assistant"
	}
	return fmt.Sprintf("%s (pid %d)", name, c.PID)
}

// AttachQuestion is what a front end asks its person when client says
// hello.
func AttachQuestion(c Client, file string) string {
	return fmt.Sprintf("%s wants to attach to %s over mdsh mcp. It can read the blocks, their output, the shells' variables and what is running; it can't change or run anything. Allow it?", c, file)
}

// OperatorOptions let an assistant attach to the session over the
// control socket. See docs/mcp/design.md.
type OperatorOptions struct {
	// Level is the most an operator may do.
	Level Level
	// Front is the front end, for the live record: live.FrontCLI,
	// FrontTUI, FrontGUI or FrontServe.
	Front string
	// Version is mdsh's version, for the live record.
	Version string
	// OnChange, if set, is called when an assistant attaches or is
	// disconnected, from the control socket's goroutines, so a front end
	// can show who is attached (Session.Operators).
	OnChange func()
	// Attach is asked, from the control socket's goroutine, when a
	// bridge says hello; false refuses it. Nil lets every bridge in, as
	// for a CLI run, where --mcp already said yes.
	Attach func(Client) bool
	// View calls f with the document and the results as the front end
	// has them, while neither changes, as under the front end's lock or
	// on its loop. It is called from the control socket's goroutines,
	// never from inside OnEvent or another hook. Nil reads the
	// session's own document and the results its events reported, which
	// is right only for a run whose document doesn't change, such as a
	// CLI run.
	View func(f func(d *doc.Document, results []*Result))
}

// operator is the session's side of attached assistants: the live
// record, the operators' tokens, their event streams and what the
// running blocks have written so far.
type operator struct {
	mu sync.Mutex
	// opts is nil while the session isn't live.
	opts  *OperatorOptions
	entry *live.Entry
	// tokens are the attached operators, by token, and n counts them.
	tokens map[string]*operatorCaller
	n      int
	subs   map[*opSub]bool
	seq    uint64
	// live is what each running block wrote so far, and its progress.
	live map[*doc.Block]*liveRun
	// done is each block's last result as its Done event reported it,
	// for a View that is nil.
	done map[*doc.Block]*Result
}

// liveRun is a running block as an operator sees it.
type liveRun struct {
	start          time.Time
	stdout, stderr bytes.Buffer
	progress       *Progress
}

// operatorCaller is who an operator's token was issued to.
type operatorCaller struct {
	client Client
	level  Level
	token  string
	n      int // the order it attached in
}

// Detached has the socket answer an operator's calls on goroutines of
// their own.
func (*operatorCaller) Detached() {}

// opSub is an open events call.
type opSub struct {
	ch chan OpEvent
}

// OpEvent is one line of an operator's events call.
type OpEvent struct {
	// Seq counts the session's events, from 1. A gap means the stream
	// fell behind and dropped some: read the state again.
	Seq uint64 `json:"seq"`
	// Kind is started, done, status, question, answered, changed or
	// vars.
	Kind string `json:"kind"`
	// Block is the block's id, for started, done, status and a
	// question about a block.
	Block string `json:"block,omitempty"`
	// Status, Failed and Running are set for done.
	Status  int  `json:"status,omitempty"`
	Failed  bool `json:"failed,omitempty"`
	Running bool `json:"running,omitempty"`
	// Text is the status line, or the question.
	Text string `json:"text,omitempty"`
	// Question is the question's id, for question and answered.
	Question string `json:"question,omitempty"`
}

// startOperator readies the session's operator side, and makes it
// live if Options.Operator is set.
func (s *Session) startOperator() {
	s.op = &operator{subs: map[*opSub]bool{}, tokens: map[string]*operatorCaller{}, live: map[*doc.Block]*liveRun{}, done: map[*doc.Block]*Result{}}
	if s.opts.Operator != nil {
		s.SetOperator(s.opts.Operator)
	}
}

// SetOperator lets assistants attach to the session with o, writing its
// live record, or, with o nil, stops: the record goes, and every
// attached operator's token and events stream end. A session that was
// live and is set again keeps its record and its operators, with o's
// level and hooks from now on. It is safe to call while blocks run.
func (s *Session) SetOperator(o *OperatorOptions) {
	op := s.op
	if o == nil {
		op.mu.Lock()
		entry := op.entry
		op.opts, op.entry = nil, nil
		op.mu.Unlock()
		entry.Remove()
		s.DisconnectOperators()
		return
	}
	c := *o
	op.mu.Lock()
	was := op.opts
	op.opts = &c
	if was == nil && c.View == nil {
		// The results so far, for a view built from events.
		for _, r := range s.results {
			if _, ok := op.done[r.Block]; !ok {
				op.done[r.Block] = copyResult(r)
			}
		}
	}
	entry := op.entry
	op.mu.Unlock()
	if s.ctl == nil || s.ctl.srv == nil {
		return
	}
	if entry != nil {
		entry.Update(func(r *live.Record) { r.Level, r.Front = string(c.Level), c.Front })
		return
	}
	entry, err := live.Register(live.Record{
		Socket:  s.ctl.srv.Path(),
		File:    absFile(s.opts.File),
		Front:   c.Front,
		Level:   string(c.Level),
		Version: c.Version,
	})
	if err != nil {
		return
	}
	op.mu.Lock()
	if op.opts == nil || op.entry != nil {
		// Stopped, or started again, meanwhile.
		op.mu.Unlock()
		entry.Remove()
		return
	}
	op.entry = entry
	op.mu.Unlock()
}

// options is the operator options now, or nil when the session isn't
// live.
func (o *operator) options() *OperatorOptions {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.opts
}

// Operators are the assistants attached now, in the order they
// attached.
func (s *Session) Operators() []Client {
	if s == nil || s.op == nil {
		return nil
	}
	s.op.mu.Lock()
	defer s.op.mu.Unlock()
	var out []*operatorCaller
	for _, oc := range s.op.tokens {
		out = append(out, oc)
	}
	slices.SortFunc(out, func(a, b *operatorCaller) int { return int(a.n - b.n) })
	clients := make([]Client, len(out))
	for i, oc := range out {
		clients[i] = oc.client
	}
	return clients
}

// DisconnectOperators ends every attached operator: its token stops
// working and its events stream closes. The session stays live, so an
// assistant may say hello again, and is asked about again.
func (s *Session) DisconnectOperators() {
	op := s.op
	op.mu.Lock()
	tokens := op.tokens
	op.tokens = map[string]*operatorCaller{}
	for sub := range op.subs {
		close(sub.ch)
		delete(op.subs, sub)
	}
	op.mu.Unlock()
	if s.ctl != nil && s.ctl.srv != nil {
		for t := range tokens {
			s.ctl.srv.Revoke(t)
		}
	}
	if len(tokens) > 0 {
		s.opChanged()
	}
}

// opChanged tells the front end that the attached operators changed.
func (s *Session) opChanged() {
	if o := s.op.options(); o != nil && o.OnChange != nil {
		o.OnChange()
	}
}

func absFile(file string) string {
	if file == "" {
		return ""
	}
	if abs, err := filepathAbs(file); err == nil {
		return abs
	}
	return file
}

// LiveID is the session's id in its live record, or "" when it isn't
// live.
func (s *Session) LiveID() string {
	if s == nil || s.op == nil {
		return ""
	}
	s.op.mu.Lock()
	e := s.op.entry
	s.op.mu.Unlock()
	if e == nil {
		return ""
	}
	return e.Record().ID
}

// stopOperator removes the live record and ends the operators, as the
// session closes.
func (s *Session) stopOperator() { s.SetOperator(nil) }

// opRenamed updates the live record after SetFile.
func (s *Session) opRenamed() {
	s.op.mu.Lock()
	e := s.op.entry
	s.op.mu.Unlock()
	if e == nil {
		return
	}
	file := absFile(s.opts.File)
	e.Update(func(r *live.Record) { r.File = file })
}

// copyResult is a copy of r that later changes to r don't reach.
func copyResult(r *Result) *Result {
	if r == nil {
		return nil
	}
	c := *r
	c.Stdout = slices.Clone(r.Stdout)
	c.Stderr = slices.Clone(r.Stderr)
	return &c
}

// opEvent tells the operators' streams about e, and keeps what a
// running block writes.
func (s *Session) opEvent(e Event) {
	o := s.op
	if o == nil {
		return
	}
	o.mu.Lock()
	if o.opts == nil {
		o.mu.Unlock()
		return
	}
	var ev *OpEvent
	switch e.Kind {
	case Started:
		o.live[e.Block] = &liveRun{start: time.Now()}
		ev = &OpEvent{Kind: "started", Block: e.Block.ID}
	case Stdout, Stderr:
		if lr := o.live[e.Block]; lr != nil {
			if e.Kind == Stdout {
				lr.stdout.Write(e.Data)
			} else {
				lr.stderr.Write(e.Data)
			}
		}
	case Status:
		if lr := o.live[e.Block]; lr != nil && e.Progress != nil {
			p := *e.Progress
			lr.progress = &p
		}
		if e.Progress != nil {
			id := ""
			if e.Block != nil {
				id = e.Block.ID
			}
			ev = &OpEvent{Kind: "status", Block: id, Text: e.Progress.Text}
		}
	case Done:
		if e.Result != nil {
			if o.opts.View == nil {
				o.done[e.Block] = copyResult(e.Result)
			}
			if !e.Result.Running {
				delete(o.live, e.Block)
			}
			ev = &OpEvent{Kind: "done", Block: e.Block.ID, Status: e.Result.ExitStatus(), Failed: e.Result.Failed(), Running: e.Result.Running}
		}
	}
	o.mu.Unlock()
	if ev != nil {
		s.opSend(*ev)
	}
}

// opSend sends ev to every open events call. A stream that has fallen
// behind drops it; the gap in Seq says so.
func (s *Session) opSend(ev OpEvent) {
	o := s.op
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seq++
	ev.Seq = o.seq
	for sub := range o.subs {
		select {
		case sub.ch <- ev:
		default:
		}
	}
}

// view calls f with the document and results, as OperatorOptions.View
// says.
func (s *Session) view(f func(d *doc.Document, results []*Result)) {
	if o := s.op.options(); o != nil && o.View != nil {
		o.View(f)
		return
	}
	s.op.mu.Lock()
	results := make([]*Result, len(s.d.Blocks))
	for i, b := range s.d.Blocks {
		if r := s.op.done[b]; r != nil {
			results[i] = r
		} else {
			results[i] = &Result{Block: b}
		}
	}
	s.op.mu.Unlock()
	f(s.d, results)
}

// hello answers an operator's hello: the person is asked, and on yes
// the bridge gets a token of its own.
func (s *Session) hello(raw json.RawMessage) ctl.Response {
	o := s.op.options()
	if o == nil {
		return ctl.Refuse("hello: this session doesn't let assistants attach; start it with --mcp")
	}
	var a ctl.HelloArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return ctl.Refuse("hello: %v", err)
	}
	c := Client{Name: a.Client, PID: a.PID}
	if o.Attach != nil && !o.Attach(c) {
		return ctl.Refuse("hello: the person running mdsh said no")
	}
	oc := &operatorCaller{client: c, level: o.Level}
	s.op.mu.Lock()
	if s.op.opts == nil {
		// Stopped while the person was asked.
		s.op.mu.Unlock()
		return ctl.Refuse("hello: this session stopped letting assistants attach")
	}
	oc.token = s.ctl.srv.Issue(oc)
	s.op.n++
	oc.n = s.op.n
	s.op.tokens[oc.token] = oc
	s.op.mu.Unlock()
	s.opChanged()
	data, _ := json.Marshal(ctl.HelloReply{Token: oc.token, Level: string(oc.level), File: absFile(s.opts.File), Front: o.Front})
	return ctl.Done(string(data))
}

// handleOperator answers a call from an attached operator.
func (s *Session) handleOperator(oc *operatorCaller, req ctl.Request) ctl.Response {
	switch req.Cmd {
	case ctl.CmdEvents:
		return s.opEvents(oc)
	case ctl.CmdDocument:
		var a DocumentArgs
		if err := unmarshalArgs(req.Args, &a); err != nil {
			return ctl.Refuse("document: %v", err)
		}
		return jsonDone(s.Document(a))
	case ctl.CmdOutput:
		var a OutputArgs
		if err := unmarshalArgs(req.Args, &a); err != nil {
			return ctl.Refuse("output: %v", err)
		}
		out, err := s.Output(a)
		if err != nil {
			return ctl.Refuse("output: %v", err)
		}
		return jsonDone(out)
	case ctl.CmdEnv:
		var a EnvArgs
		if err := unmarshalArgs(req.Args, &a); err != nil {
			return ctl.Refuse("env: %v", err)
		}
		out, err := s.EnvNow(a)
		if errors.Is(err, ErrBusy) {
			return ctl.Response{Error: "env: " + err.Error(), Code: ctl.Busy}
		}
		if err != nil {
			return ctl.Refuse("env: %v", err)
		}
		return jsonDone(out)
	case ctl.CmdVars:
		return jsonDone(s.VarsNow())
	case ctl.CmdStatus:
		return jsonDone(s.StatusNow())
	}
	return ctl.Refuse("unknown command %q", req.Cmd)
}

func unmarshalArgs(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, v)
}

func jsonDone(v any) ctl.Response {
	data, err := json.Marshal(v)
	if err != nil {
		return ctl.Refuse("%v", err)
	}
	return ctl.Done(string(data))
}

// opEvents opens oc's events stream. When it closes, oc's token stops
// working, so a bridge that exits takes its access with it.
func (s *Session) opEvents(oc *operatorCaller) ctl.Response {
	sub := &opSub{ch: make(chan OpEvent, 256)}
	srv := s.ctl.srv
	s.op.mu.Lock()
	s.op.subs[sub] = true
	s.op.mu.Unlock()
	resp := ctl.Done("")
	resp.Stream = func(send func(any) error, closed <-chan struct{}) {
		defer func() {
			s.op.mu.Lock()
			delete(s.op.subs, sub)
			_, attached := s.op.tokens[oc.token]
			delete(s.op.tokens, oc.token)
			s.op.mu.Unlock()
			srv.Revoke(oc.token)
			if attached {
				s.opChanged()
			}
		}()
		for {
			select {
			case <-closed:
				return
			case ev, ok := <-sub.ch:
				if !ok || send(ev) != nil {
					return
				}
			}
		}
	}
	return resp
}

// ErrBusy is an operator's read that can't be done while a block runs
// where it would read, such as an env's variables while a block runs
// in its shell.
var ErrBusy = errors.New("busy: a block is running in that shell; ask again when it ends")

// DocumentArgs are the arguments to document.
type DocumentArgs struct {
	// NoCode leaves the blocks' code out, for a big file.
	NoCode bool `json:"no_code,omitempty"`
}

// DocumentInfo is the document as the session has it.
type DocumentInfo struct {
	File string `json:"file"`
	// SHA256 is the hash of the file on disk, and Differs is set when
	// the session's copy isn't what the file holds.
	SHA256      string `json:"sha256,omitempty"`
	Differs     bool   `json:"differs"`
	FrontMatter string `json:"front_matter,omitempty"`
	// FrontMatterError is why the front matter doesn't parse.
	FrontMatterError string      `json:"front_matter_error,omitempty"`
	Shell            string      `json:"shell,omitempty"`
	Share            []string    `json:"share,omitempty"`
	Source           []string    `json:"source,omitempty"`
	Blocks           []BlockInfo `json:"blocks"`
	// Text is the document's source, with secret blocks' code and
	// output, and the output of blocks naming a secret variable,
	// replaced by ***.
	Text string `json:"text,omitempty"`
}

// BlockInfo is one block of DocumentInfo.
type BlockInfo struct {
	Index   int      `json:"index"`
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Lang    string   `json:"lang"`
	Line    int      `json:"line"`
	Attrs   string   `json:"attrs,omitempty"`
	Env     string   `json:"env,omitempty"`
	Wd      string   `json:"wd,omitempty"`
	Depends []string `json:"depends,omitempty"`
	Flags   []string `json:"flags,omitempty"`
	// Input is "textbox" or "choice" for an input, with its Value.
	Input string `json:"input,omitempty"`
	Value string `json:"value,omitempty"`
	Code  string `json:"code,omitempty"`
	// Secret is set when the block's code or output is masked.
	Secret bool `json:"secret,omitempty"`
	// Seq orders the session's runs; 0 is a block that hasn't run.
	Seq      uint64 `json:"seq,omitempty"`
	Ran      bool   `json:"ran"`
	Running  bool   `json:"running,omitempty"`
	Status   int    `json:"status,omitempty"`
	Failed   bool   `json:"failed,omitempty"`
	Stale    bool   `json:"stale,omitempty"`
	Skipped  bool   `json:"skipped,omitempty"`
	TimedOut bool   `json:"timed_out,omitempty"`
	Ms       int64  `json:"ms,omitempty"`
	Error    string `json:"error,omitempty"`
	// Head is the first lines of the output, this session's or else
	// the file's, and OutputBytes its size.
	Head        string `json:"head,omitempty"`
	OutputBytes int    `json:"output_bytes,omitempty"`
	// Saved is set when Head is the output saved in the file, not
	// this session's.
	Saved bool `json:"saved,omitempty"`
}

// blockFlags are the attributes a BlockInfo lists as flags.
var blockFlags = []string{"hidden", "skip", "confirm", "background", "tty", "always", "secret", "nosave"}

// headLines is how many lines of output BlockInfo.Head holds.
const headLines = 5

// masked is what stands for a secret.
const masked = "***"

// Document is the document as the session has it, for an operator.
func (s *Session) Document(a DocumentArgs) DocumentInfo {
	secrets := s.SecretVars()
	var info DocumentInfo
	s.view(func(d *doc.Document, results []*Result) {
		info = s.documentInfo(d, results, secrets, a)
	})
	return info
}

func (s *Session) documentInfo(d *doc.Document, results []*Result, secrets []string, a DocumentArgs) DocumentInfo {
	info := DocumentInfo{File: absFile(s.opts.File), Shell: d.Options.Shell, Share: d.Options.Env.Share, Source: d.Options.Env.Source}
	if info.File != "" {
		if disk, err := os.ReadFile(info.File); err == nil {
			info.SHA256 = sha256Hex(disk)
			info.Differs = !bytes.Equal(disk, d.Src)
		}
	}
	if d.FrontMatter.End > d.FrontMatter.Start {
		info.FrontMatter = string(d.Src[d.FrontMatter.Start:d.FrontMatter.End])
	}
	if d.FrontMatterErr != nil {
		info.FrontMatterError = d.FrontMatterErr.Error()
	}
	stale := Stale(d, results)
	running := s.runningNow()
	for i, b := range d.Blocks {
		r := resultAt(results, i)
		bi := BlockInfo{
			Index:   i,
			ID:      b.ID,
			Name:    d.Label(b),
			Lang:    b.Lang,
			Line:    lineNo(d.Src, b.Span.Start),
			Attrs:   strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(b.Info), b.Lang)),
			Env:     blockEnv(b),
			Wd:      b.Attrs["wd"],
			Depends: b.Depends(),
			Stale:   stale[i],
			Running: running[b],
		}
		for _, f := range blockFlags {
			if b.Attrs.Has(f) {
				bi.Flags = append(bi.Flags, f)
			}
		}
		if b.IsInput() {
			bi.Input = b.Lang
			bi.Value = b.Value()
		}
		secretCode := b.Attrs.Has("secret")
		secretOut := secretCode || NamesAny(b.Body, secrets)
		bi.Secret = secretOut
		if !a.NoCode {
			bi.Code = b.Body
			if secretCode {
				bi.Code = masked
			}
		}
		if r != nil {
			bi.Seq, bi.Ran, bi.Status, bi.Failed, bi.Skipped, bi.TimedOut = r.Seq, r.Ran, r.ExitStatus(), r.Failed(), r.Skipped, r.TimedOut
			bi.Ms = r.Duration.Milliseconds()
			if r.Running {
				bi.Running = true
			}
			if r.Err != nil {
				bi.Error = r.Err.Error()
			}
		}
		out, saved := blockOutput(d, b, r)
		bi.OutputBytes, bi.Saved = len(out), saved && len(out) > 0
		if secretOut {
			if len(out) > 0 {
				bi.Head = masked
			}
		} else {
			bi.Head = firstLines(string(out), headLines)
		}
		info.Blocks = append(info.Blocks, bi)
	}
	if !a.NoCode {
		info.Text = maskedSource(d, secrets)
	}
	return info
}

// blockOutput is b's output: this session's, stdout then stderr, or
// else what the file holds after it, with saved set.
func blockOutput(d *doc.Document, b *doc.Block, r *Result) (out []byte, saved bool) {
	if r != nil && r.Ran {
		return append(slices.Clone(r.Stdout), r.Stderr...), false
	}
	if cur := b.CurrentOutput(); cur.End > cur.Start && cur.End <= len(d.Src) {
		return d.Src[cur.Start:cur.End], true
	}
	return nil, false
}

// maskedSource is d's source with secret blocks' code and output, and
// the output of blocks whose code names a secret variable, as ***.
func maskedSource(d *doc.Document, secrets []string) string {
	type cut struct{ start, end int }
	var cuts []cut
	for _, b := range d.Blocks {
		code := b.Attrs.Has("secret")
		if code && b.BodySpan.End > b.BodySpan.Start {
			cuts = append(cuts, cut{b.BodySpan.Start, b.BodySpan.End})
		}
		if (code || NamesAny(b.Body, secrets)) && b.Output.End > b.Output.Start {
			cuts = append(cuts, cut{b.Output.Start, b.Output.End})
		}
	}
	slices.SortFunc(cuts, func(a, b cut) int { return a.start - b.start })
	var out strings.Builder
	at := 0
	for _, c := range cuts {
		if c.start < at || c.end > len(d.Src) {
			continue
		}
		out.Write(d.Src[at:c.start])
		out.WriteString(masked + "\n")
		at = c.end
	}
	out.Write(d.Src[at:])
	return out.String()
}

func firstLines(s string, n int) string {
	i := 0
	for k := 0; k < n; k++ {
		j := strings.IndexByte(s[i:], '\n')
		if j < 0 {
			return s
		}
		i += j + 1
	}
	return s[:i]
}

func lineNo(src []byte, at int) int {
	if at > len(src) {
		at = len(src)
	}
	return bytes.Count(src[:at], []byte("\n")) + 1
}

// runningNow is the blocks running now, in the foreground or the
// background.
func (s *Session) runningNow() map[*doc.Block]bool {
	out := map[*doc.Block]bool{}
	s.op.mu.Lock()
	for b := range s.op.live {
		out[b] = true
	}
	s.op.mu.Unlock()
	for _, j := range s.running() {
		out[j.r.Block] = true
	}
	return out
}

// OutputArgs are the arguments to output.
type OutputArgs struct {
	// Block is the block's id, or its index as a number.
	Block string `json:"block"`
	// Stream is stdout, stderr or both, the default.
	Stream string `json:"stream,omitempty"`
	// Offset and Limit pick bytes of it. Limit 0 is DefaultLimit.
	Offset int `json:"offset,omitempty"`
	Limit  int `json:"limit,omitempty"`
}

// The most output one call returns, by default and at most.
const (
	DefaultLimit = 64 << 10
	MaxLimit     = 512 << 10
)

// OutputInfo is a block's output, or a part of it.
type OutputInfo struct {
	Block string `json:"block"`
	Index int    `json:"index"`
	// Running is set while the block is still writing it.
	Running bool `json:"running,omitempty"`
	// Saved is set when the block hasn't run this session, and this is
	// what the file holds after it.
	Saved  bool   `json:"saved,omitempty"`
	Stdout string `json:"stdout,omitempty"`
	Stderr string `json:"stderr,omitempty"`
	// Offset is where this part starts, Size the whole output's size,
	// and Next where the next part starts, or 0 when this is the end.
	Offset int `json:"offset"`
	Size   int `json:"size"`
	Next   int `json:"next,omitempty"`
	// Image is an out=image block's image: a path or data: URI.
	Image string `json:"image,omitempty"`
	// File is an out=file block's file, which holds the whole output.
	File   string `json:"file,omitempty"`
	Status int    `json:"status,omitempty"`
	Failed bool   `json:"failed,omitempty"`
}

// errSecret refuses a secret block's output.
var errSecret = errors.New("the block's output is secret: it is marked secret, or its code names a variable mdsh ctl set --secret made; take secret off the block to let an assistant read it")

// Output is a block's output, as the session has it, for an operator.
func (s *Session) Output(a OutputArgs) (OutputInfo, error) {
	switch a.Stream {
	case "", "both", "stdout", "stderr":
	default:
		return OutputInfo{}, fmt.Errorf("stream is stdout, stderr or both, not %q", a.Stream)
	}
	if a.Offset < 0 || a.Limit < 0 {
		return OutputInfo{}, errors.New("offset and limit can't be negative")
	}
	if a.Limit == 0 || a.Limit > MaxLimit {
		a.Limit = min(cmpOr(a.Limit, DefaultLimit), MaxLimit)
	}
	secrets := s.SecretVars()
	var (
		out OutputInfo
		err error
	)
	s.view(func(d *doc.Document, results []*Result) {
		i := findBlock(d, a.Block)
		if i < 0 {
			err = fmt.Errorf("no block %q", a.Block)
			return
		}
		b := d.Blocks[i]
		if b.Attrs.Has("secret") || NamesAny(b.Body, secrets) {
			err = errSecret
			return
		}
		out = OutputInfo{Block: b.ID, Index: i}
		stdout, stderr, running := s.liveOutput(b)
		r := resultAt(results, i)
		switch {
		case running:
			out.Running = true
		case r != nil && r.Ran:
			stdout, stderr = r.Stdout, r.Stderr
			out.Status, out.Failed, out.Image = r.ExitStatus(), r.Failed(), r.Image
			if r.Spill != nil {
				out.File = r.Spill.File
			}
		default:
			saved, _ := blockOutput(d, b, r)
			stdout, out.Saved = saved, len(saved) > 0
		}
		var whole []byte
		switch a.Stream {
		case "stdout":
			whole = stdout
		case "stderr":
			whole = stderr
		default:
			whole = append(slices.Clone(stdout), stderr...)
		}
		out.Size, out.Offset = len(whole), a.Offset
		if a.Offset > len(whole) {
			a.Offset = len(whole)
		}
		end := min(a.Offset+a.Limit, len(whole))
		part := string(whole[a.Offset:end])
		if end < len(whole) {
			out.Next = end
		}
		switch a.Stream {
		case "stderr":
			out.Stderr = part
		case "stdout":
			out.Stdout = part
		default:
			// Both is stdout then stderr; say where the cut falls.
			if a.Offset < len(stdout) {
				out.Stdout = string(stdout[a.Offset:min(end, len(stdout))])
			}
			if end > len(stdout) {
				out.Stderr = string(stderr[max(a.Offset-len(stdout), 0) : end-len(stdout)])
			}
		}
	})
	return out, err
}

func cmpOr(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}

// liveOutput is what b, if it is running, has written so far.
func (s *Session) liveOutput(b *doc.Block) (stdout, stderr []byte, running bool) {
	for _, j := range s.running() {
		if j.r.Block == b {
			o, e := j.job.Output()
			return o, e, true
		}
	}
	s.op.mu.Lock()
	defer s.op.mu.Unlock()
	if lr := s.op.live[b]; lr != nil {
		return slices.Clone(lr.stdout.Bytes()), slices.Clone(lr.stderr.Bytes()), true
	}
	return nil, nil, false
}

// findBlock is the index of the block whose id is ref, or whose index
// ref is, or -1.
func findBlock(d *doc.Document, ref string) int {
	for i, b := range d.Blocks {
		if b.ID == ref {
			return i
		}
	}
	var i int
	if _, err := fmt.Sscanf(ref, "%d", &i); err == nil && fmt.Sprint(i) == ref && i >= 0 && i < len(d.Blocks) {
		return i
	}
	return -1
}

// EnvArgs are the arguments to env.
type EnvArgs struct {
	// Env is the env's name; "" is the top level.
	Env string `json:"env,omitempty"`
}

// EnvInfo is a shell's environment now.
type EnvInfo struct {
	Env string `json:"env"`
	// Started is false when no block has run in the env yet, so it has
	// no shell; Vars is then empty.
	Started bool `json:"started"`
	// Envs are the envs whose shells have started.
	Envs []string `json:"envs"`
	Dir  string   `json:"dir,omitempty"`
	Vars []EnvVar `json:"vars,omitempty"`
}

// EnvVar is one variable of EnvInfo.
type EnvVar struct {
	Name string `json:"name"`
	// Value is the value, exactly: a leading space or a trailing
	// newline is kept. It is left out when Withheld.
	Value string `json:"value,omitempty"`
	// Why says why the value is shown, or withheld: set (by a block or
	// typed command, since the shell started), base, mdsh, exposed,
	// shared (the shell started with it, as the file asked), inherited
	// (withheld: the file didn't ask for it), or secret (a
	// --secret variable, shown as ***).
	Why      string `json:"why"`
	Withheld bool   `json:"withheld,omitempty"`
}

// EnvNow reads env a.Env's exported variables as they are now, under
// the rules in docs/mcp/design.md: values the document could see are
// shown, and an inherited variable the file didn't ask for is named
// only.
func (s *Session) EnvNow(a EnvArgs) (EnvInfo, error) {
	name := strings.Trim(a.Env, "/")
	info := EnvInfo{Env: name, Envs: s.stack.Names()}
	e, began, ok := s.stack.Peek(name)
	if !ok {
		return info, nil
	}
	info.Started = true
	if !e.Shell.Interactive() && e.Shell.Busy() {
		return info, ErrBusy
	}
	ctx, cancel := contextTimeout(10 * time.Second)
	defer cancel()
	vars, err := e.Shell.Exported(ctx)
	if err != nil {
		return info, err
	}
	if st, ok := e.Shell.State(); ok {
		info.Dir = st.PWD
	} else {
		info.Dir = vars["PWD"]
	}
	start := env.Vars(began)
	caller := env.Vars(s.opts.Environ)
	exposed := map[string]bool{}
	for _, n := range strings.Split(caller[ExposeVar], ",") {
		if n = strings.TrimSpace(n); n != "" {
			exposed[n] = true
		}
	}
	secret := map[string]bool{}
	for _, n := range s.SecretVars() {
		secret[n] = true
	}
	for _, k := range sortedKeys(vars) {
		v := vars[k]
		ev := EnvVar{Name: k, Value: v}
		old, inStart := start[k]
		cv, inCaller := caller[k]
		switch {
		case secret[k]:
			ev.Value, ev.Why = masked, "secret"
		case env.IsBase(k):
			ev.Why = "base"
		case strings.HasPrefix(k, "MDSH_"):
			ev.Why = "mdsh"
		case exposed[k]:
			ev.Why = "exposed"
		case inStart && old == v:
			ev.Why = "shared"
		case inCaller && cv == v:
			// The shell has the caller's value though the file didn't
			// pass it, as a login shell's rc files may export it.
			ev.Value, ev.Why, ev.Withheld = "", "inherited", true
		default:
			ev.Why = "set"
		}
		info.Vars = append(info.Vars, ev)
	}
	return info, nil
}

// VarInfo is a variable mdsh ctl set made.
type VarInfo struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Secret bool   `json:"secret,omitempty"`
}

// VarsNow is the variables mdsh ctl set made, sorted, with a secret
// one's value ***.
func (s *Session) VarsNow() []VarInfo {
	out := []VarInfo{}
	if s.ctl == nil {
		return out
	}
	s.ctl.mu.Lock()
	defer s.ctl.mu.Unlock()
	for _, k := range sortedKeys(s.ctl.vars) {
		v := s.ctl.vars[k]
		vi := VarInfo{Name: k, Value: v.value, Secret: v.secret}
		if v.secret {
			vi.Value = masked
		}
		out = append(out, vi)
	}
	return out
}

// StatusInfo is what the session is doing.
type StatusInfo struct {
	File string `json:"file"`
	// Running are the blocks running now, foreground and background.
	Running []RunningInfo `json:"running"`
	// Questions are the questions waiting for someone, oldest first.
	Questions []QuestionInfo `json:"questions"`
	// Differs is set when the file on disk isn't the session's copy.
	Differs bool   `json:"differs"`
	Level   string `json:"level"`
}

// RunningInfo is one running block.
type RunningInfo struct {
	Block      string `json:"block"`
	Index      int    `json:"index"`
	Background bool   `json:"background,omitempty"`
	Ms         int64  `json:"ms"`
	Timeout    string `json:"timeout,omitempty"`
	// Status is its last status line, from mdsh ctl status or a report
	// on its pipe, and State and Kind what that said.
	Status string `json:"status,omitempty"`
	State  string `json:"state,omitempty"`
	Kind   string `json:"kind,omitempty"`
}

// QuestionInfo is one pending question.
type QuestionInfo struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Block is the block it is about; Of, for a depends= question, the
	// block that depends on it.
	Block   string   `json:"block,omitempty"`
	Of      string   `json:"of,omitempty"`
	Text    string   `json:"text,omitempty"`
	Choices []string `json:"choices,omitempty"`
}

// StatusNow is what the session is doing, for an operator.
func (s *Session) StatusNow() StatusInfo {
	info := StatusInfo{File: absFile(s.opts.File), Running: []RunningInfo{}, Questions: []QuestionInfo{}}
	if o := s.op.options(); o != nil {
		info.Level = string(o.Level)
	}
	type run struct {
		b          *doc.Block
		start      time.Time
		background bool
		p          *Progress
	}
	var runs []run
	s.op.mu.Lock()
	for b, lr := range s.op.live {
		runs = append(runs, run{b: b, start: lr.start, p: lr.progress})
	}
	s.op.mu.Unlock()
	for _, j := range s.running() {
		if !slices.ContainsFunc(runs, func(r run) bool { return r.b == j.r.Block }) {
			runs = append(runs, run{b: j.r.Block, start: j.start, background: true})
		} else {
			for k := range runs {
				if runs[k].b == j.r.Block {
					runs[k].background = true
				}
			}
		}
	}
	for _, q := range s.Pending() {
		qi := QuestionInfo{ID: q.ID, Kind: string(q.Kind), Text: q.Text, Choices: q.Choices}
		if q.Block != nil {
			qi.Block = q.Block.ID
		}
		if q.Of != nil {
			qi.Of = q.Of.ID
		}
		if q.Secret {
			qi.Text += " (secret answer)"
		}
		info.Questions = append(info.Questions, qi)
	}
	s.view(func(d *doc.Document, _ []*Result) {
		index := map[*doc.Block]int{}
		for i, b := range d.Blocks {
			index[b] = i
		}
		for _, r := range runs {
			ri := RunningInfo{Block: r.b.ID, Index: -1, Background: r.background, Ms: time.Since(r.start).Milliseconds(), Timeout: r.b.Attrs["timeout"]}
			if i, ok := index[r.b]; ok {
				ri.Index = i
			}
			if r.p != nil {
				rep := r.p.Report()
				ri.Status, ri.State, ri.Kind = rep.Msg, string(rep.State), string(rep.Kind)
			}
			info.Running = append(info.Running, ri)
		}
		if info.File != "" {
			if disk, err := os.ReadFile(info.File); err == nil {
				info.Differs = !bytes.Equal(disk, d.Src)
			}
		}
	})
	slices.SortFunc(info.Running, func(a, b RunningInfo) int { return a.Index - b.Index })
	return info
}

func filepathAbs(file string) (string, error) { return filepath.Abs(file) }

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func contextTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}
