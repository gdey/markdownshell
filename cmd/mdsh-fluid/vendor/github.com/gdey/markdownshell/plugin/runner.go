package plugin

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/pluginabi"
	"github.com/gdey/markdownshell/run"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

// A run plugin runs blocks rather than drawing fences: it keeps a
// workspace, as an interpreter does, that every block of its language in
// a document runs in, in turn. See docs/plugins/octave.md.
//
// Its run.wasm runs in one child process per document session, started
// by the first block of its language and kept until the session ends,
// Stop drops it, or a fault ends it. The child's module reads a
// RunRequest a line and answers each with any number of Stream lines and
// one RunResponse.

// Run is a language a plugin runs, as blocks: a [[run]] in its
// manifest.
type Run struct {
	Lang string `toml:"lang"`
	// Out are the out= kinds it takes, the first the default:
	// pluginabi.OutKinds.
	Out []string `toml:"out"`
	// Workspace means every block of the language in a document shares
	// state, so env=, share= and wd= are refused.
	Workspace bool `toml:"workspace"`
	// Stream says it writes Stream lines while a block runs.
	Stream bool `toml:"stream"`
}

// Limits on a run plugin; see pluginabi.
const (
	RunTimeout     = pluginabi.RunTimeout
	RunGrace       = pluginabi.RunGrace
	RunMemoryPages = pluginabi.RunMemoryPages
	MaxRunEnv      = pluginabi.MaxRunEnv
	MaxRunOutput   = pluginabi.MaxRunOutput
	MaxFigures     = pluginabi.MaxFigures
	MaxStreamLine  = pluginabi.MaxStreamLine
	// maxRunLine is the longest line mdsh reads from a run plugin: a
	// response with its text and figures at their limits.
	maxRunLine = 2*MaxRunOutput + 2*MaxFigures + 1<<20
)

// Refused is a run's fault when its plugin may not run blocks: the user
// hasn't allowed it run.
const Refused = "refused"

// ErrNoRun is a run's error when no enabled plugin runs the block's
// language.
var ErrNoRun = errors.New("no plugin runs this language")

// Run is m's [[run]] for lang, or nil when it runs none.
func (m Manifest) Run(lang string) *Run {
	for i := range m.Runs {
		if m.Runs[i].Lang == lang {
			return &m.Runs[i]
		}
	}
	return nil
}

// DrawsNothing reports whether every one of m's languages is a control
// or one it runs, so it needs no outputs.
func (m Manifest) DrawsNothing() bool {
	for _, l := range m.Langs {
		if m.Control(l) == nil && m.Run(l) == nil {
			return false
		}
	}
	return len(m.Langs) > 0
}

// NeedsRunModule reports whether m's plugin has a run.wasm: it runs a
// language.
func (m Manifest) NeedsRunModule() bool { return len(m.Runs) > 0 }

func (m Manifest) checkRuns() []error {
	var errs []error
	seen := map[string]bool{}
	for _, r := range m.Runs {
		switch {
		case !slices.Contains(m.Langs, r.Lang):
			errs = append(errs, fmt.Errorf("run %q must be one of langs", r.Lang))
		case seen[r.Lang]:
			errs = append(errs, fmt.Errorf("run %q is declared twice", r.Lang))
		case m.Control(r.Lang) != nil:
			errs = append(errs, fmt.Errorf("run %q is a control too", r.Lang))
		case len(r.Out) == 0:
			errs = append(errs, fmt.Errorf("run %q: out must name at least one of %v", r.Lang, pluginabi.OutKinds))
		}
		for _, o := range r.Out {
			if !slices.Contains(pluginabi.OutKinds, o) {
				errs = append(errs, fmt.Errorf("run %q: out %q is not one of %v", r.Lang, o, pluginabi.OutKinds))
			}
		}
		if d, ok := defaultRunner(r.Lang); ok && (!slices.Equal(d.Out, r.Out) || d.Workspace != r.Workspace) {
			errs = append(errs, fmt.Errorf("run %q: out must be %v and workspace %v, as mdsh's own %s is", r.Lang, d.Out, d.Workspace, r.Lang))
		}
		seen[r.Lang] = true
	}
	if len(m.Runs) > 0 && m.ABI < RunABI {
		errs = append(errs, fmt.Errorf("a plugin with [[run]] speaks abi %d", RunABI))
	}
	if len(m.Runs) > 0 && !m.Needs.Run {
		errs = append(errs, errors.New("a plugin with [[run]] needs run"))
	}
	if len(m.Runs) == 0 && m.Needs.Run {
		errs = append(errs, errors.New("needs.run without a [[run]]"))
	}
	return errs
}

