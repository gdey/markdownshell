package plugin

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsManifest(t *testing.T) {
	head := "name = \"x\"\nabi = 1\nlangs = [\"x\"]\noutputs = [\"text/plain\"]\n"
	good := head + `
[[settings]]
name = "sort"
kind = "choice"
choices = ["a", "b"]
default = "b"
[[settings]]
name = "top"
kind = "int"
min = 1
max = 9
[[settings]]
name = "labels"
kind = "bool"
default = true
label = "Show labels"
[[settings]]
name = "title"
kind = "string"
`
	m, err := ParseManifest([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	vals := m.Values(nil)
	want := map[string]any{"sort": "b", "top": 1, "labels": true, "title": ""}
	if got, _ := json.Marshal(vals); string(got) != mustJSON(t, want) {
		t.Errorf("defaults: %s", got)
	}
	vals = m.Values(map[string]string{"sort": "a", "top": "12", "labels": "false", "title": "Hi", "gone": "1"})
	want = map[string]any{"sort": "a", "top": 1, "labels": false, "title": "Hi"}
	if got, _ := json.Marshal(vals); string(got) != mustJSON(t, want) {
		t.Errorf("set, with top out of range kept at its default: %s", got)
	}
	if (Manifest{}).Values(map[string]string{"a": "b"}) != nil {
		t.Error("a plugin with no settings got some")
	}
	for name, bad := range map[string]string{
		"bad name":         "[[settings]]\nname = \"Sort\"\nkind = \"bool\"\n",
		"unknown kind":     "[[settings]]\nname = \"s\"\nkind = \"float\"\n",
		"twice":            "[[settings]]\nname = \"s\"\nkind = \"bool\"\n[[settings]]\nname = \"s\"\nkind = \"int\"\n",
		"no choices":       "[[settings]]\nname = \"s\"\nkind = \"choice\"\n",
		"choice twice":     "[[settings]]\nname = \"s\"\nkind = \"choice\"\nchoices = [\"a\", \"a\"]\n",
		"default not one":  "[[settings]]\nname = \"s\"\nkind = \"choice\"\nchoices = [\"a\"]\ndefault = \"b\"\n",
		"default wrong":    "[[settings]]\nname = \"s\"\nkind = \"int\"\ndefault = \"3\"\n",
		"bool from string": "[[settings]]\nname = \"s\"\nkind = \"bool\"\ndefault = \"on\"\n",
		"out of range":     "[[settings]]\nname = \"s\"\nkind = \"int\"\nmin = 1\ndefault = 0\n",
		"min over max":     "[[settings]]\nname = \"s\"\nkind = \"int\"\nmin = 2\nmax = 1\n",
		"min on a bool":    "[[settings]]\nname = \"s\"\nkind = \"bool\"\nmin = 1\n",
		"choices on text":  "[[settings]]\nname = \"s\"\nkind = \"string\"\nchoices = [\"a\"]\n",
		"unknown key":      "[[settings]]\nname = \"s\"\nkind = \"bool\"\nvalues = 1\n",
	} {
		if _, err := ParseManifest([]byte(head + bad)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	for text, want := range map[string]any{"on": true, "TRUE": true, "0": false, "no": false} {
		if v, err := (Setting{Name: "b", Kind: KindBool}).Parse(text); err != nil || v != want {
			t.Errorf("bool %q: %v, %v", text, v, err)
		}
	}
	if _, err := (Setting{Name: "s", Kind: KindString}).Parse(strings.Repeat("x", MaxSettingText+1)); err == nil {
		t.Error("a string over the limit was taken")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSettingsRender sets the bars example's settings as Settings ›
// Plugins does, and draws with them: mdsh hands them to the plugin,
// logs each change, and draws again when one changes.
func TestSettingsRender(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "plugins")
	st := OpenStore(filepath.Join(root, "plugins.json"))
	log := &memLog{}
	mg := &Manager{Dir: dir, Store: st, Log: log, By: BySettings}
	if _, err := mg.Install(context.Background(), barsSource(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := mg.Enable("bars", nil); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Dir: dir, Store: st, CacheDir: cacheDir})
	defer h.Close()
	d, b := fence(t, "bars", "", "small 1\nbig 9\nmiddle 5")
	draw := func() string {
		t.Helper()
		r, err := h.Render(context.Background(), d, b, WantPlain, Look{Width: 60})
		if err != nil {
			t.Fatal(err)
		}
		var labels []string
		for _, line := range strings.Split(strings.TrimSpace(string(r.Data)), "\n") {
			labels = append(labels, strings.Fields(line)[0])
		}
		return strings.Join(labels, " ")
	}
	if got := draw(); got != "small big middle" {
		t.Errorf("as written: %q", got)
	}
	if err := mg.Set("bars", "sort", "largest first"); err != nil {
		t.Fatal(err)
	}
	if err := mg.Set("bars", "top", "2"); err != nil {
		t.Fatal(err)
	}
	if got := draw(); got != "big middle" {
		t.Errorf("largest first, top 2: %q", got)
	}
	f := log.last(EventSetting)
	if f[FieldPlugin] != "bars" || f[FieldSetting] != "top" || f[FieldValue] != 2 || f["by"] != BySettings {
		t.Errorf("plugin.setting: %v", f)
	}
	n := log.count(EventSetting)
	if err := mg.Set("bars", "top", "2"); err != nil || log.count(EventSetting) != n {
		t.Errorf("setting it again: %v, %d events", err, log.count(EventSetting)-n)
	}
	for _, c := range [][2]string{{"top", "101"}, {"top", "two"}, {"sort", "random"}, {"colour", "red"}} {
		if err := mg.Set("bars", c[0], c[1]); err == nil {
			t.Errorf("%s=%s: no error", c[0], c[1])
		}
	}
	list, _ := List(dir, st)
	got := map[string]SettingInfo{}
	for _, s := range list[0].Settings {
		got[s.Name] = s
	}
	if s := got["top"]; s.Kind != KindInt || s.Value != 2 || !s.Set || s.Default != 0 || *s.Max != 100 || s.Label != "Show at most" {
		t.Errorf("info top: %+v", s)
	}
	if s := got["sort"]; s.Value != "largest first" || len(s.Choices) != 3 {
		t.Errorf("info sort: %+v", s)
	}

	// Installing it again keeps them: they are the user's choices, not
	// grants.
	if _, err := mg.Install(context.Background(), barsSource(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := mg.Enable("bars", nil); err != nil {
		t.Fatal(err)
	}
	if got := draw(); got != "big middle" {
		t.Errorf("after installing again: %q", got)
	}
	if err := mg.Reset("bars", "top"); err != nil {
		t.Fatal(err)
	}
	if f := log.last(EventSetting); f[FieldSetting] != "top" || f[FieldValue] != nil {
		t.Errorf("reset: %v", f)
	}
	if got := draw(); got != "big middle small" {
		t.Errorf("top reset: %q", got)
	}
	g, _ := st.Grant("bars")
	if len(g.Settings) != 1 || g.Settings["sort"] != "largest first" {
		t.Errorf("store: %v", g.Settings)
	}
}
