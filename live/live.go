// Package live keeps the records of live sessions: sessions a person
// has let an assistant attach to, so that mdsh mcp can find them.
//
// A record is a small JSON file, one per session, in Dir: the session's
// control socket, its pid, its file, its front end, its level and when
// it started. It holds no token, document text, output or environment:
// reading one tells you a file is open and where its socket is, which
// the process list mostly tells you already. The token comes only from
// the socket's hello, after the person says yes.
package live

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"uuid"
)

// DirVar, if set, is the directory records live in, instead of the
// one under the home folder. Tests set it.
const DirVar = "MDSH_LIVE_DIR"

// Dir is where records live: ~/.local/state/mdsh/live on every
// platform, so that the app and the mdsh inside it, started from a
// terminal, agree. It is not ~/.mdsh/sessions, which holds the app's
// dated notebooks.
func Dir() (string, error) {
	if d := os.Getenv(DirVar); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "mdsh", "live"), nil
}

// The front ends a session can be in.
const (
	FrontCLI   = "cli"
	FrontTUI   = "tui"
	FrontGUI   = "gui"
	FrontServe = "serve"
)

// Record is one live session.
type Record struct {
	ID      string    `json:"id"`
	PID     int       `json:"pid"`
	Socket  string    `json:"socket"`
	File    string    `json:"file"`
	Front   string    `json:"front"`
	Level   string    `json:"level"`
	Started time.Time `json:"started"`
	Version string    `json:"version,omitempty"`
}

// Entry is a registered record, to update or remove.
type Entry struct {
	mu   sync.Mutex
	path string
	rec  Record
}

// Register writes rec, with a new id, to Dir, making the directory
// (mode 0700) if need be. The file is mode 0600.
func Register(rec Record) (*Entry, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// MkdirAll leaves an existing directory's mode as it was.
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	if rec.ID == "" {
		rec.ID = NewID()
	}
	if rec.PID == 0 {
		rec.PID = os.Getpid()
	}
	if rec.Started.IsZero() {
		rec.Started = time.Now().UTC().Truncate(time.Second)
	}
	e := &Entry{path: filepath.Join(dir, rec.ID+".json"), rec: rec}
	if err := e.write(); err != nil {
		return nil, err
	}
	return e, nil
}

// Record is the entry's record as last written.
func (e *Entry) Record() Record {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.rec
}

// Update changes the record with f and writes it again.
func (e *Entry) Update(f func(*Record)) error {
	e.mu.Lock()
	f(&e.rec)
	e.mu.Unlock()
	return e.write()
}

// Remove deletes the record. Removing it twice does nothing.
func (e *Entry) Remove() error {
	if e == nil {
		return nil
	}
	err := os.Remove(e.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (e *Entry) write() error {
	e.mu.Lock()
	data, err := json.MarshalIndent(e.rec, "", "  ")
	e.mu.Unlock()
	if err != nil {
		return err
	}
	// Write it whole, then rename, so a reader never sees half.
	tmp, err := os.CreateTemp(filepath.Dir(e.path), ".rec-*")
	if err != nil {
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), e.path)
}

// List reads the live records, oldest first. A record whose process is
// gone, or whose socket doesn't answer, is stale: List deletes it and
// leaves it out. A file that isn't a record is left alone.
func List() ([]Record, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, ent := range ents {
		name := ent.Name()
		if !strings.HasSuffix(name, ".json") || ent.IsDir() {
			continue
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var rec Record
		if json.Unmarshal(data, &rec) != nil || rec.ID+".json" != name {
			continue
		}
		if !Alive(rec) {
			os.Remove(path)
			continue
		}
		out = append(out, rec)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Started.Equal(out[j].Started) {
			return out[i].Started.Before(out[j].Started)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Alive reports whether rec's process is running and its socket takes
// a connection.
func Alive(rec Record) bool {
	if rec.PID <= 0 || !processAlive(rec.PID) || rec.Socket == "" {
		return false
	}
	conn, err := net.DialTimeout("unix", rec.Socket, time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// NewID is a UUIDv7, as block ids are: time-ordered, so records sort
// by when they were made.
func NewID() string { return uuid.NewV7().String() }