// defaultRunner is mdsh's own entry for lang, which a plugin that runs it
// must keep, so a document means the same with it or without it.
func defaultRunner(lang string) (doc.Runner, bool) {
	for _, r := range doc.DefaultRunners {
		if r.Lang == lang {
			return r, true
		}
	}
	return doc.Runner{}, false
}

// manifestCache is the manifests Runners read, by grant.
type manifestCache struct {
	mu sync.Mutex
	by map[string]*Manifest // by grantID; nil when it didn't read
}

var manifests manifestCache

// manifestOf reads g's manifest, verified, once for each version of it,
// or nil.
func (h *Host) manifestOf(g Grant) *Manifest {
	id := grantID(g)
	manifests.mu.Lock()
	defer manifests.mu.Unlock()
	if m, ok := manifests.by[id]; ok {
		return m
	}
	var mp *Manifest
	if data, err := readVerified(filepath.Join(h.opts.Dir, g.Name), ManifestFile, g); err == nil {
		if m, err := ParseManifest(data); err == nil {
			mp = &m
		}
	}
	if manifests.by == nil {
		manifests.by = map[string]*Manifest{}
	}
	manifests.by[id] = mp
	return mp
}

// Runners are the languages the enabled plugins run, as blocks: the
// table doc.ParseWith takes. A language is in it when its plugin is
// enabled for it, whatever the user allowed, so a document means the
// same: a block whose plugin may not run fails closed rather than
// showing as code. Only the manifest is read, verified, not the module.
func (h *Host) Runners() []doc.Runner {
	if h == nil {
		return nil
	}
	gs, err := h.opts.Store.Grants()
	if err != nil {
		return nil
	}
	var out []doc.Runner
	for _, g := range gs {
		if !g.Enabled {
			continue
		}
		m := h.manifestOf(g)
		if m == nil || !m.Supported() {
			continue
		}
		for _, r := range m.Runs {
			if slices.Contains(g.Langs, r.Lang) {
				out = append(out, doc.Runner{Lang: r.Lang, Out: slices.Clone(r.Out), Workspace: r.Workspace})
			}
		}
	}
	return out
}

// RunsWith names the enabled plugin that runs lang, or "".
func (h *Host) RunsWith(lang string) string {
	if h == nil {
		return ""
	}
	g, ok := h.opts.Store.For(lang)
	if !ok {
		return ""
	}
	if m := h.manifestOf(g); m != nil && m.Run(lang) != nil {
		return g.Name
	}
	return ""
}

// Runner runs one language's blocks for one document session, in its
// plugin's process, which it starts on the first block and keeps. A nil
// *Runner runs nothing. Kill and Close may come from another goroutine
// while Run runs; Run itself runs one block at a time.
type Runner struct {
	h    *Host
	lang string

	run sync.Mutex // one block at a time

	mu   sync.Mutex
	p    *runProc
	busy bool
}

// Runner returns the runner for lang's blocks, for one session. Nothing
// starts until a block runs.
func (h *Host) Runner(lang string) *Runner {
	if h == nil {
		return nil
	}
	return &Runner{h: h, lang: lang}
}

// runProc is a run plugin's live process.
type runProc struct {
	plugin, version, id string
	cmd                 *exec.Cmd
	stdin               io.WriteCloser
	out                 *bufio.Reader
	stderr              *lockedCapped
	e                   *running
	// done is closed when the process has ended; killed then says it
	// was killed from the Processes tab.
	done   chan struct{}
	killed bool
	// why is set by mdsh when it kills the process: DropStop,
	// DropTimeout or DropFault.
	whyMu sync.Mutex
	why   string
}

func (p *runProc) setWhy(why string) {
	p.whyMu.Lock()
	defer p.whyMu.Unlock()
	if p.why == "" {
		p.why = why
	}
}

func (p *runProc) getWhy() string {
	p.whyMu.Lock()
	defer p.whyMu.Unlock()
	return p.why
}

