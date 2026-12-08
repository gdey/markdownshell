package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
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
  readme NAME            show a plugin's README: what it draws and why it
                         asks for what it asks
  enable NAME [LANG...]  draw LANG (default: every language it declares)
                         with NAME, taking it from any other plugin
  disable NAME [LANG...] stop drawing LANG (default: all) with NAME
  approve NAME           approve a plugin whose files changed on disk, so
                         it loads again; it is granted nothing it had
  allow NAME NEED...     let NAME use NEED: javascript (run its player in
                         mdsh-gui and --serve), clipboard (copy without
                         a button of mdsh's), attrs (write the attributes
                         it declares on its own block), control (fill in
                         the controls it draws, whose values blocks run
                         with), run (run the blocks of the languages it
                         runs)
  deny NAME NEED...      take NEED back
  set NAME KEY=VALUE...  set one of NAME's settings, for every document:
                         on or off, a whole number, or text, as info
                         lists them
  reset NAME KEY...      put a setting back to its default
  remove NAME            delete a plugin
  sign DIR --key FILE    sign the plugin in DIR with the key in FILE,
                         writing DIR/plugin.sig; FILE must be readable by
                         you alone
  sign --new-key FILE --id ID
                         make a signing key pair: the private key in FILE,
                         its public half in FILE.pub, for plugin/keys,
                         and print its fingerprint
  keys [FILE.pub...]     list the signing keys this mdsh carries, or those
                         in FILE.pub, with their fingerprints

