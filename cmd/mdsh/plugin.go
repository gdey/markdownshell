package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/termsafe"
)

const pluginUsage = `usage: mdsh plugin [--audit FILE] COMMAND [args]

Plugins draw fences in languages mdsh doesn't, as pictures, HTML or
text, in the printout, -i, --html and --pdf. Each is a WebAssembly
module that runs with no files, no network and no environment. See
docs/plugins/design.md.

  install PATH|URL       install a plugin from a folder, a .zip or a .tar.gz,
                         off until enabled
  list                   list installed plugins and what they draw
  info NAME              show a plugin's manifest, files and grants
  enable NAME [LANG...]  draw LANG (default: every language it declares)
                         with NAME, taking it from any other plugin
  disable NAME [LANG...] stop drawing LANG (default: all) with NAME
  approve NAME           approve a plugin whose files changed on disk, so
                         it loads again; it is granted nothing it had
  remove NAME            delete a plugin

--audit FILE adds plugin.install, plugin.remove, plugin.grant and
plugin.revoke events to FILE, one JSON object per line.
`

// pluginCmd is mdsh plugin.
func pluginCmd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mdsh plugin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { io.WriteString(stderr, pluginUsage) }
	auditFile := fs.String("audit", "", "write the change's audit events to this file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 || fs.Arg(0) == "help" {
		io.WriteString(stdout, pluginUsage)
		return nil
	}
	dir, err := plugin.Dir()
	if err != nil {
		return err
	}
	path, err := plugin.StorePath()
	if err != nil {
		return err
	}
	pc := &pluginCtl{dir: dir, st: plugin.OpenStore(path), out: stdout}
	if *auditFile != "" {
		// Appended to, unlike a run's: each change is a run of its
		// own, and a log of them is worth keeping whole.
		f, err := os.OpenFile(*auditFile, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			return fmt.Errorf("--audit: %w", err)
		}
		defer f.Close()
		pc.log = audit.New(f)
	}
	cmd, rest := fs.Arg(0), fs.Args()[1:]
	need := func(n int, usage string) error {
		if len(rest) < n {
			return fmt.Errorf("usage: mdsh plugin %s %s", cmd, usage)
		}
		return nil
	}
	switch cmd {
	case "install":
		if err := need(1, "PATH|URL"); err != nil {
			return err
		}
		err = pc.install(rest[0])
	case "list":
		err = pc.list()
	case "info":
		if err := need(1, "NAME"); err != nil {
			return err
		}
		err = pc.info(rest[0])
	case "enable":
		if err := need(1, "NAME [LANG...]"); err != nil {
			return err
		}
		err = pc.enable(rest[0], rest[1:])
	case "disable":
		if err := need(1, "NAME [LANG...]"); err != nil {
			return err
		}
		err = pc.disable(rest[0], rest[1:])
	case "approve":
		if err := need(1, "NAME"); err != nil {
			return err
		}
		err = pc.approve(rest[0])
	case "remove":
		if err := need(1, "NAME"); err != nil {
			return err
		}
		err = pc.remove(rest[0])
	default:
		fs.Usage()
		return fmt.Errorf("unknown plugin command %q", cmd)
	}
	if err == nil {
		err = pc.log.Err()
	}
	return err
}

type pluginCtl struct {
	dir string
	st  *plugin.Store
	out io.Writer
	log *audit.Log
}

// shown is text from a plugin's manifest, made safe for the terminal.
func shown(s string) string { return termsafe.Visible(s) }

func (pc *pluginCtl) install(src string) error {
	in, err := plugin.Install(context.Background(), pc.dir, pc.st, src)
	if err != nil {
		return err
	}
	m := in.Manifest
	pc.log.Event("plugin.install", audit.Fields{"plugin": m.Name, "version": m.Version, "hashes": in.Hashes, "by": "cli"})
	verb := "Installed"
	if in.Replaced {
		verb = "Replaced"
	}
	fmt.Fprintf(pc.out, "%s %s %s in %s\n", verb, shown(m.Name), shown(m.Version), in.Dir)
	pc.describe(m)
	if !m.Supported() {
		fmt.Fprintf(pc.out, "It needs a newer mdsh (abi %d; this one speaks %d), so it won't load.\n", m.ABI, plugin.ABI)
		return nil
	}
	fmt.Fprintf(pc.out, "It is off. To draw %s with it: mdsh plugin enable %s\n", shown(strings.Join(m.Langs, ", ")), m.Name)
	return nil
}

