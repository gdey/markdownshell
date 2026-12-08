package plugin

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/doc"
)

// cacheDir keeps compiled modules for every test's host, so each
// module is compiled once.
var cacheDir = func() string {
	d, err := os.MkdirTemp("", "mdsh-wazero-")
	if err != nil {
		panic(err)
	}
	return d
}()

func TestMain(m *testing.M) {
	code := m.Run()
	os.RemoveAll(cacheDir)
	os.Exit(code)
}

// echoWasm is testdata/echo built for wasip1, once per test run.
var (
	echoOnce sync.Once
	echoWasm []byte
	echoErr  error
)

// buildWasm builds the Go module in dir for wasip1.
func buildWasm(dir string) ([]byte, error) {
	tmp, err := os.MkdirTemp("", "mdsh-plugin-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	out := filepath.Join(tmp, ModuleFile)
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", out, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOFLAGS=-mod=mod", "GOWORK=off", "CGO_ENABLED=0")
	if msg, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("building %s: %v\n%s", dir, err, msg)
	}
	return os.ReadFile(out)
}

func echoModule(t *testing.T) []byte {
	t.Helper()
	echoOnce.Do(func() { echoWasm, echoErr = buildWasm(filepath.Join("testdata", "echo")) })
	if echoErr != nil {
		t.Fatal(echoErr)
	}
	return echoWasm
}

// echoSource writes the echo plugin's files into a new directory.
func echoSource(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	mf, err := os.ReadFile(filepath.Join("testdata", "echo", ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, ManifestFile), mf)
	write(t, filepath.Join(src, ModuleFile), echoModule(t))
	write(t, filepath.Join(src, ReadmeFile), []byte("# echo\n\nDraws an echo fence as its own text.\n"))
	return src
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// memLog keeps audit events.
type memLog struct {
	mu     sync.Mutex
	events []string
	fields []audit.Fields
}

func (l *memLog) Event(name string, f audit.Fields) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, name)
	l.fields = append(l.fields, f)
}

func (l *memLog) count(name string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, e := range l.events {
		if e == name {
			n++
		}
	}
	return n
}

func (l *memLog) last(name string) audit.Fields {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.events) - 1; i >= 0; i-- {
		if l.events[i] == name {
			return l.fields[i]
		}
	}
	return nil
}

