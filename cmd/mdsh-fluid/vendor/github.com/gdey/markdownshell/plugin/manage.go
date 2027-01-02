package plugin

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/gdey/markdownshell/audit"
)

// Manager makes the user's changes to the installed plugins, logging
// each: mdsh plugin and Settings › Plugins both use one.
type Manager struct {
	Dir   string
	Store *Store
	// Log gets plugin.install, plugin.remove, plugin.grant,
	// plugin.revoke and plugin.setting. Nil logs nothing.
	Log Logger
	// By is the events' by: ByCLI or BySettings.
	By string
}

// DefaultManager is a manager for the user's plugins.
func DefaultManager(log Logger, by string) (*Manager, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	path, err := StorePath()
	if err != nil {
		return nil, err
	}
	return &Manager{Dir: dir, Store: OpenStore(path), Log: log, By: by}, nil
}

func (mg *Manager) event(name string, f audit.Fields) {
	if mg.Log != nil {
		mg.Log.Event(name, f)
	}
}

// Install installs the plugin at src, off; see Install.
func (mg *Manager) Install(ctx context.Context, src string) (*Installed, error) {
	in, err := Install(ctx, mg.Dir, mg.Store, src)
	if err != nil {
		mg.refusedSignature(err)
		return nil, err
	}
	mg.event(EventInstall, installFields(in.Manifest.Name, in.Manifest.Version, in.Hashes, in.Key, mg.By))
	return in, nil
}

// installFields are a plugin.install's: with signer and key when key
// signed it.
func installFields(name, version string, hashes map[string]string, key, by string) audit.Fields {
	f := audit.Fields{FieldPlugin: name, audit.FieldVersion: version, FieldHashes: hashes, audit.FieldBy: by}
	if key != "" {
		f[FieldSigner], f[FieldKey] = SignerMdsh, key
	}
	return f
}

// refusedSignature logs a plugin.refused for err, when it is a
// signature that didn't verify.
func (mg *Manager) refusedSignature(err error) {
	var se *SignatureError
	if errors.As(err, &se) {
		mg.event(EventRefused, audit.Fields{FieldPlugin: se.Plugin, audit.FieldWhat: WhatSignature, FieldNote: se.Err.Error(), audit.FieldBy: mg.By})
	}
}

func (mg *Manager) grant(name string) (Grant, error) {
	g, ok := mg.Store.Grant(name)
	if !ok {
		return g, fmt.Errorf("plugin %s is not installed", name)
	}
	return g, nil
}

// Enable turns name on for langs, or every language it declares when
// langs is empty, and returns the plugin that drew each language it
// took.
func (mg *Manager) Enable(name string, langs []string) (took map[string]string, err error) {
	g, err := mg.grant(name)
	if err != nil {
		return nil, err
	}
	m, _, err := Verify(filepath.Join(mg.Dir, name), g)
	if err != nil {
		return nil, fmt.Errorf("%s can't be enabled: %w", name, err)
	}
	if len(langs) == 0 {
		langs = m.Langs
	}
	for _, l := range langs {
		if !slices.Contains(m.Langs, l) {
			return nil, fmt.Errorf("%s doesn't draw %s; it declares %v", name, l, m.Langs)
		}
	}
	if took, err = mg.Store.Enable(name, langs); err != nil {
		return nil, err
	}
	if !g.Enabled {
		mg.event(EventGrant, audit.Fields{FieldPlugin: name, audit.FieldWhat: "enabled", audit.FieldBy: mg.By})
	}
	for _, l := range langs {
		if slices.Contains(g.Langs, l) {
			continue
		}
		mg.event(EventGrant, audit.Fields{FieldPlugin: name, audit.FieldWhat: "lang:" + l, audit.FieldBy: mg.By})
		if from, ok := took[l]; ok {
			mg.event(EventRevoke, audit.Fields{FieldPlugin: from, audit.FieldWhat: "lang:" + l, audit.FieldBy: mg.By})
			if after, _ := mg.Store.Grant(from); !after.Enabled {
				mg.event(EventRevoke, audit.Fields{FieldPlugin: from, audit.FieldWhat: "enabled", audit.FieldBy: mg.By})
			}
		}
	}
	return took, nil
}

