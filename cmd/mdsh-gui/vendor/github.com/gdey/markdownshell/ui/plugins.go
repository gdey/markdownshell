package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/png"
	"slices"
	"strings"
	"unicode"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/termrec"
)

// tabsLog logs an event to every open file's Events: a change in
// Settings › Plugins changes what each of them draws.
type tabsLog struct{ a *App }

func (l tabsLog) Event(event string, f audit.Fields) {
	l.a.mu.Lock()
	tabs := make([]*docTab, 0, len(l.a.tabs))
	for _, t := range l.a.tabs {
		tabs = append(tabs, t)
	}
	l.a.mu.Unlock()
	for _, t := range tabs {
		t.eventLog().Event(event, f)
	}
}

// pluginManager makes Settings › Plugins' changes.
func (a *App) pluginManager() (*plugin.Manager, error) {
	if a.plugins == nil {
		return nil, errors.New("plugins need a config folder, and there is none")
	}
	return plugin.DefaultManager(tabsLog{a}, plugin.BySettings)
}

// redrawPlugins has every open file drawn again, after a change to what
// plugins draw.
func (a *App) redrawPlugins() {
	a.mu.Lock()
	tabs := make([]*docTab, 0, len(a.tabs))
	for _, t := range a.tabs {
		tabs = append(tabs, t)
	}
	a.mu.Unlock()
	for _, t := range tabs {
		// The controls plugins draw may have changed, and with them
		// which fences are inputs.
		t.mu.Lock()
		n := t.n
		t.mu.Unlock()
		if n != nil {
			_, _ = n.SyncControls()
		}
		t.emit(EmitBlock, notebook.Event{Kind: notebook.KindDrawn, Block: -1})
	}
}

// Plugins lists the installed plugins, for Settings › Plugins.
func (a *App) Plugins() ([]plugin.Info, error) {
	mg, err := a.pluginManager()
	if err != nil {
		return nil, err
	}
	return plugin.List(mg.Dir, mg.Store)
}

// PluginPrintouts is whether mdsh's printout draws fences with plugins.
func (a *App) PluginPrintouts() bool {
	if a.plugins == nil {
		return false
	}
	return a.plugins.Store().Printouts()
}

// SetPluginPrintouts turns drawing fences with plugins in mdsh's
// printout on or off.
func (a *App) SetPluginPrintouts(on bool) error {
	mg, err := a.pluginManager()
	if err != nil {
		return err
	}
	return mg.Store.SetPrintouts(on)
}

// InstallPlugin installs the plugin at src, a folder, a .zip or .tar.gz
// of one, or an http(s) URL of either. It is off until a language is
// turned on.
func (a *App) InstallPlugin(ctx context.Context, src string) (plugin.Info, error) {
	mg, err := a.pluginManager()
	if err != nil {
		return plugin.Info{}, err
	}
	in, err := mg.Install(ctx, src)
	if err != nil {
		return plugin.Info{}, err
	}
	a.redrawPlugins()
	list, err := plugin.List(mg.Dir, mg.Store)
	if i := slices.IndexFunc(list, func(p plugin.Info) bool { return p.Name == in.Manifest.Name }); i >= 0 {
		return list[i], err
	}
	return plugin.Info{}, err
}

// SetPluginLang turns drawing lang with the plugin name on or off. On
// takes lang from any plugin that drew it, which it returns.
func (a *App) SetPluginLang(name, lang string, on bool) (took string, err error) {
	mg, err := a.pluginManager()
	if err != nil {
		return "", err
	}
	if on {
		t, err := mg.Enable(name, []string{lang})
		if err != nil {
			return "", err
		}
		took = t[lang]
	} else if _, err := mg.Disable(name, []string{lang}); err != nil {
		return "", err
	}
	a.redrawPlugins()
	return took, nil
}

// ApprovePlugin approves a plugin whose files changed on disk as they
// are now, taking back what it was granted.
func (a *App) ApprovePlugin(name string) error {
	mg, err := a.pluginManager()
	if err != nil {
		return err
	}
	if _, _, err := mg.Approve(name); err != nil {
		return err
	}
	a.redrawPlugins()
	return nil
}

// SetPluginSetting sets the plugin name's setting key to value, as
// text: "true" or "false" for a bool, digits for an int. Every open
// file draws its fences again with it.
func (a *App) SetPluginSetting(name, key, value string) error {
	mg, err := a.pluginManager()
	if err != nil {
		return err
	}
	if err := mg.Set(name, key, value); err != nil {
		return err
	}
	a.redrawPlugins()
	return nil
}

// ResetPluginSetting puts the plugin name's setting key back to its
// default.
func (a *App) ResetPluginSetting(name, key string) error {
	mg, err := a.pluginManager()
	if err != nil {
		return err
	}
	if err := mg.Reset(name, key); err != nil {
		return err
	}
	a.redrawPlugins()
	return nil
}

// RemovePlugin deletes a plugin.
func (a *App) RemovePlugin(name string) error {
	mg, err := a.pluginManager()
	if err != nil {
		return err
	}
	if err := mg.Remove(name); err != nil {
		return err
	}
	a.redrawPlugins()
	return nil
}