// setup installs the echo plugin, enabled for echo, and returns a host
// for it.
func setup(t *testing.T) (*Host, *memLog, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "plugins")
	st := OpenStore(filepath.Join(root, "plugins.json"))
	if _, err := Install(context.Background(), dir, st, echoSource(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Enable("echo", []string{"echo"}); err != nil {
		t.Fatal(err)
	}
	log := &memLog{}
	h := New(Options{Dir: dir, Store: st, Log: log, Timeout: 3 * time.Second, CacheDir: cacheDir})
	t.Cleanup(func() { h.Close() })
	return h, log, dir
}

func fence(t *testing.T, lang, attrs, body string) (*doc.Document, *doc.Block) {
	t.Helper()
	info := lang
	if attrs != "" {
		info += " {" + attrs + "}"
	}
	d, err := doc.Parse([]byte("# t\n\n```" + info + "\n" + body + "\n```\n"))
	if err != nil {
		t.Fatal(err)
	}
	return d, d.Blocks[0]
}

func TestParseManifest(t *testing.T) {
	good := "name = \"d2\"\nabi = 1\nlangs = [\"d2\"]\noutputs = [\"image/svg+xml\", \"text/plain\"]\n[needs]\njavascript = true\n[[needs.attrs]]\nname = \"frame\"\nkind = \"int\"\n"
	m, err := ParseManifest([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if !m.Supported() || !slices.Equal(m.Asks(), []string{"javascript", "attrs"}) {
		t.Errorf("manifest %+v asks %v", m, m.Asks())
	}
	for name, src := range map[string]string{
		"bad name":     strings.Replace(good, `"d2"`, `"D2"`, 1),
		"reserved":     strings.Replace(good, `["d2"]`, `["sh"]`, 1),
		"no langs":     strings.Replace(good, `["d2"]`, `[]`, 1),
		"bad output":   strings.Replace(good, `"text/plain"`, `"text/javascript"`, 1),
		"unknown key":  good + "\nfoo = 1\n",
		"no abi":       strings.Replace(good, "abi = 1\n", "", 1),
		"writes id":    strings.Replace(good, `"frame"`, `"id"`, 1),
		"not toml":     "name = ",
		"lang with sp": strings.Replace(good, `["d2"]`, `["d 2"]`, 1),
	} {
		if _, err := ParseManifest([]byte(src)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	m, err = ParseManifest([]byte(strings.Replace(good, "abi = 1", "abi = 3", 1)))
	if err != nil || m.Supported() {
		t.Errorf("abi 3: err %v, supported %v", err, m.Supported())
	}
}

func TestStore(t *testing.T) {
	st := OpenStore(filepath.Join(t.TempDir(), "sub", "plugins.json"))
	if !st.Printouts() {
		t.Error("printouts off by default")
	}
	if _, err := st.Enable("a", []string{"x"}); err == nil {
		t.Error("enabled a plugin that isn't installed")
	}
	st.Record("a", map[string]string{"f": "1"})
	st.Record("b", map[string]string{"f": "2"})
	if g, _ := st.Grant("a"); g.Enabled || len(g.Langs) > 0 {
		t.Errorf("a new plugin is on: %+v", g)
	}
	st.Enable("a", []string{"x", "y"})
	took, err := st.Enable("b", []string{"y"})
	if err != nil || took["y"] != "a" {
		t.Errorf("took %v, %v", took, err)
	}
	if g, ok := st.For("y"); !ok || g.Name != "b" {
		t.Errorf("y is drawn by %+v", g)
	}
	if g, ok := st.For("x"); !ok || g.Name != "a" {
		t.Errorf("x is drawn by %+v", g)
	}
	st.Disable("a", []string{"x"})
	if g, _ := st.Grant("a"); g.Enabled {
		t.Errorf("a with no language is on: %+v", g)
	}
	if _, ok := st.For("x"); ok {
		t.Error("x still drawn")
	}
	if err := st.SetPrintouts(false); err != nil || st.Printouts() {
		t.Errorf("printouts: %v", err)
	}
	if err := st.Forget("b"); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Grant("b"); ok {
		t.Error("b kept")
	}
	info, err := os.Stat(st.path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("store mode: %v %v", info.Mode(), err)
	}
	os.WriteFile(st.path, []byte("{"), 0o600)
	if err := st.Record("c", nil); err == nil {
		t.Error("a broken store was started over")
	}
}

func TestInstall(t *testing.T) {
	src := echoSource(t)
	root := t.TempDir()
	dir := filepath.Join(root, "plugins")
	st := OpenStore(filepath.Join(root, "plugins.json"))

	in, err := Install(context.Background(), dir, st, src)
	if err != nil {
		t.Fatal(err)
	}
	if in.Manifest.Name != "echo" || in.Replaced || in.Dir != filepath.Join(dir, "echo") {
		t.Errorf("installed %+v", in)
	}
	g, ok := st.Grant("echo")
	if !ok || g.Enabled || len(g.Hashes) != 3 {
		t.Errorf("grant %+v", g)
	}

	// Archives, with the plugin in a folder, as zipping one makes.
	files := map[string][]byte{}
	for _, f := range []string{ManifestFile, ModuleFile, ReadmeFile} {
		files["echo/"+f], _ = os.ReadFile(filepath.Join(src, f))
	}
	zipPath := filepath.Join(t.TempDir(), "echo.zip")
	write(t, zipPath, zipOf(t, files))
	in, err = Install(context.Background(), dir, st, zipPath)
	if err != nil || !in.Replaced {
		t.Fatalf("zip: %+v %v", in, err)
	}
	tgzPath := filepath.Join(t.TempDir(), "echo.tar.gz")
	write(t, tgzPath, tgzOf(t, files))
	if _, err := Install(context.Background(), dir, st, tgzPath); err != nil {
		t.Fatalf("tgz: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "echo.old")); !os.IsNotExist(err) {
		t.Errorf("old copy left: %v", err)
	}

	// An entry outside the plugin is refused, and nothing is installed.
	bad := map[string][]byte{"../evil": []byte("x"), ManifestFile: files["echo/"+ManifestFile]}
	badPath := filepath.Join(t.TempDir(), "bad.zip")
	write(t, badPath, zipOf(t, bad))
	if _, err := Install(context.Background(), dir, st, badPath); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Errorf("../evil: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "evil")); !os.IsNotExist(err) {
		t.Error("../evil written")
	}

	// A folder with a link in it is refused.
	linked := echoSource(t)
	if err := os.Symlink("/etc/passwd", filepath.Join(linked, "passwd")); err == nil {
		if _, err := Install(context.Background(), dir, st, linked); err == nil {
			t.Error("installed a plugin with a link")
		}
	}

	// No module.
	noMod := t.TempDir()
	write(t, filepath.Join(noMod, ManifestFile), files["echo/"+ManifestFile])
	if _, err := Install(context.Background(), dir, st, noMod); err == nil {
		t.Error("installed a plugin with no module")
	}

	// No README, or an empty one.
	for _, readme := range [][]byte{nil, {}} {
		noReadme := echoSource(t)
		os.Remove(filepath.Join(noReadme, ReadmeFile))
		if readme != nil {
			write(t, filepath.Join(noReadme, ReadmeFile), readme)
		}
		if _, err := Install(context.Background(), dir, st, noReadme); err == nil || !strings.Contains(err.Error(), "no "+ReadmeFile) {
			t.Errorf("installed a plugin with no README (%v): %v", readme != nil, err)
		}
	}

	// Nothing left behind but the plugin.
	es, _ := os.ReadDir(dir)
	if len(es) != 1 || es[0].Name() != "echo" {
		var names []string
		for _, e := range es {
			names = append(names, e.Name())
		}
		t.Errorf("plugin folder holds %v", names)
	}

	if err := Remove(dir, st, "echo"); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Grant("echo"); ok {
		t.Error("grant kept")
	}
	if err := Remove(dir, st, "echo"); err == nil {
		t.Error("removed twice")
	}
	if err := Remove(dir, st, "../x"); err == nil {
		t.Error("removed ../x")
	}
}

func zipOf(t *testing.T, files map[string][]byte) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, name := range slices.Sorted(mapsKeys(files)) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(files[name])
	}
	zw.Close()
	return b.Bytes()
}

func tgzOf(t *testing.T, files map[string][]byte) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, name := range slices.Sorted(mapsKeys(files)) {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(files[name])), Typeflag: tar.TypeReg})
		tw.Write(files[name])
	}
	tw.Close()
	gz.Close()
	return b.Bytes()
}

