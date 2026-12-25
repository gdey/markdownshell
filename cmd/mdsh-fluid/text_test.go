package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gdey/markdownshell/library"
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
