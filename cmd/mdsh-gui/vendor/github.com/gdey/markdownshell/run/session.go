package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/docroot"
	"github.com/gdey/markdownshell/env"
	"github.com/gdey/markdownshell/termrec"
)

// Session runs a document's blocks, keeping each env's shell alive from
// one run to the next. Run uses one to run the whole document; an
// interactive front end uses one to run blocks as they are picked.
//
// A Session runs one thing at a time: don't call RunFrom or RunBlock
// while another call is running.
type Session struct {
	// images remembers the files blocks with a history saved, for
	// rotateAssets.
	images   lastImages
	d        *doc.Document
	opts     Options
	stack    *env.Stack
	selected map[*doc.Block]bool
	results  []*Result
	lookup   doc.Lookup
	// baseLookup is lookup without the variables mdsh ctl set made.
	baseLookup doc.Lookup
	ctl        *ctlState
	qs         questions
	wanted     map[string][]string
	tty        bool // whether the shells have terminals of their own
	// jobs are the background blocks still running. jobsMu guards
	// it, since StopBackground can come while a run reaps.
	jobsMu sync.Mutex
	jobs   []*bgJob
	seq    uint64 // the last Result.Seq given out
	// started holds when each running block started, for its
	// Result.Duration.
	startMu sync.Mutex
	started map[*doc.Block]time.Time
	// ended holds the envs whose shell a block's run was logged ending,
	// and restarts those whose shell has started, for the audit log.
	ended, restarts map[string]bool
	// killed is set by Kill, so the shell's end is logged as killed.
	killed atomic.Bool
	// side, while RunSide runs a block, is the stack it runs in.
	side *env.Stack
	// octave is the workspace octave blocks run in.
	octave octave
	// plugins run the blocks of the languages run plugins run, made
	// on the first. runMu guards it, since Kill comes from another
	// goroutine while a block runs.
	runMu   sync.Mutex
	plugins PluginRuns
	// badFrontMatter is set when the front matter didn't parse as the
	// session started, so its shells have the default settings.
	badFrontMatter bool
	// op is set when Options.Operator lets assistants attach.
	op *operator
}

// NewSession reads d's include blocks and readies its envs. No shell is
// started until a block runs in it. Close the session when done.
func NewSession(d *doc.Document, opts Options) (*Session, error) {
	if opts.Environ == nil {
		opts.Environ = os.Environ()
	}
	opts.Environ = WithMode(opts.Environ, mode(opts.Mode))
	if opts.Dir == "" && opts.File != "" {
		opts.Dir = filepath.Dir(opts.File)
	}
	shell := opts.Shell
	if shell == "" {
		shell = Shell(d)
	}
	selected, err := selectBlocks(d, opts.Only)
	if err != nil {
		return nil, err
	}
	s := &Session{
		d:        d,
		opts:     opts,
		selected: selected,
		stack: env.NewStack(env.Config{
			Path:      shell,
			Env:       TopEnv(d, opts),
			Dir:       opts.Dir,
			Args:      opts.Args,
			TTY:       hasTTY(d) || opts.PTY,
			KillAfter: opts.KillAfter,
			// The top-level shell runs interactively only where a
			// terminal shows it; Stack starts sub-envs scripted.
			Interactive: opts.InteractiveShell && opts.PTY && opts.Terminal != nil && env.CanInteractive(shell),
			Login:       opts.LoginShell,
		}),
		tty:            hasTTY(d) || opts.PTY,
		badFrontMatter: d.FrontMatterErr != nil,
	}
	s.stack.Strict = opts.Remote
	s.stack.Prepare = s.prepare
	if opts.Audit != nil {
		s.stack.OnStart = s.logEnv
		s.stack.OnExited = s.logExited
	}
	// Includes are part of the document, not steps of the run, so they
	// are read whatever runs.
	s.results = Includes(d, opts)
	s.startCtl()
	s.refs()
	s.startOperator()
	return s, nil
}

// sourceError is the error a shell can't start with: env.source wasn't
// approved, or a file it names can't be read. It stops a run, since
// every later block would fail the same way, after asking again.
type sourceError struct{ err error }

func (e *sourceError) Error() string { return e.err.Error() }
func (e *sourceError) Unwrap() error { return e.err }

// isSourceError reports whether err is a sourceError.
func isSourceError(err error) bool {
	var se *sourceError
	return errors.As(err, &se)
}

