package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// startRun sends method without waiting for its answer, for a run that
// waits on a question, and returns its id.
func (c *client) startRun(method string, params any) int64 {
	c.nextID++
	raw, _ := json.Marshal(map[string]any{"id": c.nextID, "method": method, "params": params})
	if _, err := c.in.Write(append(raw, '\n')); err != nil {
		c.t.Fatal(err)
	}
	return c.nextID
}

// until reads lines until the event name or the answer to id, whichever
// comes first, and says which it was.
func (c *client) until(name string, id int64) (event map[string]json.RawMessage, answered bool) {
	c.t.Helper()
	for m := range c.lines {
		if e, ok := m["event"]; ok {
			var got string
			json.Unmarshal(e, &got)
			if got == name {
				return m, false
			}
			continue
		}
		var got int64
		json.Unmarshal(m["id"], &got)
		if got == id {
			if e, ok := m["error"]; ok {
				c.t.Logf("call %d: %s", id, e)
			}
			return m, true
		}
	}
	c.t.Fatal("bridge closed")
	return nil, false
}

// The env.source files are asked about before the first shell starts,
// with a "sources" event the app answers like a confirm; the answer is
// remembered for the file, so opening it again doesn't ask.
func TestSourcesAsked(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.md")
	os.WriteFile(filepath.Join(dir, "setup.sh"), []byte("export FROM_SETUP=yes\n"), 0o644)
	os.WriteFile(file, []byte("---\nmdsh:\n  env:\n    source: [./setup.sh]\n---\n```sh {#a}\necho \"setup=$FROM_SETUP\"\n```\n"), 0o644)
	c := newClient(t)
	var info docInfo
	c.mustCall("open", map[string]any{"file": file}, &info)

	id := c.startRun("runAll", map[string]any{"doc": info.ID})
	ev, answered := c.until("sources", id)
	if answered {
		t.Fatal("runAll ended without asking about env.source")
	}
	var q struct {
		Data struct{ Files []string }
	}
	raw, _ := json.Marshal(ev)
	json.Unmarshal(raw, &q)
	if len(q.Data.Files) != 1 || !strings.HasSuffix(q.Data.Files[0], "setup.sh") {
		t.Errorf("sources asked about %q", q.Data.Files)
	}
	c.mustCall("answer", map[string]any{"doc": info.ID, "reply": "run"}, nil)
	if _, answered := c.until("", id); !answered {
		t.Fatal("no answer to runAll")
	}
	var cells []struct {
		ID     string `json:"id"`
		Output string `json:"output"`
	}
	c.mustCall("cells", map[string]any{"doc": info.ID}, &cells)
	found := false
	for _, cl := range cells {
		if cl.ID == "a" {
			found = true
			if !strings.Contains(cl.Output, "setup=yes") {
				t.Errorf("output with setup.sh allowed = %q", cl.Output)
			}
		}
	}
	if !found {
		t.Error("no block a")
	}

	// Remembered: a restart and another run don't ask again.
	c.mustCall("restart", map[string]any{"doc": info.ID}, nil)
	id = c.startRun("runAll", map[string]any{"doc": info.ID})
	if _, answered := c.until("sources", id); !answered {
		t.Error("asked again after Allow was remembered")
	}
}

// A document's includes outside its folder stay out until answerOutside
// allows them, and the answer is remembered and shown on the start
// screen.
func TestOutsideAnswer(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "doc")
	os.Mkdir(dir, 0o755)
	os.WriteFile(filepath.Join(top, "shared.txt"), []byte("shared text\n"), 0o644)
	file := filepath.Join(dir, "doc.md")
	os.WriteFile(file, []byte("```text {<include file=../shared.txt}\n```\n"), 0o644)
	c := newClient(t)
	var info docInfo
	c.mustCall("open", map[string]any{"file": file}, &info)

	var o outsideFiles
	c.mustCall("outside", map[string]any{"doc": info.ID}, &o)
	if len(o.Paths) != 1 || o.Paths[0] != "../shared.txt" || o.Answer != "" {
		t.Fatalf("outside before answering = %+v", o)
	}
	var text string
	c.mustCall("text", map[string]any{"doc": info.ID}, &text)
	if strings.Contains(text, "shared text") {
		t.Fatalf("read before it was allowed:\n%s", text)
	}
	if err := c.call("answerOutside", map[string]any{"doc": info.ID, "answer": "maybe"}, nil); err == "" {
		t.Error("answerOutside took an unknown answer")
	}
	c.mustCall("answerOutside", map[string]any{"doc": info.ID, "answer": "allow"}, nil)
	c.mustCall("outside", map[string]any{"doc": info.ID}, &o)
	if o.Answer != "allow" {
		t.Errorf("answer after allowing = %q", o.Answer)
	}
	c.mustCall("text", map[string]any{"doc": info.ID}, &text)
	if !strings.Contains(text, "shared text") {
		t.Errorf("not read once allowed:\n%s", text)
	}
	var st start
	c.mustCall("startScreen", map[string]any{"dir": dir}, &st)
	if len(st.Outside) != 1 || st.Outside[0] != file {
		t.Errorf("start screen's outside = %q, want [%s]", st.Outside, file)
	}

	c.mustCall("answerOutside", map[string]any{"doc": info.ID, "answer": "deny"}, nil)
	c.mustCall("text", map[string]any{"doc": info.ID}, &text)
	// What was read stays in the block, as in mdsh-gui, but the
	// include isn't read again.
	if !strings.Contains(text, "outside the document's folder") {
		t.Errorf("include read again after Keep it inside:\n%s", text)
	}
}
