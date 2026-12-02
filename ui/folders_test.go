package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gdey/markdownshell/collection"
	"github.com/gdey/markdownshell/library"
	"github.com/gdey/markdownshell/settings"
)

func TestFolderSettings(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a.md", "ops/b.md", "ops/rocket.svg"} {
		p := filepath.Join(dir, filepath.FromSlash(n))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	l, err := library.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	folders, writable := startFolders(dir, l)
	if !slices.Equal(writable, []string{"", "ops"}) {
		t.Fatalf("writable = %q", writable)
	}
	a := &App{startFolders: folders}
	if err := a.SetFolderSettings("ops", collection.Settings{Title: "Ops", Icon: "rocket.svg"}); err != nil {
		t.Fatal(err)
	}
	f, err := a.FolderSettings("ops")
	if err != nil {
		t.Fatal(err)
	}
	if f.Settings.Title != "Ops" || f.Settings.Icon != "rocket.svg" || !slices.Equal(f.Images, []string{"rocket.svg"}) {
		t.Errorf("FolderSettings = %+v", f)
	}
	for _, rel := range []string{"..", "../x", "/etc", "nope"} {
		if err := a.SetFolderSettings(rel, collection.Settings{Title: "x"}); err == nil {
			t.Errorf("SetFolderSettings(%q) worked", rel)
		}
	}
}

// pickHost answers Choose Folder with dir.
type pickHost struct {
	Host
	dir, asked string
}

func (h *pickHost) ChooseFolder(_ context.Context, _, dir string) (string, error) {
	h.asked = dir
	return h.dir, nil
}

// The start screen goes up its path, down into a listed folder, to the
// folder of a pinned or recent file, and to any folder Choose Folder
// picks, but nowhere else.
func TestShowStartFolder(t *testing.T) {
	root := t.TempDir()
	start := filepath.Join(root, "a", "b")
	other := filepath.Join(root, "other")
	recent := filepath.Join(root, "recent")
	for _, d := range []string{filepath.Join(start, "c"), other, recent, filepath.Join(root, "ab")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	st, err := settings.Open(filepath.Join(t.TempDir(), "gui.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Update(func(s *settings.Settings) { s.Recent = []string{filepath.Join(recent, "x.md")} }); err != nil {
		t.Fatal(err)
	}
	h := &pickHost{}
	a := &App{dir: start, host: h, settings: st}
	for _, bad := range []string{other, filepath.Join(root, "ab"), filepath.Join(start, "nope")} {
		if err := a.ShowStartFolder(bad); err == nil {
			t.Errorf("ShowStartFolder(%q) took a folder the start screen doesn't show", bad)
		}
	}
	if got := a.startDir(); got != start {
		t.Fatalf("start folder = %q after refusals, want %q", got, start)
	}
	for _, dir := range []string{filepath.Join(root, "a"), start, filepath.Join(start, "c"), recent} {
		if err := a.ShowStartFolder(dir); err != nil {
			t.Fatal(err)
		}
		if got := a.startDir(); got != dir {
			t.Errorf("start folder = %q, want %q", got, dir)
		}
	}

	if ok, err := a.ChooseStartFolder(context.Background()); ok || err != nil {
		t.Errorf("a cancelled Choose Folder = %v, %v", ok, err)
	}
	if h.asked != recent {
		t.Errorf("Choose Folder started in %q, want %q", h.asked, recent)
	}
	h.dir = other
	if ok, err := a.ChooseStartFolder(context.Background()); !ok || err != nil {
		t.Fatalf("ChooseStartFolder = %v, %v", ok, err)
	}
	if got := a.startDir(); got != other {
		t.Errorf("start folder = %q after Choose Folder, want %q", got, other)
	}
}
