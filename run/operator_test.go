//go:build !windows

package run_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/ctl"
	"github.com/gdey/markdownshell/live"
	"github.com/gdey/markdownshell/run"
)

// liveSession starts a session that lets operators attach, with its
// live record in a temp dir, and returns it with its record.
func liveSession(t *testing.T, src string, opts run.Options) (*run.Session, live.Record) {
	t.Helper()
	t.Setenv(live.DirVar, t.TempDir())
	if opts.Dir == "" {
		opts.Dir = t.TempDir()
	}
	if opts.File == "" {
		opts.File = filepath.Join(opts.Dir, "doc.md")
		os.WriteFile(opts.File, []byte(src), 0o644)
	}
	if opts.Environ == nil {
		opts.Environ = []string{"PATH=" + os.Getenv("PATH")}
	}
	if opts.Operator == nil {
		opts.Operator = &run.OperatorOptions{Level: run.LevelRead, Front: live.FrontCLI}
	}
	s, err := run.NewSession(parse(t, src), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	recs, err := live.List()
	if err != nil || len(recs) != 1 {
		t.Fatalf("live records: %+v, %v", recs, err)
	}
	return s, recs[0]
}

// attach says hello as an assistant and returns the operator's token.
func attach(t *testing.T, rec live.Record) string {
	t.Helper()
	r, resp, err := ctl.Hello(rec.Socket, "test-client", os.Getpid())
	if err != nil || !resp.OK || r.Token == "" {
		t.Fatalf("hello: %+v, %+v, %v", r, resp, err)
	}
	return r.Token
}

func call(t *testing.T, rec live.Record, token, cmd string, args, v any) ctl.Response {
	t.Helper()
	resp, err := ctl.Call(rec.Socket, token, cmd, args)
	if err != nil {
		t.Fatalf("%s: %v", cmd, err)
	}
	if resp.OK && v != nil {
		if err := json.Unmarshal([]byte(resp.Value), v); err != nil {
			t.Fatalf("%s: %v in %q", cmd, err, resp.Value)
		}
	}
	return resp
}

func TestOperatorRecord(t *testing.T) {
	s, rec := liveSession(t, "```sh {#a}\necho hi\n```\n", run.Options{})
	if rec.Front != live.FrontCLI || rec.Level != "read" || rec.PID != os.Getpid() || !strings.HasSuffix(rec.File, "doc.md") || rec.ID != s.LiveID() {
		t.Errorf("record: %+v", rec)
	}
	dir := os.Getenv(live.DirVar)
	info, err := os.Stat(filepath.Join(dir, rec.ID+".json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("record file: %v, %v", info, err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, rec.ID+".json"))
	for _, no := range []string{"token", "echo hi"} {
		if strings.Contains(string(data), no) {
			t.Errorf("record holds %q: %s", no, data)
		}
	}
	s.Close()
	if recs, _ := live.List(); len(recs) != 0 {
		t.Errorf("records after Close: %+v", recs)
	}

	// A session without Operator doesn't register and refuses hello.
	plain, err := run.NewSession(parse(t, "```sh\necho hi\n```\n"), run.Options{Dir: t.TempDir(), Environ: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	if recs, _ := live.List(); len(recs) != 0 {
		t.Errorf("records for a session without Operator: %+v", recs)
	}
}

// TestOperatorAttach checks that hello asks, that a no refuses, and
// that the two kinds of token never cross: a block's is refused on
// every operator command, and an operator's on every block command.
func TestOperatorAttach(t *testing.T) {
	var asked []run.Client
	allow := false
	var logBuf syncBuffer
	l := audit.New(&logBuf)
	dir := t.TempDir()
	src := "```sh {#tok}\nprintf '%s' \"$MDSH_TOKEN\" > " + filepath.Join(dir, "token") + "\n```\n"
	s, rec := liveSession(t, src, run.Options{Audit: l, Operator: &run.OperatorOptions{Level: run.LevelRead, Front: live.FrontTUI, Attach: func(c run.Client) bool {
		asked = append(asked, c)
		return allow
	}}})
	if _, resp, err := ctl.Hello(rec.Socket, "nope", 42); err != nil || resp.OK || resp.Code != ctl.Refused {
		t.Errorf("hello answered no: %+v, %v", resp, err)
	}
	allow = true
	op := attach(t, rec)
	if len(asked) != 2 || asked[0] != (run.Client{Name: "nope", PID: 42}) || asked[1].Name != "test-client" {
		t.Errorf("asked %+v", asked)
	}

	// A block's token, kept past its run by a block that copies it.
	// TestOperatorBlockToken tries one while its block runs.
	ctx := context.Background()
	if _, err := s.RunBlock(ctx, 0); err != nil {
		t.Fatal(err)
	}
	blockToken, _ := os.ReadFile(filepath.Join(dir, "token"))
	if len(blockToken) == 0 {
		t.Fatal("the block wrote no token")
	}
	// Its run has ended, so its token is gone: every call is refused.
	for _, cmd := range []string{ctl.CmdDocument, ctl.CmdOutput, ctl.CmdEnv, ctl.CmdVars, ctl.CmdEvents} {
		if resp := call(t, rec, string(blockToken), cmd, nil, nil); resp.OK {
			t.Errorf("ended block's token on %s: %+v", cmd, resp)
		}
	}
	// The operator's token works on its commands and none of a block's.
	for _, cmd := range []string{ctl.CmdDocument, ctl.CmdVars, ctl.CmdStatus, ctl.CmdEnv} {
		if resp := call(t, rec, op, cmd, nil, nil); !resp.OK {
			t.Errorf("operator %s: %+v", cmd, resp)
		}
	}
	for cmd, args := range map[string]any{
		"set":     ctl.SetArgs{Name: "x", Value: "1"},
		"unset":   ctl.NameArgs{Name: "x"},
		"get":     ctl.NameArgs{Name: "x"},
		"ask":     ctl.AskArgs{Question: "?"},
		"confirm": ctl.AskArgs{Question: "?"},
		"check":   nil,
	} {
		if resp := call(t, rec, op, cmd, args, nil); resp.OK || resp.Code != ctl.Refused {
			t.Errorf("operator token on %s: %+v", cmd, resp)
		}
	}
	if vars := s.VarsNow(); len(vars) != 0 {
		t.Errorf("an operator's set reached the session: %+v", vars)
	}

	data := logBuf.Bytes()
	if !strings.Contains(string(data), `"actor":"operator"`) || !strings.Contains(string(data), `"client":"test-client"`) {
		t.Errorf("audit log has no operator calls:\n%s", data)
	}
	if strings.Contains(string(data), op) {
		t.Errorf("audit log holds the operator's token:\n%s", data)
	}
}

// TestOperatorBlockToken checks a running block's token against every
// operator command.
func TestOperatorBlockToken(t *testing.T) {
	dir := t.TempDir()
	src := "```sh {#probe}\nfor c in document output env vars events hello; do\n  mdsh_call=$(printf '{\"v\":1,\"token\":\"%s\",\"cmd\":\"%s\"}' \"$MDSH_TOKEN\" \"$c\")\n  echo \"$c $mdsh_call\"\ndone > " + filepath.Join(dir, "reqs") + "\nwhile [ ! -e " + filepath.Join(dir, "go") + " ]; do sleep 0.02; done\n```\n"
	s, rec := liveSession(t, src, run.Options{})
	done := make(chan error, 1)
	go func() {
		_, err := s.RunBlock(context.Background(), 0)
		done <- err
	}()
	var data []byte
	for deadline := time.Now().Add(5 * time.Second); len(data) == 0; {
		data, _ = os.ReadFile(filepath.Join(dir, "reqs"))
		if time.Now().After(deadline) {
			t.Fatal("the block never wrote its requests")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	data, _ = os.ReadFile(filepath.Join(dir, "reqs"))
	var token string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		_, req, _ := strings.Cut(line, " ")
		var r ctl.Request
		json.Unmarshal([]byte(req), &r)
		token = r.Token
	}
	if token == "" {
		t.Fatalf("no token in %q", data)
	}
	for _, cmd := range []string{ctl.CmdDocument, ctl.CmdOutput, ctl.CmdEnv, ctl.CmdVars, ctl.CmdEvents, ctl.CmdHello} {
		if resp := call(t, rec, token, cmd, nil, nil); resp.OK || resp.Code != ctl.Refused {
			t.Errorf("block token on %s: %+v", cmd, resp)
		}
	}
	// The token still works for what a block may do.
	if resp := call(t, rec, token, "get", ctl.NameArgs{Name: "x"}, nil); !resp.OK {
		t.Errorf("block get: %+v", resp)
	}
	os.WriteFile(filepath.Join(dir, "go"), nil, 0o644)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// TestOperatorEnv checks that env reads a value a block set exactly,
// leading space and all, and names an inherited variable the file
// didn't ask for without its value.
func TestOperatorEnv(t *testing.T) {
	src := "```sh {#set}\nexport GREETING=' hello'\nexport GITHUB_TOKEN=ghp_caller\nexport NL='a\nb'\n```\n\n```sh {#sub env=build}\nexport INSUB=1\n```\n"
	s, rec := liveSession(t, src, run.Options{Environ: []string{"PATH=" + os.Getenv("PATH"), "GITHUB_TOKEN=ghp_caller", "SHOWN=yes", run.ExposeVar + "=SHOWN"}})
	op := attach(t, rec)
	var info run.EnvInfo
	if resp := call(t, rec, op, ctl.CmdEnv, run.EnvArgs{}, &info); !resp.OK || info.Started {
		t.Errorf("env before any block ran: %+v, %+v", resp, info)
	}
	ctx := context.Background()
	if err := s.RunFrom(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if resp := call(t, rec, op, ctl.CmdEnv, run.EnvArgs{}, &info); !resp.OK || !info.Started {
		t.Fatalf("env: %+v, %+v", resp, info)
	}
	vars := map[string]run.EnvVar{}
	for _, v := range info.Vars {
		vars[v.Name] = v
	}
	if v := vars["GREETING"]; v.Value != " hello" || v.Why != "set" {
		t.Errorf("GREETING: %+v", v)
	}
	if v := vars["NL"]; v.Value != "a\nb" {
		t.Errorf("NL: %+v", v)
	}
	if v := vars["GITHUB_TOKEN"]; !v.Withheld || v.Value != "" || v.Why != "inherited" {
		t.Errorf("GITHUB_TOKEN: %+v", v)
	}
	if v := vars["PATH"]; v.Why != "base" || v.Value == "" {
		t.Errorf("PATH: %+v", v)
	}
	if _, ok := vars["INSUB"]; ok {
		t.Error("the top level shows a sub-env's variable")
	}
	if info.Dir == "" || len(info.Envs) != 2 {
		t.Errorf("dir %q, envs %q", info.Dir, info.Envs)
	}
	if resp := call(t, rec, op, ctl.CmdEnv, run.EnvArgs{Env: "build"}, &info); !resp.OK {
		t.Fatal(resp)
	}
	found := false
	for _, v := range info.Vars {
		if v.Name == "INSUB" && v.Value == "1" && v.Why == "set" {
			found = true
		}
		if v.Name == "GREETING" && v.Why != "shared" {
			t.Errorf("GREETING in build, which it started with: %+v", v)
		}
	}
	if !found {
		t.Errorf("build: %+v", info.Vars)
	}
}

// TestOperatorRead checks document, output, vars, status and events,
// and that a secret block's code and output never leave the session.
func TestOperatorRead(t *testing.T) {
	dir := t.TempDir()
	src := "# Doc\n\n```sh {#a}\necho one; echo two >&2\n```\n\n```sh {#pw secret}\necho hunter2\n```\n\n```sh {#slow}\necho started; while [ ! -e " + filepath.Join(dir, "go") + " ]; do sleep 0.02; done; echo finished\n```\n\n```sh {#b depends=a}\necho b\n```\n"
	s, rec := liveSession(t, src, run.Options{})
	op := attach(t, rec)
	st, err := ctl.Events(rec.Socket, op)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, i := range []int{0, 1, 3} {
		if _, err := s.RunBlock(ctx, i); err != nil {
			t.Fatal(err)
		}
	}
	var kinds []string
	for len(kinds) < 6 {
		var ev run.OpEvent
		if err := st.Next(&ev); err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, ev.Kind+":"+ev.Block)
	}
	if got := strings.Join(kinds, " "); got != "started:a done:a started:pw done:pw started:b done:b" {
		t.Errorf("events: %s", got)
	}

	var d run.DocumentInfo
	if resp := call(t, rec, op, ctl.CmdDocument, nil, &d); !resp.OK {
		t.Fatal(resp)
	}
	if len(d.Blocks) != 4 || d.Differs || d.SHA256 == "" {
		t.Fatalf("document: %+v", d)
	}
	a, pw, b := d.Blocks[0], d.Blocks[1], d.Blocks[3]
	if !a.Ran || a.Head != "one\ntwo\n" || a.Code != "echo one; echo two >&2\n" || a.Seq == 0 {
		t.Errorf("a: %+v", a)
	}
	if pw.Code != "***" || pw.Head != "***" || !pw.Secret || !strings.Contains(strings.Join(pw.Flags, " "), "secret") {
		t.Errorf("pw: %+v", pw)
	}
	if strings.Contains(d.Text, "hunter2") || !strings.Contains(d.Text, "echo one") {
		t.Errorf("text shows the secret block, or not the rest:\n%s", d.Text)
	}
	if strings.Join(b.Depends, ",") != "a" || b.Stale {
		t.Errorf("b: %+v", b)
	}
	if _, err := s.RunBlock(ctx, 0); err != nil {
		t.Fatal(err)
	}
	d = run.DocumentInfo{}
	call(t, rec, op, ctl.CmdDocument, run.DocumentArgs{NoCode: true}, &d)
	if !d.Blocks[3].Stale || d.Blocks[0].Code != "" || d.Text != "" {
		t.Errorf("after a ran again: b %+v, a code %q", d.Blocks[3], d.Blocks[0].Code)
	}

	var out run.OutputInfo
	if resp := call(t, rec, op, ctl.CmdOutput, run.OutputArgs{Block: "a"}, &out); !resp.OK || out.Stdout != "one\n" || out.Stderr != "two\n" || out.Size != 8 {
		t.Errorf("output a: %+v %+v", resp, out)
	}
	out = run.OutputInfo{}
	if resp := call(t, rec, op, ctl.CmdOutput, run.OutputArgs{Block: "0", Stream: "stdout", Offset: 1, Limit: 2}, &out); !resp.OK || out.Stdout != "ne" || out.Next != 3 {
		t.Errorf("output part: %+v %+v", resp, out)
	}
	if resp := call(t, rec, op, ctl.CmdOutput, run.OutputArgs{Block: "pw"}, nil); resp.OK || !strings.Contains(resp.Error, "secret") {
		t.Errorf("secret output: %+v", resp)
	}
	if resp := call(t, rec, op, ctl.CmdOutput, run.OutputArgs{Block: "nope"}, nil); resp.OK {
		t.Errorf("no such block: %+v", resp)
	}

	// A block still running: its output so far, and the status.
	go s.RunBlock(ctx, 2)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		call(t, rec, op, ctl.CmdOutput, run.OutputArgs{Block: "slow"}, &out)
		if out.Running && out.Stdout == "started\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slow: %+v", out)
		}
	}
	var status run.StatusInfo
	call(t, rec, op, ctl.CmdStatus, nil, &status)
	if len(status.Running) != 1 || status.Running[0].Block != "slow" || status.Level != "read" {
		t.Errorf("status: %+v", status)
	}
	// The shell is busy, so env says so rather than waiting.
	if resp := call(t, rec, op, ctl.CmdEnv, nil, nil); resp.OK || resp.Code != ctl.Busy {
		t.Errorf("env while busy: %+v", resp)
	}
	os.WriteFile(filepath.Join(dir, "go"), nil, 0o644)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		call(t, rec, op, ctl.CmdStatus, nil, &status)
		if len(status.Running) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status: %+v", status)
		}
	}

	// Closing the stream ends the operator's access.
	st.Close()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if resp := call(t, rec, op, ctl.CmdVars, nil, nil); !resp.OK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the token still works after its events stream closed")
		}
	}
}

