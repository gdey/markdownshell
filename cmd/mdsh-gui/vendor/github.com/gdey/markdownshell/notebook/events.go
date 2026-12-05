package notebook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/plugin"
)

// AuditEvent is one entry of a file's event log, as the Events pane
// shows it: what the shells, the file and the blocks run in it did, and
// why.
type AuditEvent struct {
	// Seq counts up from 1, so a page can tell it missed one.
	Seq int `json:"seq"`
	// Time is when it happened, RFC 3339 with milliseconds, in UTC.
	Time string `json:"time"`
	// Event names it, such as session.start or block.end; see
	// docs/audit.md.
	Event string `json:"event"`
	// Text says what happened, in words.
	Text string `json:"text"`
	// Lost is set when what blocks set in a shell, its variables,
	// functions and aliases, went with it.
	Lost bool `json:"lost,omitempty"`
	// JSON is the event as the audit log writes it, one line.
	JSON string `json:"json"`
}

// eventsMax is how many events a log keeps; older ones go.
const eventsMax = 2000

// EventLog is a file's event log, kept by its tab so that it outlives
// the notebook, as when the file is reloaded. It writes in mdsh
// --audit's format (see package audit) and keeps the last eventsMax
// events for the Events pane. A nil *EventLog logs nothing.
type EventLog struct {
	log    *audit.Log
	notify func(AuditEvent)

	mu     sync.Mutex
	events []AuditEvent
	// file, if set, gets every event too, as a line of JSON; path is
	// its name. See Record.
	file    io.WriteCloser
	path    string
	fileErr error
}

// NewEventLog returns an empty log. notify, if set, is called with each
// new event; it must not block or call back into the log.
func NewEventLog(notify func(AuditEvent)) *EventLog {
	l := &EventLog{notify: notify}
	l.log = audit.New(eventWriter{l})
	return l
}

// Audit is the log for run.Options.Audit.
func (l *EventLog) Audit() *audit.Log {
	if l == nil {
		return nil
	}
	return l.log
}

// Event logs one event.
func (l *EventLog) Event(event string, f audit.Fields) {
	if l != nil {
		l.log.Event(event, f)
	}
}

// List returns the events kept, oldest first.
func (l *EventLog) List() []AuditEvent {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]AuditEvent(nil), l.events...)
}

// Record writes the log to file, named path, from now on: first the
// events kept so far, then each new one, so that none is lost once
// more than the eventsMax the log keeps have come. A file it was
// writing to already is closed. A nil file stops recording, closing
// the file. It returns the error writing the events kept, and then
// stops.
func (l *EventLog) Record(file io.WriteCloser, path string) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.file.Close()
	}
	l.file, l.path, l.fileErr = nil, "", nil
	if file == nil {
		return nil
	}
	var b strings.Builder
	for _, e := range l.events {
		b.WriteString(e.JSON)
		b.WriteByte('\n')
	}
	if _, err := io.WriteString(file, b.String()); err != nil {
		file.Close()
		return err
	}
	l.file, l.path = file, path
	return nil
}

// Recording is the file Record is writing to, or "", and the error
// that stopped the last one, if any.
func (l *EventLog) Recording() (path string, err error) {
	if l == nil {
		return "", nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.path, l.fileErr
}

// Close stops recording, closing the file.
func (l *EventLog) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var err error
	if l.file != nil {
		err = l.file.Close()
	}
	l.file, l.path = nil, ""
	return err
}

