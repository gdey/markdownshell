package plugin

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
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
//   - The first time, it installs the plugin, turns it on for each
//     language it declares that no other plugin draws, and allows each
//     need it asks for: mdsh made it. Only a bundled plugin starts
//     with its needs allowed.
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
		// What this build asks for that the last didn't comes allowed,
		// as on a first install; what the user took back stays so. A
		// build from before Asked was kept asked at most these.
		asked := last.Asked
		if asked == nil {
			asked = []string{NeedJavaScript, NeedClipboard, NeedAttrs}
		}
		for _, need := range in.Manifest.Asks() {
			if err == nil && !slices.Contains(asked, need) && need != NeedRun {
				err = mg.Allow(b.Name, need, true)
			}
		}
	} else {
		if langs := st.freeLangs(b.Name, in.Manifest.Langs); len(langs) > 0 {
			_, err = mg.Enable(b.Name, langs)
		}
		// mdsh made it, so what it asks for comes allowed, each logged
		// as a grant by bundled; the user can take any back. Running
		// blocks never comes allowed: the user allows it.
		for _, need := range in.Manifest.Asks() {
			if err == nil && need != NeedRun {
				err = mg.Allow(b.Name, need, true)
			}
		}
	}
	if err != nil {
		return err
	}
	return st.setBundled(b.Name, Bundled{ID: b.ID, Hashes: in.Hashes, Asked: in.Manifest.Asks()})
}
