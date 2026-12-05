package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// playerSetup installs the echo module as "player", a plugin that
// needs JavaScript, the clipboard and the frame attribute, and turns it
// on for "play".
func playerSetup(t *testing.T) (*Host, *Manager, *memLog) {
	t.Helper()
	src := t.TempDir()
	write(t, filepath.Join(src, ManifestFile), []byte(`name = "player"
version = "1.0.0"
abi = 1
langs = ["play"]
outputs = ["text/plain"]

[needs]
javascript = true
clipboard = true
attrs = [{name = "frame", kind = "int", help = "the frame shown"}]
menu = true

[[settings]]
name = "speed"
kind = "int"
default = 2
`))
	write(t, filepath.Join(src, ModuleFile), echoModule(t))
	write(t, filepath.Join(src, ReadmeFile), []byte("# test\n"))
	write(t, filepath.Join(src, PlayerFile), []byte(`parent.postMessage({mdsh: 1, type: "height", px: 40}, "*");`))
	write(t, filepath.Join(src, PlayerStyle), []byte(`body { margin: 0 }`))
	root := t.TempDir()
	log := &memLog{}
	mg := &Manager{Dir: filepath.Join(root, "plugins"), Store: OpenStore(filepath.Join(root, "plugins.json")), Log: log, By: BySettings}
	if _, err := mg.Install(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if _, err := mg.Enable("player", nil); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Dir: mg.Dir, Store: mg.Store, CacheDir: cacheDir})
	t.Cleanup(func() { h.Close() })
	return h, mg, log
}

func TestPlayer(t *testing.T) {
	h, mg, log := playerSetup(t)
	if _, err := h.Player("player"); !errors.Is(err, ErrNoPlayer) {
		t.Fatalf("a player ran before JavaScript was allowed: %v", err)
	}
	if err := mg.Allow("player", NeedJavaScript, true); err != nil {
		t.Fatal(err)
	}
	if f := log.last(EventGrant); f["what"] != NeedJavaScript || f["by"] != BySettings {
		t.Errorf("grant event: %v", f)
	}
	p, err := h.Player("player")
	if err != nil {
		t.Fatal(err)
	}
	if p.Clipboard || len(p.Attrs) != 0 {
		t.Errorf("granted what wasn't allowed: %+v", p)
	}
	// menu is for a player mdsh carries: allowed, this one still
	// doesn't get it.
	if err := mg.Allow("player", NeedMenu, true); err != nil {
		t.Fatal(err)
	}
	if p, _ := h.Player("player"); p.Menu || p.Bundled {
		t.Errorf("an installed player got the menu: %+v", p)
	}
	if p.Settings["speed"] != 2 {
		t.Errorf("settings: %v", p.Settings)
	}
	if err := mg.Set("player", "speed", "3"); err != nil {
		t.Fatal(err)
	}
	if p, _ := h.Player("player"); p.Settings["speed"] != 3 {
		t.Errorf("settings after setting speed: %v", p.Settings)
	}
	page := string(p.Page())
	for _, want := range []string{
		"<script>parent.postMessage(",
		"<style>body { margin: 0 }</style>",
		"default-src 'none'; script-src 'sha256-",
		"sandbox allow-scripts",
	} {
		if !strings.Contains(page, want) && !strings.Contains(p.CSP(), want) {
			t.Errorf("no %q in the page or its policy:\n%s", want, page)
		}
	}
	// mdsh's look script runs first, by a hash of its own.
	if !strings.Contains(p.CSP(), cspHash([]byte(lookScript))+" "+cspHash(p.JS)) {
		t.Errorf("policy doesn't run the look script then the player: %s", p.CSP())
	}
	if l, j := strings.Index(page, lookScript), strings.Index(page, "parent.postMessage("); l < 0 || l > j {
		t.Errorf("look script missing or after the player:\n%s", page)
	}
	// Styles are inline-allowed; the meta policy leaves out sandbox,
	// which only the header can set.
	if head, _, _ := strings.Cut(page, "<title>"); !strings.Contains(p.CSP(), "style-src 'unsafe-inline';") || strings.Contains(head, "sandbox") {
		t.Errorf("styles or meta policy:\n%s", page)
	}
	if p.Bundled {
		t.Error("an installed player is marked bundled")
	}
	if !strings.HasPrefix(p.Path(), PlayerPath+"player/") {
		t.Errorf("path %s", p.Path())
	}

	mg.Allow("player", NeedClipboard, true)
	mg.Allow("player", NeedAttrs, true)
	if p, _ = h.Player("player"); !p.Clipboard || len(p.Attrs) != 1 || p.Attrs[0] != "frame" {
		t.Errorf("after allowing clipboard and attrs: %+v", p)
	}
	if err := mg.Allow("player", "network", true); err == nil {
		t.Error("allowed a need it doesn't ask for")
	}
	if err := mg.Allow("player", NeedJavaScript, false); err != nil {
		t.Fatal(err)
	}
	if f := log.last(EventRevoke); f["what"] != NeedJavaScript {
		t.Errorf("revoke event: %v", f)
	}
	if _, err := h.Player("player"); !errors.Is(err, ErrNoPlayer) {
		t.Errorf("a player ran after JavaScript was taken back: %v", err)
	}

	// A player changed on disk doesn't run, and approving it again
	// takes back what was allowed.
	mg.Allow("player", NeedJavaScript, true)
	os.WriteFile(filepath.Join(mg.Dir, "player", PlayerFile), []byte(`alert(1)`), 0o600)
	if _, err := h.Player("player"); err == nil {
		t.Error("a changed player ran")
	}
	if _, _, err := mg.Approve("player"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Player("player"); !errors.Is(err, ErrNoPlayer) {
		t.Errorf("approving it again kept JavaScript allowed: %v", err)
	}
	if in, _ := List(mg.Dir, mg.Store); len(in) != 1 || len(in[0].Asks) != 4 || len(in[0].Allowed) != 0 {
		t.Errorf("list: %+v", in)
	}

	// A player that would end its own element in the page doesn't run.
	os.WriteFile(filepath.Join(mg.Dir, "player", PlayerFile), []byte(`x = "</SCRIPT><script>alert(1)"`), 0o600)
	if _, _, err := mg.Approve("player"); err != nil {
		t.Fatal(err)
	}
	mg.Allow("player", NeedJavaScript, true)
	if _, err := h.Player("player"); err == nil || !strings.Contains(err.Error(), "</script") {
		t.Errorf("a player holding </script ran: %v", err)
	}
}