func (p *runProc) alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *runProc) kill(why string) {
	p.setWhy(why)
	p.cmd.Process.Kill()
}

// Trusted reports whether the plugin that runs the runner's language is
// one mdsh vouches for: bundled, or signed by mdsh.
func (r *Runner) Trusted() bool {
	if r == nil {
		return false
	}
	g, ok := r.h.opts.Store.For(r.lang)
	return ok && r.h.opts.Store.Trusted(g.Name)
}

// Run runs req, a block, in the workspace, starting the plugin's
// process if there is none, and calls stream with what it streams
// while it runs. secrets are the names in req.Env that hold a secret
// input's value: a plugin mdsh doesn't vouch for gets "" for each. It
// returns ErrNoRun when no enabled plugin runs req.Lang, and a *Fault
// when its plugin may not run, failed or was stopped; then the
// workspace is gone, but for Refused, NotLoaded and TooLarge.
func (r *Runner) Run(ctx context.Context, req pluginabi.RunRequest, secrets []string, stream func(pluginabi.Stream)) (*pluginabi.RunResponse, string, error) {
	resp, version, err := r.run1(ctx, req, secrets, stream)
	if errors.Is(err, ErrNoRun) {
		err = fmt.Errorf("nothing here runs %s: install a plugin that runs it, enable it for %s and allow it to run blocks in Settings › Plugins (%w)", r.lang, r.lang, err)
	}
	return resp, version, err
}

func (r *Runner) run1(ctx context.Context, req pluginabi.RunRequest, secrets []string, stream func(pluginabi.Stream)) (*pluginabi.RunResponse, string, error) {
	if r == nil {
		return nil, "", ErrNoRun
	}
	r.run.Lock()
	defer r.run.Unlock()
	h := r.h
	g, ok := h.opts.Store.For(r.lang)
	if !ok {
		r.drop(pluginabi.DropClosed)
		return nil, "", ErrNoRun
	}
	m := h.manifestOf(g)
	if m == nil || m.Run(r.lang) == nil {
		// Its manifest can't be read as approved: say so as Verify
		// does.
		if _, _, err := Verify(filepath.Join(h.opts.Dir, g.Name), g); err != nil {
			return nil, "", &Fault{Plugin: g.Name, Reason: NotLoaded, Note: err.Error()}
		}
		return nil, "", ErrNoRun
	}
	if !slices.Contains(g.Allow, NeedRun) {
		h.event(EventRefused, audit.Fields{FieldPlugin: g.Name, audit.FieldBlock: req.ID, audit.FieldWhat: pluginabi.RefusedRun})
		return nil, "", &Fault{Plugin: g.Name, Reason: Refused, Note: fmt.Sprintf("not allowed to run blocks: allow it in Settings › Plugins, or with mdsh plugin allow %s run", g.Name)}
	}
	if len(req.Body) > MaxBody {
		return nil, "", &Fault{Plugin: g.Name, Reason: TooLarge, Note: fmt.Sprintf("not run: the block is over %d MiB", MaxBody>>20)}
	}
	n := 0
	for k, v := range req.Env {
		n += len(k) + len(v)
	}
	if n > MaxRunEnv {
		return nil, "", &Fault{Plugin: g.Name, Reason: TooLarge, Note: fmt.Sprintf("not run: its environment is over %d MiB", MaxRunEnv>>20)}
	}
	req.Env = maps.Clone(req.Env)
	if !h.opts.Store.Trusted(g.Name) {
		kept := 0
		for _, name := range secrets {
			if _, ok := req.Env[name]; ok {
				req.Env[name] = ""
				kept++
			}
		}
		if kept > 0 {
			h.event(EventRefused, audit.Fields{FieldPlugin: g.Name, audit.FieldBlock: req.ID, audit.FieldWhat: pluginabi.RefusedSecret, FieldDropped: kept})
		}
	}
	req.V, req.Op, req.Lang = RunABI, pluginabi.OpRun, r.lang
	req.Settings = m.Values(g.Settings)
	if req.Timeout <= 0 {
		req.Timeout = int(RunTimeout / time.Millisecond)
	}
	if req.Figures == "" {
		req.Figures = pluginabi.FigurePNG
	}

	p, err := r.proc(ctx, g, *m)
	if err != nil {
		return nil, "", err
	}
	resp, err := r.send(ctx, p, req, stream)
	return resp, p.version, err
}

