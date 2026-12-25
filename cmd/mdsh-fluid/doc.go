package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gdey/markdownshell/ctl"
	"github.com/gdey/markdownshell/notebook"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/trust"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/syntax"
)

// docTab is an open document: a toolbar over its cells, or over its
// source while that is shown. The notebook does the work; the tab draws
// what notebook.Cells lays out and passes on what is clicked.
type docTab struct {
	a    *App
	tid  string
	file string
	n    *notebook.Notebook
	// done closes when the tab does, to let go of questions still asked.
	done chan struct{}

	// The fields below are the UI goroutine's.
	source   *fluidui.Property[bool]   // the source is shown, not the cells
	srcText  *fluidui.Property[string] // the source as typed
	srcBase  string                    // the file's text the typing started from
	status   *fluidui.Property[string] // the toolbar's line on what runs
	running  int                       // the block running, or -1
	outs     map[int]*fluidui.TextView // the output views of the cells drawn
	cellsNow []notebook.Cell           // the cells as last drawn
	names    map[int]string            // the blocks' names, as last drawn

	// The outline pane: whether it shows, its tree, the Run button's label
	// for the row picked, what each row is, and the headings it has shown,
	// which start open once.
	showOutline    *fluidui.Property[bool]
	outlineTree    *fluidui.TreeView
	outlineRun     *fluidui.Property[string]
	outlineEntries map[string]outlineEntry
	outlineSeen    map[string]bool

	mu      sync.Mutex     // guards the fields below, written by the run's goroutines
	live    map[int][]byte // output a running block wrote so far
	pending bool           // a redraw is posted
	asked   int            // counts questions, for their dialogs' ids
}

func (a *App) newDocTab(file string) (*docTab, error) {
	d := &docTab{
		a:           a,
		tid:         a.nextID(),
		file:        file,
		done:        make(chan struct{}),
		source:      fluidui.NewProperty(false),
		srcText:     fluidui.NewProperty(""),
		status:      fluidui.NewProperty(""),
		running:     -1,
		names:       map[int]string{},
		showOutline: fluidui.NewProperty(true),
		outs:        map[int]*fluidui.TextView{},
		live:        map[int][]byte{},
	}
	outside := trust.OpenOutside()
	n, err := notebook.Open(file, notebook.Options{
		OnEvent: d.event,
		Confirm: func(block int, question string) run.Answer {
			return d.askAnswer(d.blockName(block), question, []string{"Run", "Skip", "Stop"})
		},
		Depend: func(block, of int, question string) run.Answer {
			return d.askAnswer(d.blockName(block), question, []string{"Run it first", "Skip it", "Stop"})
		},
		Ask: d.askCtl,
		Sources: trust.OpenDefault().Ask(file, func(paths []string) run.Answer {
			return d.askAnswer("Read in these files?", "The front matter's env.source names:\n"+strings.Join(paths, "\n"), []string{"Allow", "Don't read them", "Stop"})
		}),
		Outside: func(paths []string) bool {
			allow, ok := outside.Lookup(file, paths)
			return ok && allow
		},
	})
	if err != nil {
		return nil, err
	}
	d.n = n
	return d, nil
}

func (d *docTab) id() string { return d.tid }

func (d *docTab) title() string {
	t := filepath.Base(d.file)
	if d.n.Dirty() {
		t += " •"
	}
	if d.running >= 0 {
		t = "▶ " + t
	}
	return t
}

func (d *docTab) close() {
	select {
	case <-d.done:
		return
	default:
	}
	close(d.done)
	d.n.Close()
}

func (d *docTab) page() fluidui.Element {
	id := d.tid
	notSource := fluidui.Computed(d.source, func(s bool) bool { return !s })
	cells := d.cells() // before the outline, which lists what it lays out
	return fluidui.FlexColumn(
		d.toolbar(),
		fluidui.NewSeparator().ID(id+"-rule"),
		fluidui.FlexRow(
			d.outline(),
			fluidui.NewSeparator().ID(id+"-outline-rule").Orientation(fluidui.TabsVertical).BindVisible(d.showOutline),
			fluidui.FlexColumn(
				fluidui.ScrollArea(cells).ID(id+"-scroll").Grow(1).BindVisible(notSource),
				fluidui.Textarea().ID(id+"-source").BindValue(d.srcText).WithFontFamily(fluidui.MonospaceFont).FontSize(13).Grow(1).Margin(12).BindVisible(d.source),
			).ID(id+"-main").Grow(1),
		).ID(id+"-body").Grow(1),
	).ID(id + "-doc").Grow(1)
}

