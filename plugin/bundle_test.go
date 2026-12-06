package plugin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/doc"
)

// bundledSetup is an empty plugin directory and store.
func bundledSetup(t *testing.T) (dir string, st *Store, log *memLog) {
	t.Helper()
	root := t.TempDir()
	return filepath.Join(root, "plugins"), OpenStore(filepath.Join(root, "plugins.json")), &memLog{}
}

// newBuild makes the store think mdsh last saw another build of
// mermaid, as after an mdsh upgrade.
func newBuild(t *testing.T, st *Store) {
	t.Helper()
	b, _ := st.bundled("mermaid")
	b.ID = "older"
	if err := st.setBundled("mermaid", b); err != nil {
		t.Fatal(err)
	}
}

func TestInstallBundled(t *testing.T) {
	dir, st, log := bundledSetup(t)
	if err := InstallBundled(dir, st, log); err != nil {
		t.Fatal(err)
	}
	g, ok := st.For("mermaid")
	if !ok || g.Name != "mermaid" || !g.Enabled {
		t.Fatalf("mermaid not drawn by the bundled plugin: %+v %v", g, ok)
	}
	if in := log.last(EventInstall); in["by"] != ByBundled {
		t.Errorf("install event: %v", in)
	}
	// Mermaid asks for nothing; cast's needs come allowed, as only a
	// bundled plugin's do.
	grants := map[string][]string{}
	for i, e := range log.events {
		if e == EventGrant {
			p := log.fields[i][FieldPlugin].(string)
			grants[p] = append(grants[p], fmt.Sprint(log.fields[i][audit.FieldWhat]))
		}
	}
	if want := []string{"enabled", "lang:mermaid"}; !slices.Equal(grants["mermaid"], want) {
		t.Errorf("mermaid's grants: %v, want %v", grants["mermaid"], want)
	}
	if want := []string{"enabled", "lang:cast", NeedJavaScript, NeedClipboard, NeedAttrs, NeedMenu, NeedFocus}; !slices.Equal(grants["cast"], want) {
		t.Errorf("cast's grants: %v, want %v", grants["cast"], want)
	}
	if want := []string{"enabled", "lang:textbox", "lang:choice", NeedJavaScript, NeedControl}; !slices.Equal(grants["controls"], want) {
		t.Errorf("controls' grants: %v, want %v", grants["controls"], want)
	}
	if !st.IsBundled("cast") || !st.IsBundled("mermaid") || !st.IsBundled("controls") {
		t.Error("not marked bundled")
	}
	p, err := New(Options{Dir: dir, Store: st}).Player("cast")
	if err != nil || !p.Bundled || !p.Clipboard || !p.Menu || !p.Focus || !slices.Equal(p.Attrs, []string{"frame"}) {
		t.Errorf("cast's player: %+v %v", p, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mermaid", "LICENSES")); err != nil {
		t.Error(err)
	}

	// It draws, light and dark, as SVG and PNG, and as text where
	// nothing else is shown.
	h := New(Options{Dir: dir, Store: st, CacheDir: cacheDir})
	defer h.Close()
	d, b := fence(t, "mermaid", "", "flowchart LR\n  A[Write] --> B[Draw]")
	for _, c := range []struct {
		want []string
		typ  string
		has  string
	}{
		{WantHTML, SVG, "<svg"},
		{WantPDF, PNG, "\x89PNG"},
		{WantTerminal, ANSI, "\x1b[36m-->"},
		{WantPlain, Text, "A[Write] --> B[Draw]"},
	} {
		r, err := h.Render(context.Background(), d, b, c.want, Look{Width: 80})
		if err != nil {
			t.Fatalf("%v: %v", c.want, err)
		}
		if r.Type != c.typ || !strings.Contains(string(r.Data), c.has) {
			t.Errorf("%v: %s %q", c.want, r.Type, r.Data[:min(len(r.Data), 40)])
		}
		if c.typ != Text && c.typ != ANSI && (len(r.Dark) == 0 || string(r.Dark) == string(r.Data)) {
			t.Errorf("%v: no dark drawing of its own", c.want)
		}
	}
	d, b = fence(t, "mermaid", "", "flowchart LR\n  A -->")
	if _, err := h.Render(context.Background(), d, b, WantHTML, Look{}); err == nil {
		t.Error("a diagram that doesn't parse drew")
	}

	// Cast draws a frame of a recording, as termrec does in mdsh.
	rec := "{\"version\": 2, \"width\": 20, \"height\": 3}\n[0.1, \"o\", \"one\"]\n[1.2, \"o\", \"\\u001b[2J\\u001b[Htwo\"]"
	for _, c := range []struct{ attrs, want string }{{"frame=1", "one"}, {"", "two"}} {
		d, b := fence(t, "cast", c.attrs, rec)
		r, err := h.Render(context.Background(), d, b, WantPlain, Look{})
		if err != nil || string(r.Data) != c.want {
			t.Errorf("cast %s: %q %v, want %q", c.attrs, r.Data, err, c.want)
		}
	}
	d, b = fence(t, "cast", "", rec)
	if r, err := h.Render(context.Background(), d, b, WantPDF, Look{}); err != nil || r.Type != PNG || !strings.HasPrefix(string(r.Data), "\x89PNG") {
		t.Errorf("cast for a PDF: %s %v", r.Type, err)
	}

	// Controls draws textbox and choice in the window, and nothing
	// elsewhere: it has no module, and they print as code.
	if _, err := os.Stat(filepath.Join(dir, "controls", ModuleFile)); !os.IsNotExist(err) {
		t.Errorf("controls has a module: %v", err)
	}
	if p, err := h.Player("controls"); err != nil || !p.Bundled || !p.Control {
		t.Errorf("controls' player: %+v %v", p, err)
	}
	if c, by := h.ControlOf("textbox"); c == nil || by != "controls" || !c.Grow {
		t.Errorf("textbox: %+v %s", c, by)
	}
	if got := h.Controls(); got["textbox"] != doc.ValueBody || got["choice"] != doc.ValueChecked {
		t.Errorf("controls: %v", got)
	}
	d, b = fence(t, "textbox", "", "db1")
	if _, err := h.Render(context.Background(), d, b, WantPlain, Look{}); err != ErrNone {
		t.Errorf("a textbox drew: %v", err)
	}

	// Again, with the same build: nothing to do.
	n := len(log.events)
	if err := InstallBundled(dir, st, log); err != nil || len(log.events) != n {
		t.Errorf("second run: %v, %d events", err, len(log.events)-n)
	}
}

func TestInstallBundledUpgrade(t *testing.T) {
	dir, st, log := bundledSetup(t)
	if err := InstallBundled(dir, st, log); err != nil {
		t.Fatal(err)
	}
	// The user turns it off; a new build keeps it off.
	if err := st.Disable("mermaid", nil); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "mermaid", ModuleFile), []byte("old build"), 0o600)
	newBuild(t, st)
	before := log.count(EventInstall)
	if err := InstallBundled(dir, st, log); err != nil {
		t.Fatal(err)
	}
	if log.count(EventInstall) != before+1 {
		t.Fatal("not installed again")
	}
	g, _ := st.Grant("mermaid")
	if g.Enabled || len(g.Langs) != 0 {
		t.Errorf("upgrade turned it back on: %+v", g)
	}
	if _, _, err := Verify(filepath.Join(dir, "mermaid"), g); err != nil {
		t.Errorf("upgraded files don't match the grant: %v", err)
	}
}

