package notebook

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gdey/markdownshell/doc"
)

const tasksSrc = "---\ntodo: |\n  - [ ] not a task\n---\n" +
	"- [ ] one\n- [x] two\n\n" +
	"<!-- mdsh:if {{$MDSH_GUI_NEVER_SET}} -->\n- [X] hidden\n<!-- mdsh:end -->\n" +
	"> - [ ] quoted\n\n" +
	"```sh {#a out=markdown}\necho '- [ ] output'\n```\n" +
	"<!-- mdsh:output for=\"a\" -->\n- [ ] output\n<!-- /mdsh:output -->\n\n" +
	"```\n- [ ] code\n```\n\n" +
	"1. [ ] last\n"

func TestTasks(t *testing.T) {
	file := write(t, tasksSrc)
	n, err := Open(file, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	var got [][]int
	for _, c := range n.Cells() {
		if len(c.Tasks) > 0 {
			got = append(got, c.Tasks)
		}
		if len(c.OutputTasks) > 0 {
			got = append(got, c.OutputTasks)
		}
		if boxes := strings.Count(c.HTML, `type="checkbox"`); c.Block < 0 && boxes != len(c.Tasks) {
			t.Errorf("cell %q has %d checkboxes and tasks %v", tasksSrc[c.From:c.To], boxes, c.Tasks)
		}
	}
	// The hidden task is 2, so no cell shows it. Task 4 is in a's
	// output.
	if want := [][]int{{0, 1}, {3}, {4}, {5}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("tasks = %v, want %v", got, want)
	}

	for _, s := range []struct {
		task int
		done bool
	}{{0, true}, {1, false}, {2, false}, {3, true}, {4, true}, {5, true}, {5, true}} {
		if err := n.SetTask(s.task, s.done); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.SetTask(6, true); err == nil {
		t.Error("SetTask(6) made no error")
	}
	want := strings.NewReplacer("- [ ] one", "- [x] one", "- [x] two", "- [ ] two", "- [X] hidden", "- [ ] hidden", "> - [ ] quoted", "> - [x] quoted", "-->\n- [ ] output", "-->\n- [x] output", "1. [ ] last", "1. [x] last").Replace(tasksSrc)
	if got := n.Text(); got != want {
		t.Errorf("text = %q\nwant %q", got, want)
	}
	if !n.Dirty() {
		t.Error("not dirty after SetTask")
	}
	if err := n.Save(); err != nil {
		t.Fatal(err)
	}
	if saved, _ := os.ReadFile(file); string(saved) != want {
		t.Errorf("saved %q", saved)
	}
}

func TestTextbox(t *testing.T) {
	src := "Host:\n\n```textbox {#host placeholder=\"Which host?\"}\n```\n\n" +
		"- notes:\n  ````textbox {#notes lines=3}\n  old\n  ````\n\n" +
		"```sh {#show}\necho \"$MDSH_MODE ${MDSH_TEXT_host-unset}\"\n```\n"
	n, err := Open(write(t, src), inputOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	boxes, _ := inputCells(n)
	if len(boxes) != 2 || boxes[0].Block != 0 || boxes[0].ID != "host" || boxes[0].Value != "" || boxes[0].Lines != 1 || boxes[0].Attrs["placeholder"] != "Which host?" || !boxes[0].Grow ||
		boxes[1].Block != 1 || boxes[1].ID != "notes" || boxes[1].Value != "old" || boxes[1].Lines != 3 || boxes[1].Player.Plugin != "controls" || !boxes[1].Player.Bundled || !boxes[1].Player.Edit {
		t.Fatalf("textboxes = %+v", boxes)
	}

	if err := n.setText(0, "db1"); err != nil {
		t.Fatal(err)
	}
	if err := n.setText(1, "one\n\n```\nthree"); err != nil {
		t.Fatal(err)
	}
	if err := n.setText(2, "x"); err == nil {
		t.Error("setting an sh block made no error")
	}
	wantSrc := "Host:\n\n```textbox {#host placeholder=\"Which host?\"}\ndb1\n```\n\n" +
		"- notes:\n  ````textbox {#notes lines=3}\n  one\n\n  ```\n  three\n  ````\n\n" +
		"```sh {#show}\necho \"$MDSH_MODE ${MDSH_TEXT_host-unset}\"\n```\n"
	if got := n.Text(); got != wantSrc {
		t.Errorf("text = %q\nwant %q", got, wantSrc)
	}
	if boxes, _ := inputCells(n); boxes[1].Value != "one\n\n```\nthree" {
		t.Errorf("notes = %q", boxes[1].Value)
	}

	if err := n.RunBlock(2); err != nil {
		t.Fatal(err)
	}
	if got := string(n.results[2].Stdout); got != "interactive unset\n" {
		t.Errorf("show printed %q", got)
	}
	if err := n.setText(0, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(n.Text(), "Host:\n\n```textbox {#host placeholder=\"Which host?\"}\n```\n") {
		t.Errorf("emptied: %q", n.Text())
	}
}

func TestChoice(t *testing.T) {
	src := "```choice {#env mode=radio var=env}\n- [ ] staging\n- [x] prod\nnot an option\n```\n\n" +
		"> ```choice {#regions mode=multi}\n> - [X] us\n> - [ ] eu\n> ```\n\n" +
		"<!-- mdsh:if {{$MDSH_VAR_env}}==staging -->\nStaging only.\n<!-- mdsh:end -->\n\n" +
		"Deploying to {{$MDSH_VAR_env}}.\n"
	n, err := Open(write(t, src), inputOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	html := func() (s string, choices []ControlCell) {
		for _, c := range n.Cells() {
			s += c.HTML
		}
		_, choices = inputCells(n)
		return s, choices
	}
	s, choices := html()
	if len(choices) != 2 || choices[0].Attrs["mode"] != "radio" || choices[1].Attrs["mode"] != "multi" || choices[0].Value != "prod" ||
		!slices.Equal(choices[0].Options, []doc.Option{{Label: "staging"}, {Label: "prod", Checked: true}}) {
		t.Fatalf("choices = %+v", choices)
	}
	if strings.Contains(s, "Staging only.") || !strings.Contains(s, "Deploying to prod.") {
		t.Errorf("before: %s", s)
	}

	if err := n.pick(0, []bool{true, false}); err != nil {
		t.Fatal(err)
	}
	if err := n.pick(1, []bool{true, true}); err != nil {
		t.Fatal(err)
	}
	if err := n.pick(2, nil); err == nil {
		t.Error("picking in a non-choice made no error")
	}
	want := strings.NewReplacer("- [ ] staging\n- [x] prod", "- [x] staging\n- [ ] prod", "> - [ ] eu", "> - [x] eu").Replace(src)
	if got := n.Text(); got != want {
		t.Errorf("text = %q\nwant %q", got, want)
	}
	if s, _ := html(); !strings.Contains(s, "Staging only.") || !strings.Contains(s, "Deploying to staging.") {
		t.Errorf("after: %s", s)
	}
}

func TestVarTaken(t *testing.T) {
	src := "```textbox {#a var=env}\none\n```\n\n```choice {#b var=env}\n- [x] two\n```\n"
	n, err := Open(write(t, src), inputOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	var problems []string
	for _, c := range n.Cells() {
		if c.Control != nil {
			problems = append(problems, c.Control.Problem)
		}
	}
	if want := []string{"", `var=env is already bound by "a" on line 1, and this isn't a copy of it (it is a choice, not a textbox), so it is ignored`}; !slices.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}
}

func TestMirrors(t *testing.T) {
	src := "```textbox {#a var=who}\none\n```\n\n```textbox {#b var=who}\ntwo\n```\n\nHi {{$MDSH_VAR_who}}.\n\n" +
		"```choice {#c var=env}\n- [x] x\n- [ ] y\n```\n\n```choice {#d var=env}\n- [x] x\n- [ ] y\n```\n"
	n, err := Open(write(t, src), inputOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	// On open, b takes a's value: a change, which Undo takes back.
	opened := strings.Replace(src, "two", "one", 1)
	if got := n.Text(); got != opened || !n.Dirty() {
		t.Fatalf("opened as %q, dirty %v", got, n.Dirty())
	}
	values := func() []string {
		var out []string
		for _, c := range n.Cells() {
			switch {
			case c.Control == nil:
			case c.Control.Lang == "textbox":
				out = append(out, c.Control.Value+c.Control.Problem)
			case c.Control.Lang == "choice":
				out = append(out, fmt.Sprint(c.Control.Options[0].Checked)+c.Control.Problem)
			}
		}
		return out
	}
	if got := values(); !slices.Equal(got, []string{"one", "one", "true", "true"}) {
		t.Errorf("values = %q", got)
	}
	// Typing in one types in both, and setting a choice sets its copy.
	if err := n.setText(1, "three"); err != nil {
		t.Fatal(err)
	}
	if err := n.pick(2, []bool{false, true}); err != nil {
		t.Fatal(err)
	}
	if got := values(); !slices.Equal(got, []string{"three", "three", "false", "false"}) {
		t.Errorf("values = %q", got)
	}
	if !strings.Contains(n.Text(), "Hi {{$MDSH_VAR_who}}.") {
		t.Errorf("text = %q", n.Text())
	}
}

func TestTableTasks(t *testing.T) {
	src := "- [ ] before\n\n| Item | Title |\n|------|-------|\n| - [ ]  | one |\n| [x] done | two |\n| [ ]x | not a task |\n| `[ ]` | code |\n\n" +
		"```sh {#t out=markdown}\necho '| a |'; echo '|---|'; echo '| [ ] out |'\n```\n" +
		"<!-- mdsh:output for=\"t\" -->\n| a |\n|---|\n| [ ] out |\n<!-- /mdsh:output -->\n"
	n, err := Open(write(t, src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	var tasks, outTasks []int
	var html string
	for _, c := range n.Cells() {
		tasks = append(tasks, c.Tasks...)
		outTasks = append(outTasks, c.OutputTasks...)
		html += c.HTML + c.Output
	}
	if !slices.Equal(tasks, []int{0, 1, 2}) || !slices.Equal(outTasks, []int{3}) {
		t.Errorf("tasks = %v, output tasks %v", tasks, outTasks)
	}
	for _, want := range []string{`<td><input disabled="" type="checkbox"> </td>`, `<td><input checked="" disabled="" type="checkbox"> done</td>`, `<td>[ ]x</td>`, `<td><code>[ ]</code></td>`} {
		if !strings.Contains(html, want) {
			t.Errorf("no %s in\n%s", want, html)
		}
	}
	// Output tables get checkboxes too.
	if strings.Count(html, `type="checkbox"`) != 4 {
		t.Errorf("checkboxes: %s", html)
	}
	if err := n.SetTask(1, true); err != nil {
		t.Fatal(err)
	}
	if err := n.SetTask(2, false); err != nil {
		t.Fatal(err)
	}
	if err := n.SetTask(3, true); err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer("| - [ ]  | one |", "| - [x]  | one |", "| [x] done |", "| [ ] done |", "|---|\n| [ ] out |", "|---|\n| [x] out |").Replace(src)
	if got := n.Text(); got != want {
		t.Errorf("text = %q\nwant %q", got, want)
	}
}

// TestOutputTaskSaved checks that checking a task in the output of a
// block that ran this session survives saving, which writes that output.
func TestOutputTaskSaved(t *testing.T) {
	src := "```sh {#t out=markdown}\necho '- [ ] a'; echo '- [ ] b'\n```\n"
	file := write(t, src)
	n, err := Open(file, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	if err := n.SetTask(1, true); err != nil {
		t.Fatal(err)
	}
	if err := n.Save(); err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(file)
	if want := src + "\n<!-- mdsh:output for=\"t\" -->\n- [ ] a\n- [x] b\n<!-- /mdsh:output -->\n"; noAt(saved) != want {
		t.Errorf("saved %q\nwant %q", saved, want)
	}
}

// TestRunOnce checks that Run all leaves a run=once block with saved
// output alone and Run on the block runs it.
func TestRunOnce(t *testing.T) {
	src := "```sh {#a run=once}\necho new\n```\n\n```output {for=a}\nold\n```\n"
	file := write(t, src)
	n, err := Open(file, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := n.RunFrom(0); err != nil {
		t.Fatal(err)
	}
	if c := n.Cells()[0]; !strings.Contains(c.Output, "old") {
		t.Errorf("after Run all, output = %q", c.Output)
	}
	if err := n.Save(); err != nil {
		t.Fatal(err)
	}
	if saved, _ := os.ReadFile(file); string(saved) != src {
		t.Errorf("after Run all: %q", saved)
	}
	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	if err := n.Save(); err != nil {
		t.Fatal(err)
	}
	if saved, _ := os.ReadFile(file); !strings.Contains(string(saved), "new\n```\n") {
		t.Errorf("after Run: %q", saved)
	}
}

// TestNoSaveInputs checks that typing in a nosave textbox and picking in
// a nosave choice change the session, not the file: the cells show the
// value, blocks and prose see it, and saving writes the file as it was.
func TestNoSaveInputs(t *testing.T) {
	src := "```textbox {#host var=host nosave}\ndefault\n```\n\n" +
		"```choice {#env mode=radio var=env nosave}\n- [x] staging\n- [ ] prod\n```\n\n" +
		"Deploying to {{$MDSH_VAR_env}} on {{$MDSH_VAR_host}}.\n\n" +
		"```sh {#show}\necho \"$MDSH_VAR_host $MDSH_VAR_env\"\n```\n"
	file := write(t, src)
	n, err := Open(file, inputOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	cells := func() (box, choice ControlCell, html string) {
		for _, c := range n.Cells() {
			html += c.HTML
		}
		boxes, choices := inputCells(n)
		return boxes[0], choices[0], html
	}
	box, choice, _ := cells()
	if !box.NoSave || !choice.NoSave || box.Value != "default" {
		t.Fatalf("cells: %+v %+v", box, choice)
	}
	if err := n.setText(0, "db1"); err != nil {
		t.Fatal(err)
	}
	if err := n.pick(1, []bool{false, true}); err != nil {
		t.Fatal(err)
	}
	box, choice, html := cells()
	if box.Value != "db1" || choice.Options[0].Checked || !choice.Options[1].Checked {
		t.Errorf("after: %+v %+v", box, choice)
	}
	if !strings.Contains(html, "Deploying to prod on db1.") {
		t.Errorf("prose: %s", html)
	}
	if n.Text() != src {
		t.Errorf("source changed: %q", n.Text())
	}
	if n.Dirty() {
		t.Error("typing in a nosave input made the file dirty")
	}
	if what, err := n.Undo(); err != nil || what != "" {
		t.Errorf("undo = %q, %v; a nosave edit isn't a source edit", what, err)
	}
	if err := n.RunBlock(2); err != nil {
		t.Fatal(err)
	}
	if got := string(n.results[2].Stdout); got != "db1 prod\n" {
		t.Errorf("show printed %q", got)
	}
	if err := n.Save(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); !strings.HasPrefix(string(data), src) {
		t.Errorf("saved: %q", data)
	}
	for _, c := range n.Cells() {
		if c.Block == 2 && !c.Ran {
			t.Error("the run was lost")
		}
	}
}

// TestNoSaveBlock checks that a nosave block's run shows in its card but
// not in the file.
func TestNoSaveBlock(t *testing.T) {
	src := "```sh {#now nosave}\necho ran\n```\n\n```output {for=now exit=0}\nold\n```\n"
	file := write(t, src)
	n, err := Open(file, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := n.RunBlock(0); err != nil {
		t.Fatal(err)
	}
	if n.Dirty() {
		t.Error("running a nosave block made the file dirty")
	}
	for _, c := range n.Cells() {
		if c.Block == 0 && (!c.NoSave || !c.Ran || !strings.Contains(c.Output, "ran")) {
			t.Errorf("cell: %+v", c)
		}
	}
	if err := n.Save(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != src {
		t.Errorf("saved: %q", data)
	}
}