// toolbar is the row over the document: run, stop, save and the view.
func (d *docTab) toolbar() fluidui.Element {
	id := d.tid
	notSource := fluidui.Computed(d.source, func(s bool) bool { return !s })
	return fluidui.FlexRow(
		fluidui.Button("").ID(id+"-outline-toggle").Icon("panel-left").Variant(fluidui.Ghost).OnClick(d.toggleOutline),
		fluidui.Button("Run all").ID(id+"-runall").Icon("play").OnClick(func() { d.runAll() }),
		fluidui.Button("Stop").ID(id+"-stop").Icon("square").Variant(fluidui.Outline).OnClick(func() { d.n.Stop() }),
		fluidui.Button("Restart").ID(id+"-restart").Icon("rotate-ccw").Variant(fluidui.Ghost).OnClick(func() { d.do(d.n.Restart) }),
		fluidui.Button("Clear outputs").ID(id+"-clear").Icon("eraser").Variant(fluidui.Ghost).OnClick(func() { d.do(d.n.ClearOutputs) }),
		fluidui.Text("").ID(id+"-status").BindText(d.status).Muted().Truncate().Grow(1).Margin(0, 8),
		fluidui.Button("Source").ID(id+"-show-source").Icon("code").Variant(fluidui.Ghost).BindVisible(notSource).OnClick(d.showSource),
		fluidui.Button("Notebook").ID(id+"-show-cells").Icon("book-open").Variant(fluidui.Ghost).BindVisible(d.source).OnClick(d.showCells),
		fluidui.Button("Save").ID(id+"-save").Icon("save").Variant(fluidui.Outline).OnClick(d.save),
	).ID(id+"-toolbar").Gap(6).Padding(8, 12).Align(fluidui.AlignCenter).NoShrink()
}

// cells is the document laid out: prose as markdown, blocks as cards.
func (d *docTab) cells() fluidui.Element {
	cells := d.n.Cells()
	text := d.n.Text()
	d.cellsNow = cells
	d.names = map[int]string{}
	d.outs = map[int]*fluidui.TextView{}
	var items []fluidui.Element
	for k, c := range cells {
		if c.Block >= 0 {
			d.names[c.Block] = c.Name
		}
		if c.Block < 0 {
			md := ""
			if c.From >= 0 && c.To <= len(text) && c.From < c.To {
				md = text[c.From:c.To]
			}
			items = append(items, fluidui.NewMarkdownView(fluidui.MarkdownViewOptions{
				ID: d.cellID(k, c), Text: md, AutoHeight: true,
			}))
			continue
		}
		items = append(items, d.card(c))
	}
	if len(items) == 0 {
		items = append(items, fluidui.Empty("This file is empty").ID(d.tid+"-empty"))
	}
	return fluidui.FlexColumn(items...).ID(d.tid+"-cells").Gap(12).Padding(16, 24, 32, 24)
}

// card is a block: its name, language and how it last ran, its code and
// its output.
func (d *docTab) card(c notebook.Cell) fluidui.Element {
	i := c.Block
	id := d.cellID(0, c)
	head := []fluidui.Element{
		fluidui.Text(c.Name).ID(id + "-name").Weight(600),
	}
	if c.Lang != "" {
		head = append(head, fluidui.NewBadge(c.Lang, fluidui.Secondary).ID(id+"-lang"))
	}
	if c.Attrs != "" {
		head = append(head, fluidui.Text(c.Attrs).ID(id+"-attrs").Muted().FontSize(12).Truncate())
	}
	head = append(head, fluidui.FlexRow().ID(id+"-gap").Grow(1))
	if st, ok := d.blockStatus(c); ok {
		head = append(head, st)
	}
	head = append(head,
		fluidui.Button("").ID(id+"-runfrom").Icon("fast-forward").Variant(fluidui.Ghost).OnClick(func() { d.run(func() error { return d.n.RunFrom(i) }) }),
		fluidui.Button("Run").ID(id+"-run").Icon("play").Variant(fluidui.Outline).OnClick(func() { d.run(func() error { return d.n.RunBlock(i) }) }),
	)
	body := []fluidui.Element{
		fluidui.FlexRow(head...).ID(id + "-head").Gap(8).Align(fluidui.AlignCenter),
		codeView(id+"-code", c.Body, languageOf(c.Lang), true),
	}
	out := outputText(c.Output)
	d.mu.Lock()
	live, isLive := d.live[i]
	d.mu.Unlock()
	if isLive {
		out = cleanTerminal(live)
	}
	if out != "" || isLive {
		var tv *fluidui.TextView
		body = append(body,
			fluidui.Text(outputLabel(c, isLive)).ID(id+"-outlabel").Muted().FontSize(12),
			codeView(id+"-out", out, syntax.Plain, false).Into(&tv),
		)
		if isLive {
			d.outs[i] = tv
		}
	}
	return fluidui.Card(body...).ID(id).Gap(8).Padding(12)
}

