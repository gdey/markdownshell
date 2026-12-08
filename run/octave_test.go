package run_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/render"
	"github.com/gdey/markdownshell/run"
)

const octaveDoc = "# Growth\n\n" +
	"```octave {#rate}\nrate = 0.5;\nyears = 0:2;\n```\n\n" +
	"```sh {#between}\necho shell\n```\n\n" +
	"```octave {#value out=text}\nvalue = 100 * (1 + rate) .^ years\nprintf(\"last: %g\\n\", value(end));\n```\n\n" +
	"```octave {#table}\nA = [1 2; 3 4]\nplot(years, value); title('Growth');\n```\n\n" +
	"```octave {#fig out=image:res://fig.svg}\nfigure(2); plot(1:3, [1 4 9]);\n```\n\n" +
	"```octave {#oops}\nx = 1\nundefined_thing(x)\n```\n"

// octaveRunners runs test twice: once with mdsh's own interpreter, and
// once with the octave plugin, plugins/octave, enabled for octave. Both
// must pass it. opts has the runner's Plugins.
func octaveRunners(t *testing.T, test func(t *testing.T, opts run.Options)) {
	t.Run("native", func(t *testing.T) { test(t, run.Options{}) })
	t.Run("plugin", func(t *testing.T) {
		if testing.Short() || raceEnabled {
			// CI runs these without -race, apart from the rest.
			t.Skip("builds and compiles the octave plugin, too slow under -short or -race")
		}
		test(t, run.Options{Plugins: octaveHost(t)})
	})
}

func TestOctaveBlocks(t *testing.T) { octaveRunners(t, testOctaveBlocks) }

func testOctaveBlocks(t *testing.T, opts run.Options) {
	dir := t.TempDir()
	opts.Dir, opts.File = dir, filepath.Join(dir, "growth.md")
	d, results := runDoc(t, octaveDoc, opts)
	r := byID(results)
	for _, id := range []string{"rate", "between", "value", "table", "fig"} {
		if r[id].Failed() {
			t.Fatalf("%s failed: %v %d %s", id, r[id].Err, r[id].Status, r[id].Stderr)
		}
	}
	// The workspace carries from one octave block to the next, past
	// a shell block.
	if got := string(r["value"].Stdout); !strings.Contains(got, "   100   150   225\n") || !strings.HasSuffix(got, "last: 225\n") {
		t.Errorf("value stdout = %q", got)
	}
	md := string(r["table"].Stdout)
	for _, want := range []string{"| 1 | 2 |", "| 3 | 4 |", "![Figure 1: Growth](growth.md.assets/table-fig1.png)"} {
		if !strings.Contains(md, want) {
			t.Errorf("table's Markdown lacks %q:\n%s", want, md)
		}
	}
	// Figures are PNG by default, which a terminal can show.
	if data, err := os.ReadFile(filepath.Join(dir, "growth.md.assets", "table-fig1.png")); err != nil || !strings.HasPrefix(string(data), "\x89PNG") {
		t.Errorf("table's figure: %v %.40q", err, data)
	}
	if r["fig"].Image != "growth.md.assets/fig.svg" {
		t.Errorf("fig's image = %q", r["fig"].Image)
	}
	if _, err := os.Stat(filepath.Join(dir, "growth.md.assets", "fig.svg")); err != nil {
		t.Error(err)
	}
	// An error is on stderr, naming the document's line, and fails
	// the block.
	oops := r["oops"]
	if oops.Status != 1 || !oops.Failed() {
		t.Errorf("oops: status %d, err %v", oops.Status, oops.Err)
	}
	if got := string(oops.Stderr); !strings.HasPrefix(got, "error: 'undefined_thing' undefined\n") {
		t.Errorf("oops stderr = %q", got)
	}
	// In Markdown output, the error is only on stderr; what came before
	// it stays.
	if got := string(oops.Stdout); got != "`x = 1`\n" {
		t.Errorf("oops stdout = %q", got)
	}
	out := noAt(string(render.Markdown(d, results, render.Options{WriteBack: true})))
	for _, want := range []string{
		"```output {for=value exit=0}\nvalue =\n",
		"![fig](growth.md.assets/fig.svg)",
		"stream=stderr}\nerror:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("written back lacks %q:\n%s", want, out)
		}
	}
}

func TestOctaveErrorLine(t *testing.T) { octaveRunners(t, testOctaveErrorLine) }

func testOctaveErrorLine(t *testing.T, opts run.Options) {
	src := "intro\n\n```octave {#a}\nx = 1;\ny = nosuch + x;\n```\n"
	_, results := runDoc(t, src, opts)
	if got := string(results[0].Stderr); !strings.Contains(got, "nosuch") || !strings.HasSuffix(got, "error: called from\n    a at line 5 column 1\n") {
		t.Fatalf("stderr = %q", got)
	}
	if results[0].Stdout != nil && len(results[0].Stdout) != 0 {
		t.Errorf("stdout = %q", results[0].Stdout)
	}
}

