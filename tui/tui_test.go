package tui

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/writable"
)

// newModel writes src to a file and opens it in a model 80x40 big.
func newModel(t *testing.T, src string, opts Options) (*Model, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := doc.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	opts.Run.File = file
	opts.Run.Environ = []string{"PATH=" + os.Getenv("PATH")}
	opts.Style = "notty"
	if opts.Save == nil {
		opts.Save = func(file string, b []byte) error { return os.WriteFile(file, b, 0o644) }
	}
	m, err := New(d, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	return m, file
}

func press(m *Model, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "right":
			msg = tea.KeyMsg{Type: tea.KeyRight}
		case "space":
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
		case "ctrl+u":
			msg = tea.KeyMsg{Type: tea.KeyCtrlU}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		m.Update(msg)
	}
}

// pump feeds run events to m until the run ends or asks for an answer.
func pump(t *testing.T, m *Model) {
	t.Helper()
	for {
		select {
		case msg := <-m.events:
			m.Update(msg)
			switch msg.(type) {
			case runDoneMsg:
				return
			case confirmMsg:
				if m.prompt != nil {
					return
				}
			case askMsg, askGoneMsg:
				return
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for the run")
		}
	}
}

// read returns file's text with the at= stamps on its outputs dropped,
// since a test can't know when its blocks ran.
func read(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return noAt(string(b))
}

// atStamp matches the at= a run stamps on its output.
var atStamp = regexp.MustCompile(` at="?\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"?`)

func noAt(s string) string { return atStamp.ReplaceAllString(s, "") }

const twoBlocks = "# Title\n\n```sh {#one}\nX=hi; echo $X\n```\n\nSome prose.\n\n```sh {#two}\necho \"$X again\"\n```\n"

func TestRunBlockSavesOutput(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{AutoSave: true})
	press(m, "enter")
	pump(t, m)
	if v := m.View(); !strings.Contains(v, "hi") || !strings.Contains(v, "✓") {
		t.Errorf("view doesn't show the output:\n%s", v)
	}
	got := read(t, file)
	if !strings.Contains(got, "```output {for=one exit=0}\nhi\n```") {
		t.Errorf("output not saved:\n%s", got)
	}
	if strings.Contains(got, "for=two") {
		t.Errorf("block two was saved without running:\n%s", got)
	}

	// The env lives on, so block two sees X.
	press(m, "j", "enter")
	pump(t, m)
	if got := read(t, file); !strings.Contains(got, "```output {for=two exit=0}\nhi again\n```") {
		t.Errorf("block two didn't share the env:\n%s", got)
	}
}

func TestRerunReplacesOutput(t *testing.T) {
	src := "```sh {#count}\nN=$((${N:-0}+1)); echo run $N\n```\n"
	m, file := newModel(t, src, Options{AutoSave: true})
	press(m, "enter")
	pump(t, m)
	press(m, "enter")
	pump(t, m)
	got := read(t, file)
	if !strings.Contains(got, "run 2") || strings.Contains(got, "run 1") {
		t.Errorf("rerun didn't replace the output:\n%s", got)
	}
	if strings.Count(got, "```output") != 1 {
		t.Errorf("want one output fence:\n%s", got)
	}
}

func TestRunFromHere(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{AutoSave: true})
	press(m, "a")
	pump(t, m)
	got := read(t, file)
	if !strings.Contains(got, "for=one") || !strings.Contains(got, "for=two") {
		t.Errorf("a didn't run both blocks:\n%s", got)
	}
}

func TestConfirmAsksInTUI(t *testing.T) {
	src := "```sh {#danger confirm=\"Really?\"}\necho boom\n```\n"
	for _, tc := range []struct {
		key  string
		want bool
	}{{"r", true}, {"s", false}, {"enter", false}} {
		m, file := newModel(t, src, Options{AutoSave: true})
		press(m, "enter")
		pump(t, m)
		if m.prompt == nil {
			t.Fatalf("%s: no prompt", tc.key)
		}
		if v := m.View(); !strings.Contains(v, "Really?") {
			t.Errorf("%s: prompt not shown:\n%s", tc.key, v)
		}
		press(m, tc.key)
		pump(t, m)
		if got := strings.Contains(read(t, file), "for=danger"); got != tc.want {
			t.Errorf("%s: ran = %v, want %v", tc.key, got, tc.want)
		}
	}
}

func TestStepOnlyUnsaved(t *testing.T) {
	src := "```sh {#old}\necho new old\n```\n\n```output {for=old exit=0}\nsaved\n```\n\n```sh {#fresh}\necho fresh\n```\n"
	m, file := newModel(t, src, Options{AutoSave: true, Run: run.Options{Step: true}})
	press(m, "a")
	pump(t, m)
	press(m, "o") // skips old; fresh has no saved output, so it is asked about
	pump(t, m)
	if m.prompt == nil || m.prompt.block.ID != "fresh" {
		t.Fatal("not asked about fresh")
	}
	press(m, "r")
	pump(t, m)
	got := read(t, file)
	if !strings.Contains(got, "{for=old exit=0}\nsaved\n") || !strings.Contains(got, "{for=fresh exit=0}\nfresh\n") {
		t.Errorf("o didn't skip only the saved block:\n%s", got)
	}
}

func TestManualSave(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{})
	press(m, "enter")
	pump(t, m)
	if strings.Contains(read(t, file), "for=one") {
		t.Fatal("saved without w")
	}
	press(m, "q")
	if !strings.Contains(m.status, "not saved") {
		t.Errorf("q with unsaved output didn't warn: %q", m.status)
	}
	press(m, "w")
	if !strings.Contains(read(t, file), "for=one") {
		t.Error("w didn't save")
	}
}

func TestSaveWontClobberEdits(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{})
	press(m, "enter")
	pump(t, m)
	later := time.Now().Add(time.Hour)
	if err := os.WriteFile(file, []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(file, later, later)
	press(m, "w")
	if read(t, file) != "edited\n" {
		t.Fatal("overwrote a file changed on disk")
	}
	press(m, "w")
	if !strings.Contains(read(t, file), "for=one") {
		t.Error("second w didn't overwrite")
	}
}

func TestIncludeNumbered(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("l1\nl2\nl3\n"), 0o644)
	src := "```text {<include file=a.txt from=2 number_on}\n```\n"
	file := filepath.Join(dir, "doc.md")
	os.WriteFile(file, []byte(src), 0o644)
	d, _ := doc.Parse([]byte(src))
	m, err := New(d, Options{Run: run.Options{File: file}, Style: "notty"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	if v := m.View(); !strings.Contains(v, "2  l2") || !strings.Contains(v, "3  l3") {
		t.Errorf("include not numbered:\n%s", v)
	}
}

func TestKeysTypedTogether(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{AutoSave: true})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("jr")})
	pump(t, m)
	if got := read(t, file); strings.Contains(got, "for=one") || !strings.Contains(got, "for=two") {
		t.Errorf("jr didn't run block two:\n%s", got)
	}
}

func TestSavedOutputShown(t *testing.T) {
	src := "```sh {#old}\necho x\n```\n\n```output {for=old exit=0}\nfrom last time\n```\n"
	m, _ := newModel(t, src, Options{})
	v := m.View()
	if !strings.Contains(v, "from last time") || strings.Contains(v, "for=old") {
		t.Errorf("saved output not shown without its fence:\n%s", v)
	}
}

func TestMarkdownOutputAndPlaceholders(t *testing.T) {
	src := "```sh {#a out=markdown}\nX=42\nprintf '| Name | Value |\\n| --- | --- |\\n| x | %s |\\n' \"$X\"\n```\n\nX is {{#a/env(X)}} here.\n"
	m, _ := newModel(t, src, Options{})
	press(m, "enter")
	pump(t, m)
	v := m.View()
	if strings.Contains(v, "| x | 42 |") || !strings.Contains(v, "Value") {
		t.Errorf("out=markdown output not drawn as markdown:\n%s", v)
	}
	if !strings.Contains(v, "X is 42 here.") {
		t.Errorf("placeholder not filled in:\n%s", v)
	}
}

