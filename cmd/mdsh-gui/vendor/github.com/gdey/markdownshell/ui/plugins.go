package ui

import (
	"context"
	"errors"
	"slices"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/plugin"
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
