package plugin

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gdey/markdownshell/audit"
)

// A plugin that needs JavaScript ships a player: player.js, and
// player.css if it wants one, beside its module. mdsh-gui and --serve
// run it in a sandboxed frame, when the user allowed it, and hand it the
// rendering by postMessage; see docs/plugins/design.md, "JavaScript".
const (
	PlayerFile  = "player.js"
	PlayerStyle = "player.css"
)

// The needs a plugin can ask for and the user can grant, as Grant.Allow
// and Manifest.Asks name them.
const (
	// NeedJavaScript runs the plugin's player.
	NeedJavaScript = "javascript"
	// NeedClipboard lets the player put text on the clipboard without
	// the user pressing a button of mdsh's.
	NeedClipboard = "clipboard"
	// NeedAttrs lets the player write the attributes its manifest
	// declares on its own block.
	NeedAttrs = "attrs"
	// NeedMenu lets the player put items in the window's right-click
	// menu over its frame. Only a player mdsh carries gets it, for now.
	NeedMenu = "menu"
	// NeedFocus lets the player take the focus back when its frame is
	// drawn again, as after its own set-attrs, if its frame had it. Only
	// a player mdsh carries gets it, for now.
	NeedFocus = "focus"
	// NeedControl lets the player fill in the values of the controls it
	// draws, which blocks run with (docs/plugins/controls.md).
	NeedControl = "control"
	// NeedRun lets a run plugin run the blocks of the languages it is
	// enabled for (docs/plugins/octave.md). Nothing allows it but the
	// user: not an install, and not mdsh for a plugin it carries.
	NeedRun = "run"
)

// AllNeeds are the needs there are, in the order Settings shows them.
var AllNeeds = []string{NeedJavaScript, NeedClipboard, NeedAttrs, NeedMenu, NeedFocus, NeedControl, NeedRun}

// BundledOnly are the needs only a player mdsh vouches for (Trusted), as mdsh
// installed it, is given, however they are allowed: a plugin the user
// installed may ask, and be allowed, but the window doesn't honour
// them (docs/plugins/design.md, "Menus and focus").
var BundledOnly = []string{NeedMenu, NeedFocus}

// MaxPlayer is the most a player's script and style may be, together.
const MaxPlayer = 4 << 20

// PlayerPath is where the window loads a player's frame from:
// PlayerPath + name + "/" + the script's hash.
const PlayerPath = "/plugin-player/"

// Player is a plugin's player, as verified.
type Player struct {
	Plugin string
	JS     []byte
	CSS    []byte
	// Attrs are the attributes it may write, when the user allowed
	// attrs; Clipboard whether it may write the clipboard itself.
	Attrs     []string
	Clipboard bool
	// Bundled is a player mdsh carries, as mdsh installed it: the
	// window may draw it in the page with its own code.
	Bundled bool
	// Trusted is a player mdsh vouches for, bundled or signed by a key
	// mdsh carries (Store.Trusted): the window takes asks from it that
	// it takes from no other player (docs/plugins/design.md, "cast as a
	// plugin"), and hands it secret controls.
	Trusted bool
	// Menu and Focus say the window takes its menu and focus asks: it
	// asks for each, the user allowed it, and it is Trusted.
	Menu, Focus bool
	// Control says the window takes its set-value: it draws controls,
	// asks for control, and the user allowed it.
	Control bool
	// Settings are the user's settings for the plugin, as a render
	// gets them, for init.
	Settings map[string]any
}

// Hash is the player's address: the script's and style's SHA-256, so
// a frame loaded before the plugin changed doesn't load the new one.
func (p *Player) Hash() string {
	h := sha256.New()
	h.Write([]byte(lookScript))
	h.Write([]byte{0})
	h.Write(p.JS)
	h.Write([]byte{0})
	h.Write(p.CSS)
	return fmt.Sprintf("%x", h.Sum(nil))[:32]
}

// Path is where the window loads p's frame.
func (p *Player) Path() string { return PlayerPath + p.Plugin + "/" + p.Hash() }