// JSONLines is the events kept, oldest first, one line of JSON each,
// as mdsh --audit writes them.
func (l *EventLog) JSONLines() []byte {
	var b bytes.Buffer
	for _, e := range l.List() {
		b.WriteString(e.JSON)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// eventWriter takes the lines audit.Log writes, one per Write.
type eventWriter struct{ l *EventLog }

func (w eventWriter) Write(p []byte) (int, error) {
	line := strings.TrimSuffix(string(p), "\n")
	var f map[string]any
	if err := json.Unmarshal([]byte(line), &f); err != nil {
		// audit.Log writes JSON; anything else isn't an event.
		return len(p), nil
	}
	e := AuditEvent{JSON: line}
	if n, ok := f[audit.FieldSeq].(float64); ok {
		e.Seq = int(n)
	}
	e.Time, _ = f[audit.FieldT].(string)
	e.Event, _ = f[audit.FieldEvent].(string)
	for _, k := range []string{"v", "seq", "t", "event"} {
		delete(f, k)
	}
	e.Text, e.Lost = Describe(e.Event, f)
	w.l.mu.Lock()
	w.l.events = append(w.l.events, e)
	if len(w.l.events) > eventsMax {
		w.l.events = append(w.l.events[:0:0], w.l.events[len(w.l.events)-eventsMax:]...)
	}
	var failed error
	if w.l.file != nil {
		if _, err := io.WriteString(w.l.file, line+"\n"); err != nil {
			// A full disk, say: stop, and say why in Recording and
			// the Console.
			failed = fmt.Errorf("audit log %s stopped: %w", w.l.path, err)
			w.l.file.Close()
			w.l.file, w.l.path, w.l.fileErr = nil, "", err
		}
	}
	w.l.mu.Unlock()
	if failed != nil {
		slog.Warn(failed.Error())
	}
	if w.l.notify != nil {
		w.l.notify(e)
	}
	return len(p), nil
}

// Why a notebook's shells start or end, for session.start and
// session.end.
const (
	whyOpen        = "open"
	whyReload      = "reload"
	whyRestart     = "restart"
	whyRunOptions  = "run options"
	whyHistory     = "history pane"
	whySaveAs      = "save as"
	whyTTY         = "tty block"
	whyFrontMatter = "front matter"
	whyClose       = "close"
)

// reasons says each reason in words.
var reasons = map[string]string{
	whyOpen:        "the file was opened",
	whyReload:      "the file was reloaded from disk",
	whyRestart:     "Restart Shells",
	whyRunOptions:  "the shell or the files the shells source changed",
	whyHistory:     "the History pane needs shells on a terminal",
	whySaveAs:      "Save As moved the file to another folder",
	whyTTY:         "the first tty block needs shells on a terminal",
	whyFrontMatter: "the front matter was fixed",
	whyClose:       "the file was closed",
}

// Reason says why, a session.start or session.end reason, in words.
func Reason(why string) string {
	if r, ok := reasons[why]; ok {
		return r
	}
	return why
}

// Describe says what an audit event, with its fields besides v, seq, t
// and event, means, and whether what blocks set in a shell was lost
// with it.
func Describe(event string, f map[string]any) (text string, lost bool) {
	str := func(k string) string {
		switch v := f[k].(type) {
		case string:
			return v
		case nil:
			return ""
		case float64:
			return fmt.Sprint(v)
		default:
			b, _ := json.Marshal(v)
			return string(b)
		}
	}
	envName := func() string {
		if e := str(audit.FieldEnv); e != "" {
			return "env " + e
		}
		return "the top level"
	}
	block := func() string {
		if b := str(audit.FieldBlock); b != "" {
			return b
		}
		return "a block"
	}
	switch event {
	case audit.EventSessionStart:
		switch {
		case str(audit.FieldReason) == whyOpen:
			return "Shells ready: " + Reason(whyOpen) + ". Each starts with its first block.", false
		case f[audit.FieldLost] == true:
			return "Shells started again: " + Reason(str(audit.FieldReason)) + ". What blocks set in the old ones is gone.", true
		}
		return "Shells started again: " + Reason(str(audit.FieldReason)) + ". No block had run in them yet.", false
	case audit.EventRestartNeeded:
		return "Shells kept: " + Reason(str(audit.FieldReason)) + ", which takes Restart Shells. Until you restart them, the shells and what blocks set in them stay as they are.", false
	case audit.EventArgs:
		return "Set the arguments, $1 and on, in the shells as they are.", false
	case audit.EventOutputsClear:
		return "Cleared all outputs. The shells keep what blocks set in them.", false
	case audit.EventSessionEnd:
		return "Shells ended: " + Reason(str(audit.FieldReason)) + ".", false
	case audit.EventFileChanged:
		return "The file changed on disk.", false
	case audit.EventFileReload:
		return "Reloaded the file from disk.", false
	case audit.EventFileSave:
		return "Saved " + str(audit.FieldFile) + ".", false
	case audit.EventEnvStart:
		if f[audit.FieldAgain] == true {
			return "A new shell started for " + envName() + ", without what blocks set in the last one.", false
		}
		return "Shell started for " + envName() + ".", false
	case audit.EventEnvEnd:
		switch str(audit.FieldReason) {
		case "timeout":
			return fmt.Sprintf("Block %s timed out, which ended the shell for %s. The next block there starts a new one.", block(), envName()), true
		case "stopped":
			return fmt.Sprintf("Stopping block %s ended the shell for %s. The next block there starts a new one.", block(), envName()), true
		case "killed":
			return fmt.Sprintf("You killed the shell for %s, as block %s wouldn't stop. The next block there starts a new one.", envName(), block()), true
		case "exit":
			return fmt.Sprintf("Block %s ended the shell for %s (status %s). The next block there starts a new one.", block(), envName(), str(audit.FieldExit)), true
		}
		return fmt.Sprintf("The shell for %s had ended (status %s), not by a block's run. A new one starts in its place.", envName(), str(audit.FieldExit)), true
	case audit.EventBlockStart:
		return "Block " + block() + " started.", false
	case audit.EventBlockEnd:
		t := fmt.Sprintf("Block %s ended: status %s, %sms.", block(), str(audit.FieldExit), str(audit.FieldMs))
		switch e := str(audit.FieldError); {
		case e == "context canceled" && f[audit.FieldExited] != true:
			return fmt.Sprintf("Block %s was stopped (%sms). Its shell, and what blocks set there, stay.", block(), str(audit.FieldMs)), false
		case strings.HasPrefix(e, "timed out") && f[audit.FieldExited] != true:
			return fmt.Sprintf("Block %s %s and was interrupted. Its shell, and what blocks set there, stay.", block(), e), false
		}
		if e := str(audit.FieldError); e != "" {
			t += " " + e
		}
		return t, false
	case audit.EventBlockSkip:
		return fmt.Sprintf("Block %s didn't run (%s).", block(), str(audit.FieldReason)), false
	case audit.EventCtl:
		t := "mdsh ctl " + str(audit.FieldCmd)
		if b := str(audit.FieldBlock); b != "" {
			t += " from block " + b
		}
		if e := str(audit.FieldError); e != "" {
			return t + ": " + e, false
		}
		return t + ".", false
	case audit.EventVar:
		return "Variable " + str(audit.FieldName) + " changed by mdsh ctl.", false
	case plugin.EventLoad:
		return fmt.Sprintf("Plugin %s %s loaded (%sms).", str(plugin.FieldPlugin), str(audit.FieldVersion), str(audit.FieldMs)), false
	case plugin.EventRender:
		return fmt.Sprintf("Plugin %s drew a %s fence%s as %s (%sms).", str(plugin.FieldPlugin), str(plugin.FieldLang), inBlock(str(audit.FieldBlock)), str(plugin.FieldType), str(audit.FieldMs)), false
	case plugin.EventFault:
		t := fmt.Sprintf("Plugin %s failed%s: %s.", str(plugin.FieldPlugin), inBlock(str(audit.FieldBlock)), str(audit.FieldReason))
		if n := str(plugin.FieldNote); n != "" {
			t += " " + n
		}
		return t, false
	case plugin.EventEvent:
		return fmt.Sprintf("Plugin %s reported %s%s.", str(plugin.FieldPlugin), str(audit.FieldName), inBlock(str(audit.FieldBlock))), false
	case plugin.EventRefused:
		return fmt.Sprintf("Plugin %s%s asked for more than it may (%s); %s dropped.", str(plugin.FieldPlugin), inBlock(str(audit.FieldBlock)), str(audit.FieldWhat), str(plugin.FieldDropped)), false
	case plugin.EventInstall:
		if str(audit.FieldBy) == plugin.ByApprove {
			return fmt.Sprintf("Approved plugin %s %s as it is now.", str(plugin.FieldPlugin), str(audit.FieldVersion)), false
		}
		return fmt.Sprintf("Installed plugin %s %s.", str(plugin.FieldPlugin), str(audit.FieldVersion)), false
	case plugin.EventGrant:
		return "Plugin " + str(plugin.FieldPlugin) + ": " + what(str(audit.FieldWhat), "on") + ".", false
	case plugin.EventRevoke:
		t := "Plugin " + str(plugin.FieldPlugin) + ": " + what(str(audit.FieldWhat), "off")
		if str(audit.FieldBy) == plugin.ByChanged {
			t += ", as its files changed"
		}
		return t + ".", false
	case plugin.EventRemove:
		return "Removed plugin " + str(plugin.FieldPlugin) + ".", false
	case plugin.EventSetting:
		if _, ok := f[plugin.FieldValue]; !ok {
			return fmt.Sprintf("Plugin %s: %s put back to its default.", str(plugin.FieldPlugin), str(plugin.FieldSetting)), false
		}
		return fmt.Sprintf("Plugin %s: %s set to %s.", str(plugin.FieldPlugin), str(plugin.FieldSetting), str(plugin.FieldValue)), false
	}
	keys := make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(event)
	for _, k := range keys {
		fmt.Fprintf(&b, " %s=%s", k, str(k))
	}
	return b.String(), false
}

// inBlock is " in block id", or nothing without one.
func inBlock(id string) string {
	if id == "" {
		return ""
	}
	return " in block " + id
}

// what says a plugin.grant or plugin.revoke's what, turned on or off.
func what(w, on string) string {
	if l, ok := strings.CutPrefix(w, "lang:"); ok {
		return "drawing " + l + " fences " + on
	}
	if w == "enabled" {
		return "turned " + on
	}
	return w + " " + on
}
