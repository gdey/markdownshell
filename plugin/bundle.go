package plugin

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"sync"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/plugin/bundled"
)

// ByBundled is the by of the events InstallBundled logs: mdsh put its
// own plugin in place.
const ByBundled = "bundled"

// AutoBundle makes Default install the bundled plugins first, once per
// process. mdsh's and mdsh-gui's mains turn it on; tests leave it off,
// so they never write to the user's config folder.
var AutoBundle bool

var autoBundled sync.Once

// InstallBundled puts each plugin mdsh ships with in dir, the plugin
// directory, with its grant in st, and logs what it did to log, which
// may be nil:
//
//   - The first time, it installs the plugin and turns it on for each
//     language it declares that no other plugin draws.
//   - When mdsh carries a new build of a plugin it installed, it
//     installs that in its place and keeps the user's switches: the
//     user approved the upgrade.
//   - A plugin the user removed stays removed, and one the user
//     installed over it, or approved as changed, is the user's.
func InstallBundled(dir string, st *Store, log Logger) error {
	var errs []error
	for _, b := range bundled.All() {
		if err := installBundled(dir, st, log, b); err != nil {
			errs = append(errs, fmt.Errorf("installing the bundled %s plugin: %w", b.Name, err))
		}
	}
	return errors.Join(errs...)
}

func installBundled(dir string, st *Store, log Logger, b bundled.Plugin) error {
	last, seen := st.bundled(b.Name)
	if seen && last.ID == b.ID {
		return nil
	}
	g, have := st.Grant(b.Name)
	ours := have && seen && last.Hashes != nil && maps.Equal(g.Hashes, last.Hashes)
	if have && !ours || seen && !have {
		// The user's, or removed by the user: note the build as seen
		// and leave it.
		return st.setBundled(b.Name, Bundled{ID: b.ID})
	}
	tmp, err := os.MkdirTemp("", "mdsh-bundled-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := b.Write(tmp); err != nil {
		return err
	}
	in, err := Install(context.Background(), dir, st, tmp)
	if err != nil {
		return err
	}
	mg := &Manager{Dir: dir, Store: st, Log: log, By: ByBundled}
	mg.event(EventInstall, audit.Fields{FieldPlugin: b.Name, audit.FieldVersion: in.Manifest.Version, FieldHashes: in.Hashes, audit.FieldBy: ByBundled})
	if ours {
		err = st.restore(g)
	} else if langs := st.freeLangs(b.Name, in.Manifest.Langs); len(langs) > 0 {
		_, err = mg.Enable(b.Name, langs)
	}
	if err != nil {
		return err
	}
	return st.setBundled(b.Name, Bundled{ID: b.ID, Hashes: in.Hashes})
}