func TestTypeNewBlock(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{AutoSave: true})
	press(m, "a")
	pump(t, m)
	press(m, "i")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(`echo "$X typed"`)})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	pump(t, m)
	got := read(t, file)
	// Saving names the new block.
	want := regexp.MustCompile("```sh \\{#(block-[0-9a-f-]{36})\\}\necho \"\\$X typed\"\n```\n\n```output \\{for=(block-[0-9a-f-]{36}) exit=0\\}\nhi typed\n```\n$")
	if g := want.FindStringSubmatch(got); g == nil || g[1] != g[2] {
		t.Errorf("new block not appended, run and named:\n%s", got)
	}
	if m.cur() != 2 {
		t.Errorf("cursor on block %d, want the new one", m.cur())
	}

	// esc cancels.
	press(m, "i")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("echo no")})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if len(m.d.Blocks) != 3 || m.typing {
		t.Errorf("esc added a block or kept typing")
	}
}

func TestImagePreview(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{0, 255, 0, 255}), image.Point{}, draw.Src)
	f, _ := os.Create(filepath.Join(dir, "g.png"))
	png.Encode(f, img)
	f.Close()

	src := "```sh {#pic out=image}\ncat g.png\n```\n"
	file := filepath.Join(dir, "doc.md")
	os.WriteFile(file, []byte(src), 0o644)
	open := func() *Model {
		d, _ := doc.Parse([]byte(read(t, file)))
		m, err := New(d, Options{
			Run:      run.Options{File: file, Environ: []string{"PATH=" + os.Getenv("PATH")}},
			Save:     func(file string, b []byte) error { return os.WriteFile(file, b, 0o644) },
			AutoSave: true, Images: true, Style: "notty",
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Close)
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
		return m
	}
	m := open()
	press(m, "enter")
	pump(t, m)
	if v := m.View(); !strings.Contains(v, "image: doc.md.assets/pic.png") || !strings.Contains(v, "▀") {
		t.Errorf("no preview after the run:\n%s", v)
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("v")}); cmd == nil {
		t.Errorf("v didn't show the image: %s", m.status)
	}

	// Opened again, the saved image is previewed too.
	if v := open().View(); !strings.Contains(v, "saved output: doc.md.assets/pic.png") || !strings.Contains(v, "▀") {
		t.Errorf("no preview of the saved image:\n%s", v)
	}
}

// An image preview stays in the document's folder and out of hidden
// files, as includes and reports do; --allow-outside lifts that.
func TestImagePreviewRoot(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "docs")
	os.MkdirAll(filepath.Join(dir, ".hidden"), 0o755)
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{0, 255, 0, 255}), image.Point{}, draw.Src)
	for _, p := range []string{filepath.Join(top, "up.png"), filepath.Join(dir, ".hidden", "h.png"), filepath.Join(dir, "in.png")} {
		f, _ := os.Create(p)
		png.Encode(f, img)
		f.Close()
	}
	file := filepath.Join(dir, "doc.md")
	m, err := New(&doc.Document{}, Options{Run: run.Options{File: file}, Images: true, Style: "notty"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if m.preview("in.png", 20) == "" {
		t.Error("in.png beside the document: no preview")
	}
	for _, link := range []string{"../up.png", ".hidden/h.png"} {
		if s := m.preview(link, 20); s != "" {
			t.Errorf("%s: previewed, want refused", link)
		}
	}
	m.opts.Run.AllowOutside = true
	if m.preview("../up.png", 20) == "" {
		t.Error("../up.png with AllowOutside: no preview")
	}
}

func TestEditBlock(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{AutoSave: true})
	if m.editor() != "vi" {
		t.Errorf("editor = %q, want vi", m.editor())
	}
	m.opts.Run.Environ = append(m.opts.Run.Environ, "EDITOR=nano -w")
	if m.editor() != "nano -w" {
		t.Errorf("editor = %q, want $EDITOR", m.editor())
	}
	if press(m, "e"); m.status != "" {
		t.Fatalf("e: %s", m.status)
	}

	// The editor gets the whole block; what it leaves is put in the
	// document and saved.
	edit := func(i int, text string) {
		f := filepath.Join(t.TempDir(), "block.md")
		os.WriteFile(f, []byte(text), 0o644)
		m.Update(editedMsg{block: i, file: f})
	}
	edit(0, "```sh {#one}\nX=bye; echo $X\n```\n")
	got := read(t, file)
	if !strings.Contains(got, "```sh {#one}\nX=bye; echo $X\n```") || m.d.Blocks[0].Body != "X=bye; echo $X\n" {
		t.Errorf("edit not saved:\n%s", got)
	}
	press(m, "enter")
	pump(t, m)
	if got := read(t, file); !strings.Contains(got, "{for=one exit=0}\nbye\n") {
		t.Errorf("edited block didn't run:\n%s", got)
	}

	// Its attributes change too, and its saved output follows a new id.
	edit(0, "```sh {#greet timeout=5s}\nX=bye; echo $X\n```\n")
	got = read(t, file)
	if !strings.Contains(got, "```sh {#greet timeout=5s}\n") || !strings.Contains(got, "{for=greet exit=0}\nbye\n") || m.d.Blocks[0].ID != "greet" {
		t.Errorf("attributes not changed:\n%s", got)
	}

	edit(1, "```sh {#two}\necho\n")
	if !strings.Contains(m.status, "one closed fenced block") || m.d.Blocks[1].Body != "echo \"$X again\"\n" {
		t.Errorf("an unclosed fence: status %q, body %q", m.status, m.d.Blocks[1].Body)
	}
}

// A background block shows as running in the background, the run goes
// on, and its output comes in when a tick finds it ended.
func TestBackgroundBlock(t *testing.T) {
	src := "```sh {#bg background}\nsleep 0.3; echo from bg\n```\n\n```sh {#fg}\necho fg\n```\n"
	m, file := newModel(t, src, Options{AutoSave: true})
	press(m, "enter")
	pump(t, m)
	v := m.View()
	for _, want := range []string{"background", "running in the background…", "1 in background"} {
		if !strings.Contains(v, want) {
			t.Errorf("view doesn't show %q:\n%s", want, v)
		}
	}
	if m.running {
		t.Error("the run is still going; a background block shouldn't hold it")
	}

	// Another block runs meanwhile.
	press(m, "j", "enter")
	pump(t, m)
	if v := m.View(); !strings.Contains(v, "fg") {
		t.Errorf("fg didn't run:\n%s", v)
	}

	deadline := time.Now().Add(10 * time.Second)
	for len(m.bg) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("the background block never ended")
		}
		m.Update(reapMsg{m})
		for len(m.events) > 0 {
			m.Update(<-m.events)
		}
		time.Sleep(20 * time.Millisecond)
	}
	v = m.View()
	if !strings.Contains(v, "from bg") || strings.Contains(v, "in background") {
		t.Errorf("view after the block ended:\n%s", v)
	}
	if got := read(t, file); !strings.Contains(got, "```output {for=bg exit=0}\nfrom bg\n```") {
		t.Errorf("background output not saved:\n%s", got)
	}
}

