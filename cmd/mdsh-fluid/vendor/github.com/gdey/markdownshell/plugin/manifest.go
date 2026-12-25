// Package plugin draws fences with WebAssembly modules the user
// installed: a plugin reads one fence, as JSON on its stdin, and writes
// one rendering of it, a picture, some HTML, markdown or text, as JSON
// on its stdout. Plugins run in wazero with no files, no network, no
// environment and a clock that doesn't move, under limits of time,
// memory and output, so a document, which drives them with what its
// fences hold, can make one fail but not reach past it.
//
// A plugin is a directory under Dir holding plugin.toml, its Manifest,
// and render.wasm. Install puts one there; the Store, a JSON file beside
// it, keeps the SHA-256 of each of its files as installed, whether the
// user enabled it and for which languages. A plugin whose files no
// longer match is not loaded. A document can never install, enable or
// name a plugin: it only writes a fence in a language one renders.
//
// See docs/plugins/design.md.
package plugin

import (
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/BurntSushi/toml"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/pluginabi"
)

// ABI is the render protocol this mdsh speaks: the manifest's abi and
// the request's v. RunABI is the run protocol, a run plugin's abi.
const (
	ABI    = pluginabi.Version
	RunABI = pluginabi.Version2
)

// ManifestFile, ModuleFile and ReadmeFile are the files every plugin
// has; Install refuses one without them.
const (
	ManifestFile = pluginabi.ManifestFile
	ModuleFile   = pluginabi.ModuleFile
	// RunModuleFile is a run plugin's module, which runs its blocks.
	RunModuleFile = pluginabi.RunModuleFile
	// ReadmeFile says, for the person deciding whether to install and
	// allow the plugin, what it draws and why it asks for what it asks.
	ReadmeFile = "README.md"
)

// Content types a plugin can return.
const (
	HTML     = pluginabi.HTML
	SVG      = pluginabi.SVG
	PNG      = pluginabi.PNG
	Markdown = pluginabi.Markdown
	Text     = pluginabi.Text
	ANSI     = pluginabi.ANSI
)

// Types are the content types mdsh knows, in no order.
var Types = pluginabi.Types

// Manifest is a plugin's plugin.toml.
type Manifest struct {
	Name     string   `toml:"name"`
	Version  string   `toml:"version"`
	Summary  string   `toml:"summary"`
	Homepage string   `toml:"homepage"`
	ABI      int      `toml:"abi"`
	Langs    []string `toml:"langs"`
	// Outputs are what render can return, best first.
	Outputs []string `toml:"outputs"`
	Needs   Needs    `toml:"needs"`
	// Settings are what the user can set for it, once for every
	// document: see Setting.
	Settings []Setting `toml:"settings"`
	// Controls are the languages of Langs it draws as controls, fences
	// someone fills in: see Control.
	Controls []Control `toml:"control"`
	// Runs are the languages of Langs it runs, as blocks: see Run.
	Runs []Run `toml:"run"`
}

// Needs are the capabilities a plugin asks for. Each is granted by the
// user in Settings, per plugin, never by a document. Phase 0 records
// them; the user grants each in Settings › Plugins or with mdsh plugin
// allow.
type Needs struct {
	JavaScript bool       `toml:"javascript"`
	Clipboard  bool       `toml:"clipboard"`
	Attrs      []AttrSpec `toml:"attrs"`
	// Menu and Focus are for a player mdsh carries: see BundledOnly.
	Menu  bool `toml:"menu"`
	Focus bool `toml:"focus"`
	// Control lets the player fill in its controls' values.
	Control bool `toml:"control"`
	// Run lets it run the blocks its [[run]] languages name.
	Run bool `toml:"run"`
	// Files, Hosts and Env are named and not built
	// (docs/plugins/octave.md, "Grants"): a plugin that asks for one
	// needs a newer mdsh, so it can't be installed into one that would
	// ignore the ask.
	Files any `toml:"files"`
	Hosts any `toml:"hosts"`
	Env   any `toml:"env"`
}

// AttrSpec is an attribute a plugin may write on its block.
type AttrSpec struct {
	Name string `toml:"name"`
	Kind string `toml:"kind"`
	Help string `toml:"help"`
}

