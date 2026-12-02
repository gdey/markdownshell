package run_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/run"
)

// A block with wd= runs there, relative to the document's folder, and
// the shell goes back to where it was after, OLDPWD too, whether the
// block passed, failed, cd'd elsewhere or timed out.
func TestWorkDir(t *testing.T) {
	dir := t.TempDir()
	dir, _ = filepath.EvalSymlinks(dir)
	for _, sub := range []string{"sub", "other", "start"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	src := "```sh {#a}\ncd other; cd ../start\n```\n" +
		"```sh {#in wd=sub}\npwd\n```\n" +
		"```sh {#back}\npwd; echo \"$OLDPWD\"\n```\n" +
		"```sh {#fail wd=sub on_error=continue}\ncd /; false\n```\n" +
		"```sh {#back2}\npwd\n```\n" +
		"```sh {#missing wd=nope on_error=continue}\necho ran\n```\n" +
		"```sh {#back4}\npwd\n```\n" +
		"```sh {#bg wd=sub background}\npwd\n```\n" +
		"```sh {#abs wd=" + dir + "/other}\npwd\n```\n" +
		"```sh {#slow wd=sub timeout=200ms}\nsleep 5\n```\n"
	_, results := runDoc(t, src, run.Options{Dir: dir})
	r := byID(results)
	start, sub := dir+"/start\n", dir+"/sub\n"
	for id, want := range map[string]string{
		"in": sub, "back": start + dir + "/other\n", "back2": start, "back4": start,
		"bg": sub, "abs": dir + "/other\n",
	} {
		if got := string(r[id].Stdout); got != want {
			t.Errorf("%s stdout = %q, want %q", id, got, want)
		}
	}
	if !r["fail"].Failed() || !r["slow"].TimedOut {
		t.Error("fail should fail and slow time out")
	}
	m := r["missing"]
	if !m.Failed() || strings.Contains(string(m.Stdout), "ran") || !strings.Contains(string(m.Stderr), "nope") {
		t.Errorf("missing: status %d stdout %q stderr %q", m.Status, m.Stdout, m.Stderr)
	}
}

// A block with wd= that times out, or is stopped, still leaves the
// shell where it was.
func TestWorkDirStopped(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := doc.Parse([]byte("```sh {#slow wd=sub timeout=200ms}\nsleep 5\n```\n```sh {#after}\npwd\n```\n"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := run.NewSession(d, run.Options{Dir: dir, Environ: []string{"PATH=" + os.Getenv("PATH")}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r, _ := s.RunBlock(context.Background(), 0)
	if r == nil || !r.TimedOut {
		t.Fatalf("slow: %+v", r)
	}
	r, err = s.RunBlock(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(r.Stdout); got != dir+"\n" {
		t.Errorf("after stdout = %q, want %q", got, dir+"\n")
	}
}
