package plugin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/pluginabi"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// Limits on a render. Rendering runs on open, on every fence a document
// holds, with input the document controls.
const (
	// Timeout is how long one render may take.
	Timeout = pluginabi.Timeout
	// MemoryPages caps an instance's memory: 4096 pages of 64 KiB, 256
	// MiB.
	MemoryPages = pluginabi.MemoryPages
	// MaxBody is the largest fence handed to a plugin.
	MaxBody = pluginabi.MaxBody
	// MaxResponse is the most a plugin may write on stdout.
	MaxResponse = pluginabi.MaxResponse
	// MaxStderr is how much of its stderr is kept.
	MaxStderr = pluginabi.MaxStderr
	// MaxEvents is how many of its own events one render may log, and
	// MaxEventBytes how large each one's fields may be, as JSON.
	MaxEvents     = pluginabi.MaxEvents
	MaxEventBytes = pluginabi.MaxEventBytes
	// cacheEntries bounds the render cache.
	cacheEntries = 512
)

// Fault reasons.
const (
	Trap        = "trap"
	TimedOut    = "timeout"
	OutOfMemory = "memory"
	TooMuch     = "output"
	Exited      = "exit"
	BadResponse = "bad-response"
	// Killed is a render killed from the Processes tab.
	Killed = "killed"
	// NotLoaded is a plugin that can't be loaded: changed on disk,
	// gone, or for a newer mdsh. It isn't logged as a fault.
	NotLoaded = "not-loaded"
	// TooLarge is a fence over MaxBody. It isn't handed to the plugin,
	// or logged.
	TooLarge = "too-large"
)

// ErrNone is Render's error when no plugin draws the fence: no plugin
// is enabled for its language, it is a fence mdsh never hands to one,
// or its plugin can't produce anything the surface shows. The fence is
// shown as code, with nothing said.
var ErrNone = errors.New("no plugin draws this fence")

// ErrChanged is a plugin whose files are not the ones approved.
var ErrChanged = errors.New("changed on disk since it was approved")

// Fault is a render that failed. The fence shows as code, with the
// fault's note under it.
type Fault struct {
	Plugin string
	Reason string
	Note   string
}

func (f *Fault) Error() string { return f.Plugin + ": " + f.Note }

// Rendering is a plugin's drawing of one fence.
type Rendering struct {
	Plugin string
	Type   string
	// Data is the rendering, and Dark the same for the dark look: the
	// bytes of a picture, decoded, or the text.
	Data, Dark []byte
	Note       string
	Copies     []string
}

// Logger gets audit events. *audit.Log is one.
type Logger interface {
	Event(event string, f audit.Fields)
}

// Options set up a Host.
type Options struct {
	// Dir is the plugin directory; Store its grants.
	Dir   string
	Store *Store
	// Log gets the host's audit events. Nil logs nothing.
	Log Logger
	// CacheDir is where compiled modules are kept between runs. Empty
	// keeps them in a folder of the host's own until it is closed, as
	// each render's process compiles the module again from it.
	CacheDir string
	// Timeout overrides the Timeout limit, for tests.
	Timeout time.Duration
	// Exec is the program a render runs in: one that imports this
	// package, whose init runs the render. Empty is this process's own
	// executable.
	Exec string
}

// Host loads plugins and renders fences with them. A nil *Host draws
// nothing. It is safe to use from more than one goroutine.
type Host struct {
	*core
	log Logger

	// loads are the plugins whose plugin.load this host has logged.
	loadMu sync.Mutex
	loads  map[string]bool
}

// core is what hosts made by WithLog share: the runtime, the compiled
// plugins and the cache.
type core struct {
	opts Options

	mu     sync.Mutex
	rt     wazero.Runtime
	loaded map[string]*loaded
	cache  map[string]cached
	order  []string
	closed bool
	// tmpCache is the cache folder the host made, removed on Close.
	tmpCache string
	// running are the renders going on, by their process's pid.
	running map[int]*running
}

type cached struct {
	r   *Rendering
	err error
}

// loaded is a plugin compiled and ready, or why it isn't.
type loaded struct {
	name string
	// id names its approved files, for the cache.
	id   string
	m    Manifest
	wasm []byte
	err  error
	// run holds renders to one at a time.
	run sync.Mutex
	ms  int64
}

// New returns a host for the plugins in opts.Dir that opts.Store
// enabled.
func New(opts Options) *Host {
	if opts.Timeout == 0 {
		opts.Timeout = Timeout
	}
	c := &core{opts: opts, loaded: map[string]*loaded{}, cache: map[string]cached{}}
	if opts.CacheDir == "" {
		if dir, err := os.MkdirTemp("", "mdsh-wazero-"); err == nil {
			c.opts.CacheDir, c.tmpCache = dir, dir
		}
	}
	return &Host{core: c, log: opts.Log}
}

