package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// Statuses of an installed plugin.
const (
	StatusOn      = "on"
	StatusOff     = "off"
	StatusChanged = "changed"
	StatusBroken  = "broken"
)

// Info is an installed plugin as Settings and mdsh plugin list show it.
type Info struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Summary  string `json:"summary"`
	Homepage string `json:"homepage"`
	// Langs are the languages it declares, and Draws those it draws
	// here.
	Langs []string `json:"langs"`
	Draws []string `json:"draws"`
	// Outputs are the types it returns; Asks the needs it declares,
	// and Allowed those of them the user granted.
	Outputs []string `json:"outputs"`
	// Runs are the languages it runs, as blocks, rather than draws.
	Runs    []string `json:"runs"`
	Asks    []string `json:"asks"`
	Allowed []string `json:"allowed"`
	// Status is on, off, changed (its files changed on disk since it was
	// approved) or broken (it can't load: Note says why).
	Status string `json:"status"`
	Note   string `json:"note"`
	Dir    string `json:"dir"`
	// Readme says it has a README.md to show; one installed before a
	// README was required may not.
	Readme bool `json:"readme"`
	// Bundled is a plugin mdsh carries, as mdsh installed it.
	Bundled bool `json:"bundled"`
	// Trusted is a plugin mdsh vouches for, bundled or signed: only it
	// is given the BundledOnly needs.
	Trusted bool `json:"trusted"`
	// Signer is SignerMdsh for a plugin signed by a key mdsh carries,
	// Key, else "".
	Signer string `json:"signer"`
	Key    string `json:"key"`
	// Fingerprint is Key's, to compare with the one mdsh publishes.
	Fingerprint string `json:"fingerprint"`
	// SignNote says why a plugin.sig it has doesn't make it mdsh's: a
	// key this mdsh doesn't know.
	SignNote string `json:"signNote"`
	// Settings are what the user can set for it, and what each is.
	Settings []SettingInfo `json:"settings"`
}

// List lists the plugins in st, in the order installed, as they
// stand in dir.
func List(dir string, st *Store) ([]Info, error) {
	gs, err := st.Grants()
	if err != nil {
		return nil, err
	}
	out := make([]Info, 0, len(gs))
	for _, g := range gs {
		in := info(dir, g)
		in.Bundled = st.IsBundled(g.Name)
		in.Trusted = st.Trusted(g.Name)
		out = append(out, in)
	}
	return out, nil
}

func info(dir string, g Grant) Info {
	pdir := filepath.Join(dir, g.Name)
	in := Info{Name: g.Name, Draws: g.Langs, Dir: pdir, Status: StatusOff}
	if in.Draws == nil {
		in.Draws = []string{}
	}
	m, _, err := Verify(pdir, g)
	if err != nil && m.Name == "" {
		// Show what the manifest says, if it can be read, even when
		// the plugin won't load.
		if src, rerr := os.ReadFile(filepath.Join(pdir, ManifestFile)); rerr == nil {
			m, _ = ParseManifest(src)
		}
	}
	in.Version, in.Summary, in.Homepage = m.Version, m.Summary, m.Homepage
	in.Langs, in.Outputs, in.Asks = nonNil(m.Langs), nonNil(m.Outputs), nonNil(m.Asks())
	in.Runs = []string{}
	for _, r := range m.Runs {
		in.Runs = append(in.Runs, r.Lang)
	}
	in.Allowed = []string{}
	for _, n := range in.Asks {
		if slices.Contains(g.Allow, n) {
			in.Allowed = append(in.Allowed, n)
		}
	}
	in.Readme = g.Hashes[ReadmeFile] != ""
	if g.Signer != "" && KnownKey(g.Key) {
		in.Signer, in.Key = g.Signer, g.Key
		k, _ := key(g.Key)
		in.Fingerprint = k.Fingerprint()
	} else if g.Hashes[SigFile] != "" {
		in.SignNote = ErrUnknownKey.Error()
	}
	in.Settings = settingInfos(m, g)
	switch {
	case errors.Is(err, ErrChanged):
		in.Status, in.Note = StatusChanged, err.Error()
	case err != nil:
		in.Status, in.Note = StatusBroken, err.Error()
	case g.Enabled:
		in.Status = StatusOn
	}
	return in
}

// MaxReadme is the most of a README Readme reads.
const MaxReadme = 256 << 10

// Readme is the plugin name's README.md, as approved: its text as the
// plugin wrote it, for showing to the user as plain text. It fails for
// a README changed since it was approved, and for a plugin installed
// before a README was required.
func Readme(dir string, st *Store, name string) ([]byte, error) {
	g, ok := st.Grant(name)
	if !ok {
		return nil, fmt.Errorf("plugin %s is not installed", name)
	}
	if g.Hashes[ReadmeFile] == "" {
		return nil, fmt.Errorf("%s was installed without a %s", name, ReadmeFile)
	}
	data, err := readVerified(filepath.Join(dir, name), ReadmeFile, g)
	if err != nil {
		return nil, fmt.Errorf("%s's %s: %w", name, ReadmeFile, err)
	}
	if len(data) > MaxReadme {
		data = append(data[:MaxReadme:MaxReadme], "\n…"...)
	}
	return data, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