// prepare readies the shells' Init before the first one starts: the
// env.source files, if ApproveSources lets them in, then opts.Source.
func (s *Session) prepare(cfg *env.Config) error {
	paths, err := SourcePaths(s.d, s.opts)
	if err != nil {
		return &sourceError{err}
	}
	if len(paths) > 0 {
		a := Stop
		if s.opts.ApproveSources != nil {
			a = s.opts.ApproveSources(paths)
		}
		switch a {
		case Stop:
			return &sourceError{fmt.Errorf("%w: %s", ErrSourcesNotApproved, strings.Join(paths, ", "))}
		case Skip:
			paths = nil
		}
	}
	scripts := make([]string, 0, len(paths)+1)
	for _, p := range paths {
		// The paths were shown and approved, so they may be anywhere,
		// such as ~/.aliases; they must still be plain files.
		src, err := docroot.ReadFile("", p, 0)
		if err != nil {
			return &sourceError{fmt.Errorf("env.source: %w", err)}
		}
		scripts = append(scripts, string(src))
	}
	cfg.Init = joinScripts(append(scripts, s.opts.Source)...)
	return nil
}

// SourcePaths is the files the front matter's env.source names, as the
// shells would read them: a leading ~/ is the home folder, and other
// relative paths are relative to the document's folder (opts.File's,
// else opts.Dir). Each is made absolute and cleaned.
func SourcePaths(d *doc.Document, opts Options) ([]string, error) {
	base := opts.Dir
	if opts.File != "" {
		base = filepath.Dir(opts.File)
	}
	var paths []string
	for _, p := range d.Options.Env.Source {
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("env.source %s: %w", p, err)
			}
			p = filepath.Join(home, rest)
		} else if !filepath.IsAbs(p) && base != "" {
			p = filepath.Join(base, p)
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, fmt.Errorf("env.source %s: %w", p, err)
		}
		paths = append(paths, abs)
	}
	return paths, nil
}

