package ui

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/session"
	"github.com/gdey/markdownshell/settings"
)

// auditNow is the time audit logs are named and pruned by; tests
// replace it.
var auditNow = time.Now

// auditDir is the folder Settings › Files names for audit logs, with ~
// spelled out.
func auditDir(s settings.Settings) string {
	home, _ := os.UserHomeDir()
	if strings.TrimSpace(s.AuditFolder) == "" {
		return audit.DefaultDir(home)
	}
	return session.Dir(s.AuditFolder, home)
}

// recordEvents starts or stops writing t's event log to a file of its
// own, as the settings say: one file for each file opened in a tab,
// which reloading keeps, starting with the events kept so far. A log
// already being written in the right folder carries on.
func (a *App) recordEvents(t *docTab) {
	s := a.settings.Get()
	t.mu.Lock()
	events := t.events
	file := ""
	if t.n != nil {
		file = t.n.File()
	}
	t.mu.Unlock()
	if events == nil {
		return
	}
	path, _ := events.Recording()
	if !s.AuditLog || file == "" {
		if path != "" {
			events.Close()
		}
		return
	}
	dir := auditDir(s)
	if path != "" && filepath.Dir(path) == filepath.Clean(dir) {
		return
	}
	f, err := audit.Create(dir, file, auditNow())
	if err != nil {
		slog.Warn("audit log: "+err.Error(), "file", file)
		events.Close()
		return
	}
	if err := events.Record(f, f.Name()); err != nil {
		slog.Warn("audit log: "+err.Error(), "file", file)
	}
}

// recordAll brings every tab's audit log in line with the settings and
// deletes the logs older than they keep.
func (a *App) recordAll() {
	a.mu.Lock()
	tabs := make([]*docTab, 0, len(a.tabs))
	for _, t := range a.tabs {
		tabs = append(tabs, t)
	}
	a.mu.Unlock()
	var inUse []string
	for _, t := range tabs {
		a.recordEvents(t)
		if p, _ := t.eventLog().Recording(); p != "" {
			inUse = append(inUse, p)
		}
	}
	a.pruneAudit(inUse...)
}

// pruneAudit deletes the audit logs older than the settings keep, but
// not those in inUse.
func (a *App) pruneAudit(inUse ...string) {
	s := a.settings.Get()
	if s.AuditKeepDays <= 0 {
		return
	}
	dir := auditDir(s)
	n, err := audit.Prune(dir, time.Duration(s.AuditKeepDays)*24*time.Hour, auditNow(), inUse...)
	if err != nil {
		slog.Warn("audit log: pruning: "+err.Error(), "folder", dir)
	}
	if n > 0 {
		slog.Info("audit log: deleted old logs", "count", n, "folder", dir)
	}
}

// AuditFolder is the folder audit logs go to, as Settings shows it.
func (a *App) AuditFolder() string { return auditDir(a.settings.Get()) }

// EventsFile is the file this window's file's events are being written
// to, or "" when Settings › Files › Audit log is off.
func (a *App) EventsFile(ctx context.Context) (string, error) {
	t, err := a.tab(ctx)
	if err != nil {
		return "", err
	}
	path, _ := t.eventLog().Recording()
	return path, nil
}

// SaveEvents asks where to save this window's file's event log, as
// JSON Lines in mdsh --audit's format, and saves it there: the whole
// log when it is being written to a file, and otherwise the last 2,000
// events the Events tab keeps. It returns the file, or "" if the user
// cancelled.
func (a *App) SaveEvents(ctx context.Context) (string, error) {
	t, n, err := a.notebook(ctx)
	if err != nil {
		return "", err
	}
	w := t.window()
	if w == nil {
		return "", errNoFile
	}
	events := t.eventLog()
	dest, err := a.host.SaveFile(w.win, SaveFile{
		Message: "Save the events",
		Dir:     filepath.Dir(n.File()),
		Name:    strings.TrimSuffix(filepath.Base(n.File()), filepath.Ext(n.File())) + "-events.jsonl",
		Filter:  "JSON Lines",
		Pattern: "*.jsonl",
	})
	if err != nil || dest == "" {
		return "", err
	}
	return dest, saveEvents(events, dest)
}

// saveEvents writes events to dest, owner-only as --audit does: a copy
// of the file the log is being written to, if any, which has them all,
// or else the events kept.
func saveEvents(events *notebook.EventLog, dest string) error {
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if path, _ := events.Recording(); path != "" && path != dest {
		if in, err := os.Open(path); err == nil {
			_, err = io.Copy(out, in)
			in.Close()
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			return err
		}
	}
	_, err = out.Write(events.JSONLines())
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
