package plugin

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

// A render runs in a child process: mdsh, or mdsh-gui, started again
// with childEnv set. The host kills it when its time is up. wazero can
// stop a module itself only by checking for it as the module runs
// (WithCloseOnContextDone), which made a plugin about three times as
// slow; a process can be stopped from outside at no cost to it.
//
// The parent writes the child a childJob as one JSON line, then the
// module's bytes, then the request; the child writes back one
// childResult as JSON, after a childReady line once the module is
// compiled and about to run. The time limit starts from that line, so
// the child's start-up (an exec that the system may check first, as
// macOS does a new binary, and reading the compile cache) doesn't eat
// into the plugin's time. The module goes by its bytes rather than its
// path, so what runs is what the parent verified.
const childEnv = "MDSH_PLUGIN_CHILD"

// childReady is the line the child writes when the module is about to
// run.
const childReady = "ready\n"

// startLimit is how long a child has to get ready: generous, since a
// module missing from the cache is compiled there.
const startLimit = time.Minute

type childJob struct {
	// CacheDir is where compiled modules are kept, so the child doesn't
	// compile what the parent did. Empty compiles each time.
	CacheDir    string `json:"cache_dir"`
	MemoryPages uint32 `json:"memory_pages"`
	MaxResponse int    `json:"max_response"`
	MaxStderr   int    `json:"max_stderr"`
	// Module and Request are the lengths of what follows the line.
	Module  int `json:"module"`
	Request int `json:"request"`
}

type childResult struct {
	Stdout []byte `json:"stdout"`
	Stderr string `json:"stderr"`
	// Over is set when the plugin wrote more than MaxResponse.
	Over bool `json:"over,omitempty"`
	// Exit is the plugin's exit status when it exited with one other
	// than 0; Err is why it failed otherwise, such as a trap.
	Exit *uint32 `json:"exit,omitempty"`
	Err  string  `json:"err,omitempty"`
}

// A Host starts its own executable as the child, which is whatever
// program imported this package: mdsh, mdsh-gui or a test binary. The
// package's init takes it over before its main runs.
func init() { childMain() }

// childMain runs a plugin's render and exits, when this process was
// started as a Host's child; otherwise it returns at once.
func childMain() {
	if os.Getenv(childEnv) != "1" {
		return
	}
	if os.Getenv(childRunEnv) == "1" {
		os.Exit(runChildMain(os.Stdin, os.Stdout, os.Stderr))
	}
	res := child(os.Stdin, func() { os.Stdout.WriteString(childReady) })
	if err := json.NewEncoder(os.Stdout).Encode(res); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// child runs the job read from in, calling ready just before the
// module runs.
func child(in io.Reader, ready func()) childResult {
	r := bufio.NewReader(in)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return childResult{Err: "reading the job: " + err.Error()}
	}
	var job childJob
	if err := json.Unmarshal(line, &job); err != nil {
		return childResult{Err: "reading the job: " + err.Error()}
	}
	wasm := make([]byte, job.Module)
	req := make([]byte, job.Request)
	if _, err := io.ReadFull(r, wasm); err != nil {
		return childResult{Err: "reading the module: " + err.Error()}
	}
	if _, err := io.ReadFull(r, req); err != nil {
		return childResult{Err: "reading the request: " + err.Error()}
	}
	ctx := context.Background()
	cfg := wazero.NewRuntimeConfig().WithMemoryLimitPages(job.MemoryPages)
	if job.CacheDir != "" {
		if c, err := wazero.NewCompilationCacheWithDir(job.CacheDir); err == nil {
			cfg = cfg.WithCompilationCache(c)
		}
	}
	// The runtime isn't closed: the process exits once the answer is
	// written, which frees it.
	rt := wazero.NewRuntimeWithConfig(ctx, cfg)
	wasi_snapshot_preview1.MustInstantiate(ctx, rt)
	mod, err := rt.CompileModule(ctx, wasm)
	if err != nil {
		return childResult{Err: "compiling: " + err.Error()}
	}
	stdout := &capped{max: job.MaxResponse}
	stderr := &capped{max: job.MaxStderr, drop: true}
	mcfg := wazero.NewModuleConfig().
		WithName("").
		WithStdin(bytes.NewReader(req)).
		WithStdout(stdout).
		WithStderr(stderr).
		// Random from the host; the clocks are wazero's fakes, which
		// don't tell the time, and there are no files, no
		// environment and no arguments.
		WithRandSource(rand.Reader)
	ready()
	m, err := rt.InstantiateModule(ctx, mod, mcfg)
	if m != nil {
		m.Close(ctx)
	}
	res := childResult{Stdout: stdout.Bytes(), Stderr: stderr.String(), Over: stdout.over}
	if err != nil {
		var exit *sys.ExitError
		if errors.As(err, &exit) {
			code := exit.ExitCode()
			res.Exit = &code
		} else {
			res.Err = err.Error()
		}
	}
	return res
}

// errChild is a child that died or answered with nothing a host can
// read, as when it was killed.
var errChild = errors.New("the plugin's process ended without an answer")

