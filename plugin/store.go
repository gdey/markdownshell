package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Grant is the store's entry for one installed plugin.
type Grant struct {
	Name string `json:"name"`
	// Hashes are the SHA-256 of each of the plugin's files, by path
	// in its directory, as installed or last approved. A plugin whose
	// files don't match is not loaded.
	Hashes  map[string]string `json:"hashes"`
	Enabled bool              `json:"enabled"`
	// Langs are the languages it renders here: a subset of its
	// manifest's. No language is in two grants' Langs.
	Langs []string `json:"langs"`
	// Allow are the needs the user granted: NeedJavaScript,
	// NeedClipboard, NeedAttrs, NeedMenu, NeedFocus.
	Allow []string  `json:"allow"`
	At    time.Time `json:"at"`
	// Settings are the user's settings for it, by name, as text
	// Setting.Parse reads; one not here is its default. They are the
	// user's choices, not grants, so they outlast installing it again.
	Settings map[string]string `json:"settings,omitempty"`
	// Signer is SignerMdsh when its plugin.sig verified, with Key, the
	// id of the key that signed it, when it was installed or last
	// approved; "" when it isn't signed.
	Signer string `json:"signer,omitempty"`
	Key    string `json:"key,omitempty"`
}

type storeState struct {
	Plugins []Grant `json:"plugins"`
	// NoPrintouts turns off drawing fences with plugins in mdsh's
	// printout: Settings › Plugins › Render in printouts.
	NoPrintouts bool `json:"no_printouts,omitempty"`
	// Bundled are the plugins mdsh ships with that it has put in
	// place, by name.
	Bundled map[string]Bundled `json:"bundled,omitempty"`
}

// Bundled is what mdsh last did with a plugin it ships with.
type Bundled struct {
	// ID is the build it last looked at: InstallBundled does nothing
	// more until mdsh carries another.
	ID string `json:"id"`
	// Hashes are its files as mdsh installed them. A grant with other
	// hashes is the user's, installed over it or approved as changed,
	// and is left alone. None means mdsh didn't install it.
	Hashes map[string]string `json:"hashes,omitempty"`
	// Asked are the needs that build asked for, so a later build's new
	// ones come allowed as its first install's did.
	Asked []string `json:"asked,omitempty"`
}

// Store keeps the grants in a JSON file. It reads the file on each
// lookup, so an answer given in one front end holds in the others, as
// trust.Store does. A nil *Store holds nothing.
type Store struct {
	path string
	mu   sync.Mutex
}

// Dir is where plugins are installed: mdsh/plugins in the user's config
// folder.
func Dir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mdsh", "plugins"), nil
}

// StorePath is mdsh/plugins.json in the user's config folder.
func StorePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mdsh", "plugins.json"), nil
}

// OpenStore returns the store kept in path. The file is made on the
// first change.
func OpenStore(path string) *Store { return &Store{path: path} }

