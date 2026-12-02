package doc

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// AttrKind is what kind of value a block attribute takes.
type AttrKind string

const (
	AttrFlag     AttrKind = "flag"     // no value: skip, tty
	AttrText     AttrKind = "text"     // any text: env=, file=, a confirm question
	AttrCond     AttrKind = "cond"     // a condition: run=, show=
	AttrChoice   AttrKind = "choice"   // one of Values: out=, on_error=
	AttrDuration AttrKind = "duration" // a Go duration: timeout=30s
	AttrNumber   AttrKind = "number"   // a whole number: frame=, from=
	AttrList     AttrKind = "list"     // comma-separated names: share=
)

// AttrSpec describes a block attribute, for tools that help write them,
// such as mdsh-gui's attribute form and completion.
type AttrSpec struct {
	// Name is the attribute's key; "#" is the block id, written #id.
	Name string   `json:"name"`
	Kind AttrKind `json:"kind"`
	// Bare is true when a value is optional, as for confirm and
	// show-stderr. Flags are always bare.
	Bare bool `json:"bare,omitempty"`
	// Values are the choices for AttrChoice. A value ending in ":" may
	// be followed by a path, as in out=image:plots/sales.png. For
	// AttrNumber they are words allowed besides numbers, as lines=fit.
	Values []string `json:"values,omitempty"`
	// Default says what happens without the attribute.
	Default string `json:"default,omitempty"`
	// Help is one line on what the attribute does.
	Help string `json:"help"`
	// Include is true for the attributes of include blocks. Include
	// blocks take none of the others.
	Include bool `json:"include,omitempty"`
	// Inputs are the input block languages, textbox and choice, that
	// the attribute is for. Empty for the attributes of other blocks.
	Inputs []string `json:"inputs,omitempty"`
}

