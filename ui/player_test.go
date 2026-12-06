package ui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gdey/markdownshell/plugin"
)

// The window loads a plugin's player from the app only for a plugin
// allowed JavaScript, at the player's current hash, under a policy that
// lets it load nothing.
func TestServePlayer(t *testing.T) {
	src := t.TempDir()
	echo := filepath.Join("..", "plugin", "testdata", "echo")
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", filepath.Join(src, plugin.ModuleFile), ".")
	cmd.Dir = echo
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOFLAGS=-mod=mod", "GOWORK=off", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the echo plugin: %v\n%s", err, out)
	}
	mf, _ := os.ReadFile(filepath.Join(echo, plugin.ManifestFile))
	os.WriteFile(filepath.Join(src, plugin.ManifestFile), append(mf, "\n[needs]\njavascript = true\n"...), 0o644)
	os.WriteFile(filepath.Join(src, plugin.ReadmeFile), []byte("# echo\n"), 0o644)
	os.WriteFile(filepath.Join(src, plugin.PlayerFile), []byte(`document.body.textContent = "played"`), 0o644)
	root := t.TempDir()
	mg := &plugin.Manager{Dir: filepath.Join(root, "plugins"), Store: plugin.OpenStore(filepath.Join(root, "plugins.json"))}
	if _, err := mg.Install(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if _, err := mg.Enable("echo", nil); err != nil {
		t.Fatal(err)
	}
	h := plugin.New(plugin.Options{Dir: mg.Dir, Store: mg.Store})
	defer h.Close()
	a := &App{plugins: h}
	srv := a.assets(http.NotFoundHandler())
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	if w := get(plugin.PlayerPath + "echo/x"); w.Code != http.StatusNotFound {
		t.Errorf("served a player not allowed JavaScript: %d", w.Code)
	}
	if err := mg.Allow("echo", plugin.NeedJavaScript, true); err != nil {
		t.Fatal(err)
	}
	p, err := h.Player("echo")
	if err != nil {
		t.Fatal(err)
	}
	w := get(p.Path())
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `document.body.textContent = "played"`) {
		t.Fatalf("player: %d %s", w.Code, w.Body)
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.HasPrefix(csp, "default-src 'none'; script-src 'sha256-") || !strings.Contains(csp, "sandbox allow-scripts") {
		t.Errorf("policy: %s", csp)
	}
	if w := get(plugin.PlayerPath + "echo/0123"); w.Code != http.StatusNotFound {
		t.Errorf("served a player at another hash: %d", w.Code)
	}
	if w := get(plugin.PlayerPath + "../echo/" + p.Hash()); w.Code != http.StatusNotFound {
		t.Errorf("served a player by a path out of the folder: %d", w.Code)
	}
}

func TestCastStill(t *testing.T) {
	a := &App{}
	rec := "{\"version\": 2, \"width\": 20, \"height\": 3}\n[0.1, \"o\", \"one\"]\n"
	if got, err := a.CastStill(rec, 0); err != nil || !strings.HasPrefix(got, "data:image/png;base64,iVBOR") {
		t.Errorf("still: %.40q %v", got, err)
	}
	if _, err := a.CastStill("not a cast", 0); err == nil {
		t.Error("drew a still of no recording")
	}
	// No plugins, no player: recordings show stills.
	if p := a.CastPlayer(); p != nil {
		t.Errorf("player with no plugins: %+v", p)
	}
}
