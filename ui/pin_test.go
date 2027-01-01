package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gdey/markdownshell/settings"
)

// pinHost keeps the pinned events sent to every window.
type pinHost struct {
	Host
	pinned [][]string
}

func (h *pinHost) EmitAll(name string, data any) {
	if name == EmitPinned {
		h.pinned = append(h.pinned, data.([]string))
	}
}

// Pins persist in the settings file, and the start screen lists the
// ones that still exist.
func TestPin(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.md"), filepath.Join(dir, "b.md")
	for _, f := range []string{a, b} {
		os.WriteFile(f, []byte("# x\n"), 0o644)
	}
	path := filepath.Join(t.TempDir(), "gui.json")
	st, err := settings.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	h := &pinHost{}
	app := &App{dir: dir, host: h, settings: st}
	if err := app.Pin("a.md", true); err == nil {
		t.Error("Pin took a relative path")
	}
	for _, f := range []string{b, a, b} {
		if err := app.Pin(f, true); err != nil {
			t.Fatal(err)
		}
	}
	os.Remove(a)
	start, err := app.StartScreen()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(start.Pinned, []string{b}) {
		t.Errorf("Pinned = %q, want only %s, which still exists", start.Pinned, b)
	}
	again, err := settings.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Get().Pinned; !slices.Equal(got, []string{b, a}) {
		t.Errorf("saved Pinned = %q", got)
	}
	if err := app.Pin(b, false); err != nil {
		t.Fatal(err)
	}
	if got := st.Get().Pinned; !slices.Equal(got, []string{a}) {
		t.Errorf("after unpinning, Pinned = %q", got)
	}
	// Each pin and unpin tells every window, for the tabs' pins.
	if len(h.pinned) != 4 || !slices.Equal(h.pinned[3], []string{a}) {
		t.Errorf("pinned events = %q, want 4 ending with [%s]", h.pinned, a)
	}
}
