package plugin

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdey/markdownshell/doc"
)

func TestControlManifest(t *testing.T) {
	good := "name = \"sl\"\nabi = 1\nlangs = [\"slider\", \"textbox\"]\noutputs = [\"text/plain\"]\n[needs]\njavascript = true\ncontrol = true\n" +
		"[[control]]\nlang = \"slider\"\nvalue = \"body\"\ngrow = true\n[[control]]\nlang = \"textbox\"\nvalue = \"body\"\n"
	m, err := ParseManifest([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if c := m.Control("slider"); c == nil || !c.Grow || c.Value != "body" {
		t.Errorf("slider: %+v", c)
	}
	if got := strings.Join(m.Asks(), " "); got != "javascript control" {
		t.Errorf("asks %s", got)
	}
	// With no outputs it draws nothing outside the window, and needs
	// no module.
	if !m.NeedsModule() || !m.ControlsOnly() {
		t.Errorf("needs a module %v, controls only %v", m.NeedsModule(), m.ControlsOnly())
	}
	if bare, err := ParseManifest([]byte(strings.Replace(good, `outputs = ["text/plain"]`, "outputs = []", 1))); err != nil || bare.NeedsModule() {
		t.Errorf("no outputs: %v, needs a module %v", err, bare.NeedsModule())
	}
	for name, src := range map[string]string{
		// A built-in control keeps its rule.
		"textbox checked": strings.Replace(good, "lang = \"textbox\"\nvalue = \"body\"", "lang = \"textbox\"\nvalue = \"checked\"", 1),
		"not in langs":    strings.Replace(good, `["slider", "textbox"]`, `["textbox"]`, 1),
		"bad rule":        strings.Replace(good, `value = "body"`+"\ngrow", `value = "eval"`+"\ngrow", 1),
		"no control need": strings.Replace(good, "control = true\n", "", 1),
		"no javascript":   strings.Replace(good, "javascript = true\n", "", 1),
		"twice":           good + "[[control]]\nlang = \"slider\"\nvalue = \"body\"\n",
		// A render plugin still can't take textbox, nor a control sh.
		"textbox drawn":  strings.Replace(good, "[[control]]\nlang = \"textbox\"\nvalue = \"body\"\n", "", 1),
		"sh control":     strings.Replace(strings.Replace(good, `"textbox"]`, `"sh"]`, 1), "lang = \"textbox\"", "lang = \"sh\"", 1),
		"need, no table": "name = \"x\"\nabi = 1\nlangs = [\"x\"]\noutputs = [\"text/plain\"]\n[needs]\njavascript = true\ncontrol = true\n",
		// Only a plugin that draws nothing but controls may have no
		// outputs.
		"no outputs": strings.Replace(strings.Replace(good, `outputs = ["text/plain"]`, "outputs = []", 1), `["slider", "textbox"]`, `["slider", "textbox", "other"]`, 1),
	} {
		if _, err := ParseManifest([]byte(src)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// controlSetup installs a plugin drawing slider, a body control, and
// chips, a checked one that grows, and turns it on.
func controlSetup(t *testing.T) (*Host, *Manager, *memLog) {
	t.Helper()
	src := t.TempDir()
	write(t, filepath.Join(src, ManifestFile), []byte(`name = "sl"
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
`))
	write(t, filepath.Join(src, ModuleFile), echoModule(t))
	write(t, filepath.Join(src, ReadmeFile), []byte("# test\n"))
	write(t, filepath.Join(src, PlayerFile), []byte(`parent.postMessage({mdsh: 1, type: "ready"}, "*");`))
	root := t.TempDir()
	log := &memLog{}
	mg := &Manager{Dir: filepath.Join(root, "plugins"), Store: OpenStore(filepath.Join(root, "plugins.json")), Log: log, By: BySettings}
	if _, err := mg.Install(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Dir: mg.Dir, Store: mg.Store, CacheDir: cacheDir})
	t.Cleanup(func() { h.Close() })
	return h, mg, log
}

func TestHostControls(t *testing.T) {
	h, mg, _ := controlSetup(t)
	if got := h.Controls(); len(got) != 0 {
		t.Errorf("controls of a plugin that is off: %v", got)
	}
	if _, err := mg.Enable("sl", []string{"slider"}); err != nil {
		t.Fatal(err)
	}
	// Only the languages it is on for; whatever it is allowed.
	got := h.Controls()
	if len(got) != 1 || got["slider"] != doc.ValueBody {
		t.Errorf("controls: %v", got)
	}
	if c, name := h.ControlOf("chips"); c != nil || name != "" {
		t.Errorf("chips, which it is off for: %+v %s", c, name)
	}
	if _, err := mg.Enable("sl", nil); err != nil {
		t.Fatal(err)
	}
	if c, name := h.ControlOf("chips"); c == nil || !c.Grow || name != "sl" {
		t.Errorf("chips: %+v %s", c, name)
	}
	if err := mg.Allow("sl", NeedJavaScript, true); err != nil {
		t.Fatal(err)
	}
	if p, err := h.Player("sl"); err != nil || p.Control {
		t.Errorf("control before it was allowed: %+v %v", p, err)
	}
	if err := mg.Allow("sl", NeedControl, true); err != nil {
		t.Fatal(err)
	}
	if p, err := h.Player("sl"); err != nil || !p.Control {
		t.Errorf("control allowed: %+v %v", p, err)
	}
}

func TestHandedControl(t *testing.T) {
	d, err := doc.Parse([]byte("```textbox {#a}\nx\n```\n\n```textbox {#s secret}\nx\n```\n\n```slider {#n secret}\n1\n```\n\n```sh {#c}\nls\n```\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id      string
		bundled bool
		want    bool
	}{
		{"a", false, true}, {"a", true, true},
		// A secret only to a plugin mdsh carries.
		{"s", false, false}, {"s", true, true},
		{"n", false, false}, {"n", true, true},
		// Never code mdsh runs.
		{"c", true, false},
	} {
		if got := HandedControl(d.Block(c.id), c.bundled); got != c.want {
			t.Errorf("%s, bundled %v: %v, want %v", c.id, c.bundled, got, c.want)
		}
	}
}
