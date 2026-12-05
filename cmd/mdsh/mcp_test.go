//go:build !windows

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/hinshun/vt10x"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/gdey/markdownshell/live"
)

// TestMCPEndToEnd starts mdsh -i --mcp on a terminal, runs a block
// there, then has an MCP client start mdsh mcp and read the block's
// output: the TUI asks before the bridge attaches, and y lets it.
func TestMCPEndToEnd(t *testing.T) {
	mdshOnPath(t)
	dir := t.TempDir()
	t.Setenv(live.DirVar, filepath.Join(dir, "live"))
	file := filepath.Join(dir, "deploy.md")
	os.WriteFile(file, []byte("# Deploy\n\n```sh {#token}\nexport API_TOKEN=' abc123'\necho \"token set\"\n```\n"), 0o644)

	cmd := exec.Command("mdsh", "-i", "--mcp", file)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
		tty.Close()
	}()
	term := vt10x.New(vt10x.WithWriter(tty), vt10x.WithSize(100, 30))
	go func() {
		r := bufio.NewReader(tty)
		for term.Parse(r) == nil {
		}
	}()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s; the screen:\n%s", what, term.String())
			}
		}
	}
	screen := func(s string) func() bool { return func() bool { return strings.Contains(term.String(), s) } }
	waitFor("the live record", func() bool { recs, _ := live.List(); return len(recs) == 1 })
	waitFor("the document", screen("#token"))
	tty.Write([]byte("\r"))
	waitFor("the block to run", screen("token set"))

	client := mcp.NewClient(&mcp.Implementation{Name: "e2e-client", Version: "1"}, nil)
	exe, _ := exec.LookPath("mdsh")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: exec.Command(exe, "mcp")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s isn't marked read-only", tool.Name)
		}
	}
	if got := strings.Join(names, " "); got != "mdsh_document mdsh_env mdsh_output mdsh_sessions mdsh_status mdsh_vars" {
		t.Errorf("tools: %s", got)
	}

	type answer struct {
		res *mcp.CallToolResult
		err error
	}
	got := make(chan answer, 1)
	go func() {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "mdsh_output", Arguments: map[string]any{"block": "token"}})
		got <- answer{res, err}
	}()
	waitFor("the attach question", screen("e2e-client"))
	tty.Write([]byte("y"))
	a := <-got
	if a.err != nil || a.res.IsError {
		t.Fatalf("mdsh_output: %v %+v", a.err, a.res)
	}
	var out struct {
		Stdout string `json:"stdout"`
		Block  string `json:"block"`
	}
	data, _ := json.Marshal(a.res.StructuredContent)
	if json.Unmarshal(data, &out); out.Stdout != "token set\n" || out.Block != "token" {
		t.Errorf("output: %s", data)
	}

	// Attached once: env needs no second question, and shows the
	// value exactly.
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "mdsh_env", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("mdsh_env: %v %+v", err, res)
	}
	data, _ = json.Marshal(res.StructuredContent)
	if !strings.Contains(string(data), `{"name":"API_TOKEN","value":" abc123","why":"set"}`) {
		t.Errorf("env: %s", data)
	}

	// The document resource.
	recs, _ := live.List()
	rr, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "mdsh://" + recs[0].ID + "/document"})
	if err != nil || len(rr.Contents) != 1 || !strings.Contains(rr.Contents[0].Text, "export API_TOKEN") {
		t.Errorf("document resource: %+v, %v", rr, err)
	}
}
