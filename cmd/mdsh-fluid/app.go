package main

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// App is the window: a tab bar over the pages of its tabs, one shown at a
// time. A tab is the start screen or an open document. Everything here
// runs on the UI goroutine; work from other goroutines comes in through
// post.
type App struct {
	ui   *fluidui.UI
	root string // the folder the start screen lists

	tabs    []tab
	active  *fluidui.Property[string]
	seq     int
	toaster *fluidui.Toaster
	// runAll runs the files named on the command line as they open.
	runAll bool
	// sourceView opens the files named on the command line on their source.
	sourceView bool

	mu     sync.Mutex // guards closed
	closed bool
}

// tab is one page of the window.
type tab interface {
	// id names the tab, and prefixes the ids of its widgets, which must be
	// unique in the window.
	id() string
	// title is what the tab bar shows.
	title() string
	// page is the tab's page, built once when the tab opens.
	page() fluidui.Element
	// close ends what the tab runs.
	close()
}

func newApp(root string) *App {
	return &App{root: root, active: fluidui.NewProperty("")}
}

// nextID is a new tab id.
func (a *App) nextID() string {
	a.seq++
	return fmt.Sprintf("t%d", a.seq)
}

// content is the window's tree: the tab bar and the pages, with a start
// screen, or a tab for each of files.
func (a *App) content(files []string) fluidui.Element {
	for _, f := range files {
		d, err := a.newDocTab(f)
		if err != nil {
			s := a.newStartTab()
			s.err = err.Error()
			a.tabs = append(a.tabs, s)
			continue
		}
		a.tabs = append(a.tabs, d)
		if a.sourceView {
			d.showSource()
		}
		if a.runAll {
			// The window has to be up to ask a block's questions.
			go func() {
				time.Sleep(300 * time.Millisecond)
				a.post(d.runAll)
			}()
		}
	}
	if len(a.tabs) == 0 {
		a.tabs = append(a.tabs, a.newStartTab())
	}
	a.active.Set(a.tabs[0].id())
	pages := []fluidui.Element{}
	for _, t := range a.tabs {
		pages = append(pages, a.pageOf(t))
	}
	return fluidui.FlexColumn(
		fluidui.FlexRow(a.tabBar()).ID("tabbar-host").NoShrink(),
		fluidui.NewSeparator().ID("tabbar-rule"),
		fluidui.FlexColumn(pages...).ID("pages").Grow(1),
		fluidui.NewToaster(fluidui.ToasterOptions{ID: "toaster"}).Into(&a.toaster),
	).ID("root").Fill()
}

// pageOf is t's page, shown while t is the active tab.
func (a *App) pageOf(t tab) fluidui.Element {
	id := t.id()
	shown := fluidui.Computed(a.active, func(active string) bool { return active == id })
	return fluidui.FlexColumn(t.page()).ID(id + "-page").Grow(1).BindVisible(shown)
}

// tabBar draws a button for each tab, the active one solid, with a close
// button, and a + for a new start screen.
func (a *App) tabBar() fluidui.Element {
	var items []fluidui.Element
	for _, t := range a.tabs {
		t := t
		v := fluidui.Ghost
		if t.id() == a.active.Get() {
			v = fluidui.Secondary
		}
		items = append(items, fluidui.FlexRow(
			fluidui.Button(t.title()).ID(t.id()+"-tab").Variant(v).Truncate().OnClick(func() { a.show(t.id()) }),
			fluidui.Button("").ID(t.id()+"-tab-close").Icon("x").Variant(fluidui.Ghost).OnClick(func() { a.closeTab(t.id()) }),
		).ID(t.id()+"-tab-item").Gap(0).Align(fluidui.AlignCenter))
	}
	items = append(items, fluidui.Button("").ID("tab-new").Icon("plus").Variant(fluidui.Ghost).OnClick(a.newTab))
	return fluidui.FlexRow(items...).ID("tabbar").Gap(4).Padding(6, 8).Align(fluidui.AlignCenter)
}

// redrawTabs builds the tab bar again, for a tab added, closed, shown or
// renamed.
func (a *App) redrawTabs() {
	if a.ui == nil {
		return
	}
	_ = a.ui.RemoveTree("tabbar")
	_ = a.ui.AddChildTree("tabbar-host", a.tabBar())
}

// show makes the tab id the one shown.
func (a *App) show(id string) {
	a.active.Set(id)
	a.redrawTabs()
}

// add opens t in a new tab and shows it.
func (a *App) add(t tab) {
	a.tabs = append(a.tabs, t)
	if err := a.ui.AddChildTree("pages", a.pageOf(t)); err != nil {
		a.toast("Couldn't open the tab", err.Error())
	}
	a.show(t.id())
}

// newTab opens a start screen in a new tab.
func (a *App) newTab() { a.add(a.newStartTab()) }

// open opens file in a new tab, or shows the tab it is open in. from is
// the start screen it was picked on, which it replaces.
func (a *App) open(file string, from tab) {
	for _, t := range a.tabs {
		if d, ok := t.(*docTab); ok && d.file == file {
			a.show(d.id())
			return
		}
	}
	d, err := a.newDocTab(file)
	if err != nil {
		a.toast("Couldn't open "+filepath.Base(file), err.Error())
		return
	}
	a.add(d)
	if from != nil {
		a.closeTab(from.id())
	}
}

// closeTab closes the tab id, and shows the one beside it. The last tab
// closed leaves a start screen.
func (a *App) closeTab(id string) {
	i := a.indexOf(id)
	if i < 0 {
		return
	}
	t := a.tabs[i]
	t.close()
	a.tabs = append(a.tabs[:i], a.tabs[i+1:]...)
	_ = a.ui.RemoveTree(id + "-page")
	if len(a.tabs) == 0 {
		a.add(a.newStartTab())
		return
	}
	if a.active.Get() == id {
		a.active.Set(a.tabs[min(i, len(a.tabs)-1)].id())
	}
	a.redrawTabs()
}

func (a *App) indexOf(id string) int {
	for i, t := range a.tabs {
		if t.id() == id {
			return i
		}
	}
	return -1
}

// post runs f on the UI goroutine. It may be called from any goroutine,
// and does nothing once the window has gone.
func (a *App) post(f func()) {
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed || a.ui == nil {
		return
	}
	a.ui.Post(f)
}

// toast reports a failure in the window.
func (a *App) toast(title, detail string) {
	if a.toaster == nil {
		return
	}
	_, _ = a.toaster.Add(fluidui.ToastOptions{Title: title, Description: detail, Variant: fluidui.Destructive})
}

// closeAll ends every tab's shells, as the app quits.
func (a *App) closeAll() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	for _, t := range a.tabs {
		t.close()
	}
}
