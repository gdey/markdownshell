package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/settings"
)

// TestPluginSettings works Settings › Plugins: install, turn a
// language on and off, and remove, each logged in the open file's
// Events.
func TestPluginSettings(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)
	t.Setenv("AppData", cfg)
	src := t.TempDir()
	echo := filepath.Join("..", "plugin", "testdata", "echo")
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", filepath.Join(src, plugin.ModuleFile), ".")
	cmd.Dir = echo
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOFLAGS=-mod=mod", "GOWORK=off", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the echo plugin: %v\n%s", err, out)
	}
	mf, _ := os.ReadFile(filepath.Join(echo, plugin.ManifestFile))
	if err := os.WriteFile(filepath.Join(src, plugin.ManifestFile), mf, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, plugin.ReadmeFile), []byte("# echo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := settings.Open(filepath.Join(cfg, "gui.json"))
	if err != nil {
		t.Fatal(err)
	}
	a := &App{host: quietHost{}, settings: st, tabs: map[int]*docTab{}, tabWindow: map[*docTab]*docWindow{}, plugins: plugin.Default(nil)}
	defer a.plugins.Close()
	tab := &docTab{app: a, id: 1}
	a.tabs[1] = tab
	file := filepath.Join(t.TempDir(), "p.md")
	if err := os.WriteFile(file, []byte("# P\n\n```echo\nhi\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tab.open(file, notebook.RunOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if n, err := tab.notebook(); err == nil {
			n.Close()
		}
		tab.eventLog().Close()
	})

	in, err := a.InstallPlugin(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if in.Name != "echo" || in.Status != plugin.StatusOff {
		t.Errorf("installed: %+v", in)
	}
	if _, err := a.SetPluginLang("echo", "echo", true); err != nil {
		t.Fatal(err)
	}
	list, err := a.Plugins()
	if err != nil || len(list) != 1 || list[0].Status != plugin.StatusOn {
		t.Fatalf("Plugins: %+v %v", list, err)
	}
	if err := a.SetPluginPrintouts(true); err != nil || !a.PluginPrintouts() {
		t.Errorf("printouts: %v %v", a.PluginPrintouts(), err)
	}
	if _, err := a.SetPluginLang("echo", "echo", false); err != nil {
		t.Fatal(err)
	}
	if err := a.RemovePlugin("echo"); err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, e := range tab.eventLog().List() {
		if strings.HasPrefix(e.Event, "plugin.") {
			events = append(events, e.Event+": "+e.Text)
		}
	}
	got := strings.Join(events, "\n")
	for _, want := range []string{
		"plugin.install: Installed plugin echo 1.0.0.",
		"plugin.grant: Plugin echo: drawing echo fences on.",
		"plugin.revoke: Plugin echo: turned off.",
		"plugin.remove: Removed plugin echo.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Events lack %q:\n%s", want, got)
		}
	}
}