// nameRE is what a plugin's name, and its directory's, may be.
var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// langRE is what a language a plugin renders may be: what a fence's
// info string can start with.
var langRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_+.-]{0,63}$`)

// Reserved are languages mdsh runs, or reads as controls or recordings,
// itself. A plugin may not render them: a picture in place of code that
// runs would hide what runs.
var Reserved = []string{"sh", "zsh", "http", "octave", "textbox", "choice", "tape", "output"}

// RunReserved are the languages of Reserved a plugin may run, when it
// declares them under [[run]]: those mdsh runs without a shell, as
// doc.DefaultRunners has them. sh, zsh and http stay reserved for
// every plugin: they are the shell and its client.
var RunReserved = []string{doc.OctaveLang}

// ValidName reports whether name can be a plugin's name.
func ValidName(name string) bool { return nameRE.MatchString(name) }

// ParseManifest reads and checks a plugin.toml.
func ParseManifest(src []byte) (Manifest, error) {
	var m Manifest
	md, err := toml.Decode(string(src), &m)
	if err != nil {
		return m, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		return m, fmt.Errorf("%s: unknown key %s", ManifestFile, un[0])
	}
	return m, m.Check()
}

// Check reports what is wrong with m, if anything. A manifest whose abi
// this mdsh doesn't speak is not wrong: see Supported.
func (m Manifest) Check() error {
	var errs []error
	if !ValidName(m.Name) {
		errs = append(errs, fmt.Errorf("name %q must be lowercase letters, digits and -, starting with a letter", m.Name))
	}
	if m.ABI < 1 {
		errs = append(errs, errors.New("abi must be set"))
	}
	if len(m.Langs) == 0 {
		errs = append(errs, errors.New("langs must name at least one language"))
	}
	for _, l := range m.Langs {
		switch {
		case !langRE.MatchString(l):
			errs = append(errs, fmt.Errorf("language %q is not one a fence can name", l))
		case slices.Contains(Reserved, l) && !(doc.IsControl(l) && m.Control(l) != nil) && !(slices.Contains(RunReserved, l) && m.Run(l) != nil):
			errs = append(errs, fmt.Errorf("language %q is one mdsh runs or reads itself", l))
		}
	}
	// A plugin that only draws controls may draw nothing elsewhere:
	// with no outputs, its controls print as code, and it needs no
	// render.wasm.
	if len(m.Outputs) == 0 && !m.DrawsNothing() {
		errs = append(errs, errors.New("outputs must name at least one content type"))
	}
	for _, t := range m.Outputs {
		if !slices.Contains(Types, t) {
			errs = append(errs, fmt.Errorf("output %q is not one of %v", t, Types))
		}
	}
	for _, a := range m.Needs.Attrs {
		if a.Name == "" || a.Name == "id" {
			errs = append(errs, fmt.Errorf("needs.attrs: %q can't be written by a plugin", a.Name))
		}
	}
	errs = append(errs, m.checkSettings()...)
	errs = append(errs, m.checkControls()...)
	errs = append(errs, m.checkRuns()...)
	return errors.Join(errs...)
}

// Supported reports whether this mdsh can load m's plugin: it speaks its
// abi and has every need it asks for.
func (m Manifest) Supported() bool { return m.Unsupported() == "" }

// Unsupported says why this mdsh can't load m's plugin, or "".
func (m Manifest) Unsupported() string {
	switch {
	case m.ABI != ABI && m.ABI != RunABI:
		return fmt.Sprintf("abi %d; this mdsh speaks %d and %d", m.ABI, ABI, RunABI)
	case m.Needs.Files != nil:
		return "it asks for files, which this mdsh can't grant"
	case m.Needs.Hosts != nil:
		return "it asks for hosts, which this mdsh can't grant"
	case m.Needs.Env != nil:
		return "it asks for env, which this mdsh can't grant"
	}
	return ""
}

// Asks lists what m needs, as the store's Grant.Allow names them.
func (m Manifest) Asks() []string {
	var out []string
	if m.Needs.JavaScript {
		out = append(out, NeedJavaScript)
	}
	if m.Needs.Clipboard {
		out = append(out, NeedClipboard)
	}
	if len(m.Needs.Attrs) > 0 {
		out = append(out, NeedAttrs)
	}
	if m.Needs.Menu {
		out = append(out, NeedMenu)
	}
	if m.Needs.Focus {
		out = append(out, NeedFocus)
	}
	if m.Needs.Control {
		out = append(out, NeedControl)
	}
	if m.Needs.Run {
		out = append(out, NeedRun)
	}
	return out
}
