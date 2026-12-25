package main

import (
	"github.com/gdey/markdownshell/notebook"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// outlineWidth is the outline pane's width.
const outlineWidth = 240

// outlineEntry is what the outline knows of a row: the cell's widget, to
// scroll to, and what Run runs for it.
type outlineEntry struct {
	// block is a block's index, or -1 for a heading.
	block int
	// from and to are the blocks a heading's section runs,
	// notebook.Cell.SectionFrom and SectionTo; both 0 when none runs.
	from, to int
}

// outlineNodes lists cells' headings and blocks as a tree, as mdsh-gui's
// outline does: each heading holds what follows it up to the next heading
// of the same or a higher level, and each block shows its state. A node's
// ID is the id of the cell's widget in the notebook view, as cellID makes
// it. running is the block running, or -1.
func outlineNodes(cells []notebook.Cell, running int, cellID func(k int, c notebook.Cell) string) (nodes []fluidui.TreeNode, entries map[string]outlineEntry) {
	entries = map[string]outlineEntry{}
	type open struct {
		level int
		id    string
	}
	var stack []open
	parent := func() string {
		if len(stack) == 0 {
			return ""
		}
		return stack[len(stack)-1].id
	}
	branches := map[string]bool{}
	for k, c := range cells {
		switch {
		case c.Block < 0 && c.Heading > 0:
			for len(stack) > 0 && stack[len(stack)-1].level >= c.Heading {
				stack = stack[:len(stack)-1]
			}
			id := cellID(k, c)
			title := c.Title
			if title == "" {
				title = "(untitled)"
			}
			nodes = append(nodes, fluidui.TreeNode{ID: id, Parent: parent(), Text: title})
			branches[parent()] = true
			entries[id] = outlineEntry{block: -1, from: c.SectionFrom, to: c.SectionTo}
			stack = append(stack, open{c.Heading, id})
		case c.Block >= 0:
			id := cellID(k, c)
			icon, detail := blockState(c, running)
			nodes = append(nodes, fluidui.TreeNode{ID: id, Parent: parent(), Text: c.Name, Icon: icon, Detail: detail, Muted: c.Hidden != ""})
			branches[parent()] = true
			entries[id] = outlineEntry{block: c.Block}
		}
	}
	for i := range nodes {
		nodes[i].Branch = branches[nodes[i].ID]
		if nodes[i].Branch {
			nodes[i].Icon = 0
		}
	}
	return nodes, entries
}

// blockState is the mark and the word the outline shows for a block.
func blockState(c notebook.Cell, running int) (lucide.Icon, string) {
	switch {
	case c.Block == running || c.Running:
		return lucide.LoaderCircle, "running"
	case c.TimedOut:
		return lucide.Clock, "timed out"
	case c.Ran && c.Failed:
		return lucide.CircleX, "failed"
	case c.Stale:
		return lucide.TriangleAlert, "stale"
	case c.Ran:
		return lucide.CircleCheck, ""
	case c.At != "" || c.Output != "":
		return lucide.CircleDot, "saved"
	}
	return lucide.Circle, ""
}

// outline is the pane beside the cells: the tree, and a button that runs
// the block or section picked in it. A click on a row scrolls to it, and
// Enter runs it.
func (d *docTab) outline() fluidui.Element {
	id := d.tid
	d.outlineRun = fluidui.NewProperty("")
	nodes, entries := outlineNodes(d.cellsNow, d.running, d.cellID)
	d.outlineEntries, d.outlineSeen = entries, map[string]bool{}
	var expanded []string
	for _, n := range nodes {
		if n.Branch {
			expanded = append(expanded, n.ID)
			d.outlineSeen[n.ID] = true
		}
	}
	defer d.outlinePointer()
	canRun := fluidui.Computed(d.outlineRun, func(s string) bool { return s != "" })
	return fluidui.FlexColumn(
		fluidui.Text("Outline").ID(id+"-outline-title").Weight(600).FontSize(12).Muted().Padding(0, 4),
		fluidui.NewTreeView(fluidui.TreeViewOptions{
			ID:         id + "-outline",
			Nodes:      nodes,
			Expanded:   expanded,
			RowHeight:  26,
			TextSize:   13,
			Indent:     14,
			OnSelect:   d.outlineSelected, // by keyboard
			OnActivate: d.outlineActivate,
			// A press, even on the row already picked, scrolls to it:
			// the tree's own press calls OnSelect only for a new row.
			ManualPress: true,
		}).Into(&d.outlineTree).Grow(1),
		fluidui.Button("").ID(id+"-outline-run").BindText(d.outlineRun).Icon("play").Variant(fluidui.Outline).Truncate().BindVisible(canRun).OnClick(func() {
			d.outlineActivate(d.outlineTree.State().Selected)
		}),
	).ID(id+"-outline-pane").Width(fluidui.Px(outlineWidth)).NoShrink().Gap(6).Padding(12, 8).BindVisible(d.showOutline)
}

// outlinePointer picks the row pressed in the outline and scrolls to it.
func (d *docTab) outlinePointer() {
	tv := d.outlineTree
	tv.Root().OnPointer = func(ev fluidui.PointerEvent) bool {
		if ev.Phase != fluidui.PointerPress || d.a.ui == nil {
			return false
		}
		// The event is in the tree's own coordinates, RowAt the window's.
		at, ok := d.a.ui.Bounds(tv.Root().ID)
		if !ok {
			return false
		}
		node, ok := tv.RowAt(at.X+ev.X, at.Y+ev.Y)
		if !ok {
			return false
		}
		_ = tv.Select(node)
		d.outlineSelect(node)
		return true
	}
}

// redrawOutline gives the tree the cells as they are now, keeping what
// is folded and picked.
func (d *docTab) redrawOutline(cells []notebook.Cell) {
	if d.outlineTree == nil {
		return
	}
	nodes, entries := outlineNodes(cells, d.running, d.cellID)
	d.outlineEntries = entries
	st := d.outlineTree.State()
	if d.outlineSeen == nil {
		d.outlineSeen = map[string]bool{}
	}
	open := map[string]bool{}
	for _, e := range st.Expanded {
		open[e] = true
	}
	// Headings start open; one folded stays folded.
	var expanded []string
	for _, n := range nodes {
		if !n.Branch {
			continue
		}
		if open[n.ID] || !d.outlineSeen[n.ID] {
			expanded = append(expanded, n.ID)
		}
		d.outlineSeen[n.ID] = true
	}
	_ = d.outlineTree.SetTree(nodes, expanded)
	if _, ok := entries[st.Selected]; ok {
		_ = d.outlineTree.Select(st.Selected)
	}
	d.outlineSelected(st.Selected)
}

// outlineSelect scrolls the cells to the row pressed.
func (d *docTab) outlineSelect(node string) {
	d.outlineSelected(node)
	ui := d.a.ui
	if ui == nil {
		return
	}
	area, ok1 := ui.Bounds(d.tid + "-scroll")
	cell, ok2 := ui.Bounds(node)
	st, err := ui.ScrollState(d.tid + "-scroll")
	if !ok1 || !ok2 || err != nil {
		ui.Reveal(node)
		return
	}
	_ = ui.ScrollTo(d.tid+"-scroll", st.Offset.X, max(0, st.Offset.Y+cell.Y-area.Y-12))
}

// outlineSelected sets the Run button's label for the row picked.
func (d *docTab) outlineSelected(node string) {
	if d.outlineRun == nil {
		return
	}
	e, ok := d.outlineEntries[node]
	switch {
	case !ok:
		d.outlineRun.Set("")
	case e.block >= 0:
		d.outlineRun.Set("Run " + d.nameOf(e.block))
	case e.to > e.from:
		d.outlineRun.Set("Run section")
	default:
		d.outlineRun.Set("")
	}
}

// outlineActivate runs the block, or the heading's section, of the row.
func (d *docTab) outlineActivate(node string) {
	e, ok := d.outlineEntries[node]
	switch {
	case !ok:
	case e.block >= 0:
		d.run(func() error { return d.n.RunBlock(e.block) })
	case e.to > e.from:
		d.run(func() error { return d.n.RunRange(e.from, e.to) })
	}
}

// toggleOutline shows or hides the outline.
func (d *docTab) toggleOutline() { d.showOutline.Set(!d.showOutline.Get()) }