// joinScripts joins scripts, ending each with a newline.
func joinScripts(scripts ...string) string {
	var b strings.Builder
	for _, s := range scripts {
		b.WriteString(s)
		if s != "" && !strings.HasSuffix(s, "\n") {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// refs notes the variables other blocks read from each block and readies
// the lookup for them.
func (s *Session) refs() {
	refs := s.d.Refs()
	for _, r := range s.results {
		if r.Block.IsTape() && r.Ran {
			refs = append(refs, doc.TextRefs(string(r.Stdout))...)
		}
	}
	s.wanted = map[string][]string{}
	for _, ref := range refs {
		if ref.BlockID != "" && !ref.Fact() && !ref.Response() {
			s.wanted[ref.BlockID] = append(s.wanted[ref.BlockID], ref.Var)
		}
	}
	s.baseLookup = NewLookup(s.d, s.results, s.opts.Environ)
	s.lookup = s.ctlLookup(s.baseLookup)
}

// SetFile renames the document the session runs: blocks run from now on
// see file as MDSH_FILE and save their assets in <file>.assets, linked
// from file's folder. The shells and their working directory stay as
// they are.
func (s *Session) SetFile(file string) {
	if s.opts.LinkDir != "" && s.opts.LinkDir == filepath.Dir(s.opts.File) {
		s.opts.LinkDir = filepath.Dir(file)
	}
	s.opts.File = file
	s.opRenamed()
}

// SetArgs sets the positional parameters, $1 and on, in every shell
// the session has started, and for those it starts later, keeping what
// blocks set in them. Call it while nothing runs.
func (s *Session) SetArgs(ctx context.Context, args []string) error {
	s.opts.Args = args
	return s.stack.SetArgs(ctx, args)
}

// SetChoices changes what runs and how, as --only, --step and
// --stop-on-error do, keeping the shells and what blocks set in them.
// Call it while nothing runs.
func (s *Session) SetChoices(only string, step, stopOnError bool) error {
	selected, err := selectBlocks(s.d, only)
	if err != nil {
		return err
	}
	s.selected, s.opts.Only, s.opts.Step, s.opts.StopOnError = selected, only, step, stopOnError
	return nil
}

// Results returns one result per block, in order. A block run again gets
// a new result, so hold on to the slice only while nothing runs.
func (s *Session) Results() []*Result { return s.results }

// SetResult puts r in as block i's result, as when a notebook clears a
// block's run or an undo puts it back, so depends= and Stale see it.
// The shell keeps what the run did. Call it while nothing runs.
func (s *Session) SetResult(i int, r *Result) {
	if i >= 0 && i < len(s.results) && r != nil && r.Block == s.d.Blocks[i] {
		s.results[i] = r
	}
}

// ErrRestart is Sync's answer when the document gained the first tty
// block after the session's shells started without terminals of their
// own.
var ErrRestart = errors.New("the first tty block needs mdsh to start again")

// ErrFrontMatterFixed is Sync's answer when the document's front matter
// didn't parse when the session started and now does: the shells were
// readied with the defaults, so they must start again with what it
// says. It is an ErrRestart.
var ErrFrontMatterFixed = fmt.Errorf("the front matter is fixed, so the shells start again with its settings: %w", ErrRestart)

// FrontMatterError is what running a block returns while the document's
// front matter doesn't parse: mdsh runs nothing with settings it can't
// read.
type FrontMatterError struct{ Err error }

func (e *FrontMatterError) Error() string {
	return e.Err.Error() + "; fix it to run blocks"
}
func (e *FrontMatterError) Unwrap() error { return e.Err }

// checkFrontMatter is a FrontMatterError if the document's front matter
// doesn't parse, else nil.
func (s *Session) checkFrontMatter() error {
	if s.d.FrontMatterErr != nil {
		return &FrontMatterError{s.d.FrontMatterErr}
	}
	return nil
}

// Sync catches the session up with changes to the document since it
// started: blocks appended, as by doc.AppendBlock, blocks edited in
// place, as by doc.Document.SetBlock, and a new source, as by
// doc.Document.SetSource. A block that kept its identity keeps its
// result, wherever it moved; a new block starts with none, except that
// a new include block is read. Front matter fixed since the session
// started returns ErrFrontMatterFixed. Call it while nothing runs.
func (s *Session) Sync() error {
	byBlock := make(map[*doc.Block]*Result, len(s.results))
	for _, r := range s.results {
		byBlock[r.Block] = r
	}
	results := make([]*Result, len(s.d.Blocks))
	for i, b := range s.d.Blocks {
		if r, ok := byBlock[b]; ok {
			results[i] = r
			continue
		}
		results[i] = &Result{Block: b}
		if _, ok := s.selected[b]; !ok {
			s.selected[b] = true
		}
		if b.IsInclude() {
			results[i] = s.readInclude(b)
		}
	}
	s.results = results
	s.refs()
	s.opSend(OpEvent{Kind: "changed"})
	if s.badFrontMatter && s.d.FrontMatterErr == nil {
		return ErrFrontMatterFixed
	}
	if hasTTY(s.d) && !s.tty {
		return ErrRestart
	}
	return nil
}

// ReadIncludes reads every include block's file again, as after a run
// whose blocks may have written them. Call it while nothing runs.
func (s *Session) ReadIncludes() {
	for i, b := range s.d.Blocks {
		if b.IsInclude() {
			s.results[i] = s.readInclude(b)
		}
	}
}

// IncludeFile reads the whole of the file include block b names, as
// IncludeFile does with the session's options.
func (s *Session) IncludeFile(b *doc.Block) ([]byte, error) {
	return IncludeFile(b, s.opts)
}

// readInclude reads include block b's file, or skips it with skip.
func (s *Session) readInclude(b *doc.Block) *Result {
	r := &Result{Block: b}
	if b.Attrs.Has("skip") {
		r.Skipped = true
		return r
	}
	includeBlock(b, r, s.opts)
	return r
}

// Ask runs script in the shell of the document's top-level env, where
// blocks with no env= run, and returns what it printed. It sees what
// blocks left there, such as the directory and variables, and should
// change none of it, so put it in a subshell. Call it while nothing
// runs; ending ctx ends the shell.
func (s *Session) Ask(ctx context.Context, script string) (string, error) {
	return s.AskSized(ctx, script, 0, 0)
}

// AskSized is Ask with the shell's terminal, if it has one, sized cols
// by rows first. Zero leaves it as it is. If ctx ends and the script
// won't stop, the shell is killed KillAfter later.
func (s *Session) AskSized(ctx context.Context, script string, cols, rows int) (string, error) {
	return s.AskIn(ctx, env.TopLevel, script, cols, rows)
}

// AskIn is AskSized in env name's shell, started if need be: the
// History pane asks the shell it is on.
func (s *Session) AskIn(ctx context.Context, name, script string, cols, rows int) (string, error) {
	if err := s.checkFrontMatter(); err != nil {
		return "", err
	}
	e, err := s.stack.Get(ctx, name, s.d.Options.Env.Share)
	if err != nil {
		return "", err
	}
	e.Shell.SetSize(cols, rows)
	var out bytes.Buffer
	// Nobody is asked about a question that won't stop: the shell is
	// killed KillAfter after ctx ends, as a run's would be.
	if _, _, err := e.Shell.RunKillAfter(ctx, script, &out, io.Discard, KillAfter); err != nil {
		return "", err
	}
	return out.String(), nil
}

// TopState starts the top-level shell if it hasn't started, and, if it
// runs interactively (Options.InteractiveShell), returns what it
// reported at its last prompt: its directory, jobs and variables. ok is
// false for a scripted shell, which reports nothing.
func (s *Session) TopState(ctx context.Context) (st env.State, ok bool, err error) {
	return s.StateIn(ctx, env.TopLevel)
}

// StateIn is TopState for env name's shell.
func (s *Session) StateIn(ctx context.Context, name string) (st env.State, ok bool, err error) {
	if err := s.checkFrontMatter(); err != nil {
		return st, false, err
	}
	e, err := s.stack.Get(ctx, name, s.d.Options.Env.Share)
	if err != nil {
		return st, false, err
	}
	if !e.Shell.Interactive() {
		return st, false, nil
	}
	st, ok = e.Shell.State()
	return st, ok, nil
}

// Kill ends the shell a block is running in, at once, as when a block
// that was stopped won't stop. What blocks set there is gone; the next
// block in that env starts a new shell. It reports whether a block was
// running. It is safe to call while a block runs.
func (s *Session) Kill() bool {
	if s.octave.kill() || s.killRunners() {
		return true
	}
	s.killed.Store(true)
	if !s.stack.KillBusy() {
		s.killed.Store(false)
		return false
	}
	return true
}

// InteractiveShell reports whether the session's top-level shell runs
// interactively (Options.InteractiveShell), once it starts.
func (s *Session) InteractiveShell() bool {
	return s.stack.TopInteractive()
}

// PTY reports whether the session's shells have terminals of their own,
// which RunTyped needs.
func (s *Session) PTY() bool { return s.tty }

// Close ends the session's shells, and any background block still
// running, which it reports as killed, and removes the control socket.
func (s *Session) Close() {
	for _, j := range s.running() {
		j.job.Kill()
	}
	// A block on a terminal of its own has ended once what it showed
	// there has been read.
	for _, j := range s.running() {
		if ended := j.job.Ended(); ended != nil {
			select {
			case <-ended:
			case <-time.After(2 * time.Second):
			}
		}
	}
	s.Reap()
	s.stack.Close()
	s.closeRunners()
	s.stopOperator()
	s.closeCtl()
}

// now is the time a block's run starts, in UTC to the second.
func (s *Session) now() time.Time {
	t := time.Now()
	if s.opts.Now != nil {
		t = s.opts.Now()
	}
	return t.UTC().Truncate(time.Second)
}

func (s *Session) emit(e Event) {
	switch e.Kind {
	case Started:
		s.startMu.Lock()
		if s.started == nil {
			s.started = map[*doc.Block]time.Time{}
		}
		s.started[e.Block] = time.Now()
		s.startMu.Unlock()
	case Done:
		if e.Result != nil && e.Result.Image != "" {
			s.images.set(e.Block, e.Result.Image, e.Result.At())
		}
		if e.Result != nil && e.Result.Spill != nil && !e.Block.NoSave() {
			if link := s.spillLink(e.Result.Spill); link != "" {
				s.images.set(e.Block, link, e.Result.At())
			}
			defer s.refillIncludes(e.Block)
		}
		s.startMu.Lock()
		if t, ok := s.started[e.Block]; ok {
			delete(s.started, e.Block)
			if e.Result != nil {
				e.Result.Duration = time.Since(t)
			}
		}
		s.startMu.Unlock()
	}
	s.opEvent(e)
	if s.opts.OnEvent != nil {
		s.opts.OnEvent(e)
	}
}

// RunFrom runs the blocks from index from to the end, the way Run does:
// it honors skip, run= (once included), Only, confirm, depends= and step mode, and stops when a
// block ends its shell or fails with on_error stop. Blocks it runs again
// get new results.
func (s *Session) RunFrom(ctx context.Context, from int) error {
	return s.RunRange(ctx, from, len(s.d.Blocks))
}

// RunRange runs blocks from up to but not including to, as RunFrom
// runs them: confirm, run=, skip, depends= and on_error all apply, and
// a block's dependencies run first even when they are outside the
// range. mdsh-gui uses it to run a section.
func (s *Session) RunRange(ctx context.Context, from, to int) error {
	if err := s.checkFrontMatter(); err != nil {
		return err
	}
	d, opts := s.d, s.opts
	// ran holds the blocks already run as dependencies on the way, so
	// they don't run twice.
	ran := map[*doc.Block]bool{}
	for i := max(from, 0); i < min(to, len(d.Blocks)); i++ {
		s.Reap()
		b := d.Blocks[i]
		if ran[b] {
			continue
		}
		if b.IsInclude() {
			// Read it again: a block above may have just written it.
			r := s.readInclude(b)
			s.results[i] = r
			if r.Ran {
				s.emit(Event{Kind: Done, Block: b, Result: r})
			}
			continue
		}
		r := &Result{Block: b}
		if !Runnable(b) || b.Attrs.Has("skip") || !s.selected[b] {
			r.Skipped = true
			s.results[i] = r
			switch {
			case !Runnable(b):
			case b.Attrs.Has("skip"):
				s.logSkip(b, "skip", nil)
			default:
				s.logSkip(b, "--only", nil)
			}
			continue
		}
		if c, ok := b.Cond("run"); ok {
			lookup := LookupAt(s.lookup, d, s.results, b.Span.Start)
			once := c.Once && s.hasOutput(i)
			if once || !c.Eval(lookup) {
				r.Skipped = true
				s.results[i] = r
				if once {
					s.logSkip(b, "once", nil)
				} else {
					s.logSkip(b, "run=", s.condSaw(c, lookup))
				}
				continue
			}
		}
		// b's own confirm comes after its dependencies, right
		// before it runs; with nobody to ask, the run stops before
		// any of them run.
		ask := b.Attrs.Has("confirm") || opts.Step || d.Options.Step
		if ask && opts.Confirm == nil {
			s.results[i].Declined = true
			s.logSkip(b, "stop", nil)
			_, err := s.confirm(b)
			return err
		}
		if err := s.runDepends(ctx, b, ran); err != nil {
			var de *depError
			switch {
			case errors.Is(err, errStopped):
				s.results[i].Declined = true
				s.logSkip(b, "stop", nil)
				return s.Wait(ctx)
			case errors.As(err, &de):
				// As if the dependency had failed in place: the
				// block doesn't run, and on_error says whether the
				// run goes on.
				r.Skipped = true
				s.results[i] = r
				s.logSkip(b, "depends", audit.Fields{audit.FieldFailed: de.dep.ID})
				if stopOnError(d, de.dep, opts) {
					return s.Wait(ctx)
				}
				continue
			}
			if ctx.Err() == nil {
				s.results[i].Declined = true
			}
			return err
		}
		if ask {
			a, err := s.confirm(b)
			if err != nil || a == Stop {
				s.results[i].Declined = true
				s.logSkip(b, "stop", nil)
				return err
			}
			if a == Skip {
				r.Skipped = true
				s.results[i] = r
				s.logSkip(b, "confirm", nil)
				continue
			}
		}
		s.results[i] = r
		s.run(ctx, b, r)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if isSourceError(r.Err) {
			s.Wait(ctx)
			return r.Err
		}
		// A timeout stops the run, though the block's shell is kept.
		if r.Exited || r.TimedOut || (r.Failed() && stopOnError(d, b, opts)) {
			break
		}
	}
	return s.Wait(ctx)
}

// hasOutput reports whether block i has output, for run=once: saved
// after it in the file, or from running earlier in this session.
func (s *Session) hasOutput(i int) bool {
	r := s.results[i]
	return s.d.Blocks[i].HasOutput() || r != nil && r.Ran
}

// RunBlock runs block i alone and returns its new result. It runs the
// block even if it is marked skip, its run= condition is false or Only
// leaves it out, since running it is what was asked for. First the
// blocks its depends= needs are asked about and run, from the top of the
// chain down, as Options.Depend says; a Stop there keeps the old result,
// and a failed dependency returns ErrDependency. Then a confirm block is
// confirmed, right before it runs; if the answer is not Go, the old
// result stays and RunBlock returns it. An include
// block reads its file again.
// It returns an error if the block can't run at all.
func (s *Session) RunBlock(ctx context.Context, i int) (*Result, error) {
	if i < 0 || i >= len(s.d.Blocks) {
		return nil, fmt.Errorf("no block %d", i)
	}
	if err := s.checkFrontMatter(); err != nil {
		return s.results[i], err
	}
	s.Reap()
	b := s.d.Blocks[i]
	r := &Result{Block: b}
	switch {
	case b.IsInclude():
		includeBlock(b, r, s.opts)
		s.results[i] = r
		s.emit(Event{Kind: Done, Block: b, Result: r})
		return r, nil
	case !Runnable(b):
		return s.results[i], fmt.Errorf("mdsh can't run %s blocks", b.Lang)
	}
	confirm := b.Attrs.Has("confirm")
	if confirm && s.opts.Confirm == nil {
		_, err := s.confirm(b)
		return s.results[i], err
	}
	if err := s.runDepends(ctx, b, nil); err != nil {
		if errors.Is(err, errStopped) {
			err = nil
		}
		return s.results[i], err
	}
	if confirm && s.askConfirm(b) != Go {
		return s.results[i], nil
	}
	s.results[i] = r
	s.run(ctx, b, r)
	return r, ctx.Err()
}

// errStopped is runDepends' error when the answer for a dependency was
// Stop.
var errStopped = errors.New("stopped")

// depError is runDepends' error when a dependency failed.
type depError struct {
	dep   *doc.Block
	label string // the block that didn't run
}

func (e *depError) Error() string { return fmt.Sprintf("%s didn't run: %s", e.label, ErrDependency) }
func (e *depError) Unwrap() error { return ErrDependency }

// runDepends readies b to run. It first works out every block b needs:
// the blocks b's depends= names, in the order it lists them, each after
// the blocks it needs in turn, all the way up the chain. A block is
// needed unless it has run in this session and didn't fail, isn't marked
// always and isn't stale (see Stale); a block that isn't needed isn't
// followed further. Then it walks back down that list from the top,
// asking about each block with Depend right before running it (an empty
// block, see emptyDep, runs without asking), so a block's own
// dependencies have all been dealt with by the time it is asked about,
// and an answer of Go runs the block then. A dependency the answer skips
// is left as it is, and the blocks below it are still asked about. Each
// block is asked about at most once on the way to b, always or not. If
// what ran made a block that was passed over stale, it works the chain
// out again and goes on. It returns errStopped if an answer was Stop, a
// *depError if a dependency failed or ended its shell, and ctx's error
// if ctx ended. ran, if not nil, gets each block it runs.
func (s *Session) runDepends(ctx context.Context, b *doc.Block, ran map[*doc.Block]bool) error {
	// done holds the blocks run or skipped on the way to b.
	done := map[*doc.Block]bool{}
	for {
		steps, err := s.depChain(b, done)
		if err != nil || len(steps) == 0 {
			return err
		}
		for _, st := range steps {
			a := Go
			if why := s.depOff(st.dep); why != "" && !emptyDep(st.dep) {
				a = Skip
				if s.opts.DependOff != nil {
					a = s.askDependOff(st.dep, st.of, why)
				}
				if a == Skip {
					// The reasons RunRange logs for the block in place.
					reason := strings.TrimPrefix(why, "run=")
					if why == "run=" {
						reason = why
					}
					s.logSkip(st.dep, reason, audit.Fields{audit.FieldDependedOnBy: st.of.ID})
				}
			} else if !emptyDep(st.dep) {
				if a, err = s.depend(st.dep, st.of); err != nil {
					return err
				}
			}
			done[st.dep] = true
			switch a {
			case Stop:
				return errStopped
			case Skip:
				continue
			}
			s.Reap()
			r := &Result{Block: st.dep}
			s.results[slices.Index(s.d.Blocks, st.dep)] = r
			s.run(ctx, st.dep, r)
			if ran != nil {
				ran[st.dep] = true
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if isSourceError(r.Err) {
				return r.Err
			}
			if r.Failed() {
				return &depError{dep: st.dep, label: s.d.Label(st.of)}
			}
		}
	}
}

// depStep is a block to ask about and run on the way to running another:
// dep, which of's depends= names.
type depStep struct{ dep, of *doc.Block }

// depChain lists the blocks b needs, as runDepends works them out, each
// after the blocks it needs and each once. done holds blocks already
// dealt with, which aren't needed again.
func (s *Session) depChain(b *doc.Block, done map[*doc.Block]bool) ([]depStep, error) {
	stale := Stale(s.d, s.results)
	seen := map[*doc.Block]bool{b: true}
	var steps []depStep
	var walk func(b *doc.Block) error
	walk = func(b *doc.Block) error {
		for _, id := range b.Depends() {
			// A name that isn't a block that can run is ignored: the
			// document warned about it when it was parsed.
			dep := s.d.Dep(id)
			if dep == nil || seen[dep] || done[dep] {
				continue
			}
			seen[dep] = true
			i := slices.Index(s.d.Blocks, dep)
			if r := s.results[i]; r != nil && r.Ran && !r.Failed() && !dep.Attrs.Has("always") && !stale[i] {
				continue
			}
			if !Runnable(dep) {
				return fmt.Errorf("%s depends on %s, but mdsh can't run %s blocks", s.d.Label(b), s.d.Label(dep), dep.Lang)
			}
			if err := walk(dep); err != nil {
				return err
			}
			steps = append(steps, depStep{dep: dep, of: b})
		}
		return nil
	}
	return steps, walk(b)
}

// depOff says why dep is switched off where it stands, as RunRange
// would pass it over: "skip" if it is marked skip, "run=" if its run=
// condition is false, "run=once" if it has run=once and saved output,
// and "" if it isn't.
func (s *Session) depOff(dep *doc.Block) string {
	if dep.Attrs.Has("skip") {
		return "skip"
	}
	c, ok := dep.Cond("run")
	if !ok {
		return ""
	}
	i := slices.Index(s.d.Blocks, dep)
	if c.Once && s.hasOutput(i) {
		return "run=once"
	}
	if !c.Eval(LookupAt(s.lookup, s.d, s.results, dep.Span.Start)) {
		return "run="
	}
	return ""
}

// OffReason says why a dependency is switched off, for a question
// about it: why is as DependOff gets it. It reads after the block's
// name, as in "setup is marked skip".
func OffReason(dep *doc.Block, why string) string {
	switch why {
	case "skip":
		return "is marked skip"
	case "run=once":
		return "is marked run=once and has run already"
	case "run=":
		return fmt.Sprintf("has run=%s, which is false", dep.Attrs["run"])
	}
	return "is switched off"
}

// emptyDep reports whether dep can run as a dependency without asking:
// its body has no commands, only blank lines and # comments, and it
// isn't marked confirm. Running it does nothing in the shell, so there
// is nothing to ask about, though its own dependencies are still asked
// about. A confirm block is still asked about, since an empty one is a
// way to make a run stop and ask.
func emptyDep(dep *doc.Block) bool {
	if dep.Attrs.Has("confirm") {
		return false
	}
	for line := range strings.Lines(dep.Body) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			return false
		}
	}
	return true
}

func (s *Session) depend(dep, b *doc.Block) (Answer, error) {
	if s.opts.Depend == nil {
		return Stop, fmt.Errorf("%w: %s depends on %s, which hasn't run", ErrNoConfirm, s.d.Label(b), s.d.Label(dep))
	}
	return s.askDepend(dep, b), nil
}

// RunTyped runs block i on Terminal, as if it had been typed there: what
// is typed in the terminal goes to it, and it shows what it writes. A
// block that switched to the terminal's alternate screen, as vim or top
// do, gets its session as a recording, the way a tty block does, and
// RunTyped reports it as full screen. Any other block gets the text it
// showed as its stdout. It runs with the shell's job control on, where
// the shell has it, so ctrl+z stops it, ending the run with status 128 plus SIGTSTP,
// and fg in a later RunTyped brings it back. The session needs
// Options.PTY, or a tty block, and Options.Terminal.
func (s *Session) RunTyped(ctx context.Context, i int) (r *Result, fullScreen bool, err error) {
	if i < 0 || i >= len(s.d.Blocks) {
		return nil, false, fmt.Errorf("no block %d", i)
	}
	if err := s.checkFrontMatter(); err != nil {
		return s.results[i], false, err
	}
	b := s.d.Blocks[i]
	if !Runnable(b) {
		return s.results[i], false, fmt.Errorf("mdsh can't run %s blocks", b.Lang)
	}
	if b.IsHTTP() || b.Runner() != nil {
		// A request, or a block a runner runs such as Octave, has
		// nothing to type at: it runs as it
		// would anywhere.
		r, err := s.RunBlock(ctx, i)
		return r, false, err
	}
	if s.opts.Terminal == nil {
		return s.results[i], false, ErrNoTTY
	}
	s.Reap()
	r = &Result{Block: b, Ran: true, Start: s.now()}
	s.results[i] = r
	s.rotateAssets(b)
	s.emit(Event{Kind: Started, Block: b})
	defer func() { s.emit(Event{Kind: Done, Block: b, Result: r}) }()
	e, err := envFor(ctx, s.stack, s.d, b)
	if err != nil {
		r.Err = err
		return r, false, nil
	}
	defer restoreWD(e.Shell, b, r)
	t := *s.opts.Terminal
	// Typed at a prompt, it gets the shell's job control: ctrl+z stops
	// it, and jobs, fg and bg in a later block see it.
	t.JobControl = true
	rec := termrec.NewRecorder(t.Dims())
	pre, revoke := s.issue(b)
	s.logStart(b)
	defer s.logEnd(b, r, time.Now())
	giveBack := takeTTY(b, s.opts)
	r.Status, r.Exited, err = e.Shell.RunTerminal(ctx, pre+b.Body, t, rec)
	giveBack()
	revoke()
	if err != nil && !errors.Is(err, env.ErrExited) {
		r.Err = err
	}
	shown := rec.Recording()
	if !shown.FullScreen() {
		r.Stdout = []byte(shown.Text())
		return r, false, ctx.Err()
	}
	img, err := saveRecording(b, shown, s.opts)
	r.Image = img
	if r.Err == nil {
		r.Err = err
	}
	return r, true, ctx.Err()
}

// Unrecorded is the id an unrecorded command runs as: its $MDSH_BLOCK,
// and the block the audit log names.
const Unrecorded = "unrecorded"

// RunUnrecorded runs body, in the language lang, on Terminal as
// RunTyped runs a block, but as a block that isn't in the document: as
// the History pane runs a command while recording is off. It runs in
// the document's main shell, so what it changes there, such as the
// directory or a variable, is there for the blocks that run after it,
// but no result is kept and no event is sent. It reports whether the
// command took over the screen, and r's Stdout is the text it showed
// when it didn't.
func (s *Session) RunUnrecorded(ctx context.Context, lang, body string) (r *Result, fullScreen bool, err error) {
	return s.RunUnrecordedIn(ctx, env.TopLevel, lang, body)
}

// RunUnrecordedIn is RunUnrecorded in env name's shell, as the History
// pane runs a command while it is on a sub-env.
func (s *Session) RunUnrecordedIn(ctx context.Context, name, lang, body string) (r *Result, fullScreen bool, err error) {
	if err := s.checkFrontMatter(); err != nil {
		return nil, false, err
	}
	if s.opts.Terminal == nil {
		return nil, false, ErrNoTTY
	}
	attrs := doc.Attrs{}
	if name != env.TopLevel {
		attrs["env"] = name
	}
	b := &doc.Block{ID: Unrecorded, Lang: lang, Info: lang, Body: body, Attrs: attrs}
	s.Reap()
	r = &Result{Block: b, Ran: true, Start: s.now()}
	e, err := envFor(ctx, s.stack, s.d, b)
	if err != nil {
		r.Err = err
		return r, false, nil
	}
	t := *s.opts.Terminal
	t.JobControl = true
	rec := termrec.NewRecorder(t.Dims())
	pre, revoke := s.issue(b)
	s.logStart(b)
	defer s.logEnd(b, r, time.Now())
	giveBack := takeTTY(b, s.opts)
	r.Status, r.Exited, err = e.Shell.RunTerminal(ctx, pre+body, t, rec)
	giveBack()
	revoke()
	if err != nil && !errors.Is(err, env.ErrExited) {
		r.Err = err
	}
	shown := rec.Recording()
	if shown.FullScreen() {
		return r, true, ctx.Err()
	}
	r.Stdout = []byte(shown.Text())
	return r, false, ctx.Err()
}

func (s *Session) confirm(b *doc.Block) (Answer, error) {
	if s.opts.Confirm == nil {
		return Stop, fmt.Errorf("%w: %s", ErrNoConfirm, s.d.Label(b))
	}
	return s.askConfirm(b), nil
}

func (s *Session) run(ctx context.Context, b *doc.Block, r *Result) {
	s.seq++
	r.Seq, r.Deps = s.seq, depSeqs(s.d, s.results, b)
	r.Start = s.now()
	s.rotateAssets(b)
	s.emit(Event{Kind: Started, Block: b})
	s.logStart(b)
	if err := unbound(s.d, b); err != nil {
		// It would run with the variable empty: fail it instead.
		r.Ran, r.Err = true, err
		s.logEnd(b, r, time.Now())
		s.emit(Event{Kind: Done, Block: b, Result: r})
		return
	}
	if b.IsHTTP() {
		start := time.Now()
		runHTTP(ctx, s.d, b, r, s.opts, s.emit, LookupAt(s.lookup, s.d, s.results, b.Span.Start))
		s.logEnd(b, r, start)
		s.emit(Event{Kind: Done, Block: b, Result: r})
		return
	}
	if b.IsOctave() && s.runsWith(b.Lang) == "" {
		// mdsh's own interpreter, unless a plugin is enabled for
		// octave, which then runs it below, as any run plugin's block.
		start := time.Now()
		in, octx := s.octave.start(ctx)
		runOctave(octx, s.d, b, r, s.opts, in, TopEnv(s.d, s.opts), s.wanted[b.ID], s.emit)
		s.octave.done()
		s.logEnd(b, r, start)
		s.emit(Event{Kind: Done, Block: b, Result: r})
		return
	}
	if b.Runner() != nil {
		// A language the runners table has and mdsh doesn't run itself:
		// the plugin enabled for it runs it, or it fails without
		// running, never on the shell.
		start := time.Now()
		version := s.runPlugin(ctx, b, r)
		s.logEndWith(b, r, start, s.pluginFields(b, version))
		s.emit(Event{Kind: Done, Block: b, Result: r})
		return
	}
	if b.Attrs.Has("background") {
		s.background(ctx, b, r)
		return
	}
	defer s.logEnd(b, r, time.Now())
	pre, revoke := s.issue(b)
	stack := s.stack
	if s.side != nil {
		stack = s.side
	}
	runBlock(ctx, stack, s.d, b, pre, r, s.opts, s.emit, s.wanted[b.ID], tapeFor(s.d, s.results, b), LookupAt(s.lookup, s.d, s.results, b.Span.Start))
	revoke()
	s.emit(Event{Kind: Done, Block: b, Result: r})
}

// TopEnv is the environment of d's top-level shell: opts.Environ as the
// front matter's env.share filters it. A local document gets env.Base
// and the names its env.share gives, or everything when the list has
// "..." (doc.Options.FullEnv). A remote document (opts.Remote) gets only
// the names it gives: no base set, and nothing when it names nothing.
func TopEnv(d *doc.Document, opts Options) []string {
	vars := env.Vars(opts.Environ)
	share := d.Options.Env.Share
	if share == nil {
		share = []string{}
	}
	if opts.Remote {
		return env.Environ(env.FilterStrict(vars, share))
	}
	return env.Environ(env.Filter(vars, share))
}
