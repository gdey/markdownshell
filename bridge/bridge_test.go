//go:build !windows

package bridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/live"
	"github.com/gdey/markdownshell/run"
)

// session starts a live session on src in dir, as mdsh FILE --mcp
// does, and runs its blocks.
func session(t *testing.T, dir, name, src string) *run.Session {
	t.Helper()
	file := filepath.Join(dir, name)
	os.WriteFile(file, []byte(src), 0o644)
	d, err := doc.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	s, err := run.NewSession(d, run.Options{File: file, Environ: []string{"PATH=" + os.Getenv("PATH")}, Operator: &run.OperatorOptions{Level: run.LevelRead, Front: live.FrontCLI}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.RunFrom(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	return s
}

// connect runs a bridge with opts on an in-memory transport and returns
// a client session on it.
func connect(t *testing.T, opts Options) *mcp.ClientSession {
	t.Helper()
	ct, st := mcp.NewInMemoryTransports()
	b := New(opts)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go b.Run(ctx, st)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, v any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if v != nil && !res.IsError {
		data, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(data, v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return res
}

func errText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestBridge(t *testing.T) {
	t.Setenv(live.DirVar, t.TempDir())
	dir := t.TempDir()
	cs := connect(t, Options{Cwd: dir})
	if res := call(t, cs, "mdsh_status", nil, nil); !res.IsError || !strings.Contains(errText(res), "no live mdsh session") {
		t.Errorf("no session: %+v", res)
	}

	session(t, dir, "a.md", "```sh {#hi}\necho hi\n```\n\n```sh {#pw secret}\necho hunter2\n```\n")
	var doc run.DocumentInfo
	if res := call(t, cs, "mdsh_document", nil, &doc); res.IsError || len(doc.Blocks) != 2 || doc.Blocks[0].Head != "hi\n" {
		t.Fatalf("document: %s %+v", errText(res), doc)
	}
	if res := call(t, cs, "mdsh_output", map[string]any{"block": "pw"}, nil); !res.IsError || !strings.Contains(errText(res), "secret") {
		t.Errorf("secret output: %+v", res)
	}
	if strings.Contains(doc.Text, "hunter2") {
		t.Error("the document's text shows the secret block")
	}

	// A second session, outside the working directory: with two live,
	// the one under it is picked, and session picks the other.
	other := t.TempDir()
	s2 := session(t, other, "b.md", "```sh {#b}\necho bee\n```\n")
	var out run.OutputInfo
	if res := call(t, cs, "mdsh_output", map[string]any{"block": "hi"}, &out); res.IsError || out.Stdout != "hi\n" {
		t.Errorf("picked by cwd: %s %+v", errText(res), out)
	}
	var list SessionsOut
	call(t, cs, "mdsh_sessions", nil, &list)
	if len(list.Sessions) != 2 || !list.Sessions[0].Attached || list.Sessions[1].Attached {
		t.Errorf("sessions: %+v", list)
	}
	if res := call(t, cs, "mdsh_output", map[string]any{"block": "b", "session": s2.LiveID()}, &out); res.IsError || out.Stdout != "bee\n" {
		t.Errorf("by session: %s %+v", errText(res), out)
	}
	// Pinned to a file, the bridge sees only its session.
	pinned := connect(t, Options{File: filepath.Join(other, "b.md")})
	call(t, pinned, "mdsh_sessions", nil, &list)
	if len(list.Sessions) != 1 || list.Sessions[0].ID != s2.LiveID() {
		t.Errorf("pinned: %+v", list)
	}
	// With neither under the working directory, it asks which.
	lost := connect(t, Options{Cwd: t.TempDir()})
	if res := call(t, lost, "mdsh_vars", nil, nil); !res.IsError || !strings.Contains(errText(res), "2 sessions are live") {
		t.Errorf("ambiguous: %+v", res)
	}
}
