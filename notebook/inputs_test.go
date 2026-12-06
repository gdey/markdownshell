package notebook

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdey/markdownshell/plugin"
)

// inputHost is a plugin host with the plugins mdsh carries installed as
// mdsh-gui installs them, so that the controls plugin draws textboxes
// and choices.
func inputHost(tb testing.TB) *plugin.Host {
	tb.Helper()
	h, _ := inputManager(tb)
	return h
}

// inputManager is inputHost, with a manager of its plugins.
func inputManager(tb testing.TB) (*plugin.Host, *plugin.Manager) {
	tb.Helper()
	root := tb.TempDir()
	dir, st := filepath.Join(root, "plugins"), plugin.OpenStore(filepath.Join(root, "plugins.json"))
	if err := plugin.InstallBundled(dir, st, nil); err != nil {
		tb.Fatal(err)
	}
	h := plugin.New(plugin.Options{Dir: dir, Store: st, CacheDir: pluginCache, Timeout: time.Second})
	tb.Cleanup(func() { h.Close() })
	return h, &plugin.Manager{Dir: dir, Store: st, By: plugin.BySettings}
}

// inputOpts are Options with inputHost's plugins.
func inputOpts(tb testing.TB) Options {
	return Options{Plugins: inputHost(tb)}
}

// setText types text into textbox i, as the window does.
func (n *Notebook) setText(i int, text string) error {
	return n.SetControl("controls", i, text)
}

// pick checks choice i's options as checked says, one bool each, as the
// window does.
func (n *Notebook) pick(i int, checked []bool) error {
	return n.SetControlChecks("controls", i, checked)
}

// inputCells are n's textboxes' and choices' cells, in order.
func inputCells(n *Notebook) (boxes, choices []ControlCell) {
	for _, c := range n.Cells() {
		switch {
		case c.Control == nil:
		case c.Control.Lang == "textbox":
			boxes = append(boxes, *c.Control)
		case c.Control.Lang == "choice":
			choices = append(choices, *c.Control)
		}
	}
	return boxes, choices
}

// TestBundledInputs checks that the controls plugin draws textboxes and
// choices, secret ones too, since mdsh carries it; that with it off they
// are code, though their values still bind; and that SetControl only
// takes them from it.
func TestBundledInputs(t *testing.T) {
	h, mg := inputManager(t)
	src := "```textbox {#token secret var=token}\nabc\n```\n\n```choice {#env var=env}\n- [x] prod\n```\n\n" +
		"```sh {#go}\necho \"$MDSH_VAR_token $MDSH_VAR_env\"\n```\n"
	n, err := Open(write(t, src), Options{Plugins: h})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	boxes, choices := inputCells(n)
	if len(boxes) != 1 || boxes[0].ID != "token" || boxes[0].Value != "abc" || len(choices) != 1 || choices[0].Value != "prod" {
		t.Fatalf("cells: %+v %+v", boxes, choices)
	}
	if err := n.SetControl("cast", 0, "x"); err == nil {
		t.Error("cast set a textbox")
	}

	if _, err := mg.Disable("controls", nil); err != nil {
		t.Fatal(err)
	}
	n2, err := Open(write(t, src), Options{Plugins: h})
	if err != nil {
		t.Fatal(err)
	}
	defer n2.Close()
	if boxes, choices := inputCells(n2); len(boxes)+len(choices) != 0 {
		t.Errorf("drawn with controls off: %+v %+v", boxes, choices)
	}
	if err := n2.setText(0, "x"); err == nil {
		t.Error("set a textbox with controls off")
	}
	if err := n2.RunBlock(2); err != nil {
		t.Fatal(err)
	}
	if got := string(n2.results[2].Stdout); got != "abc prod\n" {
		t.Errorf("go printed %q", got)
	}
}

// TestControlChecks checks that a choice's options are picked by
// position, so two with the same label are told apart, and that a
// count that isn't its options' is refused.
func TestControlChecks(t *testing.T) {
	src := "```choice {#c mode=radio var=c}\n- [ ] same\n- [ ] same\n- [x] other\n```\n\n```textbox {#t}\nx\n```\n"
	n, err := Open(write(t, src), inputOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := n.pick(0, []bool{false, true, false}); err != nil {
		t.Fatal(err)
	}
	if want := "- [ ] same\n- [x] same\n- [ ] other"; !strings.Contains(n.Text(), want) {
		t.Errorf("text = %q, want %q", n.Text(), want)
	}
	if err := n.pick(0, []bool{true}); err == nil {
		t.Error("too few checks made no error")
	}
	if err := n.pick(1, []bool{true}); err == nil {
		t.Error("checks for a textbox made no error")
	}
}
