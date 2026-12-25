package notebook

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/plugin"
)

// ControlCell is a control a plugin draws, a fence someone fills in
// whose language a plugin declares a control (docs/plugins/controls.md):
// the window draws it in the plugin's frame, inside the card it draws
// for a textbox or a choice.
type ControlCell struct {
	// Block is the control's index in the document, for SetControl.
	Block int    `json:"block"`
	ID    string `json:"id"`
	Lang  string `json:"lang"`
	// Rule is how its body becomes its value: body or checked.
	Rule  string `json:"rule"`
	Value string `json:"value"`
	// Options are a checked control's options, as a choice's are.
	Options []doc.Option `json:"options,omitempty"`
	Body    string       `json:"body"`
	// Attrs are its attributes as written, less its id.
	Attrs map[string]string `json:"attrs"`
	// Grow says the window sizes it in lines and draws a grip under
	// it. Lines is its lines=, at least 1, and Fit is set by lines=fit.
	Grow  bool `json:"grow,omitempty"`
	Lines int  `json:"lines,omitempty"`
	Fit   bool `json:"fit,omitempty"`
	// Problem is why its var= binds nothing, if it doesn't.
	Problem string `json:"problem,omitempty"`
	NoSave  bool   `json:"nosave,omitempty"`
	// Player is the plugin's player, which draws it. Edit says the
	// player may fill it in: the user allowed it control.
	Player *ControlPlayer `json:"player"`
}

// ControlPlayer is the player a control is drawn in, as the window
// makes its frame.
type ControlPlayer struct {
	Plugin    string         `json:"plugin"`
	Path      string         `json:"path"`
	Clipboard bool           `json:"clipboard"`
	Attrs     []string       `json:"attrs"`
	Bundled   bool           `json:"bundled"`
	Trusted   bool           `json:"trusted"`
	Menu      bool           `json:"menu,omitempty"`
	Focus     bool           `json:"focus,omitempty"`
	Edit      bool           `json:"edit"`
	Settings  map[string]any `json:"settings"`
}

// controlCell is b's cell, block i, when a plugin's player draws it as
// a control, or nil: b isn't one, or its plugin can't draw it here (it
// is off, its JavaScript isn't allowed, or b is secret and the plugin
// isn't one mdsh carries), and b is drawn as code. textbox and choice
// are drawn so by the bundled controls plugin.
func (n *Notebook) controlCell(b *doc.Block, i int) *ControlCell {
	if !b.IsInput() {
		return nil
	}
	h := n.plugins()
	c, name := h.ControlOf(b.Lang)
	if c == nil {
		return nil
	}
	p, err := h.Player(name)
	if err != nil || !plugin.HandedControl(b, p.Trusted) {
		return nil
	}
	cell := &ControlCell{
		Block: i, ID: b.ID, Lang: b.Lang, Rule: string(b.Rule()), Value: b.Value(), Body: b.Body,
		Attrs: map[string]string{}, Grow: c.Grow, Problem: b.VarTaken, NoSave: b.NoSave(),
		Player: &ControlPlayer{Plugin: p.Plugin, Path: p.Path(), Clipboard: p.Clipboard, Attrs: p.Attrs, Bundled: p.Bundled, Trusted: p.Trusted, Menu: p.Menu, Focus: p.Focus, Edit: p.Control, Settings: p.Settings},
	}
	if cell.Player.Settings == nil {
		cell.Player.Settings = map[string]any{}
	}
	for k, v := range b.Attrs {
		if k != "#" {
			cell.Attrs[k] = v
		}
	}
	if b.Rule() == doc.ValueChecked {
		cell.Options = b.Choice().Options
	}
	if c.Grow {
		t := b.Textbox()
		cell.Lines, cell.Fit = t.Lines, t.Fit
	}
	return cell
}

