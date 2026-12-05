//go:build !windows

package live

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestRegisterList(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "live")
	t.Setenv(DirVar, dir)
	sock := filepath.Join(t.TempDir(), "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	e, err := Register(Record{Socket: sock, File: "/x/deploy.md", Front: FrontTUI, Level: "read"})
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("dir: %v, %v", info, err)
	}
	// One whose process is gone, one whose socket doesn't answer, and
	// a file that isn't a record.
	dead, _ := Register(Record{Socket: sock, PID: 1 << 30, File: "/x/dead.md"})
	mute, _ := Register(Record{Socket: filepath.Join(dir, "none.sock"), File: "/x/mute.md"})
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hi"), 0o600)

	recs, err := List()
	if err != nil || len(recs) != 1 || recs[0].File != "/x/deploy.md" || recs[0].PID != os.Getpid() || recs[0].ID == "" {
		t.Fatalf("List: %+v, %v", recs, err)
	}
	for _, gone := range []*Entry{dead, mute} {
		if _, err := os.Stat(gone.path); !os.IsNotExist(err) {
			t.Errorf("stale record %s left: %v", gone.path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Errorf("List removed a file that isn't a record: %v", err)
	}

	if err := e.Update(func(r *Record) { r.File = "/x/renamed.md" }); err != nil {
		t.Fatal(err)
	}
	if recs, _ := List(); len(recs) != 1 || recs[0].File != "/x/renamed.md" {
		t.Errorf("after Update: %+v", recs)
	}
	e.Remove()
	e.Remove()
	if recs, _ := List(); len(recs) != 0 {
		t.Errorf("after Remove: %+v", recs)
	}
}