func mapsKeys(m map[string][]byte) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

func TestRenderTypes(t *testing.T) {
	h, log, _ := setup(t)
	for _, typ := range []string{HTML, SVG, PNG, Markdown, ANSI, Text} {
		d, b := fence(t, "echo", "#pic note=hi", "hello")
		r, err := h.Render(context.Background(), d, b, []string{typ, Text}, Look{})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		if r.Type != typ || r.Plugin != "echo" || r.Note != "hi" || !slices.Equal(r.Copies, []string{"hello"}) {
			t.Errorf("%s: %+v", typ, r)
		}
		switch typ {
		case PNG:
			if !bytes.HasPrefix(r.Data, []byte("\x89PNG")) || !bytes.Equal(r.Dark, r.Data) {
				t.Errorf("png: %q", r.Data[:8])
			}
		case SVG:
			if !strings.Contains(string(r.Data), "hello") || !strings.Contains(string(r.Dark), "dark") {
				t.Errorf("svg: %s / %s", r.Data, r.Dark)
			}
		case Text:
			if string(r.Data) != "drawn: hello\n" || r.Dark != nil {
				t.Errorf("text: %q %q", r.Data, r.Dark)
			}
		}
	}
	if n := log.count("plugin.load"); n != 1 {
		t.Errorf("%d loads", n)
	}
	if n := log.count("plugin.render"); n != 6 {
		t.Errorf("%d renders", n)
	}
	f := log.last("plugin.render")
	if f["plugin"] != "echo" || f["block"] != "pic" || f["lang"] != "echo" || f["type"] != Text {
		t.Errorf("render event %v", f)
	}

	// The same fence again comes from the cache, and isn't logged.
	d, b := fence(t, "echo", "#pic note=hi", "hello")
	if _, err := h.Render(context.Background(), d, b, []string{Text}, Look{}); err != nil {
		t.Fatal(err)
	}
	if n := log.count("plugin.render"); n != 6 {
		t.Errorf("a cached render was logged: %d", n)
	}
}