// BlockAttrs are the block attributes mdsh reads, in the order the spec
// lists them. Others are kept untouched.
var BlockAttrs = []AttrSpec{
	{Name: "#", Kind: AttrText, Default: "block-N", Help: "The block's name, for output, placeholders and --only"},
	{Name: "skip", Kind: AttrFlag, Default: "off", Help: "Don't run the block"},
	{Name: "run", Kind: AttrCond, Default: "run", Help: "Run only if the condition holds; once runs it only while it has no output"},
	{Name: "show", Kind: AttrCond, Default: "shown", Help: "Print the code only if the condition holds"},
	{Name: "show-output", Kind: AttrCond, Default: "shown", Help: "Print the output only if the condition holds"},
	{Name: "show-stderr", Kind: AttrCond, Bare: true, Default: "front matter show_stderr, else only when the block fails", Help: "Show stderr, or only if the condition holds"},
	{Name: "collapse", Kind: AttrCond, Bare: true, Default: "expanded", Help: "In mdsh-gui, open with the code folded to one line, or only if the condition holds"},
	{Name: "collapse-output", Kind: AttrCond, Bare: true, Default: "folded past front matter fold_output lines (25), else expanded", Help: "In mdsh-gui, open with the output folded to one line, or only if the condition holds; false keeps a long output open"},
	{Name: "history", Kind: AttrNumber, Bare: true, Default: "off", Help: "Keep the outputs of this many earlier runs under the current one, newest first; bare keeps the front matter's history, else 10"},
	{Name: "nosave", Kind: AttrFlag, Default: "off", Help: "Saving keeps what the file holds: the block's output, or a textbox's text or a choice's picks, lives in the session only"},
	{Name: "links", Kind: AttrFlag, Default: "off", Help: "Make web addresses in the output clickable, in mdsh-gui and mdsh -i; History adds it to the commands typed there"},
	{Name: "secret", Kind: AttrFlag, Default: "off", Help: "The block's code and output hold a secret: mdsh-gui and mdsh -i mask them until you show them, copying still works, reports print them as (secret) unless --show-secrets, and as with nosave its output isn't saved to the file"},
	{Name: "env", Kind: AttrText, Default: "top-level env", Help: "Run in a named sub-env; a/b stacks b on a"},
	{Name: "share", Kind: AttrList, Default: "front matter env.share, else all", Help: "Exported variables a new sub-env gets from its parent, besides PATH, HOME, USER and the rest of the base set; empty for just the base set"},
	{Name: "wd", Kind: AttrText, Default: "the shell's directory", Help: "Run in this directory, relative to the document's folder (~/ is home), and go back to where the shell was once the block ends, even if it fails or is stopped"},
	{Name: "on_error", Kind: AttrChoice, Values: []string{"stop", "continue"}, Default: "front matter on_error", Help: "Stop the run if this block fails, or go on"},
	{Name: "depends", Kind: AttrList, Default: "none", Help: "Blocks to run first, in order: each one that hasn't run this session is asked about"},
	{Name: "always", Kind: AttrFlag, Default: "off", Help: "As a dependency, run again each time a block that depends on it runs, even if it already ran this session"},
	{Name: "confirm", Kind: AttrText, Bare: true, Default: "off", Help: "Ask before running, with this question if given"},
	{Name: "timeout", Kind: AttrDuration, Default: "none", Help: "Kill the block's shell after this long; stops the run. A background block is killed alone"},
	{Name: "background", Kind: AttrFlag, Default: "off", Help: "Start the block and go on to the next; its output is kept apart, and the run waits for it at the end"},
	{Name: "tty", Kind: AttrFlag, Default: "off", Help: "Run on a terminal, for commands that need one; the session is saved as an asciinema cast, or a GIF with out=recording:<name>.gif"},
	{Name: "frame", Kind: AttrNumber, Default: "the last", Help: "With tty, or on a cast fence, the frame of the recording that still views show and the player opens at, counting from 1; mdsh-gui sets it where you leave the player"},
	{Name: "out", Kind: AttrChoice, Values: []string{"text", "markdown", "image", "image:", "screenshot", "screenshot:", "recording:", "file", "file:"}, Default: "text", Help: "How output is inserted: fenced text, raw markdown, an image saved beside the file, or a file in the assets folder that the output fence shows a window of"},
	{Name: "raw", Kind: AttrFlag, Default: "off", Help: "On an http block, save the response body as it came instead of pretty-printing JSON"},
	{Name: "embed", Kind: AttrChoice, Values: []string{"inline"}, Default: "off", Help: "With out=image or out=screenshot, write a data URI instead of a file"},
	{Name: IncludeAttr, Kind: AttrFlag, Include: true, Help: "Fill the block with lines from another file; it never runs"},
	{Name: "file", Kind: AttrText, Include: true, Help: "The file to include, relative to the document's folder; res://name is name in the document's assets folder"},
	{Name: "from", Kind: AttrNumber, Include: true, Default: "the first line", Help: "The first line to include, counting from 1"},
	{Name: "to", Kind: AttrNumber, Include: true, Default: "the last line", Help: "The last line to include"},
	{Name: "number_on", Kind: AttrFlag, Include: true, Default: "off", Help: "Show each included line's number in the file"},
	{Name: "match", Kind: AttrText, Include: true, Default: "none", Help: "Start at the first line matching this Go regexp, instead of from="},
	{Name: "symbol", Kind: AttrText, Include: true, Default: "none", Help: "Show the definition of this Go function, method (T.Method), type, const or var, with its doc comment"},
	{Name: "comment", Kind: AttrChoice, Values: []string{"true", "false"}, Include: true, Default: "true", Help: "With symbol=, false leaves out the definition's doc comment"},
	{Name: "before", Kind: AttrNumber, Include: true, Default: "0", Help: "Also show this many lines above where the window starts"},
	{Name: "lines", Kind: AttrNumber, Include: true, Default: "to the end", Help: "Show this many lines from where the window starts"},
	{Name: "until", Kind: AttrText, Include: true, Default: "to the end", Help: "End at the first line matching this Go regexp, at or after the start"},
	{Name: "lines", Kind: AttrNumber, Values: []string{LinesFit}, Inputs: []string{TextboxLang}, Default: "1", Help: "The most lines a textbox holds, 1 or less being one line; fit holds any number and sizes the box to the text"},
	{Name: "mode", Kind: AttrChoice, Values: []string{ChoiceDropdown, ChoiceRadio, ChoiceMulti}, Inputs: []string{ChoiceLang}, Default: ChoiceDropdown, Help: "Pick one from a dropdown or radio buttons, or check any number of boxes"},
	{Name: "placeholder", Kind: AttrText, Inputs: []string{TextboxLang, ChoiceLang}, Default: "none", Help: "What an empty textbox, or a dropdown with nothing chosen, shows in an interactive view"},
	{Name: "var", Kind: AttrText, Inputs: []string{TextboxLang, ChoiceLang}, Default: "none", Help: "Bind the text, or the checked options one per line, to $MDSH_VAR_<name> for blocks and conditions"},
}

// LookupAttrFor finds the spec for an attribute name on an include
// block, or on another block: lines= is one thing on an include and
// another on a textbox.
func LookupAttrFor(name string, include bool) (AttrSpec, bool) {
	i := slices.IndexFunc(BlockAttrs, func(s AttrSpec) bool { return s.Name == name && s.Include == include })
	if i < 0 {
		return anyAttr(name)
	}
	return BlockAttrs[i], true
}

// LookupAttr finds the spec for an attribute name, as other blocks than
// includes have it when the two differ.
func LookupAttr(name string) (AttrSpec, bool) { return LookupAttrFor(name, false) }

// anyAttr is the first spec named name.
func anyAttr(name string) (AttrSpec, bool) {
	i := slices.IndexFunc(BlockAttrs, func(s AttrSpec) bool { return s.Name == name })
	if i < 0 {
		return AttrSpec{}, false
	}
	return BlockAttrs[i], true
}