// cellID is the id of the widget that draws cell c, the kth: a block's
// by its index, which stays put as prose is edited, and prose's by k.
func (d *docTab) cellID(k int, c notebook.Cell) string {
	if c.Block >= 0 {
		return fmt.Sprintf("%s-b%d", d.tid, c.Block)
	}
	return fmt.Sprintf("%s-prose-%d", d.tid, k)
}

// nameOf is block i's name as last drawn. It is the UI goroutine's.
func (d *docTab) nameOf(i int) string {
	if n, ok := d.names[i]; ok {
		return n
	}
	return fmt.Sprintf("block %d", i+1)
}

// blockStatus is the chip that says how the block last ran, if it did.
func (d *docTab) blockStatus(c notebook.Cell) (fluidui.Element, bool) {
	id := fmt.Sprintf("%s-b%d-status", d.tid, c.Block)
	dot := func(label string, tone fluidui.Tone, pulse bool) (fluidui.Element, bool) {
		return fluidui.FlexRow(
			fluidui.NewStatusDot(fluidui.StatusDotProps{Label: label, Tone: tone, Pulse: pulse}).ID(id+"-dot"),
			fluidui.Text(label).ID(id+"-label").FontSize(12).Muted(),
		).ID(id).Gap(6).Align(fluidui.AlignCenter), true
	}
	switch {
	case c.Block == d.running || c.Running:
		return dot("running", fluidui.ToneInfo, true)
	case c.TimedOut:
		return dot("timed out", fluidui.ToneDestructive, false)
	case c.Ran && c.Failed:
		return dot(fmt.Sprintf("exit %d", c.Status), fluidui.ToneDestructive, false)
	case c.Stale:
		return dot("stale", fluidui.ToneWarning, false)
	case c.Ran:
		return dot("ok · "+elapsed(c.Ms), fluidui.ToneSuccess, false)
	}
	return fluidui.Element{}, false
}

func outputLabel(c notebook.Cell, live bool) string {
	switch {
	case live:
		return "Output (running)"
	case c.Ran:
		return "Output"
	case c.At != "":
		if t, err := time.Parse(time.RFC3339, c.At); err == nil {
			return "Saved output · " + t.Local().Format("Jan 2 15:04")
		}
	}
	return "Saved output"
}

func elapsed(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%d ms", ms)
	}
	return (time.Duration(ms) * time.Millisecond).Round(100 * time.Millisecond).String()
}

// codeLine is the height of a line of a code view.
const codeLine = 22

// codeView shows text in the code font, sized to its lines up to a limit,
// past which it scrolls.
func codeView(id, text string, lang syntax.Language, numbers bool) fluidui.Element {
	lines := strings.Count(strings.TrimRight(text, "\n"), "\n") + 1
	lines = min(lines, 30)
	return fluidui.NewTextView(fluidui.TextViewOptions{
		ID: id, Text: strings.TrimRight(text, "\n"), Language: lang, LineNumbers: numbers,
	}).Height(fluidui.Px(float64(lines*codeLine + 24))).NoShrink()
}

// languageOf is the highlighting for a fence's language.
func languageOf(lang string) syntax.Language {
	switch lang {
	case "sh", "bash", "zsh", "shell", "console", "tape":
		return syntax.Shell
	case "py", "python", "python3":
		return syntax.Python
	case "go":
		return syntax.Go
	case "json":
		return syntax.JSON
	case "js", "javascript", "node":
		return syntax.JavaScript
	case "ts", "typescript":
		return syntax.TypeScript
	case "sql", "sqlite", "psql":
		return syntax.SQL
	case "diff", "patch":
		return syntax.Diff
	}
	return syntax.Plain
}

