package notebook

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTerminal(t *testing.T) {
	file := write(t, "```sh {#ask tty}\necho name?\nread -r name\necho \"hi $name\"\n```\n")
	var (
		mu    sync.Mutex
		kinds []string
		shown strings.Builder
		n     *Notebook
	)
	n, err := Open(file, Options{OnEvent: func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		if e.Kind != "tty" {
			kinds = append(kinds, e.Kind)
		}
		shown.Write(e.Bytes)
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	n.SetTerminalSize(100, 20)
	go func() {
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			mu.Lock()
			asked := strings.Contains(shown.String(), "name?")
			mu.Unlock()
			if asked {
				n.Type("bob\r")
				return
			}
		}
	}()
	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(shown.String(), "hi bob") {
		t.Errorf("terminal showed %q", shown.String())
	}
	if got := strings.Join(kinds, " "); got != "started terminal terminal-end done" {
		t.Errorf("events = %s", got)
	}
	c := n.Cells()
	var img string
	for _, cell := range c {
		if cell.Block == 0 {
			img = cell.HTML + cell.Output
		}
	}
	if !strings.Contains(img, ".cast") {
		t.Errorf("no recording in the cell: %q", img)
	}
	// Keys with no tty block running go nowhere.
	n.Type("x")
	if len(n.term.keys) != 0 {
		t.Error("keys kept with nothing running")
	}
}

// A background tty block runs on a terminal of its own, in its card,
// while another block runs; keys typed in its card reach it, and its
// events say they are the background terminal's.
func TestBackgroundTerminal(t *testing.T) {
	file := write(t, "```sh {#edit background tty}\necho name?\nread -r name\necho \"hi $name\"\n```\n\n```sh {#b}\necho b\n```\n")
	var (
		mu    sync.Mutex
		kinds []string
		shown strings.Builder
	)
	n, err := Open(file, Options{OnEvent: func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		if e.Kind == "tty" && e.Block == 0 && e.Data == "background" {
			shown.Write(e.Bytes)
			return
		}
		if e.Kind != "stdout" {
			kinds = append(kinds, e.Kind+":"+e.Data)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	n.SetBackgroundTerminalSize(90, 12)
	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	if err := n.RunBlock(1); err != nil {
		t.Fatal(err)
	}
	waitShown := func(want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			mu.Lock()
			ok := strings.Contains(shown.String(), want)
			mu.Unlock()
			if ok {
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("terminal showed %q, want %q", shown.String(), want)
	}
	waitShown("name?")
	var running bool
	for _, c := range n.Cells() {
		if c.Block == 0 {
			running = c.Running && c.Terminal
		}
	}
	if !running {
		t.Error("edit's cell doesn't say it runs on a terminal")
	}
	n.TypeBackground(0, "bob\r")
	waitShown("hi bob")
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		n.reap()
		if c := n.Cells(); !c[cellOf(c, 0)].Running {
			break
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(kinds, " "); got != "background: terminal:background started: done: terminal-end:background done:" {
		t.Errorf("events = %s", got)
	}
}

func cellOf(cells []Cell, block int) int {
	for i, c := range cells {
		if c.Block == block {
			return i
		}
	}
	return -1
}

// A program on a background tty block's terminal reports what it is
// doing (OSC 7501): the block's events and cell carry the status, the
// Processes list names it, Waiting says a block needs someone, and it
// goes once the block ends.
func TestBackgroundTerminalStatus(t *testing.T) {
	file := write(t, "```sh {#deploy background tty}\nprintf '\\033]7501;state=blocked:kind=permission:app=terraform:msg=QXBwbHk/\\033\\\\'\nread -r n\n```\n")
	var (
		mu     sync.Mutex
		status []string
		shown  strings.Builder
	)
	n, err := Open(file, Options{OnEvent: func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case e.Kind == "tty" && e.Block == 0:
			shown.Write(e.Bytes)
		case e.Kind == "status":
			status = append(status, e.Data)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			mu.Lock()
			done := ok()
			mu.Unlock()
			if done {
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("no %s: shown %q, status %q", what, shown.String(), status)
	}
	wait("status event", func() bool { return len(status) > 0 })
	mu.Lock()
	first := status[0]
	mu.Unlock()
	want := `{"state":"blocked","kind":"permission","progress":-1,"text":"terraform waiting: permission Apply?"}`
	if first != want {
		t.Errorf("status event %s, want %s", first, want)
	}
	c := n.Cells()
	if p := c[cellOf(c, 0)].Program; p == nil || p.Text != "terraform waiting: permission Apply?" || p.State != "blocked" {
		t.Errorf("cell's program status %+v", p)
	}
	if !n.Waiting() {
		t.Error("Waiting is false with a blocked program")
	}
	var named string
	for _, sh := range n.Processes() {
		for _, p := range sh.Children {
			if p.Block == "deploy" {
				named = p.Status
			}
		}
	}
	if named != "terraform waiting: permission Apply?" {
		t.Errorf("process status %q", named)
	}
	n.TypeBackground(0, "\r")
	wait("end", func() bool {
		return len(status) == 2 && status[1] == ""
	})
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		n.reap()
		if c := n.Cells(); !c[cellOf(c, 0)].Running {
			break
		}
	}
	if n.Waiting() {
		t.Error("Waiting is true after the block ended")
	}
	if c := n.Cells(); c[cellOf(c, 0)].Program != nil {
		t.Error("the cell keeps the program status after the block ended")
	}
}
