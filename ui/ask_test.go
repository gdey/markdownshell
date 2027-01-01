//go:build !windows

package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdey/markdownshell/ctl"
	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/settings"
)

// clientName is the name the test binary answers to as a stand-in for
// mdsh ctl ask and confirm, so blocks under test can call the socket.
const clientName = "ctl-client"

// TestMain runs the test binary as a small ctl client when it is
// called as clientName: ask|confirm [--choice a,b] [--default V]
// QUESTION, or open FILE. It prints the answer, and exits with the call's code.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == clientName {
		os.Exit(ctlClientMain(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func ctlClientMain(args []string) int {
	if args[0] == "open" {
		resp, err := ctl.Call(os.Getenv(ctl.SockVar), os.Getenv(ctl.TokenVar), "open", ctl.OpenArgs{Path: args[1]})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return ctl.NotRunning
		}
		return resp.Code
	}
	a := ctl.AskArgs{}
	cmd, rest := args[0], args[1:]
	for len(rest) > 1 && strings.HasPrefix(rest[0], "--") {
		switch rest[0] {
		case "--choice":
			a.Choices = strings.Split(rest[1], ",")
		case "--default":
			a.Default = &rest[1]
		}
		rest = rest[2:]
	}
	a.Question = strings.Join(rest, " ")
	resp, err := ctl.Call(os.Getenv(ctl.SockVar), os.Getenv(ctl.TokenVar), cmd, a)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return ctl.NotRunning
	}
	if !resp.OK {
		return resp.Code
	}
	if cmd == "ask" {
		fmt.Println(resp.Value)
	}
	return ctl.OK
}

// ctlClient puts the test binary on disk as clientName, and returns a
// shell function, mdsh_ctl, that calls it.
func ctlClient(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), clientName)
	if err := os.Symlink(exe, path); err != nil {
		t.Fatal(err)
	}
	q, _ := json.Marshal(path)
	return "mdsh_ctl() { " + string(q) + " \"$@\"; }\n"
}

// askTab opens src in a tab whose shells have mdsh_ctl.
func askTab(t *testing.T, src string) (*App, *docTab, context.Context) {
	t.Helper()
	dir := t.TempDir()
	st, err := settings.Open(filepath.Join(dir, "gui.json"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "ask.md")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{host: quietHost{}, settings: st, tabs: map[int]*docTab{}, tabWindow: map[*docTab]*docWindow{}}
	tab := &docTab{app: a, id: 1, answers: make(chan run.Answer), done: make(chan struct{})}
	a.tabs[1] = tab
	t.Cleanup(tab.shutdown)
	if err := tab.open(file, notebook.RunOptions{Source: ctlClient(t)}); err != nil {
		t.Fatal(err)
	}
	return a, tab, context.WithValue(context.Background(), tabKey{}, 1)
}

// waitAsk waits for the tab to ask a block's question, as Live gives
// it to a page, and returns it.
func waitAsk(t *testing.T, a *App, ctx context.Context) notebook.Question {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		live, _ := a.Live(ctx)
		for _, e := range live {
			if e.Name == "ask" {
				return e.Data.(notebook.Question)
			}
		}
	}
	t.Fatal("the block never asked")
	return notebook.Question{}
}

