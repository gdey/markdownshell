package run_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/render"
	"github.com/gdey/markdownshell/run"
)

// A run plugin built from source, once for the test binary.
type builtPlugin struct {
	once sync.Once
	wasm []byte
	err  error
}

var (
	tallyBuild  builtPlugin
	octaveBuild builtPlugin
	// cacheDir keeps compiled modules for the whole test binary, so
	// each test doesn't compile the octave plugin's again.
	cacheOnce sync.Once
	cacheDir  string
)

// build builds the run plugin in dir into its run.wasm, once.
func (bp *builtPlugin) build(t *testing.T, dir string) []byte {
	t.Helper()
	bp.once.Do(func() {
		tmp, err := os.MkdirTemp("", "mdsh-plugin-")
		if err != nil {
			bp.err = err
			return
		}
		defer os.RemoveAll(tmp)
		cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", filepath.Join(tmp, "run.wasm"), ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off", "CGO_ENABLED=0", "GOTOOLCHAIN=local")
		if _, err := os.Stat(filepath.Join(dir, "vendor")); err != nil {
			cmd.Env = append(cmd.Env, "GOFLAGS=-mod=mod")
		} else {
			cmd.Env = append(cmd.Env, "GOFLAGS=-mod=vendor")
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			bp.err = fmt.Errorf("building %s: %w\n%s", dir, err, out)
			return
		}
		bp.wasm, bp.err = os.ReadFile(filepath.Join(tmp, "run.wasm"))
	})
	if bp.err != nil {
		t.Fatal(bp.err)
	}
	return bp.wasm
}

// runPluginHost installs the run plugin name, built from source in
// dir, enabled and, with allow, allowed to run, and returns a host for
// it logging to log.
func runPluginHost(t *testing.T, bp *builtPlugin, name, dir string, allow bool, log plugin.Logger) *plugin.Host {
	t.Helper()
	wasm := bp.build(t, dir)
	src := t.TempDir()
	for _, f := range []string{"plugin.toml", "README.md"} {
		data, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(src, f), data, 0o644)
	}
	os.WriteFile(filepath.Join(src, "run.wasm"), wasm, 0o644)
	root := t.TempDir()
	plugins := filepath.Join(root, "plugins")
	st := plugin.OpenStore(filepath.Join(root, "plugins.json"))
	if _, err := plugin.Install(context.Background(), plugins, st, src); err != nil {
		t.Fatal(err)
	}
	mg := &plugin.Manager{Dir: plugins, Store: st}
	if _, err := mg.Enable(name, nil); err != nil {
		t.Fatal(err)
	}
	if allow {
		if err := mg.Allow(name, plugin.NeedRun, true); err != nil {
			t.Fatal(err)
		}
	}
	cacheOnce.Do(func() {
		cacheDir, _ = os.MkdirTemp("", "mdsh-plugin-cache-")
	})
	h := plugin.New(plugin.Options{Dir: plugins, Store: st, Log: log, CacheDir: cacheDir})
	t.Cleanup(func() { h.Close() })
	return h
}

// tallyHost installs plugin/testdata/tally, a run plugin for tally, a
// made-up language, enabled and, with allow, allowed to run, and returns
// a host for it logging to log.
func tallyHost(t *testing.T, allow bool, log plugin.Logger) *plugin.Host {
	t.Helper()
	return runPluginHost(t, &tallyBuild, "tally", filepath.Join("..", "plugin", "testdata", "tally"), allow, log)
}

// octaveHost installs plugins/octave, the octave plugin, enabled for
// octave and allowed to run, and returns a host for it.
func octaveHost(t *testing.T) *plugin.Host {
	t.Helper()
	return runPluginHost(t, &octaveBuild, "octave", filepath.Join("..", "plugins", "octave"), true, nil)
}

const tallyDoc = "# Count\n\n" +
	"```textbox {#tok var=token secret}\ns3cret\n```\n\n" +
	"```tally {#one}\nprint counting\nadd 2\nfigure\n```\n\n" +
	"```sh {#between}\necho shell\n```\n\n" +
	"```tally {#two out=text}\nadd 3\nshow\nenv MDSH_VAR_token\nenv MDSH_BLOCK\n```\n\n" +
	"```tally {#pic out=image:res://pic.png}\nfigure\n```\n\n" +
	"n is {{#two/env(n)}}.\n\n" +
	"```tally {#oops}\nfail no such thing\n```\n"

