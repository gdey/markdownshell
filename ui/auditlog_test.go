package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/settings"
)

// TestAuditLog checks that with the audit log on, each file opened in a
// tab gets a log file of its own, which reloading keeps and which ends
// with the shells' session.end; that turning it off stops it; and that
// Save Events saves the whole file.
func TestAuditLog(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	st, err := settings.Open(filepath.Join(dir, "gui.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Update(func(s *settings.Settings) { s.AuditLog, s.AuditFolder = true, logs }); err != nil {
		t.Fatal(err)
	}
	one, two := filepath.Join(dir, "one.md"), filepath.Join(dir, "two.md")
	for _, f := range []string{one, two} {
		if err := os.WriteFile(f, []byte("# Doc\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{host: quietHost{}, settings: st, tabs: map[int]*docTab{}, tabWindow: map[*docTab]*docWindow{}}
	tab := &docTab{app: a, id: 1}
	a.tabs[1] = tab
	t.Cleanup(func() {
		if n, err := tab.notebook(); err == nil {
			n.Close()
		}
		tab.eventLog().Close()
	})
	recording := func() string {
		t.Helper()
		p, err := tab.eventLog().Recording()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	read := func(p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	if err := tab.open(one, notebook.RunOptions{}); err != nil {
		t.Fatal(err)
	}
	first := recording()
	if filepath.Dir(first) != logs || !strings.HasPrefix(filepath.Base(first), "one.md-") || !strings.HasSuffix(first, ".audit.jsonl") {
		t.Fatalf("log for one.md: %q", first)
	}
	if info, err := os.Stat(first); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("log mode: %v, %v; want 0600", info.Mode(), err)
	}
	if !strings.Contains(read(first), `"event":"session.start"`) {
		t.Errorf("log lacks session.start:\n%s", read(first))
	}

	if err := tab.open(one, notebook.RunOptions{}); err != nil { // reloaded
		t.Fatal(err)
	}
	if p := recording(); p != first {
		t.Errorf("reloading started another log: %q, want %q", p, first)
	}

	if err := tab.open(two, notebook.RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if p := recording(); p == first || !strings.HasPrefix(filepath.Base(p), "two.md-") {
		t.Errorf("log for two.md: %q", p)
	}
	if !strings.Contains(read(first), `"reason":"close"`) {
		t.Errorf("one.md's log lacks its session.end:\n%s", read(first))
	}

	// Save Events copies the whole log.
	second := recording()
	saved := filepath.Join(dir, "saved.jsonl")
	if err := saveEvents(tab.eventLog(), saved); err != nil {
		t.Fatal(err)
	}
	if got, want := read(saved), read(second); got != want || got == "" {
		t.Errorf("saved:\n%s\nwant:\n%s", got, want)
	}

	// Off: it stops, and Save Events saves the events kept.
	if err := st.Update(func(s *settings.Settings) { s.AuditLog = false }); err != nil {
		t.Fatal(err)
	}
	a.recordAll()
	if p := recording(); p != "" {
		t.Errorf("still recording to %q once off", p)
	}
	if err := saveEvents(tab.eventLog(), saved); err != nil {
		t.Fatal(err)
	}
	if got, want := read(saved), string(tab.eventLog().JSONLines()); got != want || got == "" {
		t.Errorf("saved with the log off:\n%s\nwant:\n%s", got, want)
	}
	if info, err := os.Stat(saved); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("saved mode: %v, %v; want 0600", info.Mode(), err)
	}
}