func TestRenderRequest(t *testing.T) {
	h, _, _ := setup(t)
	d, b := fence(t, "echo", "#pic a=1", "probe")
	r, err := h.Render(context.Background(), d, b, []string{Text}, Look{})
	if err != nil {
		t.Fatal(err)
	}
	// No files, no environment, no arguments, and a clock that isn't
	// the real one.
	notNow := fmt.Sprintf("year=%d\n", time.Now().Year())
	if want := "file=true\ndir=true\nenv=0\nargs=0\n"; !strings.HasPrefix(string(r.Data), want) || strings.HasSuffix(string(r.Data), notNow) {
		t.Errorf("probe:\n%s", r.Data)
	}
}

func TestNotHanded(t *testing.T) {
	h, log, _ := setup(t)
	h.opts.Store.Enable("echo", []string{"echo2"})
	for name, c := range map[string][3]string{
		"secret":     {"echo", "secret", "hello"},
		"include":    {"echo", "<include file=x.txt", ""},
		"not on":     {"other", "", "hello"},
		"no type":    {"echo", "", "hello"},
		"reserved":   {"sh", "", "echo hi"},
		"second off": {"echo3", "", "x"},
	} {
		d, b := fence(t, c[0], c[1], c[2])
		want := []string{Text}
		if name == "no type" {
			want = []string{"image/gif"}
		}
		if _, err := h.Render(context.Background(), d, b, want, Look{}); !errors.Is(err, ErrNone) {
			t.Errorf("%s: %v", name, err)
		}
	}
	d, b := fence(t, "echo2", "", "x")
	if _, err := h.Render(context.Background(), d, b, []string{Text}, Look{}); err != nil {
		t.Errorf("echo2: %v", err)
	}
	if !h.Draws("echo2") || h.Draws("other") {
		t.Error("Draws")
	}
	var nilHost *Host
	if _, err := nilHost.Render(context.Background(), d, b, []string{Text}, Look{}); !errors.Is(err, ErrNone) {
		t.Errorf("nil host: %v", err)
	}
	if log.count("plugin.fault") != 0 {
		t.Error("a fence not handed was a fault")
	}
}

func TestFaults(t *testing.T) {
	h, log, _ := setup(t)
	for body, reason := range map[string]string{
		"exit 3":    Exited,
		"panic":     Exited,
		"loop":      TimedOut,
		"oom":       OutOfMemory,
		"bad":       BadResponse,
		"wrongtype": BadResponse,
		"big":       TooMuch,
		"badpng":    BadResponse,
	} {
		d, b := fence(t, "echo", "#f", body)
		want := []string{Text}
		if body == "badpng" {
			want = []string{PNG}
		}
		_, err := h.Render(context.Background(), d, b, want, Look{})
		var f *Fault
		if !errors.As(err, &f) || f.Reason != reason || f.Plugin != "echo" {
			t.Errorf("%s: %v, want a %s fault", body, err, reason)
			continue
		}
		if body == "exit 3" && f.Note != "exited with status 3: giving up as asked" {
			t.Errorf("exit note %q", f.Note)
		}
	}
	if n := log.count("plugin.fault"); n != 8 {
		t.Errorf("%d faults logged", n)
	}
	// The plugin is still used after its faults.
	d, b := fence(t, "echo", "", "fine")
	if _, err := h.Render(context.Background(), d, b, []string{Text}, Look{}); err != nil {
		t.Errorf("after faults: %v", err)
	}
	// Too large isn't handed over.
	d, b = fence(t, "echo", "", strings.Repeat("x", MaxBody+1))
	var f *Fault
	if _, err := h.Render(context.Background(), d, b, []string{Text}, Look{}); !errors.As(err, &f) || f.Reason != TooLarge {
		t.Errorf("too large: %v", err)
	}
}