// WithLog returns a host that shares h's compiled plugins and cache but
// logs to log, as each open file in mdsh-gui logs to its own Events.
// Closing either closes both.
func (h *Host) WithLog(log Logger) *Host {
	if h == nil {
		return nil
	}
	return &Host{core: h.core, log: log}
}

// Default returns a host for the user's plugins, logging to log, or nil
// when there is no config folder.
func Default(log Logger) *Host {
	dir, err1 := Dir()
	path, err2 := StorePath()
	if err1 != nil || err2 != nil {
		return nil
	}
	st := OpenStore(path)
	if AutoBundle {
		autoBundled.Do(func() {
			if err := InstallBundled(dir, st, log); err != nil {
				fmt.Fprintln(os.Stderr, "mdsh:", err)
			}
		})
	}
	cache := ""
	if c, err := os.UserCacheDir(); err == nil {
		cache = filepath.Join(c, "mdsh", "wazero")
	}
	return New(Options{Dir: dir, Store: st, Log: log, CacheDir: cache})
}

// Store is the host's store.
func (h *Host) Store() *Store {
	if h == nil {
		return nil
	}
	return h.opts.Store
}

// Close frees the compiled modules. The host draws nothing after it.
func (h *Host) Close() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.tmpCache != "" {
		defer os.RemoveAll(h.tmpCache)
	}
	if h.rt == nil {
		return nil
	}
	return h.rt.Close(context.Background())
}

// Draws reports whether an enabled plugin renders lang, without loading
// it.
func (h *Host) Draws(lang string) bool {
	if h == nil {
		return false
	}
	_, ok := h.opts.Store.For(lang)
	return ok
}

// Handed reports whether mdsh hands b to a plugin at all: never a block
// marked secret, an include, or a language mdsh runs or reads itself.
func Handed(b *doc.Block) bool {
	return !b.Attrs.Has("secret") && !b.IsInclude() && !slices.Contains(Reserved, b.Lang)
}

// Render draws b, a fence of d, with the plugin enabled for its
// language, as the first of want, the types the surface can show, best
// first, that the plugin produces. It returns ErrNone when no plugin
// draws b, and a *Fault when its plugin failed.
func (h *Host) Render(ctx context.Context, d *doc.Document, b *doc.Block, want []string, look Look) (*Rendering, error) {
	if h == nil || !Handed(b) {
		return nil, ErrNone
	}
	g, ok := h.opts.Store.For(b.Lang)
	if !ok {
		return nil, ErrNone
	}
	p := h.load(g)
	if p.err != nil {
		return nil, &Fault{Plugin: g.Name, Reason: NotLoaded, Note: p.err.Error()}
	}
	var types []string
	for _, t := range want {
		if slices.Contains(p.m.Outputs, t) && !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	want = types
	if len(want) == 0 {
		return nil, ErrNone
	}
	if len(b.Body) > MaxBody {
		return nil, &Fault{Plugin: p.name, Reason: TooLarge, Note: fmt.Sprintf("not drawn: the fence is over %d MiB", MaxBody>>20)}
	}
	attrs := maps.Clone(map[string]string(b.Attrs))
	if attrs == nil {
		attrs = map[string]string{}
	}
	// The id is in ID; doc keeps it under "#".
	delete(attrs, "#")
	req := Request{V: ABI, Lang: b.Lang, ID: b.ID, Name: d.Label(b), Body: b.Body, Attrs: attrs, Want: want, Look: look, Settings: p.m.Values(g.Settings)}
	key := cacheKey(p.id, req)
	if c, ok := h.cached(key); ok {
		return c.r, c.err
	}
	r, err := h.render(ctx, p, req)
	if ctx.Err() != nil {
		// Cancelled from outside: not the plugin's doing, and not
		// worth keeping.
		return r, err
	}
	h.keep(key, cached{r, err})
	return r, err
}

func cacheKey(id string, req Request) string {
	src, _ := json.Marshal(req)
	return id + ":" + hashOf(src)
}

func (h *Host) cached(key string) (cached, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.cache[key]
	return c, ok
}

func (h *Host) keep(key string, c cached) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.cache[key]; ok {
		return
	}
	h.cache[key] = c
	h.order = append(h.order, key)
	if len(h.order) > cacheEntries {
		delete(h.cache, h.order[0])
		h.order = h.order[1:]
	}
}