// describe prints what m declares.
func (pc *pluginCtl) describe(m plugin.Manifest) {
	w := tabwriter.NewWriter(pc.out, 0, 0, 2, ' ', 0)
	if m.Summary != "" {
		fmt.Fprintf(w, "  summary\t%s\n", shown(m.Summary))
	}
	if m.Homepage != "" {
		fmt.Fprintf(w, "  homepage\t%s\n", shown(m.Homepage))
	}
	fmt.Fprintf(w, "  languages\t%s\n", shown(strings.Join(m.Langs, ", ")))
	fmt.Fprintf(w, "  draws as\t%s\n", shown(strings.Join(m.Outputs, ", ")))
	if asks := m.Asks(); len(asks) > 0 {
		fmt.Fprintf(w, "  asks for\t%s (not granted by this mdsh yet)\n", strings.Join(asks, ", "))
	}
	w.Flush()
}

// status says whether g's plugin loads, and why not.
func (pc *pluginCtl) status(g plugin.Grant) (plugin.Manifest, string) {
	m, _, err := plugin.Verify(filepath.Join(pc.dir, g.Name), g)
	switch {
	case errors.Is(err, plugin.ErrChanged):
		return m, "changed on disk: mdsh plugin approve " + g.Name
	case err != nil:
		return m, err.Error()
	case g.Enabled:
		return m, "on"
	}
	return m, "off"
}