func (st *Store) read() (storeState, error) {
	var s storeState
	src, err := os.ReadFile(st.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(src, &s)
}

// Grants lists every installed plugin's grant, in the order installed.
func (st *Store) Grants() ([]Grant, error) {
	if st == nil {
		return nil, nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	s, err := st.read()
	return s.Plugins, err
}

// Grant returns name's grant.
func (st *Store) Grant(name string) (Grant, bool) {
	gs, _ := st.Grants()
	for _, g := range gs {
		if g.Name == name {
			return g, true
		}
	}
	return Grant{}, false
}

// For returns the grant of the enabled plugin that renders lang.
func (st *Store) For(lang string) (Grant, bool) {
	gs, _ := st.Grants()
	for _, g := range gs {
		if g.Enabled && slices.Contains(g.Langs, lang) {
			return g, true
		}
	}
	return Grant{}, false
}

// Printouts reports whether mdsh's printout draws fences with plugins.
// It does unless turned off.
func (st *Store) Printouts() bool {
	if st == nil {
		return true
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	s, _ := st.read()
	return !s.NoPrintouts
}

// SetPrintouts turns drawing fences with plugins in mdsh's printout on
// or off.
func (st *Store) SetPrintouts(on bool) error {
	return st.update(func(s *storeState) error {
		s.NoPrintouts = !on
		return nil
	})
}

// Record keeps hashes as name's files, as installed, in place of any
// earlier grant for name: the new plugin is off, renders nothing and is
// granted nothing until the user says so. It keeps the user's
// settings.
func (st *Store) Record(name string, hashes map[string]string) error {
	return st.update(func(s *storeState) error {
		g := Grant{Name: name, Hashes: maps.Clone(hashes), At: time.Now().UTC()}
		if i := s.index(name); i >= 0 {
			g.Settings = s.Plugins[i].Settings
			s.Plugins[i] = g
		} else {
			s.Plugins = append(s.Plugins, g)
		}
		return nil
	})
}

// Reapprove keeps hashes as name's files after they changed on disk,
// and takes back every need it was granted, so a changed plugin is seen
// before it draws again and is granted nothing it wasn't asked for
// again. It stays enabled for its languages.
func (st *Store) Reapprove(name string, hashes map[string]string) (revoked []string, err error) {
	err = st.update(func(s *storeState) error {
		i := s.index(name)
		if i < 0 {
			return fmt.Errorf("plugin %s is not installed", name)
		}
		revoked = s.Plugins[i].Allow
		s.Plugins[i].Hashes = maps.Clone(hashes)
		s.Plugins[i].Allow = nil
		s.Plugins[i].Signer, s.Plugins[i].Key = "", ""
		s.Plugins[i].At = time.Now().UTC()
		return nil
	})
	return revoked, err
}

// Enable turns name on for langs, taking each from any other plugin
// that rendered it, which is returned by language: one plugin renders a
// language. langs must be among those name's manifest declares; the
// caller checks.
func (st *Store) Enable(name string, langs []string) (took map[string]string, err error) {
	err = st.update(func(s *storeState) error {
		i := s.index(name)
		if i < 0 {
			return fmt.Errorf("plugin %s is not installed", name)
		}
		for j := range s.Plugins {
			if j == i {
				continue
			}
			kept := slices.DeleteFunc(slices.Clone(s.Plugins[j].Langs), func(l string) bool {
				if slices.Contains(langs, l) {
					if took == nil {
						took = map[string]string{}
					}
					took[l] = s.Plugins[j].Name
					return true
				}
				return false
			})
			s.Plugins[j].Langs = kept
		}
		g := &s.Plugins[i]
		g.Enabled = true
		for _, l := range langs {
			if !slices.Contains(g.Langs, l) {
				g.Langs = append(g.Langs, l)
			}
		}
		return nil
	})
	return took, err
}

// Disable turns name off for langs, or altogether when langs is empty.
// A plugin left with no language is off.
func (st *Store) Disable(name string, langs []string) error {
	return st.update(func(s *storeState) error {
		i := s.index(name)
		if i < 0 {
			return fmt.Errorf("plugin %s is not installed", name)
		}
		g := &s.Plugins[i]
		if len(langs) == 0 {
			g.Langs = nil
		} else {
			g.Langs = slices.DeleteFunc(g.Langs, func(l string) bool { return slices.Contains(langs, l) })
		}
		g.Enabled = len(g.Langs) > 0
		return nil
	})
}

// bundled returns what mdsh last did with the bundled plugin name.
func (st *Store) bundled(name string) (Bundled, bool) {
	if st == nil {
		return Bundled{}, false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	s, err := st.read()
	if err != nil {
		return Bundled{}, false
	}
	b, ok := s.Bundled[name]
	return b, ok
}

// IsBundled reports whether the plugin name is the one mdsh carries,
// as mdsh installed it: not one the user installed over it, or
// approved as changed.
func (st *Store) IsBundled(name string) bool {
	last, seen := st.bundled(name)
	g, ok := st.Grant(name)
	return seen && ok && last.Hashes != nil && maps.Equal(g.Hashes, last.Hashes)
}

// Trusted reports whether the plugin name is one mdsh vouches for:
// bundled, or signed by a key mdsh carries. It is the gate for what only
// mdsh's own plugins are given: secret controls, the BundledOnly needs.
// A plugin whose files changed since it was signed doesn't load, and
// loses its signer when approved unless its signature still verifies.
func (st *Store) Trusted(name string) bool {
	if st.IsBundled(name) {
		return true
	}
	g, ok := st.Grant(name)
	return ok && g.Signer == SignerMdsh && KnownKey(g.Key)
}

// setSigned keeps key as the key that signed name's files, or forgets
// it when key is "".
func (st *Store) setSigned(name, key string) error {
	return st.update(func(s *storeState) error {
		i := s.index(name)
		if i < 0 {
			return fmt.Errorf("plugin %s is not installed", name)
		}
		s.Plugins[i].Signer, s.Plugins[i].Key = "", key
		if key != "" {
			s.Plugins[i].Signer = SignerMdsh
		}
		return nil
	})
}

// setBundled keeps b as what mdsh last did with name.
func (st *Store) setBundled(name string, b Bundled) error {
	return st.update(func(s *storeState) error {
		if s.Bundled == nil {
			s.Bundled = map[string]Bundled{}
		}
		s.Bundled[name] = b
		return nil
	})
}

// restore puts back g's switches (on, languages, needs granted) after
// name was installed again, keeping the new hashes.
func (st *Store) restore(g Grant) error {
	return st.update(func(s *storeState) error {
		i := s.index(g.Name)
		if i < 0 {
			return fmt.Errorf("plugin %s is not installed", g.Name)
		}
		s.Plugins[i].Enabled, s.Plugins[i].Langs, s.Plugins[i].Allow = g.Enabled, g.Langs, g.Allow
		return nil
	})
}

// freeLangs are those of langs no other plugin than name draws.
func (st *Store) freeLangs(name string, langs []string) []string {
	gs, _ := st.Grants()
	return slices.DeleteFunc(slices.Clone(langs), func(l string) bool {
		return slices.ContainsFunc(gs, func(g Grant) bool { return g.Name != name && slices.Contains(g.Langs, l) })
	})
}

// setAllow grants name need, or takes it back.
func (st *Store) setAllow(name, need string, on bool) error {
	return st.update(func(s *storeState) error {
		i := s.index(name)
		if i < 0 {
			return fmt.Errorf("plugin %s is not installed", name)
		}
		g := &s.Plugins[i]
		g.Allow = slices.DeleteFunc(g.Allow, func(n string) bool { return n == need })
		if on {
			g.Allow = append(g.Allow, need)
		}
		return nil
	})
}

// setSetting sets name's setting key to *value, or forgets it when
// value is nil.
func (st *Store) setSetting(name, key string, value *string) error {
	return st.update(func(s *storeState) error {
		i := s.index(name)
		if i < 0 {
			return fmt.Errorf("plugin %s is not installed", name)
		}
		g := &s.Plugins[i]
		if value == nil {
			delete(g.Settings, key)
			if len(g.Settings) == 0 {
				g.Settings = nil
			}
			return nil
		}
		if g.Settings == nil {
			g.Settings = map[string]string{}
		}
		g.Settings[key] = *value
		return nil
	})
}

// Forget drops name's grant.
func (st *Store) Forget(name string) error {
	return st.update(func(s *storeState) error {
		s.Plugins = slices.DeleteFunc(s.Plugins, func(g Grant) bool { return g.Name == name })
		return nil
	})
}

func (s *storeState) index(name string) int {
	return slices.IndexFunc(s.Plugins, func(g Grant) bool { return g.Name == name })
}

// update reads the store, changes it with f and writes it back, 0600.
// Unlike trust.Store, a store that doesn't parse is an error, not
// started over: starting over would lose which plugins were approved,
// and nothing is lost by refusing until the user looks.
func (st *Store) update(f func(*storeState) error) error {
	if st == nil {
		return errors.New("no plugin store")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	s, err := st.read()
	if err != nil {
		return fmt.Errorf("%s: %w", st.path, err)
	}
	if err := f(&s); err != nil {
		return err
	}
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o700); err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}
