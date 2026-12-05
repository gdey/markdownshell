package plugin

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
	if log.count(EventGrant) != 2 {
		t.Errorf("want enabled and lang:mermaid grants, got %d", log.count(EventGrant))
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
