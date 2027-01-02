package main

import (
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/gdey/markdownshell/library"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// startTab is the start screen: the markdown files under the app's folder,
// as library.List finds them, grouped by folder, to open one.
type startTab struct {
	a   *App
	tid string
	// err, if set, says why a file named on the command line didn't open.
	err string
	// tree is the file list, once drawn, and openFile opens a file picked
	// there: App.open, but for tests.
	tree     *fluidui.TreeView
	openFile func(file string)
}

func (a *App) newStartTab() *startTab {
	s := &startTab{a: a, tid: a.nextID()}
	s.openFile = func(file string) { a.open(file, s) }
	return s
}

func (s *startTab) id() string    { return s.tid }
func (s *startTab) title() string { return "Start" }
func (s *startTab) close()        {}

func (s *startTab) page() fluidui.Element {
	id := s.tid
	l, err := library.List(s.a.root)
	head := []fluidui.Element{
		fluidui.Text("mdsh").ID(id + "-title").FontSize(28).Weight(700),
		fluidui.Text(s.a.root).ID(id + "-root").Muted().Truncate(),
	}
	if s.err != "" {
		head = append(head, fluidui.NewAlert("Couldn't open the file", fluidui.AlertProps{Description: s.err, Variant: fluidui.Destructive}).ID(id+"-err"))
	}
	if err != nil {
		head = append(head, fluidui.Empty("Couldn't list the folder: "+err.Error()).ID(id+"-empty"))
		return fluidui.FlexColumn(head...).ID(id + "-start").Padding(24).Gap(8).Grow(1)
	}
	if len(l.Files) == 0 {
		head = append(head, fluidui.Empty("No markdown files here").ID(id+"-empty"))
		return fluidui.FlexColumn(head...).ID(id + "-start").Padding(24).Gap(8).Grow(1)
	}
	nodes, expanded, files := startNodes(l)
	openNode := func(node string) {
		if f, ok := files[node]; ok {
			s.openFile(f)
		}
	}
	var tv *fluidui.TreeView
	tree := fluidui.NewTreeView(fluidui.TreeViewOptions{
		ID:         id + "-files",
		Nodes:      nodes,
		Expanded:   expanded,
		Guides:     true,
		OnActivate: openNode, // Enter
		RowTooltip: func(node string) string { return files[node] },
		// The tree view has no double click, so presses come to the
		// OnPointer below, which picks the row and opens it on the second.
		ManualPress: true,
	}).Into(&tv).Grow(1)
	s.tree = tv
	var clicks doubleClick
	tv.Root().OnPointer = func(ev fluidui.PointerEvent) bool {
		if ev.Phase != fluidui.PointerPress {
			return false
		}
		// The event is in the tree's own coordinates, RowAt the window's.
		at, ok := s.a.ui.Bounds(tv.Root().ID)
		if !ok {
			return false
		}
		node, ok := tv.RowAt(at.X+ev.X, at.Y+ev.Y)
		if !ok {
			return false
		}
		_ = tv.Select(node)
		if clicks.press(node, time.Now()) {
			openNode(node)
		}
		return true
	}
	count := fmt.Sprintf("%d files", len(l.Files))
	if l.Full {
		count += " (the first %d)"
		count = fmt.Sprintf(count, library.MaxFiles)
	}
	head = append(head,
		fluidui.Text(count+" · double-click or press Enter to open").ID(id+"-hint").Muted().FontSize(12),
		fluidui.Card(tree).ID(id+"-files-card").Grow(1).Padding(4),
	)
	return fluidui.FlexColumn(head...).ID(id + "-start").Padding(24).Gap(8).Grow(1)
}

// doubleClickTime is how close together two presses on a row open it.
const doubleClickTime = 500 * time.Millisecond

// doubleClick tells a second press on the same row, soon after the first,
// from a single one.
type doubleClick struct {
	node string
	at   time.Time
}

// press notes a press on node at now, and reports whether it is the second
// of a double click.
func (c *doubleClick) press(node string, now time.Time) bool {
	double := node == c.node && now.Sub(c.at) <= doubleClickTime
	if double {
		*c = doubleClick{}
		return true
	}
	c.node, c.at = node, now
	return false
}

// startNodes lays l out as a tree: a branch for each folder, open, and a
// row for each file with its block count and description. files maps a
// file's node to its path.
func startNodes(l library.Listing) (nodes []fluidui.TreeNode, expanded []string, files map[string]string) {
	files = map[string]string{}
	dirs := map[string]bool{"": true}
	var addDir func(dir string)
	addDir = func(dir string) {
		if dirs[dir] {
			return
		}
		parent := path.Dir(dir)
		if parent == "." {
			parent = ""
		}
		addDir(parent)
		dirs[dir] = true
		nodes = append(nodes, fluidui.TreeNode{ID: "d:" + dir, Parent: dirNode(parent), Text: path.Base(dir) + "/", Icon: lucide.Folder, Branch: true})
		expanded = append(expanded, "d:"+dir)
	}
	for _, f := range l.Files {
		dir := path.Dir(f.Rel)
		if dir == "." {
			dir = ""
		}
		addDir(dir)
		node := "f:" + f.Rel
		files[node] = f.Path
		nodes = append(nodes, fluidui.TreeNode{ID: node, Parent: dirNode(dir), Text: path.Base(f.Rel), Icon: lucide.FileText, Detail: fileDetail(f), Muted: f.Blocks < 0})
	}
	return nodes, expanded, files
}

func dirNode(dir string) string {
	if dir == "" {
		return ""
	}
	return "d:" + dir
}

// fileDetail is the line under a file's name: its block count and its
// description.
func fileDetail(f library.File) string {
	var parts []string
	switch {
	case f.Blocks < 0:
		parts = append(parts, "doesn't parse")
	case f.Blocks == 1:
		parts = append(parts, "1 block")
	default:
		parts = append(parts, fmt.Sprintf("%d blocks", f.Blocks))
	}
	if d := strings.Join(strings.Fields(f.Description), " "); d != "" {
		parts = append(parts, d)
	}
	return strings.Join(parts, " · ")
}