// CastPlayer is the player that plays recordings: that of the plugin
// drawing cast fences, when it has one the user allowed to run. The
// window plays a tty block's recording, and a linked .cast file, in it
// as it plays a cast fence.
type CastPlayer struct {
	Plugin    string   `json:"plugin"`
	Path      string   `json:"path"`
	Clipboard bool     `json:"clipboard"`
	Attrs     []string `json:"attrs"`
	// Trusted is a player mdsh vouches for: see plugin.Player.
	Trusted bool `json:"trusted"`
	// Menu and Focus say the window takes its menu and focus asks.
	Menu  bool `json:"menu"`
	Focus bool `json:"focus"`
	// Settings are the user's settings for the plugin, for init.
	Settings map[string]any `json:"settings"`
}

// CastPlayer is the player recordings play in, or nil when no plugin
// draws cast fences with a player allowed to run: a recording then
// shows a still frame (CastStill).
func (a *App) CastPlayer() *CastPlayer {
	if a.plugins == nil {
		return nil
	}
	g, ok := a.plugins.Store().For("cast")
	if !ok {
		return nil
	}
	p, err := a.plugins.Player(g.Name)
	if err != nil {
		return nil
	}
	return &CastPlayer{Plugin: p.Plugin, Path: p.Path(), Clipboard: p.Clipboard, Attrs: slices.Clone(p.Attrs), Trusted: p.Trusted, Menu: p.Menu, Focus: p.Focus, Settings: p.Settings}
}

// CastStill is frame n of cast, an asciicast v2 recording, counting
// from 1 (0 for the last), as a PNG data: URL: what a recording shows
// with no player to play it.
func (a *App) CastStill(cast string, n int) (string, error) {
	rec, err := termrec.ReadCast(strings.NewReader(cast))
	if err != nil {
		return "", err
	}
	img, err := termrec.Still(rec, n)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes()), nil
}

// PluginReadme is the plugin name's README.md as it was approved, as
// HTML for Settings › Plugins to show: drawn and cleaned, with only the
// plugin's own images (plugin.ReadmeHTML). Its links are the window's
// to ask about before OpenURL opens one.
func (a *App) PluginReadme(name string) (string, error) {
	mg, err := a.pluginManager()
	if err != nil {
		return "", err
	}
	data, err := plugin.ReadmeHTML(mg.Dir, mg.Store, name)
	return string(data), err
}

// AllowPlugin grants the plugin name need (plugin.NeedJavaScript,
// NeedClipboard or NeedAttrs), or takes it back.
func (a *App) AllowPlugin(name, need string, on bool) error {
	mg, err := a.pluginManager()
	if err != nil {
		return err
	}
	if err := mg.Allow(name, need, on); err != nil {
		return err
	}
	a.redrawPlugins()
	return nil
}

// SetPluginAttrs writes attrs on the lang fence holding body, as the
// player of the plugin name asked, if it may. Undo takes it back.
func (a *App) SetPluginAttrs(ctx context.Context, name, lang, body string, attrs map[string]string) error {
	t, n, err := a.notebook(ctx)
	if err != nil {
		return err
	}
	err = n.SetPluginAttrs(name, lang, body, attrs)
	t.changed()
	return err
}

// PluginEvent logs one of the plugin name's player's own events, for
// block, in this file's Events.
func (a *App) PluginEvent(ctx context.Context, name, block, event string, fields map[string]any) error {
	_, n, err := a.notebook(ctx)
	if err != nil {
		return err
	}
	n.PlayerEvent(name, block, event, fields)
	return nil
}

// Limits on a player's right-click menu.
const (
	maxMenuItems = 20
	maxMenuLabel = 80
)

// PluginMenu is a right-click menu a player asked for: its items, where
// to open it in the page, and Token, which the page gave the frame, so
// it knows which frame a pick is for.
type PluginMenu struct {
	Token string     `json:"token"`
	Items []MenuItem `json:"items"`
	X     int        `json:"x"`
	Y     int        `json:"y"`
}

// MenuItem is an item of a player's menu: ID is what the player is told
// was picked. A separator has neither ID nor label.
type MenuItem struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Disabled  bool   `json:"disabled"`
	Separator bool   `json:"separator"`
}

// PluginMenuPick is EmitPluginMenu's data: the item picked, and the menu's
// token.
type PluginMenuPick struct {
	Token string `json:"token"`
	ID    string `json:"id"`
}

// ErrNoMenus is OpenPluginMenu's error where the host has no menus of
// its own: the page draws the menu.
var ErrNoMenus = errors.New("no menus here")

// OpenPluginMenu opens m, the right-click menu of a player the page
// checked may have one (Player.Menu), over the calling window. Labels
// are cut short and control characters taken out; past maxMenuItems
// items are dropped.
func (a *App) OpenPluginMenu(ctx context.Context, m PluginMenu) error {
	if m.Token == "" || len(m.Token) > 64 {
		return errors.New("a menu needs a token")
	}
	var items []MenuItem
	for _, it := range m.Items {
		if len(items) == maxMenuItems {
			break
		}
		if it.Separator {
			if len(items) > 0 && !items[len(items)-1].Separator {
				items = append(items, MenuItem{Separator: true})
			}
			continue
		}
		label := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, it.Label)
		if r := []rune(label); len(r) > maxMenuLabel {
			label = string(r[:maxMenuLabel-1]) + "…"
		}
		if it.ID == "" || len(it.ID) > 64 || strings.TrimSpace(label) == "" {
			continue
		}
		items = append(items, MenuItem{ID: it.ID, Label: label, Disabled: it.Disabled})
	}
	for len(items) > 0 && items[len(items)-1].Separator {
		items = items[:len(items)-1]
	}
	if len(items) == 0 {
		return nil
	}
	m.Items = items
	if err := a.host.OpenMenu(ctx, m); err != nil {
		return ErrNoMenus
	}
	return nil
}
