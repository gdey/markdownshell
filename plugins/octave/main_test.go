package main

import (
	"bytes"
	"strings"
	"testing"

	abi "github.com/gdey/markdownshell/pluginabi"
)

// The plugin's run/octave_test.go in mdsh runs every octave test
// against the built module; these check the workspace natively.

func req(id, body, out string) abi.RunRequest {
	return abi.RunRequest{V: abi.Version2, Op: abi.OpRun, Lang: "octave", ID: id, Body: body, Line: 3, Out: out, Timeout: 5000}
}

func TestWorkspace(t *testing.T) {
	var lines bytes.Buffer
	ws := &workspace{w: abi.NewRunWriter(&lines)}
	r := ws.run(req("a", "x = 2;\nprintf('hi %s\\n', getenv('WHO'));\n", abi.OutText))
	if r.Status != 0 || r.Stdout != "hi \n" {
		t.Fatalf("a: %+v", r)
	}
	rq := req("b", "y = x * 3\nplot(1:3); title('[a] b');\n", abi.OutMarkdown)
	rq.Env = map[string]string{"WHO": "j"}
	rq.Vars = []string{"y", "missing"}
	r = ws.run(rq)
	if r.Status != 0 || len(r.Figures) != 1 || r.Figures[0].MIME != "image/png" {
		t.Fatalf("b: %+v", r)
	}
	if !strings.HasSuffix(r.Stdout, "\n\n![Figure 1: (a) b](fig:1)\n") || r.Vars["y"] != "6" || r.Vars["missing"] != "" {
		t.Errorf("b: %q %v", r.Stdout, r.Vars)
	}
	if !strings.Contains(lines.String(), `{"stream":"stdout","data":"hi \n"}`) {
		t.Errorf("didn't stream: %s", lines.String())
	}
	r = ws.run(req("c", "z = 1;\nnosuch(z)\n", abi.OutText))
	if r.Status != 1 || !strings.HasPrefix(r.Stderr, "error: 'nosuch' undefined\n") || !strings.HasSuffix(r.Stderr, "    c at line 4 column 1\n") {
		t.Errorf("c: %+v", r)
	}
	r = ws.run(req("d", "while true\nend\n", abi.OutText))
	if !r.TimedOut || r.Status != 1 {
		t.Errorf("d: %+v", r)
	}
	r = ws.run(req("e", "exit(3)\n", abi.OutText))
	if r.Status != 3 {
		t.Errorf("e: %+v", r)
	}
	if got := ws.vars([]string{"x"}); got["x"] != "2" {
		t.Errorf("vars: %v", got)
	}
}

func TestSeed(t *testing.T) {
	draw := func(settings map[string]any) string {
		ws := &workspace{w: abi.NewRunWriter(&bytes.Buffer{})}
		rq := req("r", "disp(rand())\n", abi.OutText)
		rq.Settings = settings
		return ws.run(rq).Stdout
	}
	if a, b := draw(nil), draw(map[string]any{"seed": float64(42)}); a != b {
		t.Errorf("seed 42 isn't the default: %q %q", a, b)
	}
	if a, b := draw(nil), draw(map[string]any{"seed": float64(7)}); a == b {
		t.Errorf("seed 7 drew what 42 does: %q", a)
	}
}

func TestStream(t *testing.T) {
	var lines bytes.Buffer
	s := &stream{w: abi.NewRunWriter(&lines)}
	s.Write([]byte("par"))
	if lines.Len() != 0 {
		t.Fatalf("sent half a line: %s", lines.String())
	}
	s.Write([]byte("tial\nnext"))
	s.flush()
	if got := lines.String(); got != `{"stream":"stdout","data":"partial\n"}`+"\n"+`{"stream":"stdout","data":"next"}`+"\n" {
		t.Errorf("got %s", got)
	}
	// A long line goes in chunks, none splitting a character, and
	// streaming stops at streamMax.
	lines.Reset()
	s.reset()
	s.Write([]byte(strings.Repeat("é", streamMax)))
	s.flush()
	n := 0
	for l := range strings.SplitSeq(strings.TrimSpace(lines.String()), "\n") {
		if len(l) > abi.MaxStreamLine || strings.Contains(l, `�`) {
			t.Fatalf("bad line: %.80s", l)
		}
		n++
	}
	if s.sent > streamMax || n < streamMax/streamChunk {
		t.Errorf("sent %d in %d lines", s.sent, n)
	}
}