// proc is the live process for g, started if there is none or the one
// there is runs another plugin, or another version of it.
func (r *Runner) proc(ctx context.Context, g Grant, m Manifest) (*runProc, error) {
	id := grantID(g)
	r.mu.Lock()
	p := r.p
	r.mu.Unlock()
	if p != nil && (!p.alive() || p.id != id) {
		why := pluginabi.DropClosed
		if !p.alive() {
			why = pluginabi.DropFault
			if p.killed {
				why = pluginabi.DropStop
			}
		}
		r.drop(why)
		p = nil
	}
	if p != nil {
		return p, nil
	}
	h := r.h
	start := time.Now()
	wasm, err := readVerified(filepath.Join(h.opts.Dir, g.Name), RunModuleFile, g)
	if err == nil && !m.Supported() {
		err = fmt.Errorf("needs a newer mdsh (%s)", m.Unsupported())
	}
	if err != nil {
		return nil, &Fault{Plugin: g.Name, Reason: NotLoaded, Note: err.Error()}
	}
	p, err = h.startRun(ctx, g.Name, r.lang, wasm)
	if err != nil {
		note := "its process didn't start: " + err.Error()
		reason := Trap
		if errors.Is(err, errSlowStart) {
			reason, note = TimedOut, fmt.Sprintf("its process took over %s to start", startLimit)
		}
		h.event(EventFault, audit.Fields{FieldPlugin: g.Name, audit.FieldReason: reason, FieldNote: note})
		return nil, &Fault{Plugin: g.Name, Reason: reason, Note: note}
	}
	p.plugin, p.version, p.id = g.Name, m.Version, id
	h.event(EventLoad, audit.Fields{FieldPlugin: g.Name, audit.FieldVersion: m.Version, FieldHashes: g.Hashes, FieldLangs: []string{r.lang}, audit.FieldMs: time.Since(start).Milliseconds()})
	r.mu.Lock()
	r.p = p
	r.mu.Unlock()
	return p, nil
}