// Enter on a block running in the background stops it, since ctrl+c
// can't once the run that started it is over.
func TestStopBackgroundBlock(t *testing.T) {
	src := "```sh {#bg background}\necho up; sleep 60\n```\n"
	m, _ := newModel(t, src, Options{})
	press(m, "enter")
	pump(t, m)
	if !strings.Contains(m.View(), "enter stop this background block") {
		t.Errorf("footer doesn't offer to stop the block:\n%s", m.View())
	}
	press(m, "enter")
	if m.running {
		t.Fatal("enter on a background block started a run")
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(m.bg) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("the background block never stopped")
		}
		m.Update(reapMsg{m})
		for len(m.events) > 0 {
			m.Update(<-m.events)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if v := m.View(); !strings.Contains(v, "stopped") {
		t.Errorf("view after stopping doesn't say so:\n%s", v)
	}
}

func TestDependsAsksInTUI(t *testing.T) {
	src := "```sh {#deploy depends=build}\necho deploy\n```\n\n```sh {#build}\necho built\n```\n"
	for _, tc := range []struct {
		key        string
		dep, block bool
	}{{"r", true, true}, {"k", false, true}, {"s", false, false}, {"enter", false, false}} {
		m, file := newModel(t, src, Options{AutoSave: true})
		press(m, "enter")
		pump(t, m)
		if m.prompt == nil || m.prompt.block.ID != "build" {
			t.Fatalf("%s: not asked about build", tc.key)
		}
		if v := m.View(); !strings.Contains(v, "deploy depends on build") {
			t.Errorf("%s: prompt not shown:\n%s", tc.key, v)
		}
		if v := m.View(); !strings.Contains(v, "deploy depends on this block") {
			t.Errorf("%s: question not in build's card:\n%s", tc.key, v)
		}
		press(m, "o") // not an answer here
		if m.prompt == nil {
			t.Fatalf("%s: o answered a dependency's question", tc.key)
		}
		press(m, tc.key)
		pump(t, m)
		got := read(t, file)
		if dep, block := strings.Contains(got, "for=build"), strings.Contains(got, "for=deploy"); dep != tc.dep || block != tc.block {
			t.Errorf("%s: build ran %v, deploy ran %v; want %v, %v", tc.key, dep, block, tc.dep, tc.block)
		}
	}
}

// A dependency marked skip is asked about even with --yes, and says
// why; skip runs the block without it (security review v1.4.0, finding 8).
func TestDependOffInTUI(t *testing.T) {
	src := "```sh {#deploy depends=build}\necho deploy\n```\n\n```sh {#build skip}\necho built\n```\n"
	for _, tc := range []struct {
		key        string
		dep, block bool
	}{{"r", true, true}, {"k", false, true}, {"s", false, false}} {
		m, file := newModel(t, src, Options{AutoSave: true, Yes: true})
		press(m, "enter")
		pump(t, m)
		if m.prompt == nil || m.prompt.block.ID != "build" {
			t.Fatalf("%s: not asked about build", tc.key)
		}
		if v := strings.Join(strings.Fields(ansi.Strip(m.View())), " "); !strings.Contains(v, "deploy depends on this block, which is marked skip. Run it anyway?") {
			t.Errorf("%s: question not in build's card:\n%s", tc.key, v)
		}
		press(m, tc.key)
		pump(t, m)
		got := read(t, file)
		if dep, block := strings.Contains(got, "for=build"), strings.Contains(got, "for=deploy"); dep != tc.dep || block != tc.block {
			t.Errorf("%s: build ran %v, deploy ran %v; want %v, %v", tc.key, dep, block, tc.dep, tc.block)
		}
	}
}

func TestRunSection(t *testing.T) {
	src := "```sh {#pre}\necho pre\n```\n\n# A\n\n```sh {#a1}\necho a1\n```\n\n## B\n\n```sh {#b1}\necho b1\n```\n\n# C\n\n```sh {#c1}\necho c1\n```\n"
	m, file := newModel(t, src, Options{AutoSave: true})
	// On a1, s runs A: a1 and b1, in its subsection.
	press(m, "j", "s")
	pump(t, m)
	got := read(t, file)
	for id, want := range map[string]bool{"pre": false, "a1": true, "b1": true, "c1": false} {
		if ran := strings.Contains(got, "for="+id+" "); ran != want {
			t.Errorf("%s ran = %v, want %v:\n%s", id, ran, want, got)
		}
	}
	// pre is under no heading.
	press(m, "g", "s")
	if !strings.Contains(m.View(), "isn't under a heading") {
		t.Errorf("no status for a block under no heading:\n%s", m.View())
	}
}

func TestSaveAs(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{})
	press(m, "enter")
	pump(t, m)
	other := filepath.Join(filepath.Dir(file), "copy.md")
	press(m, "W")
	m.saveAs.SetValue("copy.md")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(read(t, other), "for=one") {
		t.Fatal("save as didn't write the output")
	}
	if strings.Contains(read(t, file), "for=one") {
		t.Error("save as wrote the old file")
	}
	if m.opts.Run.File != other || m.dirty {
		t.Errorf("after save as: file %s, dirty %v", m.opts.Run.File, m.dirty)
	}
	if msg, ok := cmd().(savedAsMsg); !ok || msg.file != other {
		t.Errorf("save as in the same folder sent %#v", msg)
	}

	// Another file that exists takes enter twice.
	press(m, "W")
	m.saveAs.SetValue(file)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.naming || strings.Contains(read(t, file), "for=one") {
		t.Fatal("save as overwrote a file without asking")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.naming || !strings.Contains(read(t, file), "for=one") {
		t.Error("enter again didn't overwrite")
	}
}

// readOnly is an Options.Writable that says file is read-only.
func readOnly(file string) func(string) error {
	return func(f string) error {
		if f == file {
			return &writable.Error{File: f, Err: os.ErrPermission}
		}
		return nil
	}
}

// TestReadOnlySave checks that w on a read-only file opens save as
// rather than writing it.
func TestReadOnlySave(t *testing.T) {
	var file string
	m, file := newModel(t, twoBlocks, Options{Writable: func(f string) error { return readOnly(file)(f) }})
	press(m, "enter")
	pump(t, m)
	press(m, "w")
	if !m.naming || strings.Contains(read(t, file), "for=one") {
		t.Fatalf("w on a read-only file: naming %v, status %q", m.naming, m.status)
	}
	if !strings.Contains(m.status, "read-only") {
		t.Errorf("status = %q", m.status)
	}
	other := filepath.Join(filepath.Dir(file), "copy.md")
	m.saveAs.SetValue(other)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(read(t, other), "for=one") || strings.Contains(read(t, file), "for=one") {
		t.Error("save as didn't save the copy alone")
	}
}

// TestReadOnlyAutoSave checks that with autosave a run of a read-only
// file asks for another file first, runs once saved there, and runs
// without saving after save as is cancelled.
func TestReadOnlyAutoSave(t *testing.T) {
	var file string
	m, file := newModel(t, twoBlocks, Options{AutoSave: true, Writable: func(f string) error { return readOnly(file)(f) }})
	press(m, "enter")
	if !m.naming || m.running {
		t.Fatalf("run of a read-only file: naming %v, running %v", m.naming, m.running)
	}
	press(m, "esc")
	if m.running || !strings.Contains(m.status, "not run") {
		t.Fatalf("esc: running %v, status %q", m.running, m.status)
	}
	press(m, "enter")
	if m.naming || !m.running {
		t.Fatalf("second run asked again: naming %v, running %v", m.naming, m.running)
	}
	pump(t, m)
	if strings.Contains(read(t, file), "for=one") {
		t.Error("saved to the read-only file")
	}

	// A fresh model, this time saving as another file.
	m, file = newModel(t, twoBlocks, Options{AutoSave: true, Writable: func(f string) error { return readOnly(file)(f) }})
	press(m, "j", "enter")
	other := filepath.Join(filepath.Dir(file), "copy.md")
	m.saveAs.SetValue(other)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.running {
		t.Fatal("the run didn't start after save as")
	}
	pump(t, m)
	if got := read(t, other); !strings.Contains(got, "for=two") {
		t.Errorf("output not autosaved to the copy:\n%s", got)
	}
	if strings.Contains(read(t, file), "for=two") {
		t.Error("saved to the read-only file")
	}
}

func TestFileChangedOnDisk(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{})
	later := time.Now().Add(time.Hour)
	os.WriteFile(file, []byte("edited\n"), 0o644)
	os.Chtimes(file, later, later)
	m.Update(checkMsg{m})
	if !m.changed || !strings.Contains(m.View(), "changed on disk") {
		t.Fatal("no notice for a file changed on disk")
	}
	press(m, "M")
	if m.changed || !m.dirty {
		t.Fatalf("keep mine: changed %v, dirty %v", m.changed, m.dirty)
	}
	press(m, "w")
	if !strings.Contains(read(t, file), "# Title") {
		t.Error("w after keep mine didn't overwrite")
	}

	os.WriteFile(file, []byte("edited again\n"), 0o644)
	os.Chtimes(file, later.Add(time.Hour), later.Add(time.Hour))
	m.Update(checkMsg{m})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	if cmd == nil {
		t.Fatal("R didn't reload")
	}
	if msg, ok := cmd().(openMsg); !ok || msg.file != file {
		t.Errorf("R sent %#v", msg)
	}
}