// event is the notebook's report of a block starting, writing and
// ending. It comes from the run's goroutines.
func (d *docTab) event(e notebook.Event) {
	select {
	case <-d.done:
		return
	default:
	}
	switch e.Kind {
	case notebook.KindStarted, notebook.KindBackground:
		d.mu.Lock()
		d.live[e.Block] = []byte{}
		d.mu.Unlock()
		d.a.post(func() {
			if e.Kind == notebook.KindStarted {
				d.running = e.Block
				d.status.Set("Running " + d.nameOf(e.Block) + "…")
			}
			d.redraw()
		})
	case notebook.KindStdout, notebook.KindStderr, notebook.KindTTY:
		if e.Block < 0 {
			return
		}
		d.mu.Lock()
		d.live[e.Block] = append(d.live[e.Block], e.Bytes...)
		if e.Kind != notebook.KindTTY && e.Data != "" && len(e.Bytes) == 0 {
			d.live[e.Block] = append(d.live[e.Block], e.Data...)
		}
		out := cleanTerminal(d.live[e.Block])
		d.mu.Unlock()
		d.a.post(func() {
			if tv := d.outs[e.Block]; tv != nil {
				_ = tv.SetText(out)
				return
			}
			d.redraw()
		})
	case notebook.KindDone, notebook.KindTerminalEnd:
		d.mu.Lock()
		delete(d.live, e.Block)
		d.mu.Unlock()
		d.a.post(func() {
			if d.running == e.Block {
				d.running = -1
				d.status.Set("")
			}
			d.redraw()
		})
	case notebook.KindChanged:
		d.a.post(d.redraw)
	case notebook.KindError:
		d.a.post(func() { d.a.toast("mdsh", e.Data) })
	}
}

// redraw lays the cells out again, and the tab's title, on the UI
// goroutine. Calls close together draw once.
func (d *docTab) redraw() {
	d.mu.Lock()
	if d.pending {
		d.mu.Unlock()
		return
	}
	d.pending = true
	d.mu.Unlock()
	d.a.post(func() {
		d.mu.Lock()
		d.pending = false
		d.mu.Unlock()
		ui := d.a.ui
		_ = ui.RemoveTree(d.tid + "-cells")
		if err := ui.AddChildTree(d.tid+"-scroll", d.cells()); err != nil {
			d.a.toast("Couldn't draw the document", err.Error())
		}
		d.redrawOutline(d.cellsNow)
		d.a.redrawTabs()
	})
}

func (d *docTab) blockName(i int) string {
	for _, c := range d.n.Cells() {
		if c.Block == i {
			return c.Name
		}
	}
	return fmt.Sprintf("block %d", i+1)
}

// runAll runs every block from the first, as mdsh does.
func (d *docTab) runAll() { d.run(func() error { return d.n.RunFrom(0) }) }

// run starts a run off the UI goroutine, after applying the source if it
// is shown, and reports why it couldn't start.
func (d *docTab) run(start func() error) {
	if d.source.Get() && !d.applySource() {
		return
	}
	go func() {
		if err := start(); err != nil {
			d.a.post(func() { d.a.toast("Couldn't run", err.Error()) })
		}
	}()
}

// do runs f off the UI goroutine, and draws the document again once it
// is done.
func (d *docTab) do(f func() error) {
	go func() {
		err := f()
		d.a.post(func() {
			if err != nil {
				d.a.toast("mdsh", err.Error())
			}
			d.redraw()
		})
	}()
}

func (d *docTab) save() {
	if d.source.Get() && !d.applySource() {
		return
	}
	if err := d.n.Save(); err != nil {
		d.a.toast("Couldn't save", err.Error())
		return
	}
	d.status.Set("Saved " + time.Now().Format("15:04:05"))
	d.redraw()
}

// showSource shows the file's text to edit.
func (d *docTab) showSource() {
	d.srcBase = d.n.Text()
	d.srcText.Set(d.srcBase)
	d.source.Set(true)
}

// showCells applies what was typed in the source and shows the cells.
func (d *docTab) showCells() {
	if !d.applySource() {
		return
	}
	d.source.Set(false)
	d.redraw()
}