// send runs req in p.
func (r *Runner) send(ctx context.Context, p *runProc, req pluginabi.RunRequest, stream func(pluginabi.Stream)) (*pluginabi.RunResponse, error) {
	h := r.h
	line, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	r.setBusy(true, req.Name)
	defer r.setBusy(false, "")
	p.stderr.Reset()
	start := time.Now()
	// The plugin stops the block at its budget; mdsh kills the process
	// a grace after it, or when the run is stopped.
	late := time.AfterFunc(time.Duration(req.Timeout)*time.Millisecond+RunGrace, func() { p.kill(pluginabi.DropTimeout) })
	defer late.Stop()
	stop := context.AfterFunc(ctx, func() { p.kill(pluginabi.DropStop) })
	defer stop()

	fault := func(reason, note string) (*pluginabi.RunResponse, error) {
		p.kill(pluginabi.DropFault)
		<-p.done
		h.event(EventFault, audit.Fields{FieldPlugin: p.plugin, audit.FieldBlock: req.ID, audit.FieldReason: reason, FieldNote: note})
		why := p.getWhy()
		if reason == Killed {
			why = pluginabi.DropStop
		}
		r.drop(why)
		return nil, fmt.Errorf("%w; the %s workspace is gone, so the next %s block starts a new one", &Fault{Plugin: p.plugin, Reason: reason, Note: note}, r.lang, r.lang)
	}
	// died reads why p ended without an answer.
	died := func() (*pluginabi.RunResponse, error) {
		<-p.done
		switch p.getWhy() {
		case pluginabi.DropTimeout:
			return fault(TimedOut, fmt.Sprintf("didn't answer within %s of the block's %s budget, so its process was killed", RunGrace, time.Duration(req.Timeout)*time.Millisecond))
		case pluginabi.DropStop:
			return fault(Killed, "stopped")
		}
		if p.killed {
			return fault(Killed, "killed from the Processes tab")
		}
		errs := p.stderr.String()
		if strings.Contains(errs, "out of memory") {
			return fault(OutOfMemory, fmt.Sprintf("ran out of memory (%d MiB)", RunMemoryPages*64>>10))
		}
		if trap, ok := strings.CutPrefix(lastLine(errs), childTrap); ok {
			return fault(Trap, "crashed: "+trap)
		}
		note := fmt.Sprintf("exited with status %d", p.cmd.ProcessState.ExitCode())
		if last := lastLine(errs); last != "" {
			note += ": " + last
		}
		return fault(Exited, note)
	}
	if _, err := p.stdin.Write(append(line, '\n')); err != nil {
		return died()
	}
	var text, figBytes int
	for {
		raw, err := readLine(p.out, maxRunLine)
		if errors.Is(err, errLongLine) {
			return fault(TooMuch, fmt.Sprintf("wrote a line over %d MiB", maxRunLine>>20))
		}
		if err != nil {
			return died()
		}
		l, err := pluginabi.ParseRunLine(raw)
		if err != nil {
			return fault(BadResponse, "wrote a line mdsh can't read: "+firstLine(err.Error()))
		}
		if l.Stream.Stream != "" {
			if len(raw) > MaxStreamLine {
				return fault(TooMuch, fmt.Sprintf("streamed a line over %d KiB", MaxStreamLine>>10))
			}
			switch l.Stream.Stream {
			case pluginabi.StreamStdout, pluginabi.StreamStderr:
				if text += len(l.Stream.Data); text > MaxRunOutput {
					return fault(TooMuch, fmt.Sprintf("wrote more than %d MiB", MaxRunOutput>>20))
				}
			case pluginabi.StreamFigure:
				if l.Stream.Figure == nil {
					return fault(BadResponse, "streamed a figure line with no figure")
				}
				n, err := checkFigure(*l.Stream.Figure)
				if err != nil {
					return fault(BadResponse, "figure: "+err.Error())
				}
				if figBytes += n; figBytes > MaxFigures {
					return fault(TooMuch, fmt.Sprintf("drew more than %d MiB of figures", MaxFigures>>20))
				}
			default:
				return fault(BadResponse, fmt.Sprintf("streamed %q, which is no stream", l.Stream.Stream))
			}
			if stream != nil {
				stream(l.Stream)
			}
			continue
		}
		resp := l.RunResponse
		if len(resp.Stdout)+len(resp.Stderr) > MaxRunOutput {
			return fault(TooMuch, fmt.Sprintf("wrote more than %d MiB", MaxRunOutput>>20))
		}
		figBytes = 0
		for _, f := range resp.Figures {
			n, err := checkFigure(f)
			if err != nil {
				return fault(BadResponse, "figure: "+err.Error())
			}
			if figBytes += n; figBytes > MaxFigures {
				return fault(TooMuch, fmt.Sprintf("drew more than %d MiB of figures", MaxFigures>>20))
			}
		}
		// Only the variables asked for, each as text.
		vars := map[string]string{}
		for _, name := range req.Vars {
			vars[name] = resp.Vars[name]
		}
		resp.Vars = vars
		h.event(EventRun, audit.Fields{FieldPlugin: p.plugin, audit.FieldBlock: req.ID, FieldLang: req.Lang, audit.FieldMs: time.Since(start).Milliseconds(), pluginabi.FieldExit: resp.Status, FieldBytes: len(resp.Stdout) + len(resp.Stderr), pluginabi.FieldFigures: len(resp.Figures), pluginabi.FieldVars: append([]string{}, req.Vars...)})
		h.pluginEvents(p.plugin, req.ID, resp.Events)
		resp.Events = nil
		return &resp, nil
	}
}

// checkFigure checks that f is a PNG or an SVG, and returns its size.
func checkFigure(f pluginabi.Figure) (int, error) {
	data, err := base64.StdEncoding.DecodeString(f.Data)
	if err != nil {
		return 0, err
	}
	switch f.MIME {
	case PNG:
		if !bytes.HasPrefix(data, []byte("\x89PNG")) {
			return 0, errors.New("not a PNG")
		}
	case SVG:
	default:
		return 0, fmt.Errorf("%q is neither %s nor %s", f.MIME, PNG, SVG)
	}
	return len(data), nil
}

var errLongLine = errors.New("line too long")

