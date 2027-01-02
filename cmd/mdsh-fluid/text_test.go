package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gdey/markdownshell/library"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/syntax"
)

func TestOutputText(t *testing.T) {
	for _, tt := range []struct{ html, want string }{
		{"", ""},
		{"<pre><code>hello, world\n</code></pre>\n", "hello, world"},
		{"<pre><code>a &lt; b &amp;&amp; c\nnext\n</code></pre>", "a < b && c\nnext"},
		{`<pre><code><span class="ansi-red">red</span> plain</code></pre>`, "red plain"},
		{"<p>one<br>two</p>", "one\ntwo"},
	} {
		if got := outputText(tt.html); got != tt.want {
			t.Errorf("outputText(%q) = %q, want %q", tt.html, got, tt.want)
		}
	}
}

func TestCleanTerminal(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"plain\n", "plain"},
		{"\x1b[31mred\x1b[0m text", "red text"},
		{"\x1b]0;title\x07after", "after"},
		{"10%\r50%\r100%\ndone\r\n", "100%\ndone"},
		{"abc\b\bX", "aX"},
		{"\b\bok", "ok"},
	} {
		if got := cleanTerminal([]byte(tt.in)); got != tt.want {
			t.Errorf("cleanTerminal(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestLanguageOf(t *testing.T) {
	for lang, want := range map[string]syntax.Language{
		"sh": syntax.Shell, "zsh": syntax.Shell, "python": syntax.Python,
		"json": syntax.JSON, "http": syntax.Plain, "": syntax.Plain,
	} {
		if got := languageOf(lang); got != want {
			t.Errorf("languageOf(%q) = %v, want %v", lang, got, want)
		}
	}
}

func TestStartArgs(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.md")
	if err := os.WriteFile(file, []byte("# a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, files, err := startArgs([]string{file})
	if err != nil || root != dir || len(files) != 1 || files[0] != file {
		t.Errorf("startArgs(file) = %q, %q, %v; want %q, [%q]", root, files, err, dir, file)
	}
	root, files, err = startArgs([]string{dir})
	if err != nil || root != dir || len(files) != 0 {
		t.Errorf("startArgs(dir) = %q, %q, %v; want %q, []", root, files, err, dir)
	}
	if _, _, err := startArgs([]string{filepath.Join(dir, "missing.md")}); err == nil {
		t.Error("startArgs(missing) didn't fail")
	}
}

func TestStartNodes(t *testing.T) {
	l := library.Listing{Files: []library.File{
		{Path: "/r/a.md", Rel: "a.md", Blocks: 2, Description: "First\n  file"},
		{Path: "/r/x/y/b.md", Rel: "x/y/b.md", Blocks: -1},
	}}
	nodes, expanded, files := startNodes(l)
	type row struct{ id, parent, text, detail string }
	var got []row
	for _, n := range nodes {
		got = append(got, row{n.ID, n.Parent, n.Text, n.Detail})
	}
	want := []row{
		{"f:a.md", "", "a.md", "2 blocks · First file"},
		{"d:x", "", "x/", ""},
		{"d:x/y", "d:x", "y/", ""},
		{"f:x/y/b.md", "d:x/y", "b.md", "doesn't parse"},
	}
	if len(got) != len(want) {
		t.Fatalf("startNodes = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("node %d = %v, want %v", i, got[i], want[i])
		}
	}
	if len(expanded) != 2 || files["f:x/y/b.md"] != "/r/x/y/b.md" {
		t.Errorf("expanded = %v, files = %v", expanded, files)
	}
}

func TestDoubleClick(t *testing.T) {
	var c doubleClick
	t0 := time.Unix(1000, 0)
	steps := []struct {
		node string
		at   time.Duration
		want bool
	}{
		{"a", 0, false},
		{"a", 200 * time.Millisecond, true},  // second press opens
		{"a", 300 * time.Millisecond, false}, // a third starts again
		{"b", 400 * time.Millisecond, false}, // another row
		{"a", 500 * time.Millisecond, false},
		{"a", 1100 * time.Millisecond, false}, // too slow
		{"a", 1400 * time.Millisecond, true},
	}
	for i, s := range steps {
		if got := c.press(s.node, t0.Add(s.at)); got != s.want {
			t.Errorf("step %d: press(%s, +%v) = %v, want %v", i, s.node, s.at, got, s.want)
		}
	}
}

// TestStartDoubleClickOpens clicks the start screen's file list in a UI
// with no window: one click picks a file, a second opens it.
func TestStartDoubleClickOpens(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.md", "b.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := newApp(dir)
	s := a.newStartTab()
	var opened []string
	s.openFile = func(file string) { opened = append(opened, filepath.Base(file)) }
	ui := fluidui.NewUI()
	a.ui = ui
	if err := ui.AddTree(fluidui.FlexColumn(s.page()).ID("root").Size(800, 600)); err != nil {
		t.Fatal(err)
	}
	if err := ui.Layout(fluidui.Rect{W: 800, H: 600}); err != nil {
		t.Fatal(err)
	}
	b, ok := s.tree.RowBounds("f:b.md")
	if !ok {
		t.Fatal("no row for b.md")
	}
	click := func() {
		ui.PointerDown(b.X+40, b.Y+b.H/2)
		ui.PointerUp(b.X+40, b.Y+b.H/2)
	}
	click()
	if got := s.tree.State().Selected; got != "f:b.md" || len(opened) != 0 {
		t.Fatalf("after one click: selected %q, opened %v", got, opened)
	}
	click()
	if len(opened) != 1 || opened[0] != "b.md" {
		t.Fatalf("after a double click: opened %v, want [b.md]", opened)
	}
}
