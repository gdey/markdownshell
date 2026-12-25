package doc

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// OctaveLang is the language of an octave block: Octave code mdsh runs
// itself, in an interpreter built in (see run.Octave), with no shell and
// no Octave installed.
const OctaveLang = "octave"

// Runner is how a language that runs without a shell runs: what mdsh
// checks at parse time. Today the only one is octave, run by the
// interpreter built in; a run plugin's manifest will add more (see
// docs/plugins/octave.md).
type Runner struct {
	Lang string
	// Out are the out= kinds it takes, the first the default when out=
	// is absent.
	Out []string
	// Workspace means every block of this language in a document shares
	// state, so env=, share= and wd= make no sense and are refused.
	Workspace bool
}

// DefaultRunners are the languages that run without a shell in every
// document, with or without plugins: an octave fence is always a block
// that runs, never highlighted code.
var DefaultRunners = []Runner{
	{Lang: OctaveLang, Out: []string{"markdown", "text", "image", "file"}, Workspace: true},
}

// defaultRunners is DefaultRunners by language.
var defaultRunners = runnerTable(nil)

// runnerTable is DefaultRunners with more added, by language: a
// language DefaultRunners has keeps its entry, and an entry with no
// language or no out= kinds is left out.
func runnerTable(more []Runner) map[string]*Runner {
	out := map[string]*Runner{}
	for _, r := range slices.Concat(DefaultRunners, more) {
		if _, ok := out[r.Lang]; ok || r.Lang == "" || len(r.Out) == 0 {
			continue
		}
		r.Out = slices.Clone(r.Out)
		out[r.Lang] = &r
	}
	return out
}

// Runners are d's run languages: DefaultRunners, and any ParseWith
// added, in order of language.
func (d *Document) Runners() []Runner {
	t := d.runners
	if t == nil {
		t = defaultRunners
	}
	var out []Runner
	for _, lang := range slices.Sorted(maps.Keys(t)) {
		r := *t[lang]
		r.Out = slices.Clone(r.Out)
		out = append(out, r)
	}
	return out
}

// Runner is how b runs when its language is in the document's runners
// table, or nil. A block that wasn't parsed, made by hand, goes by
// DefaultRunners.
func (b *Block) Runner() *Runner {
	if b.IsInclude() {
		return nil
	}
	if b.runner != nil {
		return b.runner
	}
	return defaultRunners[b.Lang]
}

// IsOctave reports whether b is an octave block.
func (b *Block) IsOctave() bool { return b.Lang == OctaveLang && b.Runner() != nil }

// runnerNoShell are the attributes a block a runner runs can't take,
// and why. Those marked workspace are refused only when the runner
// keeps a workspace.
var runnerNoShell = []struct {
	attr, why string
	workspace bool
}{
	{"env", "it has no shell: every %s block shares one workspace", true},
	{"share", "it has no shell", true},
	{"wd", "it has no shell", true},
	{"tty", "it has no terminal", false},
	{"background", "it can't run in the background yet", false},
}

// checkRunners checks the attributes d's blocks that a runner runs
// take, by the runner's entry.
func checkRunners(d *Document) error {
	for _, b := range d.Blocks {
		r := b.Runner()
		if r == nil {
			continue
		}
		a := article(r.Lang)
		for _, n := range runnerNoShell {
			if n.workspace && !r.Workspace || !b.Attrs.Has(n.attr) {
				continue
			}
			why := n.why
			if strings.Contains(why, "%s") {
				why = fmt.Sprintf(why, r.Lang)
			}
			return fmt.Errorf("line %d: block %s: %s %s block takes no %s attribute, since %s", lineNo(d.Src, b.Span.Start), b.ID, a, r.Lang, n.attr, why)
		}
		if out, ok := b.Attrs["out"]; ok {
			kind, _, _ := strings.Cut(out, ":")
			if !slices.Contains(r.Out, kind) {
				return fmt.Errorf("line %d: block %s: %s %s block's out= is %s, not %s", lineNo(d.Src, b.Span.Start), b.ID, a, r.Lang, orList(r.Out), kind)
			}
		}
	}
	return nil
}

// orList is "a", "a or b", "a, b or c".
func orList(s []string) string {
	if len(s) < 2 {
		return strings.Join(s, "")
	}
	return strings.Join(s[:len(s)-1], ", ") + " or " + s[len(s)-1]
}

// article is "an" before a word that starts with a vowel, else "a".
func article(w string) string {
	if w != "" && strings.ContainsRune("aeiouAEIOU", rune(w[0])) {
		return "an"
	}
	return "a"
}