// A block's mdsh ctl ask and confirm are asked in its card, with the
// session's ids, and the answers given there reach the block: a choice,
// a confirm answered no, and a text ask given no answer, so its
// --default answers.
func TestTabCtlAsk(t *testing.T) {
	a, tab, ctx := askTab(t, "```sh {#a}\n"+
		"echo \"pick=$(mdsh_ctl ask --choice x,y 'Pick?')\"\n"+
		"mdsh_ctl confirm 'Go?'; echo \"confirm=$?\"\n"+
		"echo \"name=$(mdsh_ctl ask --default anon 'Name?')\"\n"+
		"```\n")
	n, _ := tab.notebook()
	ran := make(chan error, 1)
	go func() { ran <- tab.run(func() error { return n.RunFrom(0) }) }()

	q := waitAsk(t, a, ctx)
	if q.Kind != notebook.QuestionAsk || q.Block != 0 || q.Text != "Pick?" || strings.Join(q.Choices, ",") != "x,y" || q.ID == "" {
		t.Fatalf("first question = %+v", q)
	}
	if err := a.AnswerAsk(ctx, q.ID, "z"); err == nil {
		t.Error("an answer that isn't one of the choices was taken")
	}
	if err := a.AnswerAsk(ctx, q.ID, "y"); err != nil {
		t.Fatal(err)
	}
	if err := a.AnswerAsk(ctx, q.ID, "y"); err == nil {
		t.Error("a question was answered twice")
	}

	q2 := waitAsk(t, a, ctx)
	if q2.Kind != notebook.QuestionConfirm || q2.Text != "Go?" || q2.ID == q.ID {
		t.Fatalf("second question = %+v", q2)
	}
	if err := a.AnswerAsk(ctx, q2.ID, "maybe"); err == nil {
		t.Error("a confirm took an answer that isn't yes or no")
	}
	if err := a.AnswerAsk(ctx, q2.ID, ctl.NoValue); err != nil {
		t.Fatal(err)
	}

	q3 := waitAsk(t, a, ctx)
	if q3.Text != "Name?" || !q3.HasDefault || q3.Default != "anon" {
		t.Fatalf("third question = %+v", q3)
	}
	if err := a.NoAnswer(ctx, q3.ID); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-ran:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run never ended")
	}
	out := n.Cells()[0].Output
	for _, want := range []string{"pick=y", "confirm=1", "name=anon"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q lacks %q", out, want)
		}
	}
	if live, _ := a.Live(ctx); len(live) != 0 {
		t.Errorf("left after the run: %+v", live)
	}
	var asks []string
	for _, e := range tab.eventLog().List() {
		if e.Event == "ask" {
			asks = append(asks, e.JSON)
		}
	}
	if len(asks) != 3 || !strings.Contains(asks[0], `"by":"user"`) || !strings.Contains(asks[2], `"by":"default"`) {
		t.Errorf("ask events:\n%s", strings.Join(asks, "\n"))
	}
}

// Stop gives a block's question no answer, as ctrl+c does in mdsh -i,
// and takes it off the card.
func TestTabCtlAskStop(t *testing.T) {
	a, tab, ctx := askTab(t, "```sh {#a}\nmdsh_ctl ask 'Name?'; echo \"code=$?\"\n```\n")
	n, _ := tab.notebook()
	ran := make(chan error, 1)
	go func() { ran <- tab.run(func() error { return n.RunFrom(0) }) }()
	q := waitAsk(t, a, ctx)
	a.Stop(ctx)
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("the run never ended")
	}
	if err := a.AnswerAsk(ctx, q.ID, "late"); err == nil {
		t.Error("a stopped question took an answer")
	}
	if live, _ := a.Live(ctx); len(live) != 0 {
		t.Errorf("left after the stop: %+v", live)
	}
}

// viewHost is a quietHost that takes the view of the tab in front.
type viewHost struct{ quietHost }

func (viewHost) ShowView(View) {}

// focusWindow is a stillWindow that can come to the front.
type focusWindow struct{ stillWindow }

func (focusWindow) Focus() {}

// A block's mdsh open opens the file in a new tab beside its own, in
// its window and in front, and again brings that tab forward.
func TestTabCtlOpen(t *testing.T) {
	a, tab, _ := askTab(t, "```sh {#a}\nmdsh_ctl open \"$PWD/b.md\"; echo \"open=$?\"\nmdsh_ctl open \"$PWD/b.md\"; echo \"again=$?\"\n```\n")
	a.host = viewHost{}
	w := &docWindow{app: a, win: focusWindow{}, tabs: []*docTab{tab}, active: tab}
	a.tabWindow[tab] = w
	b := filepath.Join(filepath.Dir(tab.file()), "b.md")
	os.WriteFile(b, []byte("# b\n"), 0o644)
	n, _ := tab.notebook()
	if err := tab.run(func() error { return n.RunFrom(0) }); err != nil {
		t.Fatal(err)
	}
	if out := n.Cells()[0].Output; !strings.Contains(out, "open=0\nagain=0") {
		t.Errorf("output %q", out)
	}
	a.mu.Lock()
	tabs, active := len(w.tabs), w.active
	a.mu.Unlock()
	// The block's $PWD has symlinks resolved, as macOS's /var is.
	same := func(x, y string) bool {
		x, _ = filepath.EvalSymlinks(x)
		y, _ = filepath.EvalSymlinks(y)
		return x == y
	}
	if tabs != 2 || active == tab || !same(active.file(), b) {
		t.Fatalf("window has %d tabs, %q in front; want b.md opened beside", tabs, active.file())
	}
	t.Cleanup(active.shutdown)
}