func TestPluginBlocks(t *testing.T) {
	var logBuf bytes.Buffer
	log := audit.New(&logBuf)
	h := tallyHost(t, true, log)
	d, err := doc.ParseWith([]byte(tallyDoc), nil, h.Runners())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var streamed []string
	var mu sync.Mutex
	results, err := run.Run(context.Background(), d, run.Options{Dir: dir, File: filepath.Join(dir, "count.md"), Environ: []string{"PATH=" + os.Getenv("PATH")}, Plugins: h, Audit: log, OnEvent: func(e run.Event) {
		if e.Kind == run.Stdout && e.Block.ID == "one" {
			mu.Lock()
			streamed = append(streamed, string(e.Data))
			mu.Unlock()
		}
	}})
	if err != nil && !strings.Contains(err.Error(), "oops") {
		t.Fatal(err)
	}
	r := byID(results)
	for _, id := range []string{"one", "between", "two", "pic"} {
		if r[id].Failed() {
			t.Fatalf("%s failed: %v %d %s", id, r[id].Err, r[id].Status, r[id].Stderr)
		}
	}
	// Output streams as it prints, and the response replaces it.
	if len(streamed) != 1 || streamed[0] != "counting\n" {
		t.Errorf("streamed %q", streamed)
	}
	if got := string(r["one"].Stdout); got != "counting\n\n![a tally](count.md.assets/one-fig1.png)\n\n" {
		t.Errorf("one: %q", got)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "count.md.assets", "one-fig1.png")); err != nil || !bytes.HasPrefix(data, []byte("\x89PNG")) {
		t.Errorf("one's figure: %v", err)
	}
	// The workspace lasts past a shell block; a secret input's value
	// stays with mdsh for a plugin mdsh doesn't vouch for.
	if got := string(r["two"].Stdout); got != "n = 5\nMDSH_VAR_token=\nMDSH_BLOCK=two\n" {
		t.Errorf("two: %q", got)
	}
	if r["pic"].Image != "count.md.assets/pic.png" {
		t.Errorf("pic: %q", r["pic"].Image)
	}
	if r["oops"].Status != 1 || string(r["oops"].Stderr) != "error: no such thing\n" {
		t.Errorf("oops: %d %q", r["oops"].Status, r["oops"].Stderr)
	}
	out := noAt(string(render.Markdown(d, results, render.Options{WriteBack: true})))
	if !strings.Contains(out, `n is {{#two/env(n):"5"}}.`) {
		t.Errorf("prose doesn't read n:\n%s", out)
	}
	logged := logBuf.String()
	for _, want := range []string{`"event":"block.start","block":"one","env":"","plugin":"tally"`, `"plugin":"tally","version":"1.0.0"`, `"event":"plugin.run"`, `"event":"plugin.load"`, `"event":"plugin.refused"`, `"what":"secret"`, `"event":"plugin.workspace"`, `"reason":"closed"`} {
		if !strings.Contains(logged, want) {
			t.Errorf("the log lacks %s:\n%s", want, logged)
		}
	}
	if strings.Contains(logged, "s3cret") {
		t.Error("the secret is in the log")
	}
}

func TestPluginBlocksFailClosed(t *testing.T) {
	src := "```tally {#a}\nshow\n```\n\n```sh {#b}\necho after\n```\n"
	// Allowed nothing, its blocks fail, without running, and say how
	// to allow it.
	h := tallyHost(t, false, nil)
	d, err := doc.ParseWith([]byte(src), nil, h.Runners())
	if err != nil {
		t.Fatal(err)
	}
	results, _ := run.Run(context.Background(), d, run.Options{Dir: t.TempDir(), Environ: []string{"PATH=" + os.Getenv("PATH")}, Plugins: h})
	r := byID(results)
	if r["a"].Err == nil || !strings.Contains(r["a"].Err.Error(), "tally: not allowed to run blocks") || len(h.Running()) != 0 {
		t.Errorf("not allowed: %v", r["a"].Err)
	}
	// With no plugins at all, the same.
	results, _ = run.Run(context.Background(), d, run.Options{Dir: t.TempDir(), Environ: []string{"PATH=" + os.Getenv("PATH")}})
	if err := byID(results)["a"].Err; err == nil || !strings.Contains(err.Error(), "nothing here runs tally") {
		t.Errorf("no plugins: %v", err)
	}
}
