package doc

import (
	"fmt"
	"strings"
)

// OctaveLang is the language of an octave block: Octave code mdsh runs
// itself, in an interpreter built in (see run.Octave), with no shell and
// no Octave installed.
const OctaveLang = "octave"

// IsOctave reports whether b is an octave block.
func (b *Block) IsOctave() bool { return b.Lang == OctaveLang && !b.IsInclude() }

// octaveNoShell are the attributes an octave block can't take, and why.
var octaveNoShell = []struct{ attr, why string }{
	{"env", "it has no shell: every octave block shares one workspace"},
	{"share", "it has no shell"},
	{"wd", "it has no shell"},
	{"tty", "it has no terminal"},
	{"background", "it can't run in the background yet"},
}

// octaveOut are the out= kinds an octave block takes.
var octaveOut = []string{"text", "markdown", "image", "file"}

// checkOctave checks the attributes d's octave blocks take.
func checkOctave(d *Document) error {
	for _, b := range d.Blocks {
		if !b.IsOctave() {
			continue
		}
		for _, a := range octaveNoShell {
			if b.Attrs.Has(a.attr) {
				return fmt.Errorf("line %d: block %s: an octave block takes no %s attribute, since %s", lineNo(d.Src, b.Span.Start), b.ID, a.attr, a.why)
			}
		}
		if out, ok := b.Attrs["out"]; ok {
			kind, _, _ := strings.Cut(out, ":")
			found := false
			for _, k := range octaveOut {
				found = found || k == kind
			}
			if !found {
				return fmt.Errorf("line %d: block %s: an octave block's out= is text, markdown, image or file, not %s", lineNo(d.Src, b.Span.Start), b.ID, kind)
			}
		}
	}
	return nil
}
