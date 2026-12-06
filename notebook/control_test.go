package notebook

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdey/markdownshell/plugin"
)

// controlHost installs the echo module as "sl", a plugin that draws
// slider, a body control, and chips, a checked one that grows, turned
// on, with its player allowed and, if control, control.
func controlHost(t *testing.T, control bool) (*plugin.Host, *plugin.Manager) {
	t.Helper()
	src := t.TempDir()
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", filepath.Join(src, plugin.ModuleFile), ".")
	cmd.Dir = filepath.Join("..", "plugin", "testdata", "echo")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOFLAGS=-mod=mod", "GOWORK=off", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the echo plugin: %v\n%s", err, out)
	}
	os.WriteFile(filepath.Join(src, plugin.ManifestFile), []byte(`name = "sl"
abi = 1
langs = ["slider", "chips"]
outputs = ["text/plain"]

[needs]
javascript = true
control = true

[[control]]
lang = "slider"
value = "body"

[[control]]
lang = "chips"
value = "checked"
grow = true
`), 0o644)
	os.WriteFile(filepath.Join(src, plugin.ReadmeFile), []byte("# sl\n"), 0o644)
	os.WriteFile(filepath.Join(src, plugin.PlayerFile), []byte(`parent.postMessage({mdsh: 1, type: "ready"}, "*");`), 0o644)
	root := t.TempDir()
	mg := &plugin.Manager{Dir: filepath.Join(root, "plugins"), Store: plugin.OpenStore(filepath.Join(root, "plugins.json")), By: plugin.BySettings}
	if _, err := mg.Install(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if _, err := mg.Enable("sl", nil); err != nil {
		t.Fatal(err)
	}
	if err := mg.Allow("sl", plugin.NeedJavaScript, true); err != nil {
		t.Fatal(err)
	}
	if control {
		if err := mg.Allow("sl", plugin.NeedControl, true); err != nil {
			t.Fatal(err)
		}
	}
	h := plugin.New(plugin.Options{Dir: mg.Dir, Store: mg.Store, CacheDir: pluginCache, Timeout: time.Second})
	t.Cleanup(func() { h.Close() })
	return h, mg
}

const controlDoc = "# C\n\n```slider {#n min=0 max=9 var=n}\n3\n```\n\n" +
	"```chips {#r var=r lines=fit}\n- [x] us\n- [ ] eu\n```\n\n" +
	"```slider {#copy min=0 max=9 var=n}\n3\n```\n\n" +
	"```slider {#s secret var=s}\n1\n```\n\n" +
	"```sh {#go}\necho \"$MDSH_VAR_n $MDSH_VAR_r\"\n```\n"

func controlCells(n *Notebook) map[string]*ControlCell {
	out := map[string]*ControlCell{}
	for _, c := range n.Cells() {
		if c.Control != nil {
			out[c.Control.ID] = c.Control
		}
	}
	return out
}

func TestControls(t *testing.T) {
	h, mg := controlHost(t, true)
	n, err := Open(write(t, controlDoc), Options{Plugins: h})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	cs := controlCells(n)
	if c := cs["n"]; c == nil || c.Value != "3" || c.Rule != "body" || c.Grow || c.Player == nil || !c.Player.Edit || c.Player.Plugin != "sl" {
		t.Fatalf("n: %+v", c)
	}
	if c := cs["r"]; c == nil || c.Value != "us" || len(c.Options) != 2 || !c.Grow || !c.Fit {
		t.Errorf("r: %+v", c)
	}
	// A secret control is handed to no plugin: it is code.
	if cs["s"] != nil {
		t.Error("the secret control is drawn by the plugin")
	}

	// Setting one sets its copy, and the variable blocks run with.
	idx := func(id string) int {
		for k, b := range n.d.Blocks {
			if b.ID == id {
				return k
			}
		}
		return -1
	}
	if err := n.SetControl("sl", idx("n"), "7"); err != nil {
		t.Fatal(err)
	}
	if err := n.SetControl("sl", idx("r"), "eu\nus"); err != nil {
		t.Fatal(err)
	}
	src := string(n.d.Src)
	if !strings.Contains(src, "```slider {#n min=0 max=9 var=n}\n7\n```") || !strings.Contains(src, "```slider {#copy min=0 max=9 var=n}\n7\n```") || !strings.Contains(src, "- [x] us\n- [x] eu") {
		t.Errorf("source:\n%s", src)
	}
	if err := n.SetControl("sl", idx("r"), "mars"); err == nil {
		t.Error("a label that isn't an option was taken")
	}
	if err := n.SetControl("other", idx("n"), "1"); !errors.Is(err, ErrNoControl) {
		t.Errorf("another plugin set n: %v", err)
	}
	if err := n.SetControl("sl", idx("go"), "1"); !errors.Is(err, ErrNoControl) {
		t.Errorf("set a block that runs: %v", err)
	}
	if _, err := n.Undo(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(n.d.Src), "- [x] us\n- [ ] eu") {
		t.Errorf("undo:\n%s", n.d.Src)
	}

	// Turned off for slider, slider is a fence again: n is no input.
	if _, err := mg.Disable("sl", []string{"slider"}); err != nil {
		t.Fatal(err)
	}
	if changed, err := n.SyncControls(); !changed || err != nil {
		t.Fatalf("SyncControls: %v %v", changed, err)
	}
	if n.d.Block("n").IsInput() || controlCells(n)["n"] != nil {
		t.Error("n is still a control")
	}
	if changed, _ := n.SyncControls(); changed {
		t.Error("SyncControls changed again")
	}
}

// Without control allowed, the plugin draws its controls, read only:
// set-value is refused, and logged.
func TestControlNotAllowed(t *testing.T) {
	h, _ := controlHost(t, false)
	events := NewEventLog(nil)
	n, err := Open(write(t, controlDoc), Options{Plugins: h, Events: events})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	c := controlCells(n)["n"]
	if c == nil || c.Player.Edit {
		t.Fatalf("n: %+v", c)
	}
	if err := n.SetControl("sl", c.Block, "5"); !errors.Is(err, ErrNoControl) {
		t.Errorf("set without control: %v", err)
	}
	var refused bool
	for _, e := range events.List() {
		refused = refused || e.Event == plugin.EventRefused
	}
	if !refused {
		t.Error("the refusal wasn't logged")
	}
}