// syncBuffer is a bytes.Buffer safe to write from more than one
// goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.buf.Bytes())
}

// TestSetOperator turns a session live after it started, lists and
// disconnects the attached operators, and stops it.
func TestSetOperator(t *testing.T) {
	t.Setenv(live.DirVar, t.TempDir())
	dir := t.TempDir()
	s, err := run.NewSession(parse(t, "```sh {#a}\necho hi\n```\n"), run.Options{Dir: dir, File: filepath.Join(dir, "d.md"), Environ: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if recs, _ := live.List(); len(recs) != 0 || s.LiveID() != "" {
		t.Fatalf("live before SetOperator: %+v", recs)
	}
	var changes sync.WaitGroup
	changes.Add(2) // attached, then disconnected
	s.SetOperator(&run.OperatorOptions{Level: run.LevelRead, Front: live.FrontGUI, OnChange: func() { changes.Done() }})
	recs, _ := live.List()
	if len(recs) != 1 || recs[0].ID != s.LiveID() || recs[0].Front != live.FrontGUI {
		t.Fatalf("records: %+v", recs)
	}
	op := attach(t, recs[0])
	if got := s.Operators(); len(got) != 1 || got[0].Name != "test-client" {
		t.Errorf("operators: %+v", got)
	}
	st, err := ctl.Events(recs[0].Socket, op)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s.DisconnectOperators()
	changes.Wait()
	if resp := call(t, recs[0], op, ctl.CmdVars, nil, nil); resp.OK {
		t.Error("the token works after DisconnectOperators")
	}
	var ev run.OpEvent
	if err := st.Next(&ev); err == nil {
		t.Errorf("the stream still runs: %+v", ev)
	}
	if len(s.Operators()) != 0 {
		t.Errorf("operators after disconnect: %+v", s.Operators())
	}
	s.SetOperator(nil)
	if recs, _ := live.List(); len(recs) != 0 || s.LiveID() != "" {
		t.Errorf("live after SetOperator(nil): %+v", recs)
	}
	if _, resp, err := ctl.Hello(recs[0].Socket, "x", 1); err != nil || resp.OK {
		t.Errorf("hello after stopping: %+v, %v", resp, err)
	}
}
