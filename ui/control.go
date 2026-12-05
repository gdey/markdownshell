package ui

import (
	"net/http"
	"path/filepath"

	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/settings"
	"github.com/gdey/markdownshell/trust"
)

// Control is how a Host drives its App: what its windows tell it, and
// its menu commands. It is apart from App so the frontend can't call it.
type Control struct{ a *App }

// ControlOf is a's Control.
func ControlOf(a *App) Control { return Control{a} }

// Start opens the first window, with file open in it, run with args, or
// with the start screen if file is "".
func (c Control) Start(file string, run notebook.RunOptions) error {
	t := c.a.newTab()
	if c.a.dir != "" {
		c.a.finderOpens.arg(c.a.dir)
	}
	if file == "" {
		c.a.prefetchStart()
	} else {
		c.a.finderOpens.arg(file)
	}
	if file != "" {
		ro := c.a.runOptions()
		ro.Args, ro.Only, ro.Step, ro.StopOnError = run.Args, run.Only, run.Step, run.StopOnError
		if err := t.open(file, ro); err != nil {
			return err
		}
		StartupMark("file opened")
	}
	c.a.newWindow(t)
	StartupMark("window made")
	return nil
}

// SetBuild says which build of the program is running, for the About
// tab.
func (c Control) SetBuild(b Build) { c.a.build = b }

// SetTrust sets where the answers to whether a file's env.source files
// may be read into its shells are remembered; nil remembers none.
func (c Control) SetTrust(s *trust.Store) { c.a.trust = s }

// SetMCP lets an assistant attach to every file the App opens from now
// on, through mdsh mcp, as mdsh --serve --mcp does: o gives the level,
// front end and version, and the App asks in the file's window before
// each assistant attaches. Nil lets none attach.
func (c Control) SetMCP(o *run.OperatorOptions) { c.a.mcp = o }

// SetMCPFront sets the front end that Run › Start MCP Server registers a
// file as, such as live.FrontServe for mdsh --serve; empty is
// live.FrontGUI.
func (c Control) SetMCPFront(front string) { c.a.mcpFront = front }

// SetOutside sets where the App remembers which files may reach outside
// their folder, or hidden in it. Nil remembers nothing.
func (c Control) SetOutside(s *trust.Store) { c.a.outside = s }

// SetImages sets where the App remembers the images from other sites
// the user loaded in each file. Nil remembers nothing.
func (c Control) SetImages(s *trust.Store) { c.a.images = s }

// SetLSP says how to run the language server for a file, for the
// Neovim source pane: cmd(file) is the command and its arguments.
func (c Control) SetLSP(cmd func(file string) []string) { c.a.lsp = cmd }

// Console is the App's console, for the host to log to with a handler
// from NewConsoleHandler and to send on to the windows with its Send.
func (c Control) Console() *Console { return c.a.console }

// File is the file in front of window id, or "" if it shows the start
// screen.
func (c Control) File(id uint) string {
	c.a.mu.Lock()
	w := c.a.windows[id]
	c.a.mu.Unlock()
	if w == nil {
		return ""
	}
	if t := w.activeTab(); t != nil {
		return t.file()
	}
	return ""
}

// ShowChangelog brings the changelog's tab forward, for a Help menu.
func (c Control) ShowChangelog() { c.a.ShowChangelog() }

// ShowCheatsheet brings the cheat sheet's tab forward, for a Help menu.
func (c Control) ShowCheatsheet() { c.a.ShowCheatsheet() }

// Settings are the settings the App keeps.
func (c Control) Settings() *settings.Store { return c.a.settings }

// Assets serves frontend, and at notebook.DocPrefix the files beside the
// open documents, such as the images their blocks write.
func (c Control) Assets(frontend http.Handler) http.Handler { return c.a.assets(frontend) }

// Quitting lets every window close without asking about unsaved
// output, as the program is ending.
func (c Control) Quitting() {
	c.a.mu.Lock()
	c.a.quitting = true
	c.a.mu.Unlock()
}

// ShouldQuit asks before quitting with unsaved output in any window.
func (c Control) ShouldQuit() bool { return c.a.shouldQuit() }

// Closing is told window id is closing, and says whether it may: its
// tabs close first, asking about unsaved output in each, and the window
// closes again once none are left.
func (c Control) Closing(id uint) bool {
	a := c.a
	a.mu.Lock()
	w := a.windows[id]
	if w == nil {
		a.mu.Unlock()
		return true
	}
	closing := w.closing || a.quitting
	tabs, _ := w.tabsLocked()
	a.mu.Unlock()
	if closing {
		for _, t := range tabs {
			a.dropTab(t)
		}
		a.removeWindow(w)
		return true
	}
	go w.closeTabs(tabs)
	return false
}