// Disable stops name drawing langs, or every language when langs is
// empty. It returns whether that turned it off.
func (mg *Manager) Disable(name string, langs []string) (off bool, err error) {
	g, err := mg.grant(name)
	if err != nil {
		return false, err
	}
	for _, l := range langs {
		if !slices.Contains(g.Langs, l) {
			return false, fmt.Errorf("%s doesn't draw %s here", name, l)
		}
	}
	if err := mg.Store.Disable(name, langs); err != nil {
		return false, err
	}
	gone := langs
	if len(gone) == 0 {
		gone = g.Langs
	}
	for _, l := range gone {
		mg.event(EventRevoke, audit.Fields{FieldPlugin: name, audit.FieldWhat: "lang:" + l, audit.FieldBy: mg.By})
	}
	after, _ := mg.Store.Grant(name)
	if g.Enabled && !after.Enabled {
		mg.event(EventRevoke, audit.Fields{FieldPlugin: name, audit.FieldWhat: "enabled", audit.FieldBy: mg.By})
		return true, nil
	}
	return false, nil
}

// Change is a file Approve found changed: added, changed or removed.
type Change struct {
	File string
	How  string
}

// Approve keeps name's files as they are now, after they changed on
// disk, taking back every need it was granted. It returns what changed
// and the manifest, or no changes when nothing did.
func (mg *Manager) Approve(name string) ([]Change, Manifest, error) {
	var m Manifest
	g, err := mg.grant(name)
	if err != nil {
		return nil, m, err
	}
	pdir := filepath.Join(mg.Dir, name)
	hashes, err := Hash(pdir)
	if err != nil {
		return nil, m, err
	}
	mf, err := os.ReadFile(filepath.Join(pdir, ManifestFile))
	if err != nil {
		return nil, m, err
	}
	if m, err = ParseManifest(mf); err != nil {
		return nil, m, err
	}
	if m.Name != name {
		return nil, m, fmt.Errorf("%s's manifest names it %q", name, m.Name)
	}
	if maps.Equal(hashes, g.Hashes) {
		return nil, m, nil
	}
	// Approving verifies the signature again: one that no longer
	// matches is refused, as at install, and the plugin stays changed.
	key, err := CheckSignature(pdir, name, m.Version, hashes)
	if errors.Is(err, ErrUnknownKey) {
		key, err = "", nil
	}
	if err != nil {
		mg.refusedSignature(err)
		return nil, m, err
	}
	var changes []Change
	for _, f := range slices.Sorted(maps.Keys(hashes)) {
		switch old, ok := g.Hashes[f]; {
		case !ok:
			changes = append(changes, Change{f, "added"})
		case old != hashes[f]:
			changes = append(changes, Change{f, "changed"})
		}
	}
	for _, f := range slices.Sorted(maps.Keys(g.Hashes)) {
		if _, ok := hashes[f]; !ok {
			changes = append(changes, Change{f, "removed"})
		}
	}
	revoked, err := mg.Store.Reapprove(name, hashes)
	if err != nil {
		return nil, m, err
	}
	for _, what := range revoked {
		mg.event(EventRevoke, audit.Fields{FieldPlugin: name, audit.FieldWhat: what, audit.FieldBy: ByChanged})
	}
	if key != "" {
		if err := mg.Store.setSigned(name, key); err != nil {
			return nil, m, err
		}
	}
	mg.event(EventInstall, installFields(name, m.Version, hashes, key, ByApprove))
	return changes, m, nil
}

// Remove deletes name.
func (mg *Manager) Remove(name string) error {
	g, _ := mg.Store.Grant(name)
	if err := Remove(mg.Dir, mg.Store, name); err != nil {
		return err
	}
	mg.event(EventRemove, audit.Fields{FieldPlugin: name, FieldHashes: g.Hashes, audit.FieldBy: mg.By})
	return nil
}
