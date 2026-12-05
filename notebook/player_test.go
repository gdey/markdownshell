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

// playerHost installs plugin/testdata/echo with a player, as a plugin
// that asks for JavaScript and to write frame=, on for echo, with both
// allowed.
func playerHost(t *testing.T) *plugin.Host {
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
	mf = append(mf, "\n[needs]\njavascript = true\nattrs = [{name = \"frame\", kind = \"int\"}]\n"...)
	os.WriteFile(filepath.Join(src, plugin.ManifestFile), mf, 0o644)
	os.WriteFile(filepath.Join(src, plugin.ReadmeFile), []byte("# echo\n"), 0o644)
	os.WriteFile(filepath.Join(src, plugin.PlayerFile), []byte(`parent.postMessage({mdsh: 1, type: "ready"}, "*");`), 0o644)
	root := t.TempDir()
	mg := &plugin.Manager{Dir: filepath.Join(root, "plugins"), Store: plugin.OpenStore(filepath.Join(root, "plugins.json"))}
	if _, err := mg.Install(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if _, err := mg.Enable("echo", []string{"echo"}); err != nil {
		t.Fatal(err)
	}
	for _, need := range []string{plugin.NeedJavaScript, plugin.NeedAttrs} {
		if err := mg.Allow("echo", need, true); err != nil {
			t.Fatal(err)
		}
	}
	h := plugin.New(plugin.Options{Dir: mg.Dir, Store: mg.Store, CacheDir: pluginCache, Timeout: 10 * time.Second})
	t.Cleanup(func() { h.Close() })
	return h
}

func TestPlayerFrame(t *testing.T) {
	h := playerHost(t)
	events := NewEventLog(nil)
	drawn := make(chan struct{}, 8)
	file := write(t, "# P\n\n```echo {#pic}\nhello\n```\n")
	n, err := Open(file, Options{Plugins: h, Events: events, OnEvent: func(e Event) {
		if e.Kind == KindDrawn {
			drawn <- struct{}{}
		}
	}})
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
		`<iframe class="plugin-player" sandbox="allow-scripts" src="/plugin-player/echo/`,
		`data-attrs="frame"`,
		`data-init="`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
	if strings.Contains(got, "data-clipboard") {
		t.Error("clipboard granted without being allowed")
	}

	if err := n.SetPluginAttrs("echo", "echo", "hello\n", map[string]string{"frame": "3"}); err != nil {
		t.Fatal(err)
	}
	if src := n.d.Src; !strings.Contains(string(src), "```echo {#pic frame=3}") {
		t.Errorf("frame not written:\n%s", src)
	}
	if err := n.SetPluginAttrs("echo", "echo", "hello\n", map[string]string{"depends": "x"}); err == nil {
		t.Error("wrote an attribute the manifest doesn't declare")
	}
	if err := n.SetPluginAttrs("echo", "other", "hello\n", map[string]string{"frame": "1"}); err == nil {
		t.Error("wrote on a fence the plugin doesn't draw")
	}
	refused := false
	for _, e := range events.List() {
		if e.Event == plugin.EventRefused {
			refused = true
		}
	}
	if !refused {
		t.Error("no plugin.refused for the attribute it may not write")
	}
}