--audit FILE adds plugin.install, plugin.remove, plugin.grant,
plugin.revoke and plugin.setting events to FILE, one JSON object per
line.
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
	switch fs.Arg(0) {
	case "sign":
		return signCmd(fs.Args()[1:], stdout, stderr)
	case "keys":
		return keysCmd(fs.Args()[1:], stdout)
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
	if plugin.AutoBundle {
		if err := plugin.InstallBundled(dir, pc.st, nil); err != nil {
			fmt.Fprintln(stderr, "mdsh:", err)
		}
	}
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
	pc.mg = &plugin.Manager{Dir: dir, Store: pc.st, By: plugin.ByCLI}
	if pc.log != nil {
		pc.mg.Log = pc.log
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
	case "readme":
		if err := need(1, "NAME"); err != nil {
			return err
		}
		err = pc.readme(rest[0])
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
	case "allow", "deny":
		if err := need(2, "NAME NEED..."); err != nil {
			return err
		}
		for _, n := range rest[1:] {
			if err = pc.mg.Allow(rest[0], n, cmd == "allow"); err != nil {
				break
			}
		}
		if err == nil {
			fmt.Fprintf(pc.out, "%s: %s %s\n", rest[0], map[bool]string{true: "allowed", false: "denied"}[cmd == "allow"], strings.Join(rest[1:], ", "))
		}
	case "set":
		if err := need(2, "NAME KEY=VALUE..."); err != nil {
			return err
		}
		err = pc.set(rest[0], rest[1:])
	case "reset":
		if err := need(2, "NAME KEY..."); err != nil {
			return err
		}
		err = pc.reset(rest[0], rest[1:])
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
	mg  *plugin.Manager
}

// shown is text from a plugin's manifest, made safe for the terminal.
func shown(s string) string { return termsafe.Visible(s) }

func (pc *pluginCtl) install(src string) error {
	in, err := pc.mg.Install(context.Background(), src)
	if err != nil {
		return err
	}
	m := in.Manifest
	verb := "Installed"
	if in.Replaced {
		verb = "Replaced"
	}
	fmt.Fprintf(pc.out, "%s %s %s in %s\n", verb, shown(m.Name), shown(m.Version), in.Dir)
	if in.Key != "" {
		fmt.Fprintf(pc.out, "  signed by mdsh (key %s)\n", shown(in.Key))
	} else if in.Note != "" {
		fmt.Fprintf(pc.out, "  %s\n", shown(in.Note))
	}
	pc.describe(m)
	if !m.Supported() {
		fmt.Fprintf(pc.out, "It needs a newer mdsh (%s), so it won't load.\n", m.Unsupported())
		return nil
	}
	fmt.Fprintf(pc.out, "What it does, and why it asks for what it asks: mdsh plugin readme %s\n", m.Name)
	verb = "draw"
	if len(m.Runs) == len(m.Langs) {
		verb = "run"
	}
	fmt.Fprintf(pc.out, "It is off. To %s %s with it: mdsh plugin enable %s\n", verb, shown(strings.Join(m.Langs, ", ")), m.Name)
	if m.Needs.Run {
		fmt.Fprintf(pc.out, "It runs blocks only once you allow it: mdsh plugin allow %s run\n", m.Name)
	}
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
	if len(m.Outputs) > 0 {
		fmt.Fprintf(w, "  draws as\t%s\n", shown(strings.Join(m.Outputs, ", ")))
	}
	var runs []string
	for _, r := range m.Runs {
		runs = append(runs, r.Lang)
	}
	if len(runs) > 0 {
		fmt.Fprintf(w, "  runs\t%s\n", shown(strings.Join(runs, ", ")))
	}
	if asks := m.Asks(); len(asks) > 0 {
		fmt.Fprintf(w, "  asks for\t%s (each off until you allow it: mdsh plugin allow %s NEED)\n", strings.Join(asks, ", "), m.Name)
	}
	w.Flush()
}

func (pc *pluginCtl) list() error {
	ins, err := plugin.List(pc.dir, pc.st)
	if err != nil {
		return err
	}
	if len(ins) == 0 {
		fmt.Fprintln(pc.out, "No plugins installed. mdsh plugin install PATH|URL installs one.")
		return nil
	}
	w := tabwriter.NewWriter(pc.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tVERSION\tSTATUS\tDRAWS\tDECLARES\tSIGNED")
	for _, in := range ins {
		draws := strings.Join(in.Draws, ", ")
		if draws == "" {
			draws = "-"
		}
		signed := "-"
		if in.Signer != "" {
			signed = "mdsh (" + shown(in.Key) + ")"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", in.Name, shown(in.Version), shown(statusText(in)), shown(draws), shown(strings.Join(in.Langs, ", ")), signed)
	}
	return w.Flush()
}

// signedText says who signed in, as Settings shows it, or "".
func signedText(in plugin.Info) string {
	switch {
	case in.Signer != "":
		return "signed by mdsh (key " + shown(in.Key) + ", " + in.Fingerprint + ")"
	case in.SignNote != "":
		return shown(in.SignNote)
	}
	return ""
}

// statusText is in's status as mdsh plugin shows it.
func statusText(in plugin.Info) string {
	switch in.Status {
	case plugin.StatusChanged:
		return "changed on disk: mdsh plugin approve " + in.Name
	case plugin.StatusBroken:
		return in.Note
	}
	return in.Status
}

func (pc *pluginCtl) grant(name string) (plugin.Grant, error) {
	g, ok := pc.st.Grant(name)
	if !ok {
		return g, fmt.Errorf("plugin %s is not installed; mdsh plugin list shows those that are", shown(name))
	}
	return g, nil
}

// readme prints name's README as the plugin wrote it, with any
// control characters shown rather than sent to the terminal.
func (pc *pluginCtl) readme(name string) error {
	data, err := plugin.Readme(pc.dir, pc.st, name)
	if err != nil {
		return err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_, err = io.WriteString(pc.out, shown(text))
	return err
}

func (pc *pluginCtl) info(name string) error {
	g, err := pc.grant(name)
	if err != nil {
		return err
	}
	ins, err := plugin.List(pc.dir, pc.st)
	if err != nil {
		return err
	}
	in := ins[slices.IndexFunc(ins, func(in plugin.Info) bool { return in.Name == name })]
	fmt.Fprintf(pc.out, "%s %s: %s\n", g.Name, shown(in.Version), shown(statusText(in)))
	if s := signedText(in); s != "" {
		fmt.Fprintf(pc.out, "  %s\n", s)
	}
	if len(in.Langs) > 0 {
		var runs []plugin.Run
		for _, l := range in.Runs {
			runs = append(runs, plugin.Run{Lang: l})
		}
		pc.describe(plugin.Manifest{Summary: in.Summary, Homepage: in.Homepage, Langs: in.Langs, Outputs: in.Outputs, Runs: runs})
		if len(in.Asks) > 0 {
			allowed := "none"
			if len(in.Allowed) > 0 {
				allowed = strings.Join(in.Allowed, ", ")
			}
			fmt.Fprintf(pc.out, "  asks for   %s (allowed: %s)\n", strings.Join(in.Asks, ", "), allowed)
		}
	}
	if len(in.Settings) > 0 {
		fmt.Fprintf(pc.out, "  settings   (mdsh plugin set %s KEY=VALUE)\n", name)
		sw := tabwriter.NewWriter(pc.out, 0, 0, 2, ' ', 0)
		for _, s := range in.Settings {
			fmt.Fprintf(sw, "    %s\t%s\t%s\n", s.Name, shown(settingValue(s)), shown(settingAbout(s)))
		}
		sw.Flush()
	}
	w := tabwriter.NewWriter(pc.out, 0, 0, 2, ' ', 0)
	draws := strings.Join(g.Langs, ", ")
	if draws == "" {
		draws = "nothing"
	}
	fmt.Fprintf(w, "  draws here\t%s\n", shown(draws))
	fmt.Fprintf(w, "  folder\t%s\n", in.Dir)
	fmt.Fprintf(w, "  approved\t%s\n", g.At.Local().Format("2006-01-02 15:04"))
	for _, f := range slices.Sorted(maps.Keys(g.Hashes)) {
		fmt.Fprintf(w, "  sha256\t%s  %s\n", g.Hashes[f], shown(f))
	}
	return w.Flush()
}

func (pc *pluginCtl) enable(name string, langs []string) error {
	took, err := pc.mg.Enable(name, langs)
	if err != nil {
		return err
	}
	for _, l := range slices.Sorted(maps.Keys(took)) {
		fmt.Fprintf(pc.out, "%s was drawn by %s\n", shown(l), took[l])
	}
	g, _ := pc.st.Grant(name)
	fmt.Fprintf(pc.out, "%s draws %s\n", name, shown(strings.Join(g.Langs, ", ")))
	return nil
}

func (pc *pluginCtl) disable(name string, langs []string) error {
	off, err := pc.mg.Disable(name, langs)
	if err != nil {
		return err
	}
	if off {
		fmt.Fprintf(pc.out, "%s is off\n", name)
		return nil
	}
	fmt.Fprintf(pc.out, "%s no longer draws %s\n", name, shown(strings.Join(langs, ", ")))
	return nil
}

func (pc *pluginCtl) approve(name string) error {
	changes, m, err := pc.mg.Approve(name)
	if err != nil {
		return err
	}
	if changes == nil {
		fmt.Fprintf(pc.out, "%s hasn't changed since it was approved\n", name)
		return nil
	}
	for _, c := range changes {
		fmt.Fprintf(pc.out, "  %-8s %s\n", c.How, shown(c.File))
	}
	fmt.Fprintf(pc.out, "Approved %s %s as it is now\n", name, shown(m.Version))
	if g, _ := pc.st.Grant(name); g.Key != "" {
		fmt.Fprintf(pc.out, "  signed by mdsh (key %s)\n", shown(g.Key))
	}
	return nil
}

// settingValue is s's value as info shows it: as set, or the default.
func settingValue(s plugin.SettingInfo) string {
	v := fmt.Sprint(s.Value)
	if s.Kind == plugin.KindBool {
		v = map[bool]string{true: "on", false: "off"}[s.Value == true]
	}
	if s.Kind == plugin.KindString {
		v = strconv.Quote(v)
	}
	if !s.Set {
		v += " (default)"
	}
	return v
}

// settingAbout is what s may be, and its help.
func settingAbout(s plugin.SettingInfo) string {
	var may string
	switch s.Kind {
	case plugin.KindBool:
		may = "on or off"
	case plugin.KindInt:
		may = (plugin.Setting{Min: s.Min, Max: s.Max}).Range()
	case plugin.KindChoice:
		may = "one of " + strings.Join(s.Choices, ", ")
	default:
		may = "text"
	}
	if s.Help != "" {
		return may + ": " + s.Help
	}
	return may
}

func (pc *pluginCtl) set(name string, pairs []string) error {
	for _, p := range pairs {
		key, value, ok := strings.Cut(p, "=")
		if !ok {
			return fmt.Errorf("%q: give a setting as KEY=VALUE", p)
		}
		if err := pc.mg.Set(name, key, value); err != nil {
			return err
		}
	}
	return pc.showSettings(name, pairs)
}

func (pc *pluginCtl) reset(name string, keys []string) error {
	for _, k := range keys {
		if err := pc.mg.Reset(name, k); err != nil {
			return err
		}
	}
	return pc.showSettings(name, keys)
}

// showSettings prints those of name's settings named in args, KEY or
// KEY=VALUE, as they are now.
func (pc *pluginCtl) showSettings(name string, args []string) error {
	ins, err := plugin.List(pc.dir, pc.st)
	if err != nil {
		return err
	}
	in := ins[slices.IndexFunc(ins, func(in plugin.Info) bool { return in.Name == name })]
	for _, s := range in.Settings {
		if slices.ContainsFunc(args, func(a string) bool { k, _, _ := strings.Cut(a, "="); return k == s.Name }) {
			fmt.Fprintf(pc.out, "%s: %s is %s\n", name, s.Name, shown(settingValue(s)))
		}
	}
	return nil
}

func (pc *pluginCtl) remove(name string) error {
	if err := pc.mg.Remove(name); err != nil {
		return err
	}
	fmt.Fprintf(pc.out, "Removed %s\n", name)
	return nil
}