// Dropped opens the markdown files dropped on window id.
func (c Control) Dropped(id uint, files []string) {
	a := c.a
	a.mu.Lock()
	w := a.windows[id]
	a.mu.Unlock()
	if w == nil {
		return
	}
	go func() {
		for _, f := range files {
			if ext := filepath.Ext(f); ext != ".md" && ext != ".markdown" {
				continue
			}
			if err := a.openIn(w, f); err != nil {
				a.host.ShowError(w.win, err)
			}
		}
	}()
}

// Focused is told window id came to the front.
func (c Control) Focused(id uint) {
	a := c.a
	a.mu.Lock()
	w := a.windows[id]
	a.mu.Unlock()
	if w == nil {
		return
	}
	if t := w.activeTab(); t != nil {
		a.showTabView(t)
	}
}

// Send sends action to the tab in front as a "menu" event, so its page
// runs it the way its own buttons and keys do.
func (c Control) Send(action string) {
	if t := c.a.currentTab(); t != nil {
		t.emit(EmitMenu, action)
	}
}

// SendTo sends action to the tab in front in window id as a "menu"
// event, and reports whether id is one of the App's windows.
func (c Control) SendTo(id uint, action string) bool {
	c.a.mu.Lock()
	w := c.a.windows[id]
	c.a.mu.Unlock()
	if w == nil {
		return false
	}
	if t := w.activeTab(); t != nil {
		t.emit(EmitMenu, action)
	}
	return true
}

// NewTab opens a tab with the start screen in the window in front, or in
// a new window if there is none.
func (c Control) NewTab() {
	if w := c.a.current(); w != nil {
		c.a.newTabIn(w)
	} else {
		c.a.newWindow(nil)
	}
}

// NewWindow opens a window with the start screen.
func (c Control) NewWindow() Window { return c.a.newWindow(nil).win }

// OpenSettings brings the Settings tab forward, opening one if there is
// none, at one of its own tabs, such as "about", or at the one it was on
// for "".
func (c Control) OpenSettings(tab string) { c.a.openSettingsTab(tab) }

// OpenFromSystem opens a file the system asked the app to open, such as
// from Finder's Open With. Before SystemOpensReady it is held.
func (c Control) OpenFromSystem(file string) { c.a.openFromSystem(file) }

// SystemOpensReady opens the files the system asked for before the app
// started; later ones open at once.
func (c Control) SystemOpensReady() { c.a.systemOpensReady() }

// Open asks for markdown files and opens them in the window in front.
func (c Control) Open() { c.a.openFromMenu() }

// NewFile runs File › New File…: the tab in front asks which template to
// start from. With no window open there is no page to ask in, so it
// makes a blank file.
func (c Control) NewFile() { c.a.newFromMenu() }

// NewFileIn makes Untitled.md (or Untitled 2.md, and so on) in dir and
// opens it, for Finder's New mdsh Shell. A file given for dir stands
// for its folder.
func (c Control) NewFileIn(dir string) { c.a.newFromFinder(dir) }

// OpenFile opens file in the window in front, telling the user if it
// can't.
func (c Control) OpenFile(file string) {
	if err := c.a.openIn(c.a.current(), file); err != nil {
		c.a.host.ShowError(nil, err)
	}
}

// ClearRecent forgets the recent files.
func (c Control) ClearRecent() {
	_ = c.a.settings.Update(func(s *settings.Settings) { s.Recent = nil })
	c.a.host.RecentChanged()
}

// CloseTab closes the tab in front, asking first if it has unsaved
// output.
func (c Control) CloseTab() {
	if t := c.a.currentTab(); t != nil {
		go c.a.closeTab(t)
	}
}

// CloseWindow closes the window in front.
func (c Control) CloseWindow() {
	if w := c.a.current(); w != nil {
		w.win.Close()
	}
}

// CycleTab brings the tab by places from the one in front forward.
func (c Control) CycleTab(by int) {
	if w := c.a.current(); w != nil {
		c.a.cycleTab(w, by)
	}
}

// FollowLink follows href, a link in the document of the tab in front,
// as OpenLink does; an image beside the document is shown full size in
// the tab's window.
func (c Control) FollowLink(href string) error {
	t := c.a.currentTab()
	if t == nil {
		return errNoFile
	}
	u, err := c.a.openLink(t, href)
	if err == nil && u != "" {
		t.emit(EmitViewImage, u)
	}
	return err
}

// LinkTarget is where href, a link in the document of the tab in front,
// goes: a web address or a file's path, or href itself if it can't
// tell.
func (c Control) LinkTarget(href string) string {
	if t := c.a.currentTab(); t != nil {
		if _, target, err := linkTarget(t.file(), href); err == nil {
			return target
		}
	}
	return href
}

// ShowError tells the user about err, over the window in front.
func (c Control) ShowError(err error) {
	var win Window
	if w := c.a.current(); w != nil {
		win = w.win
	}
	c.a.host.ShowError(win, err)
}