// readLine reads one line from br, less its newline, failing past max.
func readLine(br *bufio.Reader, max int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := br.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > max {
			return nil, errLongLine
		}
		switch {
		case err == nil:
			return bytes.TrimRight(line, "\r\n"), nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return nil, err
		}
	}
}

func (r *Runner) setBusy(busy bool, block string) {
	r.mu.Lock()
	p := r.p
	r.busy = busy
	r.mu.Unlock()
	if p != nil {
		r.h.mu.Lock()
		p.e.r.Idle, p.e.r.Block = !busy, block
		p.e.blockStart = time.Now()
		r.h.mu.Unlock()
	}
}

// drop forgets the runner's process, killing it if it is alive, and
// logs that its workspace is gone, and why.
func (r *Runner) drop(why string) {
	r.mu.Lock()
	p := r.p
	r.p = nil
	r.mu.Unlock()
	if p == nil {
		return
	}
	if p.alive() {
		p.kill(why)
		<-p.done
	}
	r.h.event(pluginabi.EventWorkspace, audit.Fields{FieldPlugin: p.plugin, FieldLang: r.lang, audit.FieldReason: why})
}

// Kill kills the runner's process if a block is running in it, as Stop
// does, and reports whether one was. The block fails, and the next
// starts a new workspace.
func (r *Runner) Kill() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	p, busy := r.p, r.busy
	r.mu.Unlock()
	if p == nil || !busy {
		return false
	}
	p.kill(pluginabi.DropStop)
	return true
}

// Close ends the runner's process, if it has one: it asks the plugin
// to end, closes its stdin, and kills it if it is still there a second
// later.
func (r *Runner) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	p := r.p
	r.mu.Unlock()
	if p == nil {
		return
	}
	if p.alive() {
		line, _ := json.Marshal(pluginabi.RunRequest{V: RunABI, Op: pluginabi.OpClose})
		p.stdin.Write(append(line, '\n'))
		p.stdin.Close()
		select {
		case <-p.done:
		case <-time.After(time.Second):
		}
	}
	r.drop(pluginabi.DropClosed)
}

// Busy reports whether a block is running in the runner's process.
func (r *Runner) Busy() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.busy
}

// childRunEnv, with childEnv, starts a run plugin's child.
const childRunEnv = "MDSH_PLUGIN_RUN"

// childTrap starts the stderr line a run child writes when its module
// fails other than by exiting.
const childTrap = "mdsh: trap: "

// startRun starts a run plugin's process for wasm and waits until it is
// ready for its first request.
func (h *Host) startRun(ctx context.Context, plugin, lang string, wasm []byte) (*runProc, error) {
	exe := h.opts.Exec
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	job, err := json.Marshal(childJob{CacheDir: h.opts.CacheDir, MemoryPages: RunMemoryPages, Module: len(wasm)})
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe)
	cmd.Env = append(childEnviron(), childRunEnv+"=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &lockedCapped{c: capped{max: MaxStderr, drop: true}}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &runProc{cmd: cmd, stdin: stdin, out: bufio.NewReaderSize(stdout, 64<<10), stderr: stderr, done: make(chan struct{})}
	p.e = h.started(Running{PID: cmd.Process.Pid, Plugin: plugin, Lang: lang, Runs: true, Idle: true}, cmd.Process)
	go func() {
		cmd.Wait()
		p.killed = h.ended(p.e)
		close(p.done)
	}()
	ready := make(chan error, 1)
	go func() {
		if _, err := stdin.Write(append(append(job, '\n'), wasm...)); err != nil {
			ready <- err
			return
		}
		got := make([]byte, len(childReady))
		if _, err := io.ReadFull(p.out, got); err != nil {
			ready <- fmt.Errorf("%w: %s", errChild, lastLine(stderr.String()))
			return
		}
		if string(got) != childReady {
			ready <- errors.New("it wrote before it was ready")
			return
		}
		ready <- nil
	}()
	select {
	case err = <-ready:
	case <-time.After(startLimit):
		err = errSlowStart
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		cmd.Process.Kill()
		<-p.done
		return nil, err
	}
	return p, nil
}