// errKilled is a render killed by Kill.
var errKilled = errors.New("killed")

// errTimedOut is a render that ran past its time; errSlowStart a child
// that took past startLimit to get ready.
var (
	errTimedOut  = errors.New("timed out")
	errSlowStart = errors.New("slow to start")
)

// runChild runs wasm on req in a child process, which is killed when
// ctx is done, when it isn't ready within startLimit, or when it has
// run for timeout after that; r says what it is, for Running.
func (h *Host) runChild(ctx context.Context, timeout time.Duration, r Running, wasm, req []byte) (childResult, error) {
	exe := h.opts.Exec
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return childResult{}, err
		}
	}
	job, err := json.Marshal(childJob{
		CacheDir:    h.opts.CacheDir,
		MemoryPages: MemoryPages,
		MaxResponse: MaxResponse,
		MaxStderr:   MaxStderr,
		Module:      len(wasm),
		Request:     len(req),
	})
	if err != nil {
		return childResult{}, err
	}
	in := make([]byte, 0, len(job)+1+len(wasm)+len(req))
	in = append(append(append(append(in, job...), '\n'), wasm...), req...)
	cmd := exec.Command(exe)
	// Nothing of the user's environment: the child needs none, and the
	// plugin gets none either way.
	cmd.Env = childEnviron()
	cmd.Stdin = bytes.NewReader(in)
	// The answer holds the plugin's stdout as base64, and its stderr.
	out := &capped{max: 2*MaxResponse + 2*MaxStderr + 4096}
	errOut := &capped{max: MaxStderr, drop: true}
	// The child is killed when it's late: startLimit to get ready,
	// then timeout to run. mu keeps the timer, which the ready line
	// swaps from the goroutine copying the child's output.
	var (
		late  atomic.Pointer[error]
		mu    sync.Mutex
		timer *time.Timer
	)
	swap := func(d time.Duration, why *error) {
		mu.Lock()
		defer mu.Unlock()
		if timer.Stop() {
			proc := cmd.Process
			timer = time.AfterFunc(d, func() {
				if why != nil {
					late.Store(why)
				}
				proc.Kill()
			})
		}
	}
	cmd.Stdout, cmd.Stderr = &readyWatch{
		out:   out,
		ready: func() { swap(timeout, &errTimedOut) },
		// The answer is in: the time the child takes to exit isn't
		// the plugin's, but a child that doesn't is killed.
		done: func() { swap(startLimit, nil) },
	}, errOut
	mu.Lock()
	if err := cmd.Start(); err != nil {
		mu.Unlock()
		return childResult{}, err
	}
	proc := cmd.Process
	timer = time.AfterFunc(startLimit, func() { late.Store(&errSlowStart); proc.Kill() })
	mu.Unlock()
	stop := context.AfterFunc(ctx, func() { proc.Kill() })
	r.PID = proc.Pid
	e := h.started(r, proc)
	err = cmd.Wait()
	killed := h.ended(e)
	stop()
	mu.Lock()
	timer.Stop()
	mu.Unlock()
	if ctx.Err() != nil {
		return childResult{}, ctx.Err()
	}
	if killed {
		return childResult{}, errKilled
	}
	if why := late.Load(); why != nil {
		return childResult{}, *why
	}
	var res childResult
	if jerr := json.Unmarshal(out.Bytes(), &res); jerr != nil {
		note := errChild.Error()
		if err != nil {
			note += ": " + err.Error()
		}
		if last := lastLine(errOut.String()); last != "" {
			note += ": " + last
		}
		return childResult{}, fmt.Errorf("%w (%s)", errChild, strings.TrimPrefix(note, errChild.Error()+": "))
	}
	return res, nil
}

// readyWatch passes what the child writes to out, less the childReady
// line it starts with, calling ready when that line is in and done when
// the answer, the line after it, is.
type readyWatch struct {
	out         io.Writer
	ready, done func()
	head        []byte
	seen, ended bool
}

func (w *readyWatch) Write(p []byte) (int, error) {
	if w.seen {
		if !w.ended && bytes.IndexByte(p, '\n') >= 0 {
			w.ended = true
			w.done()
		}
		return w.out.Write(p)
	}
	n := len(p)
	w.head = append(w.head, p...)
	if len(w.head) < len(childReady) {
		return n, nil
	}
	w.seen = true
	rest := w.head
	if string(w.head[:len(childReady)]) == childReady {
		rest = w.head[len(childReady):]
		w.ready()
	}
	w.head = nil
	if _, err := w.Write(rest); err != nil {
		return 0, err
	}
	return n, nil
}

// childEnviron is the child's environment: childEnv, and on Windows
// what a process there can't start without.
func childEnviron() []string {
	env := []string{childEnv + "=1"}
	if runtime.GOOS == "windows" {
		for _, k := range []string{"SystemRoot", "SYSTEMROOT", "TEMP", "TMP"} {
			if v, ok := os.LookupEnv(k); ok {
				env = append(env, k+"="+v)
			}
		}
	}
	return env
}