// SyncControls reads the document again by the controls the enabled
// plugins draw and the languages they run, when they changed, as after
// a plugin was turned on or off for a language. It reports whether they
// changed. While a block runs it waits for the next call.
func (n *Notebook) SyncControls() (bool, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.busy() {
		return false, nil
	}
	more := n.opts.Plugins.Controls()
	want := maps.Clone(doc.DefaultControls)
	for lang, r := range more {
		if _, ok := want[lang]; !ok && slices.Contains(doc.ValueRules, r) {
			want[lang] = r
		}
	}
	runners := n.opts.Plugins.Runners()
	sameRunners := slices.EqualFunc(n.d.Runners(), withDefaultRunners(runners), func(a, b doc.Runner) bool {
		return a.Lang == b.Lang && a.Workspace == b.Workspace && slices.Equal(a.Out, b.Out)
	})
	if maps.Equal(want, n.d.Controls()) && sameRunners {
		return false, nil
	}
	if !maps.Equal(want, n.d.Controls()) {
		if err := n.d.SetControls(more); err != nil {
			return false, err
		}
	}
	if !sameRunners {
		if err := n.d.SetRunners(runners); err != nil {
			return false, err
		}
	}
	return true, n.sync()
}

// ErrNoControl is a value for a block that isn't a control the plugin
// draws, or from a plugin the user didn't allow control.
var ErrNoControl = errors.New("not a control this plugin may fill in")

// SetControl sets control i's value, as plugin's player handed it over,
// and that of every copy of it: a body control's text, or the labels a
// checked control has checked, one per line, each of which must be one
// of its options. A nosave control keeps it for the session. Undo takes
// it back.
func (n *Notebook) SetControl(name string, i int, value string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	b, err := n.controlFor(name, i)
	if err != nil {
		return err
	}
	if len(value) > MaxControlValue {
		return fmt.Errorf("a control's value can be at most %d bytes", MaxControlValue)
	}
	if b.Rule() == doc.ValueBody {
		if n.d.SetValue(b, value) {
			return nil
		}
		return n.change("edit "+b.Lang, "control:"+b.ID, n.d.SetText(b, value), nil)
	}
	opts := b.Choice().Options
	picked := map[string]bool{}
	for _, l := range strings.Split(value, "\n") {
		if l == "" {
			continue
		}
		if !slices.ContainsFunc(opts, func(o doc.Option) bool { return o.Label == l }) {
			return fmt.Errorf("%q isn't one of %s's options", l, b.ID)
		}
		picked[l] = true
	}
	checked := make([]bool, len(opts))
	for j, o := range opts {
		checked[j] = picked[o.Label]
	}
	return n.setChecks(b, checked)
}

// SetControlChecks checks checked control i's options as checked says,
// one bool for each, in order, as plugin's player handed them over, and
// those of every copy of it. Unlike SetControl's labels, it can tell
// apart two options with the same label. A nosave control keeps them
// for the session. Undo takes it back.
func (n *Notebook) SetControlChecks(name string, i int, checked []bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	b, err := n.controlFor(name, i)
	if err != nil {
		return err
	}
	if b.Rule() != doc.ValueChecked {
		return fmt.Errorf("%s isn't a control with options", b.ID)
	}
	if want := len(b.Choice().Options); len(checked) != want {
		return fmt.Errorf("%s has %d options, not %d", b.ID, want, len(checked))
	}
	return n.setChecks(b, checked)
}

// controlFor is block i, when it is a control plugin name draws and may
// fill in, and no block runs.
func (n *Notebook) controlFor(name string, i int) (*doc.Block, error) {
	if n.busy() {
		return nil, ErrBusy
	}
	if i < 0 || i >= len(n.d.Blocks) {
		return nil, fmt.Errorf("no block %d", i)
	}
	b := n.d.Blocks[i]
	h := n.plugins()
	if c, by := h.ControlOf(b.Lang); c == nil || by != name || !b.IsInput() {
		return nil, ErrNoControl
	}
	p, err := h.Player(name)
	if err != nil || !p.Control {
		h.Refused(name, "control")
		return nil, ErrNoControl
	}
	if !plugin.HandedControl(b, p.Trusted) {
		return nil, ErrNoControl
	}
	return b, nil
}

// setChecks checks checked control b's options as checked says.
func (n *Notebook) setChecks(b *doc.Block, checked []bool) error {
	if n.d.SetChecks(b, checked) {
		return nil
	}
	return n.change("pick "+b.Lang, "", n.d.SetChoice(b, checked), nil)
}

// MaxControlValue is the most a control's value may be, as a request
// to mdsh ctl may.
const MaxControlValue = 1 << 20

// withDefaultRunners is runners as a document has them: with
// doc.DefaultRunners, by language, a language there keeping its entry.
func withDefaultRunners(runners []doc.Runner) []doc.Runner {
	d, _ := doc.ParseWith(nil, nil, runners)
	return d.Runners()
}
