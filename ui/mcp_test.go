//go:build !windows

package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gdey/markdownshell/ctl"
	"github.com/gdey/markdownshell/live"
	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/settings"
)

// pressHost answers every question by pressing the button labeled
// press, and keeps the questions.
type pressHost struct {
	quietHost
	mu    sync.Mutex
	press string
	asked []Question
}

func (h *pressHost) Ask(_ Window, q Question) {
	h.mu.Lock()
	h.asked = append(h.asked, q)
	press := h.press
	h.mu.Unlock()
	for _, b := range q.Buttons {
		if b.Label == press && b.Do != nil {
			go b.Do()
		}
	}
}

// stillWindow is a Window that draws nothing.
type stillWindow struct{ Window }

func (stillWindow) Emit(string, any) {}
func (stillWindow) SetTitle(string)  {}

// A file opened with SetMCP is live while it is open, asks in its
// window before an assistant attaches, and is read through the
// notebook.
func TestTabMCP(t *testing.T) {
	t.Setenv(live.DirVar, t.TempDir())
	dir := t.TempDir()
	st, err := settings.Open(filepath.Join(dir, "gui.json"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "deploy.md")
	os.WriteFile(file, []byte("```sh {#a}\necho hi\n```\n"), 0o644)
	host := &pressHost{press: "Don't Allow"}
	a := &App{host: host, settings: st, tabs: map[int]*docTab{}, tabWindow: map[*docTab]*docWindow{}}
	ControlOf(a).SetMCP(&run.OperatorOptions{Level: run.LevelRead, Front: live.FrontServe})
	tab := &docTab{app: a, id: 1, answers: make(chan run.Answer), done: make(chan struct{})}
	a.tabs[1] = tab
	a.tabWindow[tab] = &docWindow{app: a, win: stillWindow{}, tabs: []*docTab{tab}, active: tab}
	if err := tab.open(file, notebook.RunOptions{}); err != nil {
		t.Fatal(err)
	}
	recs, err := live.List()
	if err != nil || len(recs) != 1 || recs[0].File != file || recs[0].Front != live.FrontServe {
		t.Fatalf("records: %+v, %v", recs, err)
	}
	n, _ := tab.notebook()
	if n.LiveID() != recs[0].ID {
		t.Errorf("LiveID %q, record %q", n.LiveID(), recs[0].ID)
	}
	if _, resp, err := ctl.Hello(recs[0].Socket, "claude-code", 7); err != nil || resp.OK {
		t.Errorf("hello answered Don't Allow: %+v, %v", resp, err)
	}
	host.mu.Lock()
	host.press = "Allow"
	host.mu.Unlock()
	r, resp, err := ctl.Hello(recs[0].Socket, "claude-code", 7)
	if err != nil || !resp.OK {
		t.Fatalf("hello answered Allow: %+v, %v", resp, err)
	}
	host.mu.Lock()
	if len(host.asked) != 2 || !strings.Contains(host.asked[0].Message, "claude-code (pid 7)") || !strings.Contains(host.asked[0].Message, "deploy.md") {
		t.Errorf("asked %+v", host.asked)
	}
	host.mu.Unlock()

	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	resp, err = ctl.Call(recs[0].Socket, r.Token, ctl.CmdDocument, nil)
	var d run.DocumentInfo
	if err != nil || !resp.OK || json.Unmarshal([]byte(resp.Value), &d) != nil || len(d.Blocks) != 1 || d.Blocks[0].Head != "hi\n" {
		t.Errorf("document: %+v, %v, %+v", resp, err, d)
	}

	tab.shutdown()
	if recs, _ := live.List(); len(recs) != 0 {
		t.Errorf("records after the tab closed: %+v", recs)
	}
}