func TestTrap(t *testing.T) {
	// (module (func (export "_start") unreachable))
	wasm := []byte{0, 'a', 's', 'm', 1, 0, 0, 0,
		1, 4, 1, 0x60, 0, 0,
		3, 2, 1, 0,
		7, 10, 1, 6, '_', 's', 't', 'a', 'r', 't', 0, 0,
		10, 5, 1, 3, 0, 0, 0x0b}
	root := t.TempDir()
	src := t.TempDir()
	write(t, filepath.Join(src, ManifestFile), []byte("name = \"trap\"\nabi = 1\nlangs = [\"trap\"]\noutputs = [\"text/plain\"]\n"))
	write(t, filepath.Join(src, ModuleFile), wasm)
	write(t, filepath.Join(src, ReadmeFile), []byte("# test\n"))
	st := OpenStore(filepath.Join(root, "plugins.json"))
	dir := filepath.Join(root, "plugins")
	if _, err := Install(context.Background(), dir, st, src); err != nil {
		t.Fatal(err)
	}
	st.Enable("trap", []string{"trap"})
	h := New(Options{Dir: dir, Store: st})
	defer h.Close()
	d, b := fence(t, "trap", "", "x")
	var f *Fault
	if _, err := h.Render(context.Background(), d, b, []string{Text}, Look{}); !errors.As(err, &f) || f.Reason != Trap {
		t.Errorf("unreachable: %v", err)
	}
}

func TestChangedOnDisk(t *testing.T) {
	h, log, dir := setup(t)
	write(t, filepath.Join(dir, "echo", "extra.txt"), []byte("new"))
	d, b := fence(t, "echo", "", "x")
	_, err := h.Render(context.Background(), d, b, []string{Text}, Look{})
	var f *Fault
	if !errors.As(err, &f) || f.Reason != NotLoaded || !strings.Contains(f.Note, "changed") {
		t.Fatalf("changed: %v", err)
	}
	if log.count("plugin.fault") != 0 || log.count("plugin.load") != 0 {
		t.Error("a plugin not loaded was logged as loaded or a fault")
	}
	// Re-approving loads it, with its grants taken back.
	hashes, _ := Hash(filepath.Join(dir, "echo"))
	if _, err := h.Store().Reapprove("echo", hashes); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Render(context.Background(), d, b, []string{Text}, Look{}); err != nil {
		t.Errorf("re-approved: %v", err)
	}

	// The module changed, same size or not: not loaded.
	mod := filepath.Join(dir, "echo", ModuleFile)
	data, _ := os.ReadFile(mod)
	data[len(data)-1] ^= 1
	write(t, mod, data)
	h2 := New(Options{Dir: dir, Store: h.Store(), CacheDir: cacheDir})
	defer h2.Close()
	if _, err := h2.Render(context.Background(), d, b, []string{Text}, Look{}); !errors.As(err, &f) || f.Reason != NotLoaded {
		t.Errorf("module changed: %v", err)
	}
}

func TestEvents(t *testing.T) {
	h, log, _ := setup(t)
	d, b := fence(t, "echo", "#ev", "events 25")
	if _, err := h.Render(context.Background(), d, b, []string{Text}, Look{}); err != nil {
		t.Fatal(err)
	}
	if n := log.count("plugin.event"); n != MaxEvents {
		t.Errorf("%d events logged", n)
	}
	f := log.last("plugin.event")
	if f["name"] != "echo.drew" || f["plugin"] != "echo" || f["block"] != "ev" {
		t.Errorf("event %v", f)
	}
	if _, ok := f["actor"]; ok {
		t.Error("a plugin set actor")
	}
	r := log.last("plugin.refused")
	if r["what"] != "event" || r["dropped"] != 6 {
		t.Errorf("refused %v", r)
	}
}

func TestAuditLogJSON(t *testing.T) {
	// The host's events go to an audit.Log as they are.
	var b bytes.Buffer
	l := audit.New(&b)
	_, _, dir := setup(t)
	st := OpenStore(filepath.Join(filepath.Dir(dir), "plugins.json"))
	h := New(Options{Dir: dir, Store: st, Log: l, CacheDir: cacheDir})
	defer h.Close()
	d, blk := fence(t, "echo", "#a", "x")
	if _, err := h.Render(context.Background(), d, blk, []string{Text}, Look{}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("log:\n%s", b.String())
	}
	var e map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &e); err != nil || e["event"] != "plugin.render" {
		t.Errorf("%s: %v", lines[1], err)
	}
}

