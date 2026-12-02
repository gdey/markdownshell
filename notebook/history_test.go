package notebook

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	file := write(t, "# Log\n\n```sh {#setup}\nX=one\n```\n")
	var (
		mu    sync.Mutex
		panes []string
	)
	n, err := Open(file, Options{OnEvent: func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		if e.Kind == "terminal" {
			panes = append(panes, e.Data)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := n.Enter("echo $X"); !errors.Is(err, ErrHistoryOff) {
		t.Fatalf("Enter with the pane off: %v", err)
	}
	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	// A block ran, so the shells start again only when the user says so.
	if restarted, err := n.SetHistory(true, false); !errors.Is(err, ErrRestartNeeded) || restarted {
		t.Fatalf("SetHistory without leave to restart: restarted %v, err %v", restarted, err)
	}
	if err := n.Enter("true"); !errors.Is(err, ErrHistoryOff) {
		t.Fatalf("Enter after the restart was refused: %v", err)
	}
	restarted, err := n.SetHistory(true, true)
	if err != nil || !restarted {
		t.Fatalf("SetHistory: restarted %v, err %v", restarted, err)
	}
	if restarted, _ := n.SetHistory(true, true); restarted {
		t.Error("restarted shells that had terminals")
	}
	if restarted, _ := n.SetHistory(false, true); restarted {
		t.Error("restarted shells to turn the pane off")
	}
	if err := n.Enter("true"); !errors.Is(err, ErrHistoryOff) {
		t.Fatalf("Enter with the pane off again: %v", err)
	}
	if restarted, _ := n.SetHistory(true, true); restarted {
		t.Error("restarted shells that had terminals")
	}
	for _, in := range []string{
		"# Setting up\n#  the *shell*.",
		"#again",
		"X=two; cd /",
		"",
		"printf '\\033[1m%s\\033[0m %s\\n' \"$X\" \"$PWD\"",
		"# Now fail:",
		"false",
		"printf '\\033[?1049hfull\\033[?1049l'",
	} {
		if err := n.Enter(in); err != nil {
			t.Fatalf("Enter(%q): %v", in, err)
		}
	}
	want := "# Log\n\n```sh {#setup}\nX=one\n```\n\n" +
		"Setting up\n the *shell*.\nagain\n\n" +
		"```sh {#history-1 skip links}\nX=two; cd /\n```\n\n" +
		"```sh {#history-2 skip links}\nprintf '\\033[1m%s\\033[0m %s\\n' \"$X\" \"$PWD\"\n```\n\n" +
		"```output {for=history-2 exit=0}\ntwo /\n```\n\n" +
		"Now fail:\n\n" +
		"```sh {#history-3 skip links}\nfalse\n```\n\n" +
		"```output {for=history-3 exit=1}\n```\n\n" +
		"```sh {#history-4 skip links tty}\nprintf '\\033[?1049hfull\\033[?1049l'\n```\n"
	got := noAt(n.Text())
	if !strings.HasPrefix(got, want) {
		t.Errorf("text =\n%s\nwant it to start\n%s", got, want)
	}
	if !strings.Contains(got[len(want)-1:], "history-4.cast") {
		t.Errorf("no recording after the full-screen command:\n%s", got)
	}
	if !n.Dirty() {
		t.Error("not dirty")
	}
	mu.Lock()
	if got := strings.Join(panes, ","); got != "history,history,history,history" {
		t.Errorf("terminal events said %q", got)
	}
	mu.Unlock()

	// The blocks run again like any other; the setup block gets its own
	// terminal pane, not the History pane.
	if err := n.Save(); err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(file)
	if noAt(saved) != got {
		t.Error("saved file differs from the text")
	}
}

func TestHistoryNumbers(t *testing.T) {
	n, err := Open(write(t, "```sh {#history-7}\ntrue\n```\n"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := n.SetHistory(true, true); err != nil {
		t.Fatal(err)
	}
	if err := n.Enter("true"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(n.Text(), "{#history-8 skip links}") {
		t.Errorf("text = %s", n.Text())
	}
}

// TestCellLinks checks that a block's cell says whether it has links, so
// the rendered view makes the web addresses in its output clickable.
func TestCellLinks(t *testing.T) {
	n, err := Open(write(t, "```sh {#a links}\necho https://example.com\n```\n\n```sh {#b}\ntrue\n```\n"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	got := map[string]bool{}
	for _, c := range n.Cells() {
		if c.Block >= 0 {
			got[c.ID] = c.Links
		}
	}
	if !got["a"] || got["b"] {
		t.Errorf("links = %v, want a only", got)
	}
}

// TestHistoryBlock checks that a block typed in the History pane is
// added to the end of the document as typed, without running, with the
// History pane off as well as on.
func TestHistoryBlock(t *testing.T) {
	file := write(t, "# Log\n")
	n, err := Open(file, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := n.Enter("# ```sh {#greet}\necho hi > ran\n```"); err != nil {
		t.Fatal(err)
	}
	if want := "# Log\n\n```sh {#greet}\necho hi > ran\n```\n"; n.Text() != want {
		t.Errorf("text = %q, want %q", n.Text(), want)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(file), "ran")); err == nil {
		t.Error("the block ran")
	}
	if !n.Dirty() {
		t.Error("not marked changed")
	}
	if err := n.Enter("# ```sh\n```"); err == nil || n.Text() != "# Log\n\n```sh {#greet}\necho hi > ran\n```\n" {
		t.Errorf("an empty block: err %v, text %q", err, n.Text())
	}
}

func TestNoteInOpenFence(t *testing.T) {
	src := "```sh\necho open\n"
	n, err := Open(write(t, src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := n.Enter("# note"); err == nil {
		t.Error("added a note inside an open fence")
	}
	if n.Text() != src {
		t.Errorf("text = %q", n.Text())
	}
}

func TestComplete(t *testing.T) {
	n, err := Open(write(t, "```sh\ntrue\n```\n"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	for in, want := range map[string]bool{
		"echo hi":                 true,
		"echo )":                  true, // an error, but nothing to wait for
		"# it's a note":           true,
		"":                        true,
		"echo 'abc":               false,
		"if true; then":           false,
		"if true; then\necho\nfi": true,
		"for x in 1 2; do":        false,
		"echo one \\":             false,
		"echo one \\\\":           true,
		"ls |":                    false,
		"true &&":                 false,
		"cat <<EOF\nhi":           false,
		"cat <<'EOF'\nhi\nEOF":    true,
		"f() {":                   false,
		"# ```sh":                 false,
		"# ```sh\necho 'abc":      false,
		"# ```sh\necho `x\n```":   true,
	} {
		if got := n.Complete(in); got != want {
			t.Errorf("Complete(%q) = %v", in, got)
		}
	}
}

func TestPrompt(t *testing.T) {
	hash, zhash := "$", "%"
	if os.Geteuid() == 0 {
		hash, zhash = "#", "#"
	}
	for _, tc := range []struct {
		name, src, ps1, ps2 string
	}{
		{"sh", "```sh\ncd /; PS1='$PWD> '; PS2='more> '\n```\n", "/> ", "more> "},
		{"bash", "---\nmdsh:\n  shell: bash\n---\n```sh\ncd /; PS1='\\[\\e[31m\\]\\w\\$\\[\\e[0m\\] '\n```\n", "\x1b[31m/" + hash + "\x1b[0m ", ""},
		{"zsh", "```zsh\ncd /; PS1='%F{red}%~%f %# '; PS2='%_> '\nprecmd() { PS1=\"[hook] $PS1\" }\n```\n", "[hook] \x1b[31m/\x1b[39m " + zhash + " ", "> "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := exec.LookPath(tc.name); err != nil {
				t.Skip(err)
			}
			if tc.name == "bash" {
				// bash expands \ escapes from 4.4; macOS has 3.2.
				v, _ := exec.Command("bash", "-c", `echo $((BASH_VERSINFO[0]*100+BASH_VERSINFO[1]))`).Output()
				if n, _ := strconv.Atoi(strings.TrimSpace(string(v))); n < 404 {
					t.Skipf("bash %s is older than 4.4", strings.TrimSpace(string(v)))
				}
			}
			n, err := Open(write(t, tc.src), Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer n.Close()
			if err := n.RunBlock(0); err != nil {
				t.Fatal(err)
			}
			p, err := n.Prompt()
			if err != nil {
				t.Fatal(err)
			}
			if p.PS1 != tc.ps1 || p.PS2 != tc.ps2 {
				t.Errorf("prompt %q, %q; want %q, %q", p.PS1, p.PS2, tc.ps1, tc.ps2)
			}
			// The block's cd shows as the pane's directory.
			if p.Dir != "/" {
				t.Errorf("dir %q, want /", p.Dir)
			}
			// The hooks ran in a subshell, so asking again is the same.
			if again, _ := n.Prompt(); again != p {
				t.Errorf("again: %q", again)
			}
		})
	}
}

func TestHistoryRC(t *testing.T) {
	dir := t.TempDir()
	rc := filepath.Join(dir, "rc")
	if err := os.WriteFile(rc, []byte("alias hi='echo from rc'\nPS1='rc> '\necho noise; nosuchcommand\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := Open(write(t, "```sh\necho hi\n```\n"), Options{Run: RunOptions{HistoryRC: rc}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if p, _ := n.Prompt(); p.PS1 == "rc> " {
		t.Fatal("read the rc file with History off")
	}
	if _, err := n.SetHistory(true, true); err != nil {
		t.Fatal(err)
	}
	if p, _ := n.Prompt(); p.PS1 != "rc> " {
		t.Errorf("PS1 after History on: %q", p.PS1)
	}
}

func TestHistoryBackground(t *testing.T) {
	n, err := Open(write(t, "# Log\n"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := n.SetHistory(true, true); err != nil {
		t.Fatal(err)
	}
	if err := n.Enter("sleep 0.3; echo later &  "); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(n.Text(), "```sh {#history-1 skip background links}\nsleep 0.3; echo later\n```\n") {
		t.Fatalf("text = %s", n.Text())
	}
	// The prompt is back while it runs.
	if err := n.Enter("echo now"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); !strings.Contains(n.Text(), "{for=history-1"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("background output never came: %s", n.Text())
		}
	}
	if !strings.Contains(noAt(n.Text()), "{for=history-1 exit=0}\nlater\n") {
		t.Errorf("text = %s", n.Text())
	}
}

func TestBackgrounded(t *testing.T) {
	for in, want := range map[string]bool{
		"sleep 1 &": true, "a && b": false, "echo \\&": false, "cmd >&": false, "a |&": false, "x&": true, "echo hi": false,
	} {
		if _, got := backgrounded(in); got != want {
			t.Errorf("backgrounded(%q) = %v", in, got)
		}
	}
}

func TestRestart(t *testing.T) {
	src := "```sh\nX=set; PS1='$X> '\n```\n"
	n, err := Open(write(t, src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	if p, _ := n.Prompt(); p.PS1 != "set> " {
		t.Fatalf("prompt %q", p.PS1)
	}
	if err := n.Restart(); err != nil {
		t.Fatal(err)
	}
	if p, _ := n.Prompt(); p.PS1 == "set> " {
		t.Error("the shell kept what the block set")
	}
	if !strings.Contains(n.Text(), "X=set") {
		t.Errorf("text = %s", n.Text())
	}
}

// Turning History on while the pane asks the shell for its prompt, as it
// does as it opens, waits for the answer rather than failing as if a
// block were running.
func TestSetHistoryWaitsForPrompt(t *testing.T) {
	n, err := Open(write(t, "```sh\necho hi\n```\n"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	n.mu.Lock()
	n.running, n.asking = true, true // as Prompt leaves them while it asks
	n.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := n.SetHistory(true, true)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("SetHistory returned %v while the prompt was asked for", err)
	case <-time.After(100 * time.Millisecond):
	}
	n.mu.Lock()
	n.running, n.asking = false, false
	n.idle.Broadcast()
	n.mu.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("SetHistory: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("SetHistory still waiting after the prompt came back")
	}
	if !n.History() {
		t.Error("History is off")
	}
	// A block running still makes it fail.
	n.mu.Lock()
	n.running = true
	n.mu.Unlock()
	if _, err := n.SetHistory(false, true); err != ErrBusy {
		t.Errorf("SetHistory while a block runs = %v; want ErrBusy", err)
	}
	n.mu.Lock()
	n.running = false
	n.mu.Unlock()
}

// TestHistorySkipped checks that a command typed in History, added with
// skip, doesn't run again when the whole file runs, but runs by hand.
func TestHistorySkipped(t *testing.T) {
	n, err := Open(write(t, "```sh {#first}\ntrue\n```\n"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := n.SetHistory(true, true); err != nil {
		t.Fatal(err)
	}
	if err := n.Enter("echo typed >> count"); err != nil {
		t.Fatal(err)
	}
	if err := n.RunFrom(0); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		b, _ := os.ReadFile(filepath.Join(filepath.Dir(n.File()), "count"))
		return strings.Count(string(b), "typed")
	}
	if got := count(); got != 1 {
		t.Errorf("after Run all, the History command ran %d times, want 1", got)
	}
	if err := n.RunBlock(1); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 2 {
		t.Errorf("after running it by hand, it ran %d times, want 2", got)
	}
}

// The prompt is asked at the pane's size, so one drawn to fit the width
// follows the pane as it is resized, between commands too.
func TestPromptFollowsSize(t *testing.T) {
	n, err := Open(write(t, "```sh\nPS1='$COLUMNS:$(stty size </dev/tty)> '\n```\n"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := n.SetHistory(true, true); err != nil {
		t.Fatal(err)
	}
	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	for _, cols := range []int{100, 60} {
		n.SetTerminalSize(cols, 10)
		p, err := n.Prompt()
		if err != nil {
			t.Fatal(err)
		}
		if want := fmt.Sprintf("%d:10 %d> ", cols, cols); p.PS1 != want {
			t.Errorf("at %d columns: prompt %q, want %q", cols, p.PS1, want)
		}
	}
	// The pane's size wins over the terminal's, which a block's card
	// sets too.
	n.SetTerminalSize(90, 24)
	for _, cols := range []int{120, 70} {
		p, err := n.PromptAt(cols, 10)
		if err != nil {
			t.Fatal(err)
		}
		if want := fmt.Sprintf("%d:10 %d> ", cols, cols); p.PS1 != want {
			t.Errorf("at %d columns: prompt %q, want %q", cols, p.PS1, want)
		}
	}
}

func TestRCScriptShell(t *testing.T) {
	for _, c := range []struct {
		path, sh string
		read     bool
	}{
		{"~/.zshrc", "/bin/zsh", true},
		{"~/.zshrc", "/bin/sh", false},
		{"/home/me/.zshenv", "bash", false},
		{"~/.zprofile", "/bin/sh", false},
		{"~/.bashrc", "/bin/bash", true},
		{"~/.bashrc", "/bin/zsh", false},
		{"~/rc", "/bin/sh", true},
		{"", "/bin/zsh", false},
	} {
		if got := rcScript(c.path, c.sh) != ""; got != c.read {
			t.Errorf("rcScript(%q, %q) reads it: %v, want %v", c.path, c.sh, got, c.read)
		}
	}
}

// A .zshrc that sets up zoxide isn't read by bash, as macOS's /bin/sh
// is: its cd, in zsh's syntax, would fail.
func TestHistoryRCOtherShell(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	rc := filepath.Join(dir, ".zshrc")
	zoxide := `PS1='zsh> '
function __zoxide_doctor() {
    [[ ${chpwd_functions[(Ie)__zoxide_hook]:-} -eq 0 ]] || return 0
}
function cd() { __zoxide_doctor; builtin cd "$@"; }
`
	if err := os.WriteFile(rc, []byte(zoxide), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := Open(write(t, "# Log\n"), Options{Run: RunOptions{HistoryRC: rc, Shell: bash}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := n.SetHistory(true, true); err != nil {
		t.Fatal(err)
	}
	if p, _ := n.Prompt(); p.PS1 == "zsh> " {
		t.Fatal("bash read the .zshrc")
	}
	if err := n.Enter("cd " + dir); err != nil {
		t.Fatal(err)
	}
	if text := n.Text(); strings.Contains(text, "syntax error") || strings.Contains(text, "exit=1") {
		t.Errorf("text = %s", text)
	}
}

// TestHistoryUnrecorded checks that a command typed with recording off
// runs in the shell blocks run in, on the History pane, but isn't added
// to the document, while a note still is.
func TestHistoryUnrecorded(t *testing.T) {
	dir := t.TempDir()
	file := write(t, "# Log\n")
	var (
		mu     sync.Mutex
		panes  []string
		blocks []int
		shown  strings.Builder
	)
	n, err := Open(file, Options{OnEvent: func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		switch e.Kind {
		case "terminal":
			panes = append(panes, e.Data)
			blocks = append(blocks, e.Block)
		case "tty":
			shown.Write(e.Bytes)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := n.EnterUnrecorded("true"); !errors.Is(err, ErrHistoryOff) {
		t.Fatalf("EnterUnrecorded with the pane off: %v", err)
	}
	if _, err := n.SetHistory(true, true); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"X=kept; cd " + dir, "echo \"unseen $X\"", "# a note", "false"} {
		if err := n.EnterUnrecorded(in); err != nil {
			t.Fatalf("EnterUnrecorded(%q): %v", in, err)
		}
	}
	if got, want := n.Text(), "# Log\n\na note\n"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	mu.Lock()
	if got := strings.Join(panes, ","); got != "history,history,history" {
		t.Errorf("terminal events said %q", got)
	}
	for _, b := range blocks {
		if b != Unrecorded {
			t.Errorf("terminal event for block %d, want %d", b, Unrecorded)
		}
	}
	if !strings.Contains(shown.String(), "unseen kept") {
		t.Errorf("the pane showed %q", shown.String())
	}
	mu.Unlock()
	// What it set is there for the next command, which is recorded, and
	// numbered as if the others weren't typed.
	if err := n.Enter("echo \"$X $PWD\""); err != nil {
		t.Fatal(err)
	}
	got := noAt(n.Text())
	if !strings.Contains(got, "{#history-1 skip links}") || !strings.Contains(got, "kept "+dir) {
		t.Errorf("text =\n%s", got)
	}
}

// TestHistoryReuse checks that, with the reuse setting on, a command
// typed again runs its #history-N block again, which keeps the run
// before as an earlier run, rather than adding another block; and that
// with it off, as it starts, a new block is added.
func TestHistoryReuse(t *testing.T) {
	file := write(t, "# Log\n")
	n, err := Open(file, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := n.SetHistory(true, true); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"echo one", "echo one"} {
		if err := n.Enter(in); err != nil {
			t.Fatal(err)
		}
	}
	if got := noAt(n.Text()); !strings.Contains(got, "{#history-2 skip links}") {
		t.Fatalf("with reuse off, the command wasn't added again:\n%s", got)
	}
	n.SetHistoryReuse(true)
	for _, in := range []string{"echo two", "echo two", "echo one", "echo three"} {
		if err := n.Enter(in); err != nil {
			t.Fatal(err)
		}
	}
	want := "# Log\n\n" +
		"```sh {#history-1 skip links}\necho one\n```\n\n" +
		"```output {for=history-1 exit=0}\none\n```\n\n" +
		"```sh {#history-2 skip links history}\necho one\n```\n\n" +
		"```output {for=history-2 exit=0}\none\n```\n\n" +
		"```output {for=history-2 exit=0 history=1}\none\n```\n\n" +
		"```sh {#history-3 skip links history}\necho two\n```\n\n" +
		"```output {for=history-3 exit=0}\ntwo\n```\n\n" +
		"```output {for=history-3 exit=0 history=1}\ntwo\n```\n\n" +
		"```sh {#history-4 skip links}\necho three\n```\n\n" +
		"```output {for=history-4 exit=0}\nthree\n```\n"
	if got := noAt(n.Text()); got != want {
		t.Errorf("text =\n%s\nwant\n%s", got, want)
	}
}

// TestStopStuckPrompt: asking for the prompt from a shell that never
// answers, here one that drops the marker mdsh waits for, as a prompt
// drawn over it can, ends on Stop, and the process list shows the shell
// meanwhile.
func TestStopStuckPrompt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a unix shell")
	}
	sh := filepath.Join(t.TempDir(), "sh")
	if err := os.WriteFile(sh, []byte("#!/bin/sh\nexec /bin/sh \"$@\" 2>/dev/null\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	n, err := Open(write(t, "```sh\necho hi\n```\n"), Options{Run: RunOptions{Shell: sh}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	asked := make(chan error, 1)
	go func() {
		_, err := n.Prompt()
		asked <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(n.Processes()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the process list doesn't show the starting shell")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// A run asked for meanwhile waits for the prompt, and Stop stops it
	// too, rather than letting it start another shell that hangs.
	ran := make(chan error, 1)
	go func() { ran <- n.RunBlock(0) }()
	time.Sleep(200 * time.Millisecond)
	n.Stop()
	select {
	case err := <-asked:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Prompt: %v, want it stopped", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Prompt still waiting after Stop")
	}
	select {
	case err := <-ran:
		if err != nil {
			t.Errorf("RunBlock: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run waiting for the prompt went on after Stop")
	}
	if ps := n.Processes(); len(ps) != 0 {
		t.Errorf("a shell started after Stop: %+v", ps)
	}
}

// TestHistoryHere: a command entered with EnterHere is kept with wd= of
// the shell's directory, relative to the document's folder, so running
// it again from elsewhere runs it there and leaves the shell where it
// was; with reuse, only a block with the same wd= is reused.
func TestHistoryHere(t *testing.T) {
	file := write(t, "# Log\n")
	dir, _ := filepath.EvalSymlinks(filepath.Dir(file))
	if err := os.Mkdir(filepath.Join(dir, "sub dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	n, err := Open(file, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := n.SetHistory(true, true); err != nil {
		t.Fatal(err)
	}
	n.SetHistoryReuse(true)
	for _, in := range []string{"cd 'sub dir'", "pwd"} {
		if err := n.Enter(in); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.EnterHere("pwd"); err != nil {
		t.Fatal(err)
	}
	got := noAt(n.Text())
	if !strings.Contains(got, "```sh {#history-3 skip links wd=\"sub dir\"}\npwd\n```") {
		t.Fatalf("no wd= on the block:\n%s", got)
	}
	if err := n.Enter("cd /"); err != nil {
		t.Fatal(err)
	}
	// Run again from /, it runs in sub dir and the shell stays in /.
	if err := n.RunBlock(2); err != nil {
		t.Fatal(err)
	}
	if err := n.Enter("pwd"); err != nil {
		t.Fatal(err)
	}
	got = noAt(n.Text())
	// Reuse is on, so the plain pwd ran again in #history-2.
	for _, want := range []string{
		"```output {for=history-2 exit=0}\n/\n```",
		// wd= is relative to the document's folder as its path names
		// it, which on macOS is /var, not /private/var.
		"```output {for=history-3 exit=0}\n" + filepath.Dir(file) + "/sub dir\n```",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("text =\n%s\nwant it to hold\n%s", got, want)
		}
	}
	// From /, the same command kept with its directory is a new block.
	if err := n.EnterHere("pwd"); err != nil {
		t.Fatal(err)
	}
	if got := noAt(n.Text()); !strings.Contains(got, "{#history-5 skip links wd=/}") {
		t.Errorf("no history-5 with wd=/:\n%s", got)
	}
}

// TestHistoryStartEnv: with a start env, History's commands run in that
// sub-env, are added with its env=, and leave the top-level shell, where
// blocks run, as it was; the prompt shows the sub-env's directory.
func TestHistoryStartEnv(t *testing.T) {
	file := write(t, "# Log\n\n```sh {#top}\npwd; echo \"x=${X-unset}\"\n```\n")
	dir, _ := filepath.EvalSymlinks(filepath.Dir(file))
	n, err := Open(file, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	n.SetHistoryStartEnv(" /hist/ ")
	// The live pane's picker offers it, though no block names it.
	var names []string
	for _, e := range n.HistoryEnvs() {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != ",hist" {
		t.Errorf("envs = %q", names)
	}
	if _, err := n.SetHistory(true, true); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"cd /", "X=set"} {
		if err := n.Enter(in); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.EnterUnrecorded("cd /tmp"); err != nil {
		t.Fatal(err)
	}
	p, err := n.Prompt()
	if err != nil {
		t.Fatal(err)
	}
	if p.Dir != "/tmp" {
		t.Errorf("prompt dir = %q, want /tmp", p.Dir)
	}
	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	got := noAt(n.Text())
	for _, want := range []string{
		"```sh {#history-1 env=hist skip links}\ncd /\n```",
		"```output {for=top exit=0}\n" + dir + "\nx=unset\n```",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("text =\n%s\nwant it to hold\n%s", got, want)
		}
	}
}
