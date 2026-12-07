package doc

import (
	"strings"
	"testing"
)

// The runners table says which fences run without a shell and what
// they take: octave always, and more from ParseWith. A table can't
// change octave's entry.
func TestRunnersTable(t *testing.T) {
	more := []Runner{
		{Lang: "calc", Out: []string{"text", "image"}},
		{Lang: OctaveLang, Out: []string{"text"}},
		{Lang: "noout"},
	}
	src := "```octave {#o}\nx = 1\n```\n" +
		"```calc {#c env=work}\n1+1\n```\n" +
		"```noout {#n}\nx\n```\n" +
		"```sh {#s}\necho\n```\n"
	d, err := ParseWith([]byte(src), nil, more)
	if err != nil {
		t.Fatal(err)
	}
	if r := d.Block("o").Runner(); r == nil || r.Out[0] != "markdown" || !r.Workspace || !d.Block("o").IsOctave() {
		t.Errorf("octave's runner = %+v", r)
	}
	if r := d.Block("c").Runner(); r == nil || r.Lang != "calc" || r.Workspace {
		t.Errorf("calc's runner = %+v", r)
	}
	if d.Block("c").IsOctave() {
		t.Error("calc is an octave block")
	}
	if d.Block("n").Runner() != nil || d.Block("s").Runner() != nil {
		t.Error("a runner with no out= kinds, or sh, has a runner")
	}
	if got := d.Runners(); len(got) != 2 || got[0].Lang != "calc" || got[1].Lang != OctaveLang {
		t.Errorf("Runners() = %+v", got)
	}
	// A reparse keeps the table.
	if err := d.SetSource([]byte(src + "\n```calc {#c2}\n2\n```\n")); err != nil {
		t.Fatal(err)
	}
	if d.Block("c2").Runner() == nil {
		t.Error("calc lost its runner on a reparse")
	}
	// Without the table calc is a fence like any other.
	d, err = Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if d.Block("c").Runner() != nil {
		t.Error("calc has a runner without the table")
	}
	// A block made by hand goes by DefaultRunners.
	if (&Block{Lang: OctaveLang}).Runner() == nil {
		t.Error("a hand-made octave block has no runner")
	}
}

// What a runner's block may take comes from its entry.
func TestRunnerAttrs(t *testing.T) {
	more := []Runner{{Lang: "calc", Out: []string{"text", "image"}}}
	for _, c := range []struct{ src, want string }{
		{"```calc {#c tty}\n1\n```\n", "block c: a calc block takes no tty attribute, since it has no terminal"},
		{"```calc {#c out=markdown}\n1\n```\n", "block c: a calc block's out= is text or image, not markdown"},
		{"```octave {#o wd=/tmp}\n1\n```\n", "block o: an octave block takes no wd attribute, since it has no shell"},
		{"```octave {#o env=x}\n1\n```\n", "since it has no shell: every octave block shares one workspace"},
		{"```octave {#o out=table}\n1\n```\n", "an octave block's out= is markdown, text, image or file, not table"},
		{"```calc {#c env=x out=image:a.png}\n1\n```\n", ""},
	} {
		_, err := ParseWith([]byte(c.src), nil, more)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%q: %v", c.src, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%q: got %v, want %q", c.src, err, c.want)
		}
	}
}