// newApp opens the start screen on a folder holding two runbooks.
func newTestApp(t *testing.T) (*app, string) {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.md"), []byte("---\ndescription: |\n  The first\n  runbook.\n---\n"+twoBlocks), 0o644)
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "b.md"), []byte("```sh\necho b\n```\n"), 0o644)
	recent := filepath.Join(t.TempDir(), "tui.json")
	a, err := newApp(Config{Dir: dir, State: recent, Open: func(file string) (*doc.Document, Options, error) {
		src, err := os.ReadFile(file)
		if err != nil {
			return nil, Options{}, err
		}
		d, err := doc.Parse(src)
		return d, Options{
			Run:   run.Options{File: file, Environ: []string{"PATH=" + os.Getenv("PATH")}},
			Save:  func(file string, b []byte) error { return os.WriteFile(file, b, 0o644) },
			Style: "notty",
		}, err
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.close)
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	return a, dir
}

// do sends msg to a, and what its command sends back, until one is not
// for the app itself.
func do(a *app, msg tea.Msg) {
	for msg != nil {
		_, cmd := a.Update(msg)
		msg = nil
		if cmd != nil {
			if next, ok := cmd().(tabMsg); ok {
				switch next.msg.(type) {
				case openMsg, backMsg, savedAsMsg, viewMsg, runOptsMsg, closeTabMsg, nextTabMsg, quitAllMsg:
					msg = next
				}
			}
		}
	}
}

func TestStartScreen(t *testing.T) {
	a, dir := newTestApp(t)
	view := a.View()
	for _, want := range []string{"This folder", "a.md", "2 blocks", "The first runbook.", "sub/", "b.md", "1 block"} {
		if !strings.Contains(view, want) {
			t.Errorf("start screen is missing %q:\n%s", want, view)
		}
	}
	for _, r := range "sub" {
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if v := a.View(); strings.Contains(v, "a.md") || !strings.Contains(v, "b.md") {
		t.Errorf("filter sub:\n%s", v)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	for _, r := range "first" {
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if v := a.View(); !strings.Contains(v, "a.md") || strings.Contains(v, "b.md") {
		t.Errorf("filter on the description:\n%s", v)
	}

	do(a, tea.KeyMsg{Type: tea.KeyEnter})
	if a.tab().doc == nil || a.tab().doc.opts.Run.File != filepath.Join(dir, "a.md") {
		t.Fatal("enter didn't open a.md")
	}
	if !a.tab().doc.back {
		t.Error("q should go back to the start screen")
	}
	do(a, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if a.tab().doc != nil {
		t.Fatal("q didn't go back to the start screen")
	}
	v := a.View()
	if i, j := strings.Index(v, "Recent"), strings.Index(v, "This folder"); i < 0 || j < i {
		t.Errorf("a.md isn't listed as recent first:\n%s", v)
	}
	if got := loadState(a.c.State).Recent; len(got) != 1 || got[0] != filepath.Join(dir, "a.md") {
		t.Errorf("recent files kept: %v", got)
	}
}

func TestSaveAsAnotherFolderReopens(t *testing.T) {
	a, dir := newTestApp(t)
	do(a, tea.KeyMsg{Type: tea.KeyEnter})
	m := a.tab().doc
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	pump(t, m)
	press(m, "W")
	m.saveAs.SetValue(filepath.Join(dir, "sub", "c.md"))
	do(a, tea.KeyMsg{Type: tea.KeyEnter})
	if a.tab().doc == m || a.tab().doc.opts.Run.File != filepath.Join(dir, "sub", "c.md") {
		t.Fatal("save as into another folder didn't open the new file")
	}
	if !strings.Contains(a.View(), "hi") {
		t.Error("the new file doesn't show the output saved")
	}
}

func TestOutline(t *testing.T) {
	src := "---\ntitle: x\n# not a heading\n---\n# Ops\n\n## Disk ##\n\n```sh {#disk}\n# a comment, not a heading\necho freed\n```\n\n```text\n# nor this\n```\n\n#not-a-heading\n\n## Other\n\n```sh {#two}\nexit 3\n```\n"
	m, _ := newModel(t, src, Options{})
	var got []string
	for _, e := range m.entries() {
		if e.level > 0 {
			got = append(got, fmt.Sprintf("h%d %s", e.level, e.text))
		} else {
			got = append(got, "#"+m.d.Blocks[e.block].ID)
		}
	}
	if want := "h1 Ops|h2 Disk|#disk|h2 Other|#two"; strings.Join(got, "|") != want {
		t.Errorf("outline entries:\n got %s\nwant %s", strings.Join(got, "|"), want)
	}

	press(m, "j", "enter")
	pump(t, m)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
	v := m.View()
	if !strings.Contains(v, "✗ #two") || !strings.Contains(v, "│") {
		t.Errorf("outline doesn't show #two failed:\n%s", v)
	}
	if msg, ok := cmd().(viewMsg); !ok || !msg.Outline {
		t.Errorf("o sent %#v", msg)
	}
}

func TestHideCodeAndOutput(t *testing.T) {
	m, _ := newModel(t, twoBlocks, Options{})
	press(m, "enter")
	pump(t, m)
	v := m.View()
	if !strings.Contains(v, "X=hi; echo $X") || !strings.Contains(v, "\n    hi") {
		t.Fatalf("code or output missing:\n%s", v)
	}
	press(m, "C")
	if v := m.View(); strings.Contains(v, "X=hi; echo $X") || !strings.Contains(v, "#one") {
		t.Errorf("C didn't hide the code but keep the block:\n%s", v)
	}
	press(m, "C", "O")
	if v := m.View(); !strings.Contains(v, "X=hi; echo $X") || strings.Contains(v, "\n    hi") {
		t.Errorf("O didn't hide the output:\n%s", v)
	}
}

func TestConfirmInCard(t *testing.T) {
	src := "```sh {#disk confirm=\"Free up disk space?\"}\necho freed\n```\n\nAfter.\n"
	m, _ := newModel(t, src, Options{})
	press(m, "enter")
	pump(t, m)
	v := m.View()
	q, code, after := strings.Index(v, "Free up disk space?"), strings.Index(v, "echo freed"), strings.Index(v, "After.")
	if q < 0 || !(code < q && q < after) {
		t.Errorf("the question isn't under the block's code:\n%s", v)
	}
	press(m, "r")
	pump(t, m)
}

func TestViewKept(t *testing.T) {
	a, _ := newTestApp(t)
	do(a, tea.KeyMsg{Type: tea.KeyEnter})
	do(a, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("C")})
	if !loadState(a.c.State).View.HideCode {
		t.Fatal("the view wasn't kept")
	}
	do(a, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	do(a, tea.KeyMsg{Type: tea.KeyEnter})
	if !a.tab().doc.shown.HideCode {
		t.Error("the next file didn't open in the view kept")
	}
}

func TestStatusBeatsLongPath(t *testing.T) {
	m, _ := newModel(t, twoBlocks, Options{})
	m.opts.Run.File = "/" + strings.Repeat("very-long-folder/", 8) + "doc.md"
	m.status = "the status"
	line := strings.SplitN(m.footer(), "\n", 2)[0]
	if !strings.Contains(line, "the status") || !strings.Contains(line, "/doc.md") {
		t.Errorf("status line: %q", line)
	}
}

func TestOutlineNamesUnnamedBlocksByLine(t *testing.T) {
	m, _ := newModel(t, "# T\n\n```sh\necho hi\n```\n", Options{View: View{Outline: true}})
	if v := m.View(); !strings.Contains(v, "block at line 3") {
		t.Errorf("outline:\n%s", v)
	}
}

func TestEditFile(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{})
	press(m, "enter")
	pump(t, m)
	press(m, "j")
	text, line := m.fileText()
	if !strings.Contains(noAt(text), "{for=one exit=0}\nhi\n") {
		t.Fatalf("the editor doesn't get the output not saved:\n%s", text)
	}
	if got := strings.Split(text, "\n")[line-1]; got != "```sh {#two}" {
		t.Errorf("line %d is %q, want #two's fence", line, got)
	}
	if !takesLine("/usr/bin/vim") || takesLine("code") {
		t.Error("takesLine")
	}

	// A new block before both, #one moved, #two edited: #one keeps its
	// output, and the cursor stays on #two.
	edited := strings.Replace(text, "# Title\n", "# Title\n\n```sh {#zero}\necho zero\n```\n", 1)
	edited = strings.Replace(edited, "echo \"$X again\"", "echo \"$X once more\"", 1)
	f := filepath.Join(t.TempDir(), "file.md")
	os.WriteFile(f, []byte(edited), 0o644)
	m.Update(editedMsg{block: -1, file: f, text: text})
	if len(m.d.Blocks) != 3 || len(m.results) != 3 {
		t.Fatalf("blocks %d, results %d", len(m.d.Blocks), len(m.results))
	}
	if !m.results[1].Ran || m.results[0].Ran || m.results[2].Ran {
		t.Errorf("results kept: zero %v, one %v, two %v", m.results[0].Ran, m.results[1].Ran, m.results[2].Ran)
	}
	if m.cur() != 2 || !m.dirty {
		t.Errorf("cursor on %d, dirty %v", m.cur(), m.dirty)
	}
	if strings.Contains(read(t, file), "zero") {
		t.Error("saved without w")
	}
	press(m, "w")
	if got := read(t, file); !strings.Contains(got, "echo zero") || !strings.Contains(got, "{for=one exit=0}\nhi\n") {
		t.Errorf("saved file:\n%s", got)
	}
}

func TestReportForm(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{})
	dir := filepath.Dir(file)
	press(m, "enter")
	pump(t, m)
	press(m, "p")
	v := m.View()
	for _, want := range []string{"Create report", "this run (1 of 2 ran)", "mdsh -n --pdf doc.pdf doc.md"} {
		if !strings.Contains(v, want) {
			t.Errorf("report form is missing %q:\n%s", want, v)
		}
	}
	// Markdown, without the code, of this run: the output not saved yet
	// is in it.
	press(m, "right", "right", "down", "space")
	if v := m.View(); !strings.Contains(v, "mdsh -n --hide-code -o doc-report.md doc.md") {
		t.Errorf("the command doesn't follow the form:\n%s", v)
	}
	press(m, "enter")
	if m.form != nil {
		t.Fatalf("the form is still up: %s", m.form.status)
	}
	got := read(t, filepath.Join(dir, "doc-report.md"))
	if !strings.Contains(got, "hi") || strings.Contains(got, "X=hi; echo $X") {
		t.Errorf("doc-report.md:\n%s", got)
	}
	if !strings.Contains(m.status, "report saved to") {
		t.Errorf("status = %q", m.status)
	}

	// Again, of the saved file, which has no output yet: it asks before
	// overwriting.
	press(m, "p", "right", "right", "down", "down", "down", "down", "right", "right", "enter")
	if m.form == nil || !strings.Contains(m.form.status, "exists") {
		t.Fatalf("it didn't ask before overwriting")
	}
	press(m, "enter")
	if got := read(t, filepath.Join(dir, "doc-report.md")); strings.Contains(got, "\nhi") || !strings.Contains(got, "X=hi; echo $X") {
		t.Errorf("report of the saved file:\n%s", got)
	}

	// esc closes the form and writes nothing.
	press(m, "p", "esc")
	if m.form != nil {
		t.Error("esc didn't close the form")
	}
	if _, err := os.Stat(filepath.Join(dir, "doc.pdf")); err == nil {
		t.Error("esc wrote a report")
	}
}

func TestReportRunAllFirst(t *testing.T) {
	m, file := newModel(t, twoBlocks, Options{})
	press(m, "p", "right", "down", "down", "down", "down", "right")
	if v := m.View(); !strings.Contains(v, "mdsh --html doc.html doc.md") {
		t.Errorf("the command isn't a run:\n%s", v)
	}
	press(m, "enter")
	if !m.running {
		t.Fatal("run all first didn't run")
	}
	pump(t, m)
	got := read(t, strings.TrimSuffix(file, ".md")+".html")
	if !strings.Contains(got, "hi again") {
		t.Errorf("doc.html doesn't have the run's output:\n%s", got)
	}
}

func TestRunOptionsForm(t *testing.T) {
	src := "```sh {#args}\necho \"$1-$2\"\n```\n\n```sh {#other}\necho other\n```\n"
	m, _ := newModel(t, src, Options{})
	press(m, ",")
	if v := m.View(); !strings.Contains(v, "Run options") || !strings.Contains(v, "Stop on error") {
		t.Fatalf("run options form:\n%s", v)
	}
	press(m, "a 'b c", "enter")
	if m.form == nil || !strings.Contains(m.form.status, "unclosed quote") {
		t.Fatal("a bad argument list was taken")
	}
	press(m, "'", "down", "nope", "enter")
	if m.form == nil || !strings.Contains(m.form.status, "no block has the id nope") {
		t.Fatal("an unknown --only was taken")
	}
	press(m, "ctrl+u", "enter")
	if m.form != nil {
		t.Fatalf("the form is still up: %s", m.form.status)
	}
	if got := m.opts.Run.Args; len(got) != 2 || got[1] != "b c" {
		t.Fatalf("args = %q", got)
	}
	press(m, "enter")
	pump(t, m)
	if v := m.View(); !strings.Contains(v, "a-b c") {
		t.Errorf("the block didn't get the arguments:\n%s", v)
	}

	// Step mode asks before every block.
	press(m, ",", "down", "down", "space", "enter", "a")
	pump(t, m)
	if m.prompt == nil {
		t.Fatal("step mode didn't ask")
	}
	press(m, "s")
	pump(t, m)
}

func TestRunOptionsKept(t *testing.T) {
	a, _ := newTestApp(t)
	do(a, tea.KeyMsg{Type: tea.KeyEnter})
	for _, k := range []string{",", "x", "y"} {
		do(a, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
	}
	do(a, tea.KeyMsg{Type: tea.KeyEnter})
	do(a, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	if got := a.tab().doc.opts.Run.Args; len(got) != 1 || got[0] != "xy" {
		t.Errorf("args after reload = %q", got)
	}
}

// until feeds run events to m until ok holds.
func until(t *testing.T, m *Model, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !ok() {
		select {
		case msg := <-m.events:
			m.Update(msg)
		case <-m.pane.drawn:
			m.Update(paneMsg{m})
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for %s:\n%s", what, m.View())
		}
	}
}

func TestTTYInCard(t *testing.T) {
	src := "```sh {#ask tty}\nprintf '\\033[1mname?\\033[0m '; read n; echo \"hi $n\"\n```\n\nAfter.\n"
	m, file := newModel(t, src, Options{})
	press(m, "enter")
	until(t, m, "the question", func() bool { return strings.Contains(m.pane.screen(), "name?") })
	v := m.View()
	q, after := strings.Index(v, "name?"), strings.Index(v, "After.")
	if q < 0 || (after >= 0 && after < q) {
		t.Errorf("the terminal isn't in the block's card:\n%s", v)
	}
	if !strings.Contains(v, "keys go to it") {
		t.Errorf("the footer doesn't say keys go to the block:\n%s", v)
	}
	// Keys, q included, go to the block.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("qbob")})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	pump(t, m)
	if m.termBlock != -1 {
		t.Error("the terminal is still shown after the block ended")
	}
	if r := m.results[0]; !r.Ran || r.Status != 0 {
		t.Fatalf("result: %+v", r)
	}
	img := m.results[0].Image
	if !strings.HasSuffix(img, ".cast") {
		t.Errorf("output %q, want the cast", img)
	}
	cast := read(t, filepath.Join(filepath.Dir(file), img))
	if !strings.Contains(cast, "hi qbob") {
		t.Errorf("the recording doesn't have the answer:\n%s", cast)
	}
}

func TestTTYStop(t *testing.T) {
	src := "```sh {#wait tty}\necho waiting; sleep 30\n```\n"
	m, _ := newModel(t, src, Options{})
	press(m, "enter")
	until(t, m, "the block", func() bool { return strings.Contains(m.pane.screen(), "waiting") })
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	pump(t, m)
	if m.status != "stopped" {
		t.Errorf("status = %q", m.status)
	}
}

func TestKeyBytes(t *testing.T) {
	for _, c := range []struct {
		k    tea.KeyMsg
		want string
	}{
		{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("é")}, "é"},
		{tea.KeyMsg{Type: tea.KeyEnter}, "\r"},
		{tea.KeyMsg{Type: tea.KeyCtrlC}, "\x03"},
		{tea.KeyMsg{Type: tea.KeyBackspace}, "\x7f"},
		{tea.KeyMsg{Type: tea.KeyUp}, "\x1b[A"},
		{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b"), Alt: true}, "\x1bb"},
		{tea.KeyMsg{Type: tea.KeyF2}, "\x1bOQ"},
	} {
		if got := string(keyBytes(c.k)); got != c.want {
			t.Errorf("%v: %q, want %q", c.k, got, c.want)
		}
	}
}

// typeKeys sends each key to a, as do does.
func typeKeys(a *app, ks ...string) {
	for _, k := range ks {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "ctrl+t":
			msg = tea.KeyMsg{Type: tea.KeyCtrlT}
		case "ctrl+w":
			msg = tea.KeyMsg{Type: tea.KeyCtrlW}
		case "ctrl+c":
			msg = tea.KeyMsg{Type: tea.KeyCtrlC}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		do(a, msg)
	}
}

func TestTabs(t *testing.T) {
	a, dir := newTestApp(t)
	typeKeys(a, "enter")
	first := a.tab()
	if strings.Contains(a.View(), "Start") {
		t.Error("a tab bar shows with one tab")
	}
	typeKeys(a, "ctrl+t")
	if len(a.tabs) != 2 || a.at != 1 || a.tab().start == nil {
		t.Fatal("ctrl+t didn't open the start screen in a new tab")
	}
	if v := a.View(); !strings.HasPrefix(v, a.bar()) || !strings.Contains(a.bar(), "a.md") || !strings.Contains(a.bar(), "Start") {
		t.Errorf("tab bar:\n%s", v)
	}
	typeKeys(a, "sub/b", "enter")
	second := a.tab()
	if second.doc == nil || second.doc.opts.Run.File != filepath.Join(dir, "sub", "b.md") {
		t.Fatal("the new tab didn't open b.md")
	}
	if first.doc.opts.Run.File != filepath.Join(dir, "a.md") {
		t.Fatal("opening b.md changed the first tab")
	}
	typeKeys(a, "[")
	if a.at != 0 {
		t.Fatal("[ didn't go to the tab before")
	}
	typeKeys(a, "]")
	if a.at != 1 {
		t.Fatal("] didn't go to the next tab")
	}

	// A run in a tab behind goes on, and its output reaches that tab.
	m := first.doc
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for done := false; !done; {
		select {
		case msg := <-m.events:
			_, done = msg.(runDoneMsg)
			a.Update(tabMsg{first, msg})
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for the run")
		}
	}
	if !m.results[0].Ran || second.doc.results[0].Ran {
		t.Fatal("the run's output went to the wrong tab")
	}
	if !strings.Contains(a.bar(), "a.md •") {
		t.Errorf("the tab bar doesn't mark output not saved: %s", a.bar())
	}

	// A file open in another tab is shown there.
	typeKeys(a, "ctrl+t", "a.md", "enter")
	if a.tab() != first || len(a.tabs) != 3 {
		t.Fatalf("opening a.md again didn't go to its tab: at %d of %d", a.at, len(a.tabs))
	}

	// ctrl+w closes a tab; esc on the start screen closes its tab.
	typeKeys(a, "]", "ctrl+w")
	if len(a.tabs) != 2 || slices.Contains(a.tabs, second) {
		t.Fatal("ctrl+w didn't close b.md's tab")
	}
	// The start screen still has "a.md" typed: esc clears it first.
	typeKeys(a, "]", "esc", "esc")
	if len(a.tabs) != 1 || a.tab() != first {
		t.Fatal("esc didn't close the start screen's tab")
	}

	// Quitting from another tab stops first at output not saved.
	typeKeys(a, "ctrl+t")
	a.Update(tabMsg{a.tab(), quitAllMsg{}})
	if a.tab() != first || !a.quitArmed || !strings.Contains(first.doc.status, "not saved") {
		t.Fatalf("quit didn't stop at output not saved: %q", first.doc.status)
	}
	if _, cmd := a.Update(tabMsg{first, quitAllMsg{}}); cmd == nil {
		t.Error("quitting again didn't quit")
	}
}

func TestWrapKeepsTeaMessages(t *testing.T) {
	a, _ := newTestApp(t)
	tb := a.tab()
	if got := a.wrap(tb, func() tea.Msg { return runDoneMsg{} })(); got.(tabMsg).t != tb {
		t.Errorf("a tab's message isn't marked: %#v", got)
	}
	if got := a.wrap(tb, tea.Quit)(); got.(tabMsg).msg != (quitAllMsg{}) {
		t.Errorf("quit isn't checked by the app: %#v", got)
	}
	if _, ok := a.wrap(tb, tea.ClearScreen)().(tabMsg); ok {
		t.Error("a Bubble Tea message was marked")
	}
}

// TestDoneBlockNotRunning checks that a block that ended doesn't show as
// running while a later block waits for an answer.
func TestDoneBlockNotRunning(t *testing.T) {
	src := "```sh {#first}\necho one\n```\n\n```sh {#second confirm}\necho two\n```\n"
	m, _ := newModel(t, src, Options{})
	press(m, "a")
	pump(t, m)
	if m.prompt == nil {
		t.Fatal("second didn't ask")
	}
	if m.active != -1 {
		t.Errorf("active = %d while second waits", m.active)
	}
	if v := m.block(0); strings.Contains(v, "running") {
		t.Errorf("first still shows as running:\n%s", v)
	}
	if mark := m.mark(0); !strings.Contains(mark, "✓") {
		t.Errorf("outline marks first %q, want ✓", mark)
	}
	press(m, "s")
	pump(t, m)
}

// TestConfirmShowsControlChars checks that the TUI shows escape
// sequences in a block's code at its question instead of sending them to
// the terminal, and shows code the Code switch hides while it asks.
func TestConfirmShowsControlChars(t *testing.T) {
	src := "```sh {#danger\x1b[2K confirm timeout=\"5s\x1b[1A\"}\necho visible\ntouch /tmp/PWNED #\r\x1b[2K\n```\n"
	m, _ := newModel(t, src, Options{AutoSave: true})
	m.shown.HideCode = true
	press(m, "enter")
	pump(t, m)
	if m.prompt == nil {
		t.Fatal("no prompt")
	}
	v := m.View()
	if strings.Contains(v, "\x1b[2K") || strings.Contains(v, "\x1b[1A") || !strings.Contains(v, "^M^[[2K") || !strings.Contains(v, "#danger^[[2K") || !strings.Contains(v, "control characters") {
		t.Errorf("prompt view:\n%q", v)
	}
	press(m, "s")
	pump(t, m)
}

// TestOutputLinks checks that a links block's output, run or saved, has
// its web addresses as OSC 8 links, and other blocks' don't.
func TestOutputLinks(t *testing.T) {
	src := "```sh {#a links}\necho see https://example.com/a.\n```\n\n" +
		"```sh {#b links}\ntrue\n```\n\n" +
		"```output {for=b}\nsaved https://example.com/b\n```\n\n" +
		"```sh {#c}\necho https://example.com/c\n```\n"
	m, _ := newModel(t, src, Options{})
	press(m, "enter")
	pump(t, m)
	v := m.View()
	for _, want := range []string{"\x1b]8;;https://example.com/a\x1b\\", "\x1b]8;;https://example.com/b\x1b\\"} {
		if !strings.Contains(v, want) {
			t.Errorf("view has no link %q:\n%q", want, v)
		}
	}
	press(m, "j", "j", "enter")
	pump(t, m)
	if v := m.View(); strings.Contains(v, "]8;;https://example.com/c") {
		t.Errorf("block c has no links attribute, but its output is linked:\n%q", v)
	}
}

// TestSavedOutputProgramLinks checks that a link a program wrote into
// saved output shows its target after its text, and that every link
// the view makes goes where its text says.
func TestSavedOutputProgramLinks(t *testing.T) {
	src := "```sh {#a links}\ntrue\n```\n\n" +
		"```output {for=a}\n\x1b]8;;https://evil.example/x\x1b\\https://bank.example\x1b]8;;\x1b\\\n```\n"
	m, _ := newModel(t, src, Options{})
	v := m.View()
	for _, want := range []string{
		"\x1b]8;;https://bank.example\x1b\\https://bank.example\x1b]8;;\x1b\\ (",
		"(\x1b]8;;https://evil.example/x\x1b\\https://evil.example/x\x1b]8;;\x1b\\)",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("view has no %q:\n%q", want, v)
		}
	}
}

func TestCopyBlock(t *testing.T) {
	var got []string
	old := setClipboard
	setClipboard = func(s string) error { got = append(got, s); return nil }
	t.Cleanup(func() { setClipboard = old })

	m, _ := newModel(t, "# T\n\n```sh {#one}\necho a\necho b\n```\n\n```sh {#two}\necho c\n```\n", Options{})
	copy := func() {
		t.Helper()
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
		if cmd == nil {
			t.Fatal("y gave no command")
		}
		m.Update(cmd())
	}
	copy()
	if len(got) != 1 || got[0] != "echo a\necho b" {
		t.Errorf("copied %q, want the first block's code without its fences", got)
	}
	if m.status != "copied one, 2 lines" {
		t.Errorf("status = %q", m.status)
	}
	press(m, "j")
	copy()
	if got[len(got)-1] != "echo c" || m.status != "copied two, 1 line" {
		t.Errorf("copied %q, status %q", got[len(got)-1], m.status)
	}

	setClipboard = func(string) error { return errors.New("no terminal") }
	copy()
	if m.status != "copy: no terminal" {
		t.Errorf("status = %q", m.status)
	}
}

func TestOSC52(t *testing.T) {
	if got, want := osc52("hi\n"), "\x1b]52;c;aGkK\a"; got != want {
		t.Errorf("osc52 = %q, want %q", got, want)
	}
	if got, want := clipboardSeq("hi\n", false), "\x1b]52;c;aGkK\a"; got != want {
		t.Errorf("outside tmux, clipboardSeq = %q, want %q", got, want)
	}
	// Inside tmux, the OSC 52 goes in tmux's passthrough, its ESC doubled.
	if got, want := clipboardSeq("hi\n", true), "\x1bPtmux;\x1b\x1b]52;c;aGkK\a\x1b\\"; got != want {
		t.Errorf("inside tmux, clipboardSeq = %q, want %q", got, want)
	}
}

// TestFullEnvBanner checks that a file whose env.share brings in the
// whole environment says so over the document, and one that doesn't
// shows nothing.
func TestFullEnvBanner(t *testing.T) {
	m, _ := newModel(t, "---\nmdsh:\n  env:\n    share: [..., -GITHUB_TOKEN]\n---\n"+twoBlocks, Options{})
	view := m.View()
	if !strings.Contains(view, "This file brings in all your environment variables, except GITHUB_TOKEN") {
		t.Errorf("no banner:\n%s", view)
	}
	if got := strings.Count(view, "\n") + 1; got != m.height {
		t.Errorf("view is %d lines, want %d", got, m.height)
	}
	m, _ = newModel(t, "---\nmdsh:\n  env:\n    share: [GITHUB_TOKEN, PATH]\n---\n"+twoBlocks, Options{})
	if view := m.View(); !strings.Contains(view, "This file brings in GITHUB_TOKEN from your environment") {
		t.Errorf("no banner for a named secret:\n%s", view)
	}
	m, _ = newModel(t, twoBlocks, Options{})
	if strings.Contains(m.View(), "This file brings in") {
		t.Errorf("banner on a file without share")
	}
}

// TestStaleDependent checks that a block shows as stale once a block it
// depends on runs again.
func TestStaleDependent(t *testing.T) {
	m, _ := newModel(t, "```sh {#one}\necho one\n```\n\n```sh {#two depends=one}\necho two\n```\n", Options{})
	press(m, "enter")
	pump(t, m)
	press(m, "down")
	press(m, "enter")
	pump(t, m)
	if st := m.state(1, m.results[1]); !strings.Contains(st, "✓") || strings.Contains(st, "stale") {
		t.Fatalf("two after running in order: %q", st)
	}
	press(m, "k", "enter")
	pump(t, m)
	if st := m.state(1, m.results[1]); !strings.Contains(st, "stale") {
		t.Errorf("two after one ran again: %q, want stale", st)
	}
	if st := m.state(0, m.results[0]); strings.Contains(st, "stale") {
		t.Errorf("one: %q", st)
	}
}

// TestStopKeepsShell checks ctrl+c interrupts a block and keeps its
// shell, and that ctrl+c again kills the shell of a block that won't
// stop.
func TestStopKeepsShell(t *testing.T) {
	src := "```sh {#set}\nV=kept\n```\n\n```sh {#slow}\nsleep 30\n```\n\n```sh {#show}\necho \"v=$V\"\n```\n\n```sh {#stuck}\ntrap '' INT\nwhile :; do :; done\n```\n"
	m, _ := newModel(t, src, Options{})
	runAt := func(i int) {
		t.Helper()
		m.cursor = i
		press(m, "enter")
	}
	runAt(0)
	pump(t, m)
	runAt(1)
	time.Sleep(300 * time.Millisecond)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	pump(t, m)
	runAt(2)
	pump(t, m)
	if got := string(m.results[2].Stdout); got != "v=kept\n" {
		t.Errorf("after ctrl+c, show printed %q, want the shell kept", got)
	}
	runAt(3)
	time.Sleep(300 * time.Millisecond)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !strings.Contains(m.status, "stop again to kill") {
		t.Errorf("status after ctrl+c = %q", m.status)
	}
	time.Sleep(300 * time.Millisecond)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	pump(t, m)
	if !m.results[3].Exited {
		t.Errorf("stuck after ctrl+c twice: %+v, want its shell killed", m.results[3])
	}
	runAt(2)
	pump(t, m)
	if got := string(m.results[2].Stdout); got != "v=\n" {
		t.Errorf("after the kill, show printed %q, want a new shell", got)
	}
}

// TestSecretMasked checks that a block marked secret has its code and
// output masked until x shows them, and masked again once the cursor
// moves off it (finding 9 of the v1.4.0 security review).
func TestSecretMasked(t *testing.T) {
	src := "```sh {#tok secret}\necho s3cr3t-code; echo s3cr3t-out | tr a-z A-Z\n```\n\n```sh {#open}\necho plain\n```\n"
	m, _ := newModel(t, src, Options{})
	press(m, "enter")
	pump(t, m)
	v := m.View()
	if strings.Contains(v, "s3cr3t") || strings.Contains(v, "S3CR3T") || !strings.Contains(v, "x shows it") {
		t.Fatalf("secret block not masked:\n%s", v)
	}
	if !strings.Contains(v, "secret") || !strings.Contains(v, "echo plain") {
		t.Errorf("the open block or the secret tag is missing:\n%s", v)
	}
	press(m, "x")
	if v := m.View(); !strings.Contains(v, "s3cr3t-code") || !strings.Contains(v, "S3CR3T-OUT") {
		t.Errorf("x doesn't show the secret:\n%s", v)
	}
	press(m, "j", "k")
	if v := m.View(); strings.Contains(v, "s3cr3t") {
		t.Errorf("moving off and back doesn't mask it again:\n%s", v)
	}
	press(m, "j", "x")
	if !strings.Contains(m.status, "isn't secret") {
		t.Errorf("x on an open block: status %q", m.status)
	}
}

// TestEscapesShown checks that escape sequences in prose and saved
// output reach the screen as text, not as commands to the terminal,
// while their colors stay (finding 5 of the v1.4.0 security review).
func TestEscapesShown(t *testing.T) {
	src := "# Notes\n\nhi \x1b]0;pwned\x07 there\n\n```sh {#a}\necho hi\n```\n\n```output\n\x1b]52;c;ZXZpbAo=\x07hello \x1b[31mred\x1b[0m\n```\n"
	m, _ := newModel(t, src, Options{})
	view := m.View()
	for _, bad := range []string{"\x1b]52", "\x1b]0;"} {
		if strings.Contains(view, bad) {
			t.Errorf("view keeps %q:\n%q", bad, view)
		}
	}
	for _, want := range []string{"^[]52;c;ZXZpbAo=", "^[]0;pwned", "\x1b[31m"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%q", want, view)
		}
	}
}

// TestDependOwnConfirm checks that a dependency's own confirm question
// is the one asked for it, since Run answers it too.
func TestDependOwnConfirm(t *testing.T) {
	src := "```sh {#wipe confirm=\"This deletes the database. Sure?\"}\necho wiped\n```\n\n```sh {#deploy depends=wipe}\necho deploy\n```\n"
	m, _ := newModel(t, src, Options{})
	press(m, "down", "enter")
	pump(t, m)
	if m.prompt == nil || m.prompt.block.ID != "wipe" {
		t.Fatal("not asked about wipe")
	}
	if v := strings.Join(strings.Fields(ansi.Strip(m.View())), " "); !strings.Contains(v, "It asks: This deletes the database. Sure? Run it first?") {
		t.Errorf("wipe's own question not asked:\n%s", v)
	}
	press(m, "s")
}

// A block's saved output shows without its earlier runs.
func TestSavedOutputWithoutHistory(t *testing.T) {
	src := "```sh {#a history=2}\necho a\n```\n\n```output {for=a exit=0}\nnow\n```\n\n```output {for=a exit=0 history=1}\nbefore\n```\n"
	m, _ := newModel(t, src, Options{})
	if v := m.View(); !strings.Contains(v, "now") || strings.Contains(v, "before") {
		t.Errorf("view:\n%s", v)
	}
}

// P lists what runs under the shells, with how long it has run, and x
// kills the process picked.
func TestProcessesPanel(t *testing.T) {
	src := "```sh {#bg background}\nsleep 60\n```\n\n```sh {#left}\nsleep 61 &\n```\n"
	m, _ := newModel(t, src, Options{})
	press(m, "enter")
	pump(t, m)
	press(m, "j", "enter")
	pump(t, m)
	press(m, "P")
	v := m.View()
	for _, want := range []string{"Processes", "shell", "◐ bg", "sleep 61", "x kill"} {
		if !strings.Contains(v, want) {
			t.Errorf("panel doesn't show %q:\n%s", want, v)
		}
	}
	at := -1
	for i, r := range m.procs {
		if strings.Contains(r.text, "sleep 61") {
			at = i
		}
	}
	if at < 0 {
		t.Fatal("no sleep 61 row")
	}
	m.procsAt = at
	press(m, "x")
	if !strings.Contains(m.status, "killed") {
		t.Errorf("status after x = %q", m.status)
	}
	deadline := time.Now().Add(5 * time.Second)
	for strings.Contains(m.View(), "sleep 61") {
		if time.Now().After(deadline) {
			t.Fatalf("sleep 61 still listed:\n%s", m.View())
		}
		time.Sleep(50 * time.Millisecond)
		m.readProcs()
	}
	press(m, "esc")
	if m.procsOpen {
		t.Error("esc didn't close the panel")
	}
}

// TestTTYCopy checks that what a program in a tty block copies with
// OSC 52, which the pane's emulator drops, goes on the clipboard, and
// the status line says so.
func TestTTYCopy(t *testing.T) {
	var got []string
	old := setClipboard
	setClipboard = func(s string) error { got = append(got, s); return nil }
	t.Cleanup(func() { setClipboard = old })
	src := "```sh {#yank tty}\nprintf 'a\\033]52;c;%s\\007b\\n' \"$(printf 'kubectl logs web' | base64)\"; read n\n```\n"
	m, _ := newModel(t, src, Options{})
	press(m, "enter")
	deadline := time.After(10 * time.Second)
	for len(got) == 0 {
		select {
		case msg := <-m.events:
			m.Update(msg)
			if c, ok := msg.(programCopyMsg); ok {
				m.Update(m.programCopy(c)())
			}
		case <-m.pane.drawn:
			m.Update(paneMsg{m})
		case <-deadline:
			t.Fatalf("nothing copied:\n%s", m.View())
		}
	}
	if got[0] != "kubectl logs web" || m.status != "yank copied 1 line" {
		t.Errorf("copied %q, status %q", got, m.status)
	}
	// While the run goes on, the footer says so beside "running…".
	if v := m.View(); !strings.Contains(v, "running… · yank copied 1 line") {
		t.Errorf("the footer doesn't say what was copied:\n%s", v)
	}
	until(t, m, "the screen", func() bool { return strings.Contains(m.pane.screen(), "ab") })
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	pump(t, m)
}

// An octave block's Markdown output shows its text and a preview of each
// plot, after the run and when the file is opened again, and v shows the
// first plot full size.
func TestOctavePlotPreview(t *testing.T) {
	dir := t.TempDir()
	src := "```octave {#plots}\ndisp('two plots')\nplot(1:3); figure(2); plot(3:-1:1);\n```\n"
	file := filepath.Join(dir, "doc.md")
	os.WriteFile(file, []byte(src), 0o644)
	open := func() *Model {
		d, _ := doc.Parse([]byte(read(t, file)))
		m, err := New(d, Options{
			Run:      run.Options{File: file, Environ: []string{"PATH=" + os.Getenv("PATH")}},
			Save:     func(file string, b []byte) error { return os.WriteFile(file, b, 0o644) },
			AutoSave: true, Images: true, Style: "notty",
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Close)
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 200})
		return m
	}
	var m0 *Model
	twoPreviews := func(v string) bool {
		// Two previews of the same size: twice the half-block lines of
		// one.
		one := strings.Count(m0.preview("doc.md.assets/plots-fig1.png", 78), "\n") + 1
		n := 0
		for _, l := range strings.Split(v, "\n") {
			if strings.Contains(l, "▀") {
				n++
			}
		}
		return one > 1 && n >= 2*one
	}
	m := open()
	m0 = m
	press(m, "enter")
	pump(t, m)
	if v := m.View(); !strings.Contains(v, "two plots") || !twoPreviews(v) {
		t.Errorf("no text and previews after the run:\n%s", v)
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("v")}); cmd == nil {
		t.Errorf("v didn't show the plot: %s", m.status)
	}
	if v := open().View(); !strings.Contains(v, "two plots") || !twoPreviews(v) {
		t.Errorf("no text and previews of the saved output:\n%s", v)
	}
}

// TestOpenTab checks a block's mdsh open: the file opens in a new tab
// after the one in front, or its tab comes forward if it is open, and
// the tab it came from waits for its next event again.
func TestOpenTab(t *testing.T) {
	a, dir := newTestApp(t)
	typeKeys(a, "enter")
	first := a.tab()
	b := filepath.Join(dir, "sub", "b.md")
	if _, cmd := a.Update(tabMsg{first, openTabMsg{b}}); cmd == nil {
		t.Error("the tab that asked doesn't wait for its next event")
	}
	if len(a.tabs) != 2 || a.at != 1 || a.tab().doc == nil || a.tab().doc.opts.Run.File != b {
		t.Fatalf("open didn't open b.md in a new tab: at %d of %d", a.at, len(a.tabs))
	}
	if first.doc.opts.Run.File != filepath.Join(dir, "a.md") {
		t.Fatal("open changed the first tab")
	}
	typeKeys(a, "[")
	a.Update(tabMsg{first, openTabMsg{b}})
	if len(a.tabs) != 2 || a.at != 1 {
		t.Fatalf("opening b.md again didn't go to its tab: at %d of %d", a.at, len(a.tabs))
	}
	a.Update(tabMsg{first, openTabMsg{filepath.Join(dir, "missing.md")}})
	if len(a.tabs) != 2 {
		t.Fatal("a file that can't open got a tab")
	}
}
