package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/pluginabi"
)

// tallyWasm is testdata/tally built for wasip1, once per test run.
var (
	tallyOnce sync.Once
	tallyWasm []byte
	tallyErr  error
)

func tallyModule(t *testing.T) []byte {
	t.Helper()
	tallyOnce.Do(func() { tallyWasm, tallyErr = buildWasm(filepath.Join("testdata", "tally")) })
	if tallyErr != nil {
		t.Fatal(tallyErr)
	}
	return tallyWasm
}

// TallySource writes the tally plugin's files into a new directory.
func tallySource(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	for _, f := range []string{ManifestFile, ReadmeFile} {
		data, err := os.ReadFile(filepath.Join("testdata", "tally", f))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(src, f), data)
	}
	write(t, filepath.Join(src, RunModuleFile), tallyModule(t))
	return src
}

// setupTally installs the tally plugin, enabled for tally and, with
// allow, allowed to run, and returns a host for it.
func setupTally(t *testing.T, allow bool) (*Host, *memLog, *Store) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "plugins")
	st := OpenStore(filepath.Join(root, "plugins.json"))
	if _, err := Install(context.Background(), dir, st, tallySource(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Enable("tally", []string{"tally"}); err != nil {
		t.Fatal(err)
	}
	if allow {
		if err := st.setAllow("tally", NeedRun, true); err != nil {
			t.Fatal(err)
		}
	}
	log := &memLog{}
	h := New(Options{Dir: dir, Store: st, Log: log, CacheDir: cacheDir})
	t.Cleanup(func() { h.Close() })
	return h, log, st
}

func tallyReq(body string) pluginabi.RunRequest {
	return pluginabi.RunRequest{Lang: "tally", ID: "t", Name: "t", Body: body + "\n", Out: "text", Timeout: 5000}
}

func TestRunManifest(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "tally", ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseManifest(src)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Supported() || m.Run("tally") == nil || m.NeedsModule() || !m.NeedsRunModule() || !slices.Equal(m.Asks(), []string{NeedRun}) {
		t.Errorf("%+v asks %v", m, m.Asks())
	}
	good := string(src)
	for name, bad := range map[string]string{
		"abi 1":             strings.Replace(good, "abi = 2", "abi = 1", 1),
		"no need":           strings.Replace(good, "run = true", "", 1),
		"not in langs":      strings.Replace(good, `lang = "tally"`, `lang = "other"`, 1),
		"bad out":           strings.Replace(good, `"file"]`, `"html"]`, 1),
		"no out":            strings.Replace(good, `out = ["markdown", "text", "image", "file"]`, `out = []`, 1),
		"sh":                strings.ReplaceAll(good, `"tally"`, `"sh"`),
		"octave not as own": strings.Replace(strings.ReplaceAll(good, `"tally"`, `"octave"`), "workspace = true", "workspace = false", 1),
		"need without run":  good[:strings.Index(good, "[[run]]")],
	} {
		if _, err := ParseManifest([]byte(bad)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// octave may be run by a plugin that keeps mdsh's rules for it.
	if _, err := ParseManifest([]byte(strings.ReplaceAll(good, `"tally"`, `"octave"`))); err != nil {
		t.Errorf("octave: %v", err)
	}
	// The needs that aren't built make a plugin need a newer mdsh.
	for _, need := range []string{"files = true", `hosts = ["example.com"]`, `env = ["HOME"]`} {
		m, err := ParseManifest([]byte(strings.Replace(good, "run = true", "run = true\n"+need, 1)))
		if err != nil || m.Supported() {
			t.Errorf("%s: err %v, supported %v", need, err, m.Supported())
		}
	}
}

func TestRunWorkspace(t *testing.T) {
	h, log, _ := setupTally(t, true)
	if got := h.Runners(); len(got) != 1 || got[0].Lang != "tally" || !got[0].Workspace || got[0].Out[0] != "markdown" {
		t.Errorf("runners %+v", got)
	}
	rs := h.Runs()
	defer rs.Close()
	ctx := context.Background()
	var streamed []string
	req := tallyReq("print hello\nadd 2\nfigure")
	req.Out = "markdown"
	req.Vars = []string{"n", "missing"}
	resp, version, err := rs.Run(ctx, req, nil, func(s pluginabi.Stream) { streamed = append(streamed, s.Stream+":"+s.Data) })
	if err != nil {
		t.Fatal(err)
	}
	if version != "1.0.0" || resp.Stdout != "hello\n\n![a tally](fig:1)\n\n" || len(resp.Figures) != 1 || resp.Vars["n"] != "2" || resp.Vars["missing"] != "" {
		t.Errorf("first: %+v", resp)
	}
	if !slices.Equal(streamed, []string{"stdout:hello\n", "figure:"}) {
		t.Errorf("streamed %q", streamed)
	}
	// The count lives on in the same process.
	resp, _, err = rs.Run(ctx, tallyReq("add 3\nshow"), nil, nil)
	if err != nil || resp.Stdout != "n = 5\n" {
		t.Errorf("second: %+v, %v", resp, err)
	}
	if n := log.count(EventLoad); n != 1 {
		t.Errorf("%d plugin.load, want 1", n)
	}
	if n := log.count(EventRun); n != 2 {
		t.Errorf("%d plugin.run, want 2", n)
	}
	f := log.last(EventRun)
	if f[FieldPlugin] != "tally" || f[pluginabi.FieldExit] != 0 || len(f[pluginabi.FieldVars].([]string)) != 0 {
		t.Errorf("plugin.run %v", f)
	}
	procs := h.Running()
	if len(procs) != 1 || !procs[0].Runs || !procs[0].Idle {
		t.Errorf("between blocks: %+v", procs)
	}
	rs.Close()
	if len(h.Running()) != 0 {
		t.Errorf("after Close: %+v", h.Running())
	}
	if f := log.last(EventWorkspace); f[audit.FieldReason] != pluginabi.DropClosed {
		t.Errorf("plugin.workspace %v", f)
	}
}

func TestRunFailsClosed(t *testing.T) {
	h, log, st := setupTally(t, false)
	rs := h.Runs()
	defer rs.Close()
	_, _, err := rs.Run(context.Background(), tallyReq("show"), nil, nil)
	var f *Fault
	if !errors.As(err, &f) || f.Reason != Refused || !strings.Contains(err.Error(), "allow it in Settings") {
		t.Errorf("not allowed: %v", err)
	}
	if f := log.last(EventRefused); f[audit.FieldWhat] != pluginabi.RefusedRun {
		t.Errorf("plugin.refused %v", f)
	}
	if len(h.Running()) != 0 {
		t.Error("a process started for a plugin that may not run")
	}
	_, _, err = rs.Run(context.Background(), pluginabi.RunRequest{Lang: "nope", Body: "x"}, nil, nil)
	if !errors.Is(err, ErrNoRun) || !strings.Contains(err.Error(), "nothing here runs nope") {
		t.Errorf("no plugin: %v", err)
	}
	// Disabled, it runs nothing, and its language isn't a runner.
	st.setAllow("tally", NeedRun, true)
	st.Disable("tally", nil)
	if len(h.Runners()) != 0 {
		t.Errorf("disabled: %+v", h.Runners())
	}
	if _, _, err = rs.Run(context.Background(), tallyReq("show"), nil, nil); !errors.Is(err, ErrNoRun) {
		t.Errorf("disabled: %v", err)
	}
	// A nil host runs nothing.
	var none *Host
	if _, _, err = none.Runs().Run(context.Background(), tallyReq("show"), nil, nil); !errors.Is(err, ErrNoRun) {
		t.Errorf("nil host: %v", err)
	}
}

func TestRunSecrets(t *testing.T) {
	h, log, st := setupTally(t, true)
	rs := h.Runs()
	defer rs.Close()
	req := tallyReq("env MDSH_VAR_token\nenv MDSH_VAR_name")
	req.Env = map[string]string{"MDSH_VAR_token": "s3cret", "MDSH_VAR_name": "ann"}
	resp, _, err := rs.Run(context.Background(), req, []string{"MDSH_VAR_token"}, nil)
	if err != nil || resp.Stdout != "MDSH_VAR_token=\nMDSH_VAR_name=ann\n" {
		t.Errorf("untrusted: %+v, %v", resp, err)
	}
	if f := log.last(EventRefused); f[audit.FieldWhat] != pluginabi.RefusedSecret || f[FieldDropped] != 1 {
		t.Errorf("plugin.refused %v", f)
	}
	if req.Env["MDSH_VAR_token"] != "s3cret" {
		t.Error("Run changed the caller's env")
	}
	// Bundled, it is mdsh's, and is given the secret.
	g, _ := st.Grant("tally")
	if err := st.setBundled("tally", Bundled{ID: "x", Hashes: g.Hashes}); err != nil {
		t.Fatal(err)
	}
	resp, _, err = rs.Run(context.Background(), req, []string{"MDSH_VAR_token"}, nil)
	if err != nil || !strings.HasPrefix(resp.Stdout, "MDSH_VAR_token=s3cret\n") {
		t.Errorf("trusted: %+v, %v", resp, err)
	}
}

func TestRunSandbox(t *testing.T) {
	h, _, _ := setupTally(t, true)
	rs := h.Runs()
	defer rs.Close()
	resp, _, err := rs.Run(context.Background(), tallyReq("probe"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// No files, no arguments, only GOMEMLIMIT, a wall clock that
	// doesn't tell the time, and a monotonic one that moves.
	want := `file=true env=["GOMEMLIMIT=900MiB"] args=0 year=`
	if !strings.HasPrefix(resp.Stdout, want) || strings.Contains(resp.Stdout, "year="+time.Now().Format("2006")) || !strings.Contains(resp.Stdout, "moves=true") {
		t.Errorf("probe: %s", resp.Stdout)
	}
}

func TestRunFaults(t *testing.T) {
	h, log, _ := setupTally(t, true)
	rs := h.Runs()
	defer rs.Close()
	ctx := context.Background()
	for _, c := range []struct {
		body, reason, note, why string
		timeout                 int
	}{
		{"exit 3", Exited, "exited with status 3: leaving as asked", pluginabi.DropFault, 0},
		{"panic", Exited, "exited with status 2", pluginabi.DropFault, 0},
		{"bad", BadResponse, "wrote a line mdsh can't read", pluginabi.DropFault, 0},
		{"big", TooMuch, "wrote more than 8 MiB", pluginabi.DropFault, 0},
		{"oom", OutOfMemory, "ran out of memory", pluginabi.DropFault, 60000},
		{"hang", TimedOut, "didn't answer within 5s", pluginabi.DropTimeout, 100},
	} {
		rs.Run(ctx, tallyReq("add 1"), nil, nil)
		req := tallyReq(c.body)
		if c.timeout > 0 {
			req.Timeout = c.timeout
		}
		_, _, err := rs.Run(ctx, req, nil, nil)
		var f *Fault
		if !errors.As(err, &f) || f.Reason != c.reason || !strings.Contains(f.Note, c.note) || !strings.Contains(err.Error(), "workspace is gone") {
			t.Errorf("%s: %v", c.body, err)
			continue
		}
		if f := log.last(EventWorkspace); f[audit.FieldReason] != c.why {
			t.Errorf("%s: plugin.workspace %v", c.body, f)
		}
		if f := log.last(EventFault); f[audit.FieldReason] != c.reason {
			t.Errorf("%s: plugin.fault %v", c.body, f)
		}
		// The next block starts a new workspace.
		resp, _, err := rs.Run(ctx, tallyReq("show"), nil, nil)
		if err != nil || resp.Stdout != "n = 0\n" {
			t.Errorf("%s: after: %+v, %v", c.body, resp, err)
		}
	}
	// The plugin stops a block at its budget, keeping its workspace.
	rs.Run(ctx, tallyReq("add 7"), nil, nil)
	req := tallyReq("sleep 5000")
	req.Timeout = 50
	resp, _, err := rs.Run(ctx, req, nil, nil)
	if err != nil || !resp.TimedOut {
		t.Errorf("budget: %+v, %v", resp, err)
	}
	if resp, _, _ = rs.Run(ctx, tallyReq("show"), nil, nil); resp == nil || resp.Stdout != "n = 7\n" {
		t.Errorf("after the budget: %+v", resp)
	}
}

func TestRunStopAndKill(t *testing.T) {
	h, log, _ := setupTally(t, true)
	rs := h.Runs()
	defer rs.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for !rs.(*Runs).runner("tally").Busy() {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	_, _, err := rs.Run(ctx, tallyReq("hang"), nil, nil)
	var f *Fault
	if !errors.As(err, &f) || f.Reason != Killed || f.Note != "stopped" {
		t.Errorf("stopped: %v", err)
	}
	if f := log.last(EventWorkspace); f[audit.FieldReason] != pluginabi.DropStop {
		t.Errorf("plugin.workspace %v", f)
	}
	// Kill from the Processes tab.
	go func() {
		for {
			if ps := h.Running(); len(ps) == 1 && !ps[0].Idle {
				if ps[0].Block != "t" {
					t.Errorf("running %+v", ps[0])
				}
				h.Kill(ps[0].PID)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	_, _, err = rs.Run(context.Background(), tallyReq("hang"), nil, nil)
	if !errors.As(err, &f) || f.Reason != Killed || !strings.Contains(f.Note, "Processes tab") {
		t.Errorf("killed: %v", err)
	}
	// And Kill, as Stop is, while a block runs.
	go func() {
		for !rs.Kill() {
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if _, _, err = rs.Run(context.Background(), tallyReq("hang"), nil, nil); !errors.As(err, &f) || f.Reason != Killed {
		t.Errorf("Kill: %v", err)
	}
	if rs.Kill() {
		t.Error("Kill with nothing running")
	}
}

func TestRunEvents(t *testing.T) {
	h, log, _ := setupTally(t, true)
	rs := h.Runs()
	defer rs.Close()
	resp, _, err := rs.Run(context.Background(), tallyReq("add 4\nevent\nnote careful"), nil, nil)
	if err != nil || resp.Note != "careful" || resp.Events != nil {
		t.Fatalf("%+v, %v", resp, err)
	}
	if f := log.last(EventEvent); f[audit.FieldName] != "tally.counted" || f["n"] != float64(4) {
		t.Errorf("plugin.event %v", f)
	}
}

func TestRunnersParse(t *testing.T) {
	h, _, _ := setupTally(t, true)
	d, err := doc.ParseWith([]byte("```tally {#a out=text}\nshow\n```\n"), nil, h.Runners())
	if err != nil {
		t.Fatal(err)
	}
	if r := d.Blocks[0].Runner(); r == nil || r.Lang != "tally" {
		t.Errorf("runner %+v", r)
	}
	if _, err := doc.ParseWith([]byte("```tally {#a env=x}\nshow\n```\n"), nil, h.Runners()); err == nil {
		t.Error("env= on a workspace language")
	}
}