func TestOctaveTimeout(t *testing.T) { octaveRunners(t, testOctaveTimeout) }

func testOctaveTimeout(t *testing.T, opts run.Options) {
	src := "```octave {#spin timeout=200ms}\nwhile true\nend\n```\n"
	start := time.Now()
	_, results := runDoc(t, src, opts)
	if r := results[0]; !r.TimedOut || r.Err == nil || !r.Failed() {
		t.Errorf("TimedOut %v, err %v, status %d", r.TimedOut, r.Err, r.Status)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("took %s", time.Since(start))
	}
}

func TestOctaveKill(t *testing.T) { octaveRunners(t, testOctaveKill) }

func testOctaveKill(t *testing.T, opts run.Options) {
	d, err := doc.Parse([]byte("```octave {#a}\nk = 7;\n```\n\n```octave {#spin}\nwhile true\nend\n```\n\n```octave {#b}\nexist('k')\n```\n"))
	if err != nil {
		t.Fatal(err)
	}
	opts.Dir = t.TempDir()
	s, err := run.NewSession(d, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if _, err := s.RunBlock(ctx, 0); err != nil {
		t.Fatal(err)
	}
	done := make(chan *run.Result)
	go func() {
		r, _ := s.RunBlock(ctx, 1)
		done <- r
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !s.Kill() {
		if time.Now().After(deadline) {
			t.Fatal("Kill found nothing running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case r := <-done:
		if !r.Failed() {
			t.Errorf("killed block didn't fail: %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Kill didn't stop the block")
	}
	// The workspace is a new one.
	r, err := s.RunBlock(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(r.Stdout); !strings.Contains(got, "ans = 0") {
		t.Errorf("after Kill, exist('k') printed %q", got)
	}
	if s.Kill() {
		t.Error("Kill with nothing running reported a block")
	}
}

func TestOctaveNotShell(t *testing.T) {
	b := &doc.Block{Lang: "octave", Attrs: doc.Attrs{}}
	if !run.Runnable(b) || run.UsesShell(b) {
		t.Errorf("Runnable %v, UsesShell %v", run.Runnable(b), run.UsesShell(b))
	}
	for _, attrs := range []string{"env=x", "tty", "background", "wd=sub", "out=screenshot"} {
		if _, err := doc.Parse([]byte("```octave {#a " + attrs + "}\nx = 1\n```\n")); err == nil {
			t.Errorf("%s: no error", attrs)
		}
	}
	for _, attrs := range []string{"out=markdown", "out=image:plots/a.png", "timeout=5s", "out=file"} {
		if _, err := doc.Parse([]byte("```octave {#a " + attrs + "}\nx = 1\n```\n")); err != nil {
			t.Errorf("%s: %v", attrs, err)
		}
	}
}

func TestOctaveMarkdownError(t *testing.T) { octaveRunners(t, testOctaveMarkdownError) }

func testOctaveMarkdownError(t *testing.T, opts run.Options) {
	src := "```octave {#a}\nprintf(\"hi\\n\");\nerror('boom');\n```\n"
	_, results := runDoc(t, src, opts)
	r := results[0]
	if got := string(r.Stdout); got != "```text\nhi\n```\n" {
		t.Errorf("stdout = %q", got)
	}
	if got := string(r.Stderr); !strings.HasPrefix(got, "error: boom\n") {
		t.Errorf("stderr = %q", got)
	}
}

func TestOctaveVarsAndGetenv(t *testing.T) { octaveRunners(t, testOctaveVarsAndGetenv) }

func testOctaveVarsAndGetenv(t *testing.T, opts run.Options) {
	src := "---\nmdsh:\n  env:\n    share: [GREETING]\n---\n" +
		"```octave {#calc out=text}\nx = 2.5 * 2\nname = [getenv('GREETING') ', ' getenv('MDSH_BLOCK')];\nsecret = getenv('HIDDEN')\n```\n\n" +
		"x is {{#calc/env(x)}}, name is {{#calc/env(name)}}, none is {{#calc/env(none)}}.\n"
	opts.Environ = []string{"PATH=" + os.Getenv("PATH"), "GREETING=hello", "HIDDEN=no"}
	d, results := runDoc(t, src, opts)
	r := results[0]
	if r.Failed() {
		t.Fatalf("calc failed: %v %s", r.Err, r.Stderr)
	}
	if got := string(r.Stdout); !strings.HasSuffix(got, "secret = \n") {
		t.Errorf("HIDDEN, which the front matter doesn't share, was readable: %q", got)
	}
	want := map[string]string{"x": "5", "name": "hello, calc", "none": ""}
	for k, v := range want {
		if r.Vars[k] != v {
			t.Errorf("Vars[%s] = %q, want %q", k, r.Vars[k], v)
		}
	}
	out := string(render.Markdown(d, results, render.Options{WriteBack: true}))
	if !strings.Contains(out, `x is {{#calc/env(x):"5"}}, name is {{#calc/env(name):"hello, calc"}}`) {
		t.Errorf("written back:\n%s", out)
	}
}
