package audit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Ext ends the name of every log Create makes, and only those are
// pruned, so a folder shared with other files loses none of them.
const Ext = ".audit.jsonl"

// DefaultDir is where mdsh-gui writes its logs when no folder is set:
// ~/.mdsh/audit, next to ~/.mdsh/sessions.
func DefaultDir(home string) string { return filepath.Join(home, ".mdsh", "audit") }

// Create makes a new log file in dir for the document doc, opened at
// now: doc's name, then the time, such as
// deploy.md-2026-12-05T06-30-00Z.audit.jsonl. dir is made, owner-only,
// if missing, and the file is owner-only too, as --audit's is. A name
// already taken gets -2, -3 and on.
func Create(dir, doc string, now time.Time) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	base := filepath.Base(doc)
	if base == "." || base == string(filepath.Separator) {
		base = "untitled"
	}
	stem := base + "-" + now.UTC().Format("2006-01-02T15-04-05Z")
	for i := 1; ; i++ {
		name := stem
		if i > 1 {
			name = fmt.Sprintf("%s-%d", stem, i)
		}
		f, err := os.OpenFile(filepath.Join(dir, name+Ext), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) && i < 1000 {
			continue
		}
		return f, err
	}
}

// Prune deletes the logs in dir, as Create names them, last written
// before now less keep, but none of inUse, the logs still being
// written. Other files stay, and so does everything when keep is 0 or
// less. It returns how many it deleted. A missing dir has none.
func Prune(dir string, keep time.Duration, now time.Time, inUse ...string) (int, error) {
	if keep <= 0 {
		return 0, nil
	}
	list, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cut := now.Add(-keep)
	n := 0
	var errs []error
	for _, e := range list {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), Ext) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if slices.Contains(inUse, path) {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(cut) {
			continue
		}
		if err := os.Remove(path); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}
