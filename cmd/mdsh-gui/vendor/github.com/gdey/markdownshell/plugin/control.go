package plugin

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"

	"github.com/gdey/markdownshell/doc"
)

// A Control is a language a plugin draws as a control: a fence someone
// fills in, whose value blocks run with, as a textbox or a choice. mdsh
// keeps the value, by Value's rule; the plugin's player draws the
// control and hands back what is typed or picked. See
// docs/plugins/controls.md.
type Control struct {
	Lang string `toml:"lang"`
	// Value is how a fence's body becomes its value: "body" or
	// "checked" (doc.ValueBody, doc.ValueChecked).
	Value string `toml:"value"`
	// Grow says it takes lines= and the window's grip: the window sizes
	// its frame in lines, and tells it when the grip moves.
	Grow bool `toml:"grow"`
}

// Control is m's control for lang, or nil when it draws none.
func (m Manifest) Control(lang string) *Control {
	for i := range m.Controls {
		if m.Controls[i].Lang == lang {
			return &m.Controls[i]
		}
	}
	return nil
}

// HandedControl reports whether mdsh hands control b to the player of
// the plugin that draws it: never an include; a language mdsh reads
// itself only when it is a control (textbox, choice); and a block marked
// secret only to a plugin mdsh vouches for (trusted: bundled or signed
// by mdsh), since a value typed into another's frame could leave
// through it.
func HandedControl(b *doc.Block, trusted bool) bool {
	if b.IsInclude() || (b.Attrs.Has("secret") && !trusted) {
		return false
	}
	return !slices.Contains(Reserved, b.Lang) || doc.IsControl(b.Lang)
}

// ControlsOnly reports whether every one of m's languages is a control.
func (m Manifest) ControlsOnly() bool {
	for _, l := range m.Langs {
		if m.Control(l) == nil {
			return false
		}
	}
	return len(m.Langs) > 0
}

// NeedsModule reports whether m's plugin has a render.wasm. Every
// plugin does but one that draws only controls, and nothing elsewhere.
func (m Manifest) NeedsModule() bool {
	return len(m.Outputs) > 0
}

// builtinRules are the rules a plugin that draws a built-in control must
// keep, so a document means the same with it or without it.
func builtinRule(lang string) (doc.ValueRule, bool) {
	r, ok := doc.DefaultControls[lang]
	return r, ok
}

func (m Manifest) checkControls() []error {
	var errs []error
	seen := map[string]bool{}
	for _, c := range m.Controls {
		switch {
		case !slices.Contains(m.Langs, c.Lang):
			errs = append(errs, fmt.Errorf("control %q must be one of langs", c.Lang))
		case seen[c.Lang]:
			errs = append(errs, fmt.Errorf("control %q is declared twice", c.Lang))
		case !slices.Contains(doc.ValueRules, doc.ValueRule(c.Value)):
			errs = append(errs, fmt.Errorf("control %q: value must be one of %v", c.Lang, doc.ValueRules))
		}
		if r, ok := builtinRule(c.Lang); ok && r != doc.ValueRule(c.Value) {
			errs = append(errs, fmt.Errorf("control %q: value must be %q, as mdsh's own %s is", c.Lang, r, c.Lang))
		}
		seen[c.Lang] = true
	}
	if len(m.Controls) > 0 && (!m.Needs.Control || !m.Needs.JavaScript) {
		errs = append(errs, errors.New("a plugin with controls needs javascript and control"))
	}
	if len(m.Controls) == 0 && m.Needs.Control {
		errs = append(errs, errors.New("needs.control without a [[control]]"))
	}
	return errs
}

// controlsCache is what Controls read last, by grant.
type controlsCache struct {
	mu sync.Mutex
	by map[string][]Control // by grantID
}

var manifestControls controlsCache

// Controls are the languages the enabled plugins draw as controls,
// with each one's rule: the table doc.ParseWith takes. A language is in
// it when its plugin is enabled for it, whatever the user allowed: the
// value comes from the fence's body, which the file holds, so a run
// means the same; what the player may do is another matter (see
// Player.Control). Only the manifest is read, verified, not the module.
func (h *Host) Controls() map[string]doc.ValueRule {
	if h == nil {
		return nil
	}
	gs, err := h.opts.Store.Grants()
	if err != nil {
		return nil
	}
	out := map[string]doc.ValueRule{}
	for _, g := range gs {
		if !g.Enabled || len(g.Langs) == 0 {
			continue
		}
		for _, c := range h.controlsOf(g) {
			if slices.Contains(g.Langs, c.Lang) {
				out[c.Lang] = doc.ValueRule(c.Value)
			}
		}
	}
	return out
}

// ControlOf is the control the plugin enabled for lang draws it as, or
// nil.
func (h *Host) ControlOf(lang string) (*Control, string) {
	if h == nil {
		return nil, ""
	}
	g, ok := h.opts.Store.For(lang)
	if !ok {
		return nil, ""
	}
	for _, c := range h.controlsOf(g) {
		if c.Lang == lang {
			return &c, g.Name
		}
	}
	return nil, ""
}

// controlsOf reads g's manifest's controls, once for each version of
// it.
func (h *Host) controlsOf(g Grant) []Control {
	id := grantID(g)
	manifestControls.mu.Lock()
	defer manifestControls.mu.Unlock()
	if cs, ok := manifestControls.by[id]; ok {
		return cs
	}
	var cs []Control
	if data, err := readVerified(filepath.Join(h.opts.Dir, g.Name), ManifestFile, g); err == nil {
		if m, err := ParseManifest(data); err == nil {
			cs = m.Controls
		}
	}
	if manifestControls.by == nil {
		manifestControls.by = map[string][]Control{}
	}
	manifestControls.by[id] = cs
	return cs
}