// load returns g's plugin, compiling it the first time, or again if
// its grant changed.
func (h *Host) load(g Grant) *loaded {
	id := grantID(g)
	h.mu.Lock()
	defer h.mu.Unlock()
	if p, ok := h.loaded[g.Name]; ok && p.id == id {
		return p
	}
	p := &loaded{name: g.Name, id: id}
	h.loaded[g.Name] = p
	if h.closed {
		p.err = errors.New("closed")
		return p
	}
	start := time.Now()
	m, wasm, err := Verify(filepath.Join(h.opts.Dir, g.Name), g)
	if err != nil {
		p.err = err
		return p
	}
	p.m, p.wasm = m, wasm
	if wasm == nil {
		// A plugin with no module draws nothing for Render to ask.
		p.ms = time.Since(start).Milliseconds()
		return p
	}
	if h.rt == nil {
		h.rt = h.newRuntime()
	}
	// Compiled here to check it and fill the cache; each render's
	// child compiles it again, from the cache when there is one.
	if mod, err := h.rt.CompileModule(context.Background(), wasm); err != nil {
		p.err = err
	} else {
		mod.Close(context.Background())
	}
	p.ms = time.Since(start).Milliseconds()
	return p
}

func (h *Host) newRuntime() wazero.Runtime {
	ctx := context.Background()
	cfg := wazero.NewRuntimeConfig().WithMemoryLimitPages(MemoryPages)
	if h.opts.CacheDir != "" {
		if c, err := wazero.NewCompilationCacheWithDir(h.opts.CacheDir); err == nil {
			cfg = cfg.WithCompilationCache(c)
		}
	}
	rt := wazero.NewRuntimeWithConfig(ctx, cfg)
	wasi_snapshot_preview1.MustInstantiate(ctx, rt)
	return rt
}

// grantID names the files g approved.
func grantID(g Grant) string {
	keys := slices.Sorted(maps.Keys(g.Hashes))
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "=" + g.Hashes[k] + "\n")
	}
	return g.Name + "@" + hashOf([]byte(b.String()))[:16]
}

// Verify checks that the plugin in dir is the one g approved and that
// this mdsh speaks its abi, and returns its manifest and module, as
// read for the check: what is compiled is what was hashed.
func Verify(dir string, g Grant) (Manifest, []byte, error) {
	var m Manifest
	hashes, err := Hash(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return m, nil, errors.New("not found in the plugin folder")
		}
		return m, nil, fmt.Errorf("%w: %v", ErrChanged, err)
	}
	if !maps.Equal(hashes, g.Hashes) {
		return m, nil, ErrChanged
	}
	mf, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return m, nil, err
	}
	if hashOf(mf) != g.Hashes[ManifestFile] {
		return m, nil, ErrChanged
	}
	if m, err = ParseManifest(mf); err != nil {
		return m, nil, err
	}
	// A plugin that draws only controls, and nothing elsewhere, has
	// no module.
	var wasm []byte
	if m.NeedsModule() || g.Hashes[ModuleFile] != "" {
		if wasm, err = os.ReadFile(filepath.Join(dir, ModuleFile)); err != nil {
			return m, nil, err
		}
		if hashOf(wasm) != g.Hashes[ModuleFile] {
			return m, nil, ErrChanged
		}
	}
	if m.Name != g.Name {
		return m, nil, fmt.Errorf("its manifest names it %q", m.Name)
	}
	if !m.Supported() {
		return m, nil, fmt.Errorf("needs a newer mdsh (abi %d; this mdsh speaks %d)", m.ABI, ABI)
	}
	return m, wasm, nil
}

