package ui

import (
	"context"
	"errors"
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
	mf = append(mf, "\n[[settings]]\nname = \"big\"\nkind = \"bool\"\n"...)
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
	if err := a.SetPluginSetting("echo", "big", "true"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPluginSetting("echo", "big", "maybe"); err == nil {
		t.Error("set a bool to maybe")
	}
	if list, _ := a.Plugins(); len(list[0].Settings) != 1 || list[0].Settings[0].Value != true {
		t.Errorf("settings: %+v", list[0].Settings)
	}
	if err := a.ResetPluginSetting("echo", "big"); err != nil {
		t.Fatal(err)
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
		"plugin.setting: Plugin echo: big set to true.",
		"plugin.setting: Plugin echo: big put back to its default.",
		"plugin.revoke: Plugin echo: turned off.",
		"plugin.remove: Removed plugin echo.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Events lack %q:\n%s", want, got)
		}
	}
}

// menuHost keeps the menus opened, or has none.
type menuHost struct {
	quietHost
	got  []PluginMenu
	none bool
}

func (h *menuHost) OpenMenu(_ context.Context, m PluginMenu) error {
	if h.none {
		return errors.New("no menus")
	}
	h.got = append(h.got, m)
	return nil
}

func TestOpenPluginMenu(t *testing.T) {
	h := &menuHost{}
	a := &App{host: h}
	items := []MenuItem{
		{Separator: true},
		{ID: "copy", Label: "Copy"},
		{ID: "x", Label: "Bad\x1b[31m label " + strings.Repeat("y", 100)},
		{Separator: true}, {Separator: true},
		{ID: "", Label: "no id"},
		{ID: "gif", Label: "Copy as GIF", Disabled: true},
		{Separator: true},
	}
	if err := a.OpenPluginMenu(context.Background(), PluginMenu{Token: "t1", Items: items, X: 10, Y: 20}); err != nil {
		t.Fatal(err)
	}
	m := h.got[0]
	if len(m.Items) != 4 || m.Items[0].ID != "copy" || !m.Items[2].Separator || m.Items[3].ID != "gif" || !m.Items[3].Disabled || m.X != 10 || m.Token != "t1" {
		t.Errorf("menu: %+v", m)
	}
	if l := m.Items[1].Label; strings.ContainsRune(l, '\x1b') || len([]rune(l)) != maxMenuLabel {
		t.Errorf("label: %q", l)
	}
	if err := a.OpenPluginMenu(context.Background(), PluginMenu{Items: items}); err == nil {
		t.Error("a menu with no token opened")
	}
	h.none = true
	if err := a.OpenPluginMenu(context.Background(), PluginMenu{Token: "t", Items: items}); !errors.Is(err, ErrNoMenus) {
		t.Errorf("no menus: %v", err)
	}
}
