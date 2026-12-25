package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdey/markdownshell/notebook"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

func TestOutlineNodes(t *testing.T) {
	cells := []notebook.Cell{
		{Block: -1, Heading: 1, Title: "Deploy", SectionFrom: 0, SectionTo: 3},
		{Block: -1}, // a paragraph isn't listed
		{Block: -1, Heading: 2, Title: "Build", SectionFrom: 0, SectionTo: 1},
		{Block: 0, Name: "build", Ran: true},
		{Block: -1, Heading: 3, Title: "Smoke", SectionFrom: 1, SectionTo: 2},
		{Block: 1, Name: "smoke", Ran: true, Failed: true},
		{Block: -1, Heading: 2, Title: "Ship", SectionFrom: 2, SectionTo: 3},
		{Block: 2, Name: "ship"},
		{Block: -1, Heading: 2, Title: "Notes"},
	}
	id := func(k int, c notebook.Cell) string { return fmt.Sprint(k) }
	nodes, entries := outlineNodes(cells, 2, id)
	var got []string
	for _, n := range nodes {
		got = append(got, fmt.Sprintf("%s<%s %s %v %s", n.ID, n.Parent, n.Text, n.Branch, n.Detail))
	}
	want := []string{
		"0< Deploy true ",
		"2<0 Build true ",
		"3<2 build false ",
		"4<2 Smoke true ",
		"5<4 smoke false failed",
		"6<0 Ship true ",
		"7<6 ship false running",
		"8<0 Notes false ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("nodes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if nodes[2].Icon != lucide.CircleCheck || nodes[4].Icon != lucide.CircleX || nodes[6].Icon != lucide.LoaderCircle {
		t.Errorf("icons %v %v %v", nodes[2].Icon, nodes[4].Icon, nodes[6].Icon)
	}
	if e := entries["6"]; e.block != -1 || e.from != 2 || e.to != 3 {
		t.Errorf("Ship's entry = %+v", e)
	}
	if e := entries["5"]; e.block != 1 {
		t.Errorf("smoke's entry = %+v", e)
	}
}

// TestOutlineClickScrolls opens a long document in a UI with no window and
// clicks its last block in the outline: the cells scroll to it, and the
// Run button names it.
func TestOutlineClickScrolls(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Long\n\n")
	for i := range 30 {
		fmt.Fprintf(&b, "## Part %d\n\nSome words about part %d.\n\n```sh {#p%d}\necho %d\n```\n\n", i, i, i, i)
	}
	file := filepath.Join(t.TempDir(), "long.md")
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newApp(filepath.Dir(file))
	ui := fluidui.NewUI()
	a.ui = ui
	d, err := a.newDocTab(file)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if err := ui.AddTree(fluidui.FlexColumn(d.page()).ID("root").Size(1000, 700)); err != nil {
		t.Fatal(err)
	}
	if err := ui.Layout(fluidui.Rect{W: 1000, H: 700}); err != nil {
		t.Fatal(err)
	}
	row := d.tid + "-b8"
	r, ok := d.outlineTree.RowBounds(row)
	if !ok {
		t.Fatal("no outline row for p8")
	}
	click := func() float64 {
		ui.PointerDown(r.X+40, r.Y+r.H/2)
		ui.PointerUp(r.X+40, r.Y+r.H/2)
		for range 10 { // let the layout settle
			ui.Update(16 * time.Millisecond)
			_ = ui.Layout(fluidui.Rect{W: 1000, H: 700})
		}
		st, err := ui.ScrollState(d.tid + "-scroll")
		if err != nil {
			t.Fatal(err)
		}
		return st.Offset.Y
	}
	y := click()
	if y < 500 {
		t.Errorf("scrolled to %v, want well down", y)
	}
	if got := d.outlineRun.Get(); got != "Run p8" {
		t.Errorf("Run button says %q, want Run p8", got)
	}
	// Scrolled away, a click on the row already picked goes back to it.
	_ = ui.ScrollTo(d.tid+"-scroll", 0, 0)
	if again := click(); again != y {
		t.Errorf("second click scrolled to %v, want %v", again, y)
	}
}
