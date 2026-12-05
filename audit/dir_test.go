package audit

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCreateAndPrune(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "audit")
	now := time.Date(2026, 12, 5, 6, 30, 0, 0, time.UTC)
	a, err := Create(dir, "/docs/deploy.md", now)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	b, err := Create(dir, "/other/deploy.md", now)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	if got := filepath.Base(a.Name()); got != "deploy.md-2026-12-05T06-30-00Z.audit.jsonl" {
		t.Errorf("first name: %s", got)
	}
	if got := filepath.Base(b.Name()); got != "deploy.md-2026-12-05T06-30-00Z-2.audit.jsonl" {
		t.Errorf("second name: %s", got)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v, want 0700", info.Mode().Perm())
	}
	if info, _ := os.Stat(a.Name()); info.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v, want 0600", info.Mode().Perm())
	}

	other := filepath.Join(dir, "notes.jsonl")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-40 * 24 * time.Hour)
	for _, f := range []string{a.Name(), b.Name(), other} {
		if err := os.Chtimes(f, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := Prune(dir, 0, now); n != 0 || err != nil {
		t.Errorf("keep 0 pruned %d, %v", n, err)
	}
	n, err := Prune(dir, 30*24*time.Hour, now, b.Name())
	if n != 1 || err != nil {
		t.Errorf("pruned %d, %v; want 1", n, err)
	}
	for f, want := range map[string]bool{a.Name(): false, b.Name(): true, other: true} {
		if _, err := os.Stat(f); (err == nil) != want {
			t.Errorf("%s there: %v, want %v", filepath.Base(f), err == nil, want)
		}
	}
	if n, err := Prune(filepath.Join(dir, "missing"), time.Hour, now); n != 0 || err != nil {
		t.Errorf("missing folder: %d, %v", n, err)
	}
}
