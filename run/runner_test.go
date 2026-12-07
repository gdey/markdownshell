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

// A language the runners table has runs without a shell. With nothing
// to run it, it fails closed: it never reaches the shell.
func TestRunnerNothingRuns(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	src := "```calc {#c}\ntouch " + marker + "\n```\n"
	d, err := doc.ParseWith([]byte(src), nil, []doc.Runner{{Lang: "calc", Out: []string{"text"}}})
	if err != nil {
		t.Fatal(err)
	}
	b := d.Block("c")
	if !run.Runnable(b) || run.UsesShell(b) {
		t.Errorf("calc: Runnable %v, UsesShell %v", run.Runnable(b), run.UsesShell(b))
	}
	results, err := run.Run(context.Background(), d, run.Options{Dir: dir, Environ: []string{"PATH=" + os.Getenv("PATH")}})
	if err != nil {
		t.Fatal(err)
	}
	r := results[0]
	if !r.Failed() || r.Err == nil || !strings.Contains(r.Err.Error(), "nothing here runs calc") {
		t.Errorf("calc: err %v, status %d", r.Err, r.Status)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("calc ran in the shell")
	}
}