func TestInstallBundledLeavesTheUsers(t *testing.T) {
	t.Run("removed", func(t *testing.T) {
		dir, st, log := bundledSetup(t)
		InstallBundled(dir, st, log)
		if err := Remove(dir, st, "mermaid"); err != nil {
			t.Fatal(err)
		}
		newBuild(t, st)
		if err := InstallBundled(dir, st, log); err != nil {
			t.Fatal(err)
		}
		if _, ok := st.Grant("mermaid"); ok {
			t.Error("a removed bundled plugin came back")
		}
	})
	t.Run("installed over", func(t *testing.T) {
		dir, st, log := bundledSetup(t)
		InstallBundled(dir, st, log)
		src := t.TempDir()
		write(t, filepath.Join(src, ManifestFile), []byte("name = \"mermaid\"\nversion = \"9.0.0\"\nabi = 1\nlangs = [\"mermaid\"]\noutputs = [\"text/plain\"]\n"))
		write(t, filepath.Join(src, ModuleFile), echoModule(t))
		write(t, filepath.Join(src, ReadmeFile), []byte("# test\n"))
		if _, err := Install(context.Background(), dir, st, src); err != nil {
			t.Fatal(err)
		}
		mine, _ := st.Grant("mermaid")
		newBuild(t, st)
		if err := InstallBundled(dir, st, log); err != nil {
			t.Fatal(err)
		}
		if g, _ := st.Grant("mermaid"); !slices.Equal(sortedKeys(g.Hashes), sortedKeys(mine.Hashes)) || g.Hashes[ModuleFile] != mine.Hashes[ModuleFile] {
			t.Error("the user's own mermaid plugin was replaced")
		}
	})
	t.Run("language taken", func(t *testing.T) {
		dir, st, log := bundledSetup(t)
		src := t.TempDir()
		write(t, filepath.Join(src, ManifestFile), []byte("name = \"other\"\nversion = \"1.0.0\"\nabi = 1\nlangs = [\"mermaid\"]\noutputs = [\"text/plain\"]\n"))
		write(t, filepath.Join(src, ModuleFile), echoModule(t))
		write(t, filepath.Join(src, ReadmeFile), []byte("# test\n"))
		if _, err := Install(context.Background(), dir, st, src); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Enable("other", []string{"mermaid"}); err != nil {
			t.Fatal(err)
		}
		if err := InstallBundled(dir, st, log); err != nil {
			t.Fatal(err)
		}
		if g, _ := st.For("mermaid"); g.Name != "other" {
			t.Errorf("the bundled plugin took mermaid from the user's: %s", g.Name)
		}
		if g, ok := st.Grant("mermaid"); !ok || g.Enabled {
			t.Errorf("bundled plugin: %+v %v; want installed, off", g, ok)
		}
	})
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

// TestInstallBundledNewNeeds: a new build's new needs come allowed, as
// on a first install, and what the user took back stays taken back.
func TestInstallBundledNewNeeds(t *testing.T) {
	dir, st, log := bundledSetup(t)
	if err := InstallBundled(dir, st, log); err != nil {
		t.Fatal(err)
	}
	mg := &Manager{Dir: dir, Store: st, Log: log, By: BySettings}
	for _, need := range []string{NeedClipboard, NeedMenu, NeedFocus} {
		if err := mg.Allow("cast", need, false); err != nil {
			t.Fatal(err)
		}
	}
	again := func(asked []string) Grant {
		t.Helper()
		b, _ := st.bundled("cast")
		b.ID, b.Asked = "older", asked
		if err := st.setBundled("cast", b); err != nil {
			t.Fatal(err)
		}
		if err := InstallBundled(dir, st, log); err != nil {
			t.Fatal(err)
		}
		g, _ := st.Grant("cast")
		return g
	}
	// A build from before needs were kept asked for no more than
	// javascript, clipboard and attrs: menu and focus are new.
	if g := again(nil); !slices.Contains(g.Allow, NeedMenu) || !slices.Contains(g.Allow, NeedFocus) || slices.Contains(g.Allow, NeedClipboard) {
		t.Errorf("after a build from before: %v", g.Allow)
	}
	mg.Allow("cast", NeedMenu, false)
	if g := again([]string{NeedJavaScript, NeedClipboard, NeedAttrs, NeedMenu, NeedFocus}); slices.Contains(g.Allow, NeedMenu) || !slices.Contains(g.Allow, NeedFocus) {
		t.Errorf("after a build that asked the same: %v", g.Allow)
	}
	if b, _ := st.bundled("cast"); !slices.Equal(b.Asked, []string{NeedJavaScript, NeedClipboard, NeedAttrs, NeedMenu, NeedFocus}) {
		t.Errorf("asked: %v", b.Asked)
	}
}