// The example plugin builds, installs and draws what each surface asks
// for.
// barsWasm is examples/plugins/bars built for wasip1, once per run.
var (
	barsOnce sync.Once
	barsWasm []byte
	barsErr  error
)

// barsSource writes the bars example's files into a new directory.
func barsSource(t *testing.T) string {
	t.Helper()
	ex := filepath.Join("..", "examples", "plugins", "bars")
	barsOnce.Do(func() { barsWasm, barsErr = buildWasm(ex) })
	if barsErr != nil {
		t.Fatal(barsErr)
	}
	src := t.TempDir()
	mf, _ := os.ReadFile(filepath.Join(ex, ManifestFile))
	write(t, filepath.Join(src, ManifestFile), mf)
	write(t, filepath.Join(src, ModuleFile), barsWasm)
	write(t, filepath.Join(src, ReadmeFile), []byte("# test\n"))
	return src
}

func TestBarsExample(t *testing.T) {
	src := barsSource(t)
	root := t.TempDir()
	st := OpenStore(filepath.Join(root, "plugins.json"))
	dir := filepath.Join(root, "plugins")
	if _, err := Install(context.Background(), dir, st, src); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Enable("bars", []string{"bars"}); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Dir: dir, Store: st, CacheDir: cacheDir})
	defer h.Close()
	d, b := fence(t, "bars", "", "build 42\ntest 118\nnot a bar")
	for _, c := range []struct {
		want []string
		typ  string
		has  string
	}{
		{WantHTML, SVG, "<svg"},
		{WantPDF, PNG, "\x89PNG"},
		{WantTUI, PNG, "\x89PNG"},
		{WantTerminal, ANSI, "\x1b[38;2;"},
		{WantPlain, Text, "test  █"},
	} {
		r, err := h.Render(context.Background(), d, b, c.want, Look{Width: 80})
		if err != nil {
			t.Fatalf("%v: %v", c.want, err)
		}
		if r.Type != c.typ || !strings.Contains(string(r.Data), c.has) || !strings.Contains(r.Note, "left out") {
			t.Errorf("%v: %s %q, note %q", c.want, r.Type, r.Data[:min(len(r.Data), 40)], r.Note)
		}
	}
}

// TestKill lists a render in its own process while it runs, and kills
// it as the Processes tab does; another file's host sees neither.
func TestKill(t *testing.T) {
	h, _, _ := setup(t)
	other := h.WithLog(nil)
	d, b := fence(t, "echo", "#slow", "loop")
	done := make(chan error, 1)
	go func() {
		_, err := h.Render(context.Background(), d, b, []string{Text}, Look{})
		done <- err
	}()
	var r []Running
	for deadline := time.Now().Add(20 * time.Second); len(r) == 0; {
		if time.Now().After(deadline) {
			t.Fatal("the render never showed as running")
		}
		time.Sleep(10 * time.Millisecond)
		r = h.Running()
	}
	if r[0].Plugin != "echo" || r[0].Lang != "echo" || r[0].Block != "slow" || r[0].PID == 0 {
		t.Errorf("running: %+v", r[0])
	}
	if len(other.Running()) != 0 || other.Kill(r[0].PID) {
		t.Error("another file's host saw or killed the render")
	}
	if !h.Kill(r[0].PID) {
		t.Fatal("Kill found nothing")
	}
	var f *Fault
	if err := <-done; !errors.As(err, &f) || f.Reason != Killed {
		t.Errorf("killed render: %v", err)
	}
	if len(h.Running()) != 0 {
		t.Error("still running after it was killed")
	}
}

