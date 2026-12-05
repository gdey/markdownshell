package notebook

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdey/markdownshell/plugin"
)

// echoHost installs plugin/testdata/echo, enabled for echo, and returns
// a host for it.
func echoHost(t *testing.T) *plugin.Host {
	t.Helper()
	src := t.TempDir()
	echo := filepath.Join("..", "plugin", "testdata", "echo")
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", filepath.Join(src, plugin.ModuleFile), ".")
	cmd.Dir = echo
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOFLAGS=-mod=mod", "GOWORK=off", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the echo plugin: %v\n%s", err, out)
	}
	mf, _ := os.ReadFile(filepath.Join(echo, plugin.ManifestFile))
	os.WriteFile(filepath.Join(src, plugin.ManifestFile), mf, 0o644)
	os.WriteFile(filepath.Join(src, plugin.ReadmeFile), []byte("# echo\n"), 0o644)
	root := t.TempDir()
	st := plugin.OpenStore(filepath.Join(root, "plugins.json"))
	dir := filepath.Join(root, "plugins")
	if _, err := plugin.Install(context.Background(), dir, st, src); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Enable("echo", []string{"echo"}); err != nil {
		t.Fatal(err)
	}
	h := plugin.New(plugin.Options{Dir: dir, Store: st, CacheDir: pluginCache, Timeout: time.Second})
	t.Cleanup(func() { h.Close() })
	return h
}

func TestPluginFences(t *testing.T) {
	h := echoHost(t)
	events := NewEventLog(nil)
	drawn := make(chan struct{}, 8)
	n, err := Open(write(t, "# P\n\n```echo {#pic}\nhello\n```\n\n```echo {secret}\nhidden\n```\n\n```echo\nexit 5\n```\n\n```other\nplain\n```\n"), Options{
		Plugins: h,
		Events:  events,
		OnEvent: func(e Event) {
			if e.Kind == KindDrawn {
				drawn <- struct{}{}
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	html := func() string {
		var b strings.Builder
		for _, c := range n.Cells() {
			b.WriteString(c.HTML)
		}
		return b.String()
	}
	// The first layout compiles the plugin, which can take longer than
	// a layout waits: the window is told when each fence is drawn.
	deadline := time.After(drawLimit)
	for strings.Contains(html(), "Drawing with echo…") {
		select {
		case <-drawn:
		case <-deadline:
			t.Fatal("never drawn")
		}
	}
	got := html()
	for _, want := range []string{
		`<figure class="diagram" data-lang="echo" data-plugin="echo"><div class="diagram-image"><div class="plugin-html light"><p>hello</p></div><div class="plugin-html dark"><p>dark hello</p></div></div>`,
		`<code class="language-echo">hello`,
		`<p class="diagram-note">echo: exited with status 5: giving up as asked</p>`,
		`<code class="language-echo">hidden`,
		`<code class="language-other">plain`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
	if strings.Contains(got, "<script") || strings.Contains(got, "onclick") || strings.Contains(got, `class="x"`) {
		t.Errorf("not cleaned:\n%s", got)
	}
	if strings.Count(got, `data-plugin="echo"`) != 3 {
		t.Errorf("want three echo figures, the secret one too, as code:\n%s", got)
	}
	var names []string
	for _, e := range events.List() {
		names = append(names, e.Event)
	}
	if all := strings.Join(names, " "); !strings.Contains(all, "plugin.load") || !strings.Contains(all, "plugin.render") || !strings.Contains(all, "plugin.fault") {
		t.Errorf("events: %s", all)
	}
}

// A fence that takes longer than the layout waits shows as code saying
// so, and the window is told when it is drawn.
func TestPluginFenceLate(t *testing.T) {
	h := echoHost(t)
	was := drawWait
	drawWait = 10 * time.Millisecond
	defer func() { drawWait = was }()
	drawn := make(chan struct{}, 1)
	n, err := Open(write(t, "```echo\nloop\n```\n"), Options{
		Plugins: h,
		OnEvent: func(e Event) {
			if e.Kind == KindDrawn {
				drawn <- struct{}{}
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	html := func() string {
		var b strings.Builder
		for _, c := range n.Cells() {
			b.WriteString(c.HTML)
		}
		return b.String()
	}
	if got := html(); !strings.Contains(got, "Drawing with echo…") {
		t.Errorf("first layout:\n%s", got)
	}
	// Compiling the plugin comes before its 1s and isn't bounded by it:
	// on a busy runner that alone can take many seconds.
	select {
	case <-drawn:
	case <-time.After(drawLimit):
		t.Fatal("never told it was drawn")
	}
	if got := html(); !strings.Contains(got, "echo: timed out after 1s") {
		t.Errorf("after:\n%s", got)
	}
}
