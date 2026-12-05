package tui

import (
	"strings"
	"testing"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/run"
)

// TestAttach asks on the help line whether an assistant may attach,
// even with --yes, and takes y and n.
func TestAttach(t *testing.T) {
	m, _ := newModel(t, twoBlocks, Options{Yes: true})
	for _, tc := range []struct {
		key  string
		want bool
	}{{"n", false}, {"y", true}} {
		got := make(chan bool, 1)
		go func() { got <- m.attach(run.Client{Name: "claude-code", PID: 9}) }()
		pump(t, m)
		if m.asking() == nil {
			t.Fatal("not asked")
		}
		if v := m.View(); !strings.Contains(v, "mdsh mcp:") || !strings.Contains(v, "claude-code (pid 9)") {
			t.Errorf("question not shown:\n%s", v)
		}
		press(m, tc.key)
		if a := <-got; a != tc.want {
			t.Errorf("%s: %v", tc.key, a)
		}
	}
}

// TestOpView reads the document and results on the model's loop.
func TestOpView(t *testing.T) {
	m, _ := newModel(t, twoBlocks, Options{})
	got := make(chan int, 1)
	go m.opView(func(d *doc.Document, results []*run.Result) { got <- len(d.Blocks) + len(results) })
	m.Update(<-m.events)
	if n := <-got; n != 4 {
		t.Errorf("blocks and results: %d", n)
	}
}