func TestReadme(t *testing.T) {
	root := t.TempDir()
	st := OpenStore(filepath.Join(root, "plugins.json"))
	dir := filepath.Join(root, "plugins")
	if _, err := Install(context.Background(), dir, st, echoSource(t)); err != nil {
		t.Fatal(err)
	}
	if got, err := Readme(dir, st, "echo"); err != nil || !strings.HasPrefix(string(got), "# echo\n") {
		t.Errorf("readme: %q %v", got, err)
	}
	if ins, _ := List(dir, st); len(ins) != 1 || !ins[0].Readme {
		t.Errorf("list: %+v", ins)
	}
	if _, err := Readme(dir, st, "nope"); err == nil {
		t.Error("a README for a plugin not installed")
	}
	// Changed since it was approved: not shown.
	write(t, filepath.Join(dir, "echo", ReadmeFile), []byte("# echo\n\nNow it asks for everything.\n"))
	if _, err := Readme(dir, st, "echo"); !errors.Is(err, ErrChanged) {
		t.Errorf("changed readme: %v", err)
	}
	// Installed before READMEs were required: none to show, and it
	// still loads.
	g, _ := st.Grant("echo")
	os.Remove(filepath.Join(dir, "echo", ReadmeFile))
	delete(g.Hashes, ReadmeFile)
	if err := st.Record("echo", g.Hashes); err != nil {
		t.Fatal(err)
	}
	if _, err := Readme(dir, st, "echo"); err == nil || !strings.Contains(err.Error(), "without a README.md") {
		t.Errorf("no readme: %v", err)
	}
	if ins, _ := List(dir, st); ins[0].Readme || ins[0].Status == StatusBroken || ins[0].Status == StatusChanged {
		t.Errorf("old plugin: %+v", ins[0])
	}
}

// TestReadmeHTML draws a README: markdown, cleaned HTML, fences as
// code, only the plugin's own approved images, links as written.
func TestReadmeHTML(t *testing.T) {
	src := echoSource(t)
	png := []byte("\x89PNG\r\n\x1a\nfake")
	write(t, filepath.Join(src, "docs", "shot.png"), png)
	write(t, filepath.Join(src, "notes.txt"), []byte("not a picture"))
	write(t, filepath.Join(src, ReadmeFile), []byte("# echo\n\nSee [the site](https://example.com/echo) and **this**.\n\n"+
		"![shot](docs/shot.png) ![far](https://example.com/x.png) ![up](../secret.png) ![text](notes.txt) ![gone](missing.png)\n\n"+
		"<img src=\"./docs/shot.png\" alt=\"raw\" onerror=\"alert(1)\"><script>alert(2)</script>\n\n"+
		"```echo\nnot drawn\n```\n\n[bad](javascript:alert(3))\n"))
	root := t.TempDir()
	st := OpenStore(filepath.Join(root, "plugins.json"))
	dir := filepath.Join(root, "plugins")
	if _, err := Install(context.Background(), dir, st, src); err != nil {
		t.Fatal(err)
	}
	got, err := ReadmeHTML(dir, st, "echo")
	if err != nil {
		t.Fatal(err)
	}
	h := string(got)
	data := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	for _, want := range []string{
		"<h1>echo</h1>", `<a href="https://example.com/echo">the site</a>`, "<strong>this</strong>",
		`<img alt="shot" src="` + data + `">`, `<img alt="raw" src="` + data + `">`,
		"[far]", "[up]", "[text]", "[gone]",
		"<pre><code", "not drawn",
	} {
		if !strings.Contains(h, want) {
			t.Errorf("no %q in\n%s", want, h)
		}
	}
	for _, bad := range []string{`src="https://example.com/x.png"`, "<script", "onerror", "alert(2)", "javascript:"} {
		if strings.Contains(h, bad) {
			t.Errorf("%q in\n%s", bad, h)
		}
	}
	// An image changed since it was approved isn't shown.
	write(t, filepath.Join(dir, "echo", "docs", "shot.png"), []byte("\x89PNG changed"))
	if got, _ := ReadmeHTML(dir, st, "echo"); strings.Contains(string(got), "data:image/png") {
		t.Errorf("a changed image was shown:\n%s", got)
	}
	for src, ok := range map[string]bool{"a.png": true, "./d/a.png": true, "d/../a.png": true, "../a.png": false, "/a.png": false, "https://x/a.png": false, "a.png?x": false, `d\a.png`: false, "": false} {
		if _, got := readmeFile(src); got != ok {
			t.Errorf("readmeFile(%q) = %v", src, got)
		}
	}
}
