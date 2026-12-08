package pluginabi

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRunLoop(t *testing.T) {
	in := strings.NewReader(`{"v":2,"op":"run","lang":"x","id":"a","body":"1","line":4,"out":"text","timeout":1000,"env":{"A":"b"},"vars":["n"],"settings":{"seed":7}}
{"v":2,"op":"close"}
`)
	rr := NewRunReader(in)
	req, err := rr.Next()
	if err != nil {
		t.Fatal(err)
	}
	if req.V != Version2 || req.Op != OpRun || req.Line != 4 || req.Env["A"] != "b" || req.Vars[0] != "n" || req.SettingInt("seed") != 7 || req.Timeout != 1000 {
		t.Errorf("%+v", req)
	}
	if req, err = rr.Next(); err != nil || req.Op != OpClose {
		t.Errorf("second: %+v, %v", req, err)
	}
	if _, err = rr.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("at the end: %v", err)
	}

	var out bytes.Buffer
	rw := NewRunWriter(&out)
	rw.Stdout("hi\n")
	rw.Figure(Figure{Number: 1, MIME: PNG, Data: "eA=="})
	rw.Done(RunResponse{Stdout: "hi\n", Status: 2, Vars: map[string]string{"n": "3"}})
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines: %q", lines)
	}
	l, err := ParseRunLine([]byte(lines[0]))
	if err != nil || l.Stream.Stream != StreamStdout || l.Data != "hi\n" {
		t.Errorf("stdout line: %+v, %v", l, err)
	}
	if l, err = ParseRunLine([]byte(lines[1])); err != nil || l.Stream.Stream != StreamFigure || l.Figure == nil || l.Figure.Number != 1 {
		t.Errorf("figure line: %+v, %v", l, err)
	}
	if l, err = ParseRunLine([]byte(lines[2])); err != nil || l.Stream.Stream != "" || l.Status != 2 || l.Vars["n"] != "3" || l.RunResponse.Stdout != "hi\n" {
		t.Errorf("response line: %+v, %v", l, err)
	}
}