func cspHash(b []byte) string {
	sum := sha256.Sum256(b)
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// CSP is the frame's policy: it runs mdsh's look script and the
// player's script, by their hashes, and loads nothing from anywhere,
// with an opaque origin. Styles may be inline, as the window's own
// are, since a library such as xterm.js writes <style> elements as it
// draws: with nothing to load and no way out of the frame but mdsh's
// bridge, a style can change only how the frame looks.
func (p *Player) CSP() string {
	return "default-src 'none'; script-src " + cspHash([]byte(lookScript)) + " " + cspHash(p.JS) + "; style-src 'unsafe-inline'" +
		"; img-src data: blob:; media-src data: blob:; font-src data:; base-uri 'none'; form-action 'none'; sandbox allow-scripts"
}

// lookScript runs in the frame before the player's script: it sets
// the window's look as CSS variables on the frame's root, from init
// and each look after, so player.css draws in the window's colours and
// fonts with var(--mdsh-fg) and the like and needs no script for it.
// It also sets data-scheme ("light" or "dark") and color-scheme on the
// root. Its listener is added first, so the variables are set before
// the player's own listener hears the same message.
const lookScript = `"use strict";addEventListener("message",(e)=>{` +
	`const m=e.data;if(e.source!==parent||!m||m.mdsh!==1)return;` +
	`const l=m.type==="init"?m.look:m.type==="look"?m:null;if(!l||typeof l!=="object")return;` +
	`const r=document.documentElement,s=r.style;r.dataset.scheme=l.dark?"dark":"light";s.colorScheme=r.dataset.scheme;` +
	`for(const[k,v]of Object.entries(l.colors||{}))if(/^[a-z0-9-]+$/.test(k)&&typeof v==="string")s.setProperty("--mdsh-"+k,v);` +
	`if(typeof l.font==="string")s.setProperty("--mdsh-font",l.font);` +
	`if(typeof l.code==="string")s.setProperty("--mdsh-font-code",l.code);` +
	`if(typeof l.size==="number")s.setProperty("--mdsh-size",l.size+"px");});`

// Page is the frame's document. The script and style are inline, so
// the frame needs nothing else; the policy rides on the response's
// header too, which the server sets from CSP.
func (p *Player) Page() []byte {
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html><head><meta charset=\"utf-8\">")
	// A meta policy can't sandbox (the header and the frame's own
	// sandbox attribute do), and says so in the console if asked to.
	meta := strings.TrimSuffix(p.CSP(), "; sandbox allow-scripts")
	b.WriteString(`<meta http-equiv="Content-Security-Policy" content="` + html.EscapeString(meta) + `">`)
	b.WriteString("<title>" + html.EscapeString(p.Plugin) + "</title>")
	if len(p.CSS) > 0 {
		b.WriteString("<style>")
		b.Write(p.CSS)
		b.WriteString("</style>")
	}
	b.WriteString("</head><body><script>" + lookScript + "</script><script>")
	b.Write(p.JS)
	b.WriteString("</script></body></html>\n")
	return []byte(b.String())
}

// ErrNoPlayer is a plugin with no player to run: it needs no
// JavaScript, the user didn't allow it, or it is off.
var ErrNoPlayer = errors.New("no player")