// Check reports whether value suits the attribute. set is false when
// the attribute is given bare, without =.
func (s AttrSpec) Check(value string, set bool) error {
	if !set {
		if s.Kind == AttrFlag || s.Bare {
			return nil
		}
		return fmt.Errorf("%s needs a value", s.Name)
	}
	switch s.Kind {
	case AttrFlag:
		if s.Name == "number_on" { // number_on=off turns it off
			return nil
		}
		return fmt.Errorf("%s takes no value", s.Name)
	case AttrCond:
		c, err := ParseCond(value)
		if err == nil && c.Once && s.Name != "run" {
			return errOnce
		}
		return err
	case AttrChoice:
		for _, v := range s.Values {
			if path, ok := strings.CutSuffix(v, ":"); ok {
				if strings.HasPrefix(value, path+":") && len(value) > len(v) {
					return nil
				}
				continue
			}
			if value == v {
				return nil
			}
		}
		return fmt.Errorf("%s= is one of %s", s.Name, strings.Join(s.Values, ", "))
	case AttrDuration:
		if _, err := time.ParseDuration(value); err != nil {
			return fmt.Errorf("%s= is a duration such as 30s or 5m", s.Name)
		}
	case AttrNumber:
		if slices.Contains(s.Values, value) {
			return nil
		}
		if n, err := strconv.Atoi(value); err != nil || n < 0 && s.Name != "lines" {
			if len(s.Values) > 0 {
				return fmt.Errorf("%s= is a whole number or %s", s.Name, strings.Join(s.Values, ", "))
			}
			return fmt.Errorf("%s= is a whole number", s.Name)
		}
	case AttrText:
		if s.Name == "#" && value == "" {
			return fmt.Errorf("an id can't be empty")
		}
		if s.Name == "wd" && value == "" {
			return fmt.Errorf("wd= needs a directory")
		}
		if s.Name == "var" && !ValidVar(value) {
			return fmt.Errorf("var= is a name of letters, digits and _")
		}
		if s.Name == "match" || s.Name == "until" {
			if _, err := regexp.Compile(value); err != nil {
				return fmt.Errorf("%s=: %w", s.Name, err)
			}
		}
	}
	return nil
}

// Info is a fence info string split for editing: the language and the
// attribute tokens as written, so unknown attributes and the order
// survive an edit.
type Info struct {
	Lang   string
	Tokens []string // such as #build, env=build, confirm="Go on?", .sh
}

// SplitInfo splits a fence info string for editing.
func SplitInfo(info string) Info {
	info = strings.TrimSpace(info)
	rest := info
	var in Info
	if !strings.HasPrefix(info, "{") {
		i := strings.IndexFunc(info, func(r rune) bool { return unicode.IsSpace(r) || r == '{' })
		if i < 0 {
			return Info{Lang: info}
		}
		in.Lang, rest = info[:i], strings.TrimSpace(info[i:])
	}
	rest = strings.TrimSuffix(strings.TrimPrefix(rest, "{"), "}")
	in.Tokens = splitAttrs(rest)
	return in
}

// String writes the info string back: lang {tokens}.
func (in Info) String() string {
	if len(in.Tokens) == 0 {
		return in.Lang
	}
	attrs := "{" + strings.Join(in.Tokens, " ") + "}"
	if in.Lang == "" {
		return attrs
	}
	return in.Lang + " " + attrs
}

// tokenKey is the attribute a token sets: "#" for #id, "" for a class.
func tokenKey(tok string) string {
	switch {
	case strings.HasPrefix(tok, "#"):
		return "#"
	case strings.HasPrefix(tok, "."):
		return ""
	}
	k, _, _ := strings.Cut(tok, "=")
	return k
}

// Set sets key to value, in place if it is already there, else at the
// end. bare writes the key without a value, as for skip or confirm.
// For "#" the value is the id.
func (in *Info) Set(key, value string, bare bool) {
	tok := key
	switch {
	case key == "#":
		tok = "#" + value
	case !bare:
		tok = key + "=" + quoteAttr(value)
	}
	for i, t := range in.Tokens {
		if tokenKey(t) == key {
			in.Tokens[i] = tok
			return
		}
	}
	if key == "#" {
		in.Tokens = slices.Insert(in.Tokens, 0, tok) // ids go first
		return
	}
	in.Tokens = append(in.Tokens, tok)
}

// Del removes key.
func (in *Info) Del(key string) {
	in.Tokens = slices.DeleteFunc(in.Tokens, func(t string) bool { return tokenKey(t) == key })
}

// quoteAttr quotes a value that ParseInfo would otherwise split or
// misread.
func quoteAttr(v string) string {
	if v != "" && !strings.ContainsAny(v, " \t\"{}") {
		return v
	}
	return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
}