func (pc *pluginCtl) list() error {
	gs, err := pc.st.Grants()
	if err != nil {
		return err
	}
	if len(gs) == 0 {
		fmt.Fprintln(pc.out, "No plugins installed. mdsh plugin install PATH|URL installs one.")
		return nil
	}
	w := tabwriter.NewWriter(pc.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tVERSION\tSTATUS\tDRAWS\tDECLARES")
	for _, g := range gs {
		m, st := pc.status(g)
		draws := strings.Join(g.Langs, ", ")
		if draws == "" {
			draws = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", g.Name, shown(m.Version), shown(st), shown(draws), shown(strings.Join(m.Langs, ", ")))
	}
	return w.Flush()
}

func (pc *pluginCtl) grant(name string) (plugin.Grant, error) {
	g, ok := pc.st.Grant(name)
	if !ok {
		return g, fmt.Errorf("plugin %s is not installed; mdsh plugin list shows those that are", shown(name))
	}
	return g, nil
}

func (pc *pluginCtl) info(name string) error {
	g, err := pc.grant(name)
	if err != nil {
		return err
	}
	m, st := pc.status(g)
	fmt.Fprintf(pc.out, "%s %s: %s\n", g.Name, shown(m.Version), shown(st))
	if m.Name != "" {
		pc.describe(m)
	}
	w := tabwriter.NewWriter(pc.out, 0, 0, 2, ' ', 0)
	draws := strings.Join(g.Langs, ", ")
	if draws == "" {
		draws = "nothing"
	}
	fmt.Fprintf(w, "  draws here\t%s\n", shown(draws))
	fmt.Fprintf(w, "  folder\t%s\n", filepath.Join(pc.dir, g.Name))
	fmt.Fprintf(w, "  approved\t%s\n", g.At.Local().Format("2006-01-02 15:04"))
	for _, f := range slices.Sorted(maps.Keys(g.Hashes)) {
		fmt.Fprintf(w, "  sha256\t%s  %s\n", g.Hashes[f], shown(f))
	}
	return w.Flush()
}

func (pc *pluginCtl) enable(name string, langs []string) error {
	g, err := pc.grant(name)
	if err != nil {
		return err
	}
	m, _, err := plugin.Verify(filepath.Join(pc.dir, name), g)
	if err != nil {
		return fmt.Errorf("%s can't be enabled: %w", name, err)
	}
	if len(langs) == 0 {
		langs = m.Langs
	}
	for _, l := range langs {
		if !slices.Contains(m.Langs, l) {
			return fmt.Errorf("%s doesn't draw %s; it declares %s", name, shown(l), shown(strings.Join(m.Langs, ", ")))
		}
	}
	took, err := pc.st.Enable(name, langs)
	if err != nil {
		return err
	}
	if !g.Enabled {
		pc.log.Event("plugin.grant", audit.Fields{"plugin": name, "what": "enabled", "by": "cli"})
	}
	for _, l := range langs {
		if slices.Contains(g.Langs, l) {
			continue
		}
		pc.log.Event("plugin.grant", audit.Fields{"plugin": name, "what": "lang:" + l, "by": "cli"})
		if from, ok := took[l]; ok {
			pc.log.Event("plugin.revoke", audit.Fields{"plugin": from, "what": "lang:" + l, "by": "cli"})
			fmt.Fprintf(pc.out, "%s was drawn by %s\n", shown(l), from)
		}
	}
	fmt.Fprintf(pc.out, "%s draws %s\n", name, shown(strings.Join(langs, ", ")))
	return nil
}

func (pc *pluginCtl) disable(name string, langs []string) error {
	g, err := pc.grant(name)
	if err != nil {
		return err
	}
	for _, l := range langs {
		if !slices.Contains(g.Langs, l) {
			return fmt.Errorf("%s doesn't draw %s here", name, shown(l))
		}
	}
	if err := pc.st.Disable(name, langs); err != nil {
		return err
	}
	gone := langs
	if len(gone) == 0 {
		gone = g.Langs
	}
	for _, l := range gone {
		pc.log.Event("plugin.revoke", audit.Fields{"plugin": name, "what": "lang:" + l, "by": "cli"})
	}
	if after, _ := pc.st.Grant(name); g.Enabled && !after.Enabled {
		pc.log.Event("plugin.revoke", audit.Fields{"plugin": name, "what": "enabled", "by": "cli"})
		fmt.Fprintf(pc.out, "%s is off\n", name)
		return nil
	}
	fmt.Fprintf(pc.out, "%s no longer draws %s\n", name, shown(strings.Join(gone, ", ")))
	return nil
}

func (pc *pluginCtl) approve(name string) error {
	g, err := pc.grant(name)
	if err != nil {
		return err
	}
	pdir := filepath.Join(pc.dir, name)
	hashes, err := plugin.Hash(pdir)
	if err != nil {
		return err
	}
	if maps.Equal(hashes, g.Hashes) {
		fmt.Fprintf(pc.out, "%s hasn't changed since it was approved\n", name)
		return nil
	}
	mf, err := os.ReadFile(filepath.Join(pdir, plugin.ManifestFile))
	if err != nil {
		return err
	}
	m, err := plugin.ParseManifest(mf)
	if err != nil {
		return err
	}
	if m.Name != name {
		return fmt.Errorf("%s's manifest names it %q", name, shown(m.Name))
	}
	for _, f := range slices.Sorted(maps.Keys(hashes)) {
		switch old, ok := g.Hashes[f]; {
		case !ok:
			fmt.Fprintf(pc.out, "  added    %s\n", shown(f))
		case old != hashes[f]:
			fmt.Fprintf(pc.out, "  changed  %s\n", shown(f))
		}
	}
	for f := range g.Hashes {
		if _, ok := hashes[f]; !ok {
			fmt.Fprintf(pc.out, "  removed  %s\n", shown(f))
		}
	}
	revoked, err := pc.st.Reapprove(name, hashes)
	if err != nil {
		return err
	}
	for _, what := range revoked {
		pc.log.Event("plugin.revoke", audit.Fields{"plugin": name, "what": what, "by": "changed"})
	}
	pc.log.Event("plugin.install", audit.Fields{"plugin": name, "version": m.Version, "hashes": hashes, "by": "approve"})
	fmt.Fprintf(pc.out, "Approved %s %s as it is now\n", name, shown(m.Version))
	return nil
}

func (pc *pluginCtl) remove(name string) error {
	g, _ := pc.st.Grant(name)
	if err := plugin.Remove(pc.dir, pc.st, name); err != nil {
		return err
	}
	pc.log.Event("plugin.remove", audit.Fields{"plugin": name, "hashes": g.Hashes, "by": "cli"})
	fmt.Fprintf(pc.out, "Removed %s\n", name)
	return nil
}