// Player is the player of the plugin name, if it is on, asks for
// JavaScript, the user allowed it, and its files are as approved.
func (h *Host) Player(name string) (*Player, error) {
	if h == nil {
		return nil, ErrNoPlayer
	}
	g, ok := h.opts.Store.Grant(name)
	if !ok || !g.Enabled || !slices.Contains(g.Allow, NeedJavaScript) {
		return nil, ErrNoPlayer
	}
	dir := filepath.Join(h.opts.Dir, name)
	l := h.load(g)
	if l.err != nil {
		return nil, l.err
	}
	m := l.m
	var err error
	if !m.Needs.JavaScript {
		return nil, ErrNoPlayer
	}
	p := &Player{Plugin: name}
	if p.JS, err = readVerified(dir, PlayerFile, g); err != nil {
		return nil, err
	}
	if g.Hashes[PlayerStyle] != "" {
		if p.CSS, err = readVerified(dir, PlayerStyle, g); err != nil {
			return nil, err
		}
	}
	// The page holds them inline, so neither may end its own element.
	if bytes.Contains(bytes.ToLower(p.JS), []byte("</script")) || bytes.Contains(bytes.ToLower(p.CSS), []byte("</style")) {
		return nil, fmt.Errorf("its %s or %s ends its own element early (</script or </style)", PlayerFile, PlayerStyle)
	}
	if len(p.JS)+len(p.CSS) > MaxPlayer {
		return nil, fmt.Errorf("its player is over %d MiB", MaxPlayer>>20)
	}
	p.Clipboard = m.Needs.Clipboard && slices.Contains(g.Allow, NeedClipboard)
	p.Bundled = h.opts.Store.IsBundled(name)
	p.Trusted = h.opts.Store.Trusted(name)
	p.Menu = p.Trusted && m.Needs.Menu && slices.Contains(g.Allow, NeedMenu)
	p.Focus = p.Trusted && m.Needs.Focus && slices.Contains(g.Allow, NeedFocus)
	p.Control = m.Needs.Control && slices.Contains(g.Allow, NeedControl)
	p.Settings = m.Values(g.Settings)
	if slices.Contains(g.Allow, NeedAttrs) {
		for _, a := range m.Needs.Attrs {
			p.Attrs = append(p.Attrs, a.Name)
		}
	}
	return p, nil
}

// readVerified reads file from a plugin's dir, checked against the
// hash g recorded for it.
func readVerified(dir, file string, g Grant) ([]byte, error) {
	want := g.Hashes[file]
	if want == "" {
		return nil, fmt.Errorf("it has no %s", file)
	}
	data, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return nil, err
	}
	if hashOf(data) != want {
		return nil, ErrChanged
	}
	return data, nil
}

// Allow grants name need, or takes it back, and logs which.
func (mg *Manager) Allow(name, need string, on bool) error {
	g, err := mg.grant(name)
	if err != nil {
		return err
	}
	m, _, err := Verify(filepath.Join(mg.Dir, name), g)
	if err != nil {
		return fmt.Errorf("%s can't be changed: %w", name, err)
	}
	if !slices.Contains(m.Asks(), need) {
		return fmt.Errorf("%s doesn't ask for %s; it asks for %v", name, need, m.Asks())
	}
	if slices.Contains(g.Allow, need) == on {
		return nil
	}
	if err := mg.Store.setAllow(name, need, on); err != nil {
		return err
	}
	ev := EventGrant
	if !on {
		ev = EventRevoke
	}
	mg.event(ev, audit.Fields{FieldPlugin: name, audit.FieldWhat: need, audit.FieldBy: mg.By})
	return nil
}

// WantsJavaScript reports whether the plugin name asks for JavaScript
// that the user hasn't allowed, so a surface can say so.
func (h *Host) WantsJavaScript(name string) bool {
	if h == nil {
		return false
	}
	g, ok := h.opts.Store.Grant(name)
	if !ok || slices.Contains(g.Allow, NeedJavaScript) {
		return false
	}
	l := h.load(g)
	return l.err == nil && l.m.Needs.JavaScript
}

// PlayerEvent logs one of a player's own events, as plugin.event,
// within the limits a render's events keep to.
func (h *Host) PlayerEvent(plugin, block string, e Event) {
	if h != nil {
		h.pluginEvents(plugin, block, []Event{e})
	}
}

// Refused logs that the player of plugin asked for what, which it
// isn't allowed.
func (h *Host) Refused(plugin, what string) {
	if h != nil {
		h.event(EventRefused, audit.Fields{FieldPlugin: plugin, audit.FieldWhat: what, FieldDropped: 1})
	}
}
