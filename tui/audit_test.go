package tui

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gdey/markdownshell/audit"
)

// TestAuditLog checks that mdsh -i's audit log gets the file's session
// starting, the run's events, the save and the session ending, as
// mdsh-gui's Events tab does.
func TestAuditLog(t *testing.T) {
	var buf bytes.Buffer
	m, file := newModel(t, twoBlocks, Options{Audit: audit.New(&buf)})
	press(m, "enter")
	pump(t, m)
	press(m, "w")
	m.Close()
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var e map[string]any
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("%v: %s", err, line)
		}
		ev := e["event"].(string)
		switch ev {
		case "session.start", "session.end":
			if e["file"] != file {
				t.Errorf("%s names %v, not %s", ev, e["file"], file)
			}
			ev += ":" + e["reason"].(string)
		case "block.start", "block.end":
			ev += ":" + e["block"].(string)
		}
		got = append(got, ev)
	}
	want := "session.start:open block.start:one env.start block.end:one write session.end:close"
	if strings.Join(got, " ") != want {
		t.Errorf("events:\n%s\nwant:\n%s\nlog:\n%s", strings.Join(got, " "), want, buf.String())
	}
}
