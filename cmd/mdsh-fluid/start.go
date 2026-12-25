package main

import (
	"fmt"
	"path"
	"strings"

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
}

func (a *App) newStartTab() *startTab { return &startTab{a: a, tid: a.nextID()} }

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
	tree := fluidui.NewTreeView(fluidui.TreeViewOptions{
		ID:       id + "-files",
		Nodes:    nodes,
		Expanded: expanded,
		Guides:   true,
		OnActivate: func(node string) {
			if f, ok := files[node]; ok {
				s.a.open(f, s)
			}
		},
		RowTooltip: func(node string) string { return files[node] },
	}).Grow(1)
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