// render runs p on req once.
func (h *Host) render(ctx context.Context, p *loaded, req Request) (*Rendering, error) {
	p.run.Lock()
	defer p.run.Unlock()
	if h.firstUse(p.name) {
		g, _ := h.opts.Store.Grant(p.name)
		h.event(EventLoad, audit.Fields{FieldPlugin: p.name, audit.FieldVersion: p.m.Version, FieldHashes: g.Hashes, FieldLangs: g.Langs, audit.FieldMs: p.ms})
	}
	in, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	res, err := h.runChild(ctx, h.opts.Timeout, Running{Plugin: p.name, Lang: req.Lang, Block: req.Name}, p.wasm, in)
	ms := time.Since(start).Milliseconds()
	fault := func(reason, note string) (*Rendering, error) {
		f := &Fault{Plugin: p.name, Reason: reason, Note: note}
		h.event(EventFault, audit.Fields{FieldPlugin: p.name, audit.FieldBlock: req.ID, audit.FieldReason: reason, FieldNote: note})
		return nil, f
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	switch {
	case errors.Is(err, errTimedOut):
		return fault(TimedOut, fmt.Sprintf("timed out after %s", h.opts.Timeout))
	case errors.Is(err, errSlowStart):
		return fault(TimedOut, fmt.Sprintf("its process took over %s to start", startLimit))
	case errors.Is(err, errKilled):
		return fault(Killed, "killed from the Processes tab")
	case err != nil:
		return fault(Trap, "crashed: "+firstLine(err.Error()))
	case res.Over:
		return fault(TooMuch, fmt.Sprintf("wrote more than %d MiB", MaxResponse>>20))
	case res.Exit != nil || res.Err != "":
		switch {
		case strings.Contains(res.Stderr, "out of memory") || strings.Contains(res.Err, "out of memory"):
			return fault(OutOfMemory, fmt.Sprintf("ran out of memory (%d MiB)", MemoryPages*64>>10))
		case res.Exit != nil:
			note := fmt.Sprintf("exited with status %d", *res.Exit)
			if last := lastLine(res.Stderr); last != "" {
				note += ": " + last
			}
			return fault(Exited, note)
		default:
			return fault(Trap, "crashed: "+firstLine(res.Err))
		}
	}
	var resp Response
	dec := json.NewDecoder(bytes.NewReader(res.Stdout))
	if err := dec.Decode(&resp); err != nil {
		return fault(BadResponse, "wrote no response mdsh can read: "+firstLine(err.Error()))
	}
	if !slices.Contains(req.Want, resp.Type) {
		return fault(BadResponse, fmt.Sprintf("returned %q, which wasn't asked for", resp.Type))
	}
	r := &Rendering{Plugin: p.name, Type: resp.Type, Note: resp.Note, Copies: resp.Copies}
	if r.Data, err = decode(resp.Type, resp.Data); err != nil {
		return fault(BadResponse, "data: "+err.Error())
	}
	if resp.Dark != "" {
		if r.Dark, err = decode(resp.Type, resp.Dark); err != nil {
			return fault(BadResponse, "dark: "+err.Error())
		}
	}
	if r.Dark == nil && isPicture(resp.Type) {
		r.Dark = r.Data
	}
	h.event(EventRender, audit.Fields{FieldPlugin: p.name, audit.FieldBlock: req.ID, FieldLang: req.Lang, FieldType: resp.Type, audit.FieldMs: ms, FieldBytes: len(res.Stdout)})
	h.pluginEvents(p.name, req.ID, resp.Events)
	return r, nil
}

func isPicture(t string) bool { return t == SVG || t == PNG || t == HTML }

func decode(typ, data string) ([]byte, error) {
	if typ != PNG {
		return []byte(data), nil
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(b, []byte("\x89PNG")) {
		return nil, errors.New("not a PNG")
	}
	return b, nil
}

// eventNameRE is what a plugin's own event may be called.
var eventNameRE = regexp.MustCompile(pluginabi.EventNamePattern)

// reservedFields are the event fields a plugin's own can't set.
var reservedFields = pluginabi.ReservedFields

// pluginEvents logs a render's own events as plugin.event, named
// <plugin>.<name>, keeping to the limits and dropping the rest with one
// plugin.refused.
func (h *Host) pluginEvents(plugin, block string, events []Event) {
	dropped := 0
	for i, e := range events {
		if i >= MaxEvents || !eventNameRE.MatchString(e.Name) || !flat(e.Fields) {
			dropped++
			continue
		}
		f := audit.Fields{}
		for k, v := range e.Fields {
			if !slices.Contains(reservedFields, k) {
				f[k] = v
			}
		}
		f[FieldPlugin], f[audit.FieldBlock], f[audit.FieldName] = plugin, block, plugin+"."+e.Name
		h.event(EventEvent, f)
	}
	if dropped > 0 {
		h.event(EventRefused, audit.Fields{FieldPlugin: plugin, audit.FieldBlock: block, audit.FieldWhat: "event", FieldDropped: dropped})
	}
}

// flat reports whether fields holds only strings, numbers and booleans,
// in at most MaxEventBytes of JSON.
func flat(fields map[string]any) bool {
	for _, v := range fields {
		switch v.(type) {
		case string, float64, bool:
		default:
			return false
		}
	}
	src, err := json.Marshal(fields)
	return err == nil && len(src) <= MaxEventBytes
}

func (h *Host) event(name string, f audit.Fields) {
	if h.log != nil {
		h.log.Event(name, f)
	}
}

// firstUse reports whether this is h's first render with plugin.
func (h *Host) firstUse(plugin string) bool {
	h.loadMu.Lock()
	defer h.loadMu.Unlock()
	if h.loads[plugin] {
		return false
	}
	if h.loads == nil {
		h.loads = map[string]bool{}
	}
	h.loads[plugin] = true
	return true
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// capped keeps what is written up to max. Past it, it fails the write,
// or with drop, keeps nothing more and says it all went.
type capped struct {
	bytes.Buffer
	max  int
	drop bool
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := c.max - c.Len()
	if len(p) <= room {
		return c.Buffer.Write(p)
	}
	c.over = true
	if room > 0 {
		c.Buffer.Write(p[:room])
	}
	if c.drop {
		return len(p), nil
	}
	return 0, errors.New("output limit")
}