// runChildMain is a run plugin's process: it reads the job and the
// module, writes childReady once the module is compiled, and runs it on
// the rest of in, writing to out and errs. It returns the status the
// process exits with: the module's, or 70 when it failed other than by
// exiting, as errs's last line says.
func runChildMain(in io.Reader, out, errs io.Writer) int {
	r := bufio.NewReader(in)
	fail := func(err error) int {
		fmt.Fprintln(errs, childTrap+firstLine(err.Error()))
		return 70
	}
	line, err := r.ReadBytes('\n')
	if err != nil {
		return fail(err)
	}
	var job childJob
	if err := json.Unmarshal(line, &job); err != nil {
		return fail(err)
	}
	wasm := make([]byte, job.Module)
	if _, err := io.ReadFull(r, wasm); err != nil {
		return fail(err)
	}
	ctx := context.Background()
	cfg := wazero.NewRuntimeConfig().WithMemoryLimitPages(job.MemoryPages)
	if job.CacheDir != "" {
		if c, err := wazero.NewCompilationCacheWithDir(job.CacheDir); err == nil {
			cfg = cfg.WithCompilationCache(c)
		}
	}
	rt := wazero.NewRuntimeWithConfig(ctx, cfg)
	wasi_snapshot_preview1.MustInstantiate(ctx, rt)
	mod, err := rt.CompileModule(ctx, wasm)
	if err != nil {
		return fail(fmt.Errorf("compiling: %w", err))
	}
	mcfg := wazero.NewModuleConfig().
		WithName("").
		WithStdin(r).
		WithStdout(out).
		WithStderr(errs).
		// Random from the host; a monotonic clock that moves, so the
		// plugin can stop a block at its budget, and a wall clock that
		// doesn't, so what a block prints doesn't depend on when it
		// ran. No files, no arguments, and no environment but the
		// collector's limit.
		WithRandSource(rand.Reader).
		WithSysNanotime().
		WithSysNanosleep().
		WithEnv("GOMEMLIMIT", pluginabi.RunGOMEMLIMIT)
	if _, err := io.WriteString(out, childReady); err != nil {
		return fail(err)
	}
	m, err := rt.InstantiateModule(ctx, mod, mcfg)
	if m != nil {
		m.Close(ctx)
	}
	if err != nil {
		var exit *sys.ExitError
		if errors.As(err, &exit) {
			return int(exit.ExitCode())
		}
		return fail(err)
	}
	return 0
}

// lockedCapped is a capped buffer written from one goroutine and read
// from another.
type lockedCapped struct {
	mu sync.Mutex
	c  capped
}

func (l *lockedCapped) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.c.Write(p)
}

func (l *lockedCapped) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.c.String()
}

func (l *lockedCapped) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.c.Reset()
	l.c.over = false
}

// Runs runs one session's plugin blocks: a Runner for each language,
// made on its first block. It is run.PluginRuns.
type Runs struct {
	h  *Host
	mu sync.Mutex
	by map[string]*Runner
}

// Runs returns the runs for a session, which logs to h's log.
func (h *Host) Runs() run.PluginRuns { return &Runs{h: h} }

func (rs *Runs) runner(lang string) *Runner {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if r, ok := rs.by[lang]; ok {
		return r
	}
	r := rs.h.Runner(lang)
	if rs.by == nil {
		rs.by = map[string]*Runner{}
	}
	rs.by[lang] = r
	return r
}

// Run runs req with the runner for its language.
func (rs *Runs) Run(ctx context.Context, req pluginabi.RunRequest, secrets []string, stream func(pluginabi.Stream)) (*pluginabi.RunResponse, string, error) {
	r := rs.runner(req.Lang)
	if r == nil {
		return nil, "", fmt.Errorf("nothing here runs %s: plugins are off (%w)", req.Lang, ErrNoRun)
	}
	return r.Run(ctx, req, secrets, stream)
}

// RunsWith names the plugin enabled for lang that runs it, or "".
func (rs *Runs) RunsWith(lang string) string { return rs.h.RunsWith(lang) }

// Kill kills the process running a block, if one is.
func (rs *Runs) Kill() bool {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	killed := false
	for _, r := range rs.by {
		if r.Kill() {
			killed = true
		}
	}
	return killed
}

// Close ends every runner's process.
func (rs *Runs) Close() {
	rs.mu.Lock()
	by := rs.by
	rs.by = nil
	rs.mu.Unlock()
	for _, r := range by {
		r.Close()
	}
}