// applySource gives the notebook what was typed in the source, and
// reports whether it took it. It doesn't when the file changed since the
// typing started, as a run's output does; the source then shows the
// file as it is now.
func (d *docTab) applySource() bool {
	text := d.srcText.Get()
	if text == d.srcBase {
		return true
	}
	ok, err := d.n.SetText(d.srcBase, text)
	switch {
	case err != nil:
		d.a.toast("Couldn't apply the edit", err.Error())
		return false
	case !ok:
		d.a.toast("The file changed while you typed", "Your edit wasn't applied. Copy what you need, then switch views again.")
		d.srcBase = d.n.Text()
		return false
	}
	d.srcBase = d.n.Text()
	d.srcText.Set(d.srcBase)
	return true
}

// askAnswer asks title and question in a dialog, from a run's goroutine,
// with options for Go, Skip and Stop, in that order, and waits for the
// answer. Closing the tab, or the dialog, answers Stop.
func (d *docTab) askAnswer(title, question string, options []string) run.Answer {
	switch d.ask(title, question, options, nil) {
	case 0:
		return run.Go
	case 1:
		return run.Skip
	}
	return run.Stop
}

// askCtl asks what a running block put with mdsh ctl ask or confirm.
func (d *docTab) askCtl(ctx context.Context, q notebook.Question) (string, run.Answered) {
	name := d.blockName(q.Block)
	switch {
	case q.Kind == "confirm":
		if d.askCtx(ctx, name+" asks", q.Text, []string{"Yes", "No"}, nil) == 0 {
			return ctl.Yes, run.ByUser
		}
		return ctl.NoValue, run.ByUser
	case len(q.Choices) > 0:
		k := d.askCtx(ctx, name+" asks", q.Text, q.Choices, nil)
		if k < 0 {
			return "", run.ByNone
		}
		return q.Choices[k], run.ByUser
	}
	typed := fluidui.NewProperty(q.Default)
	if d.askCtx(ctx, name+" asks", q.Text, []string{"Answer", "Don't answer"}, typed) != 0 {
		return "", run.ByNone
	}
	return typed.Get(), run.ByUser
}

func (d *docTab) ask(title, question string, options []string, typed *fluidui.Property[string]) int {
	return d.askCtx(context.Background(), title, question, options, typed)
}

// askCtx shows a dialog with a button for each option, and a field bound
// to typed if it isn't nil, and returns the option picked, or -1 when the
// dialog closes without one, ctx ends or the tab closes.
func (d *docTab) askCtx(ctx context.Context, title, question string, options []string, typed *fluidui.Property[string]) int {
	d.mu.Lock()
	d.asked++
	dlg := fmt.Sprintf("%s-ask-%d", d.tid, d.asked)
	d.mu.Unlock()
	answer := make(chan int, 1)
	pick := func(k int) {
		select {
		case answer <- k:
		default:
		}
	}
	d.a.post(func() {
		var buttons []fluidui.Element
		for k, o := range options {
			v := fluidui.Outline
			if k == 0 {
				v = fluidui.Default
			}
			buttons = append(buttons, fluidui.Button(o).ID(fmt.Sprintf("%s-opt-%d", dlg, k)).Variant(v).CloseTarget(dlg).OnClick(func() { pick(k) }))
		}
		content := []fluidui.Element{}
		if typed != nil {
			content = append(content, fluidui.Input().ID(dlg+"-input").BindValue(typed).Fluid())
		}
		content = append(content, fluidui.FlexRow(buttons...).ID(dlg+"-buttons").Gap(8).Justify(fluidui.JustifyEnd))
		el := fluidui.NewDialog(fluidui.DialogProps{
			Title: title, Description: question, Open: true, HideClose: true,
			OnOpenChange: func(open bool) {
				if !open {
					pick(-1)
				}
			},
		}, fluidui.FlexColumn(content...).ID(dlg+"-content").Gap(12)).ID(dlg)
		if err := d.a.ui.AddChildTree(d.tid+"-doc", el); err != nil {
			d.a.toast("Couldn't ask", err.Error())
			pick(-1)
			return
		}
		_ = d.a.ui.OpenOverlay(dlg)
	})
	var k int
	select {
	case k = <-answer:
	case <-ctx.Done():
		k = -1
	case <-d.done:
		return -1
	}
	d.a.post(func() {
		_ = d.a.ui.CloseOverlay(dlg)
		_ = d.a.ui.RemoveTree(dlg)
	})
	return k
}
