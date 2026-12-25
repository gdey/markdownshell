package plugin

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/pluginabi"
)

// The kinds of setting a plugin can declare.
const (
	KindBool   = "bool"
	KindInt    = "int"
	KindString = "string"
	KindChoice = "choice"
)

// Kinds are the kinds of setting, in the order the docs list them.
var Kinds = []string{KindBool, KindInt, KindString, KindChoice}

// Limits on what a plugin declares as settings, and on a value the
// user sets.
const (
	// MaxSettings is how many settings one plugin may declare.
	MaxSettings = 32
	// MaxSettingText is the longest a string setting, a choice, a
	// label or help may be, in bytes.
	MaxSettingText = 1024
	// MaxChoices is how many choices a choice setting may offer.
	MaxChoices = 32
)

// The audit event and fields for a setting changed.
const (
	EventSetting = pluginabi.EventSetting
	FieldSetting = pluginabi.FieldSetting
	FieldValue   = pluginabi.FieldValue
)

// Setting is one of a plugin's settings, as its manifest declares it:
// a value the user sets in Settings › Plugins or with mdsh plugin set,
// once for every document, that mdsh hands the plugin with each render
// (Request.Settings) and its player with init. A document can't set
// one.
type Setting struct {
	Name string `toml:"name"`
	// Kind is bool, int, string or choice.
	Kind string `toml:"kind"`
	// Label is what Settings shows it as; the name when empty.
	Label string `toml:"label"`
	Help  string `toml:"help"`
	// Default is its value until the user sets one: a TOML boolean,
	// integer or string, as its kind. Missing, it is false, 0 (or
	// min), "", or the first choice.
	Default any `toml:"default"`
	// Choices are what a choice may be.
	Choices []string `toml:"choices"`
	// Min and Max bound an int.
	Min *int64 `toml:"min"`
	Max *int64 `toml:"max"`
}

// settingNameRE is what a setting's name may be.
var settingNameRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// check reports what is wrong with s.
func (s Setting) check() error {
	if !settingNameRE.MatchString(s.Name) {
		return fmt.Errorf("setting %q: a name must be lowercase letters, digits, _ and -, starting with a letter", s.Name)
	}
	bad := func(format string, a ...any) error {
		return fmt.Errorf("setting %s: %s", s.Name, fmt.Sprintf(format, a...))
	}
	if !slices.Contains(Kinds, s.Kind) {
		return bad("kind %q is not one of %v", s.Kind, Kinds)
	}
	if len(s.Label) > MaxSettingText || len(s.Help) > MaxSettingText {
		return bad("label and help may be %d bytes at most", MaxSettingText)
	}
	if s.Kind != KindChoice && len(s.Choices) > 0 {
		return bad("only a choice has choices")
	}
	if s.Kind != KindInt && (s.Min != nil || s.Max != nil) {
		return bad("only an int has min and max")
	}
	switch s.Kind {
	case KindChoice:
		if len(s.Choices) == 0 || len(s.Choices) > MaxChoices {
			return bad("a choice needs 1 to %d choices", MaxChoices)
		}
		for i, c := range s.Choices {
			if c == "" || len(c) > MaxSettingText || !utf8.ValidString(c) {
				return bad("choice %q must be text of 1 to %d bytes", c, MaxSettingText)
			}
			if slices.Contains(s.Choices[:i], c) {
				return bad("choice %q is listed twice", c)
			}
		}
	case KindInt:
		if s.Min != nil && s.Max != nil && *s.Min > *s.Max {
			return bad("min is over max")
		}
	}
	if s.Default == nil {
		return nil
	}
	var text string
	switch v := s.Default.(type) {
	case bool:
		text = strconv.FormatBool(v)
	case int64:
		text = strconv.FormatInt(v, 10)
	case string:
		text = v
	default:
		return bad("default must be a boolean, an integer or a string")
	}
	if _, err := s.Parse(text); err != nil || !s.sameType(s.Default) {
		return bad("default %v isn't a %s this setting can be", s.Default, s.Kind)
	}
	return nil
}

// sameType reports whether v, a TOML value, is of s's kind.
func (s Setting) sameType(v any) bool {
	switch v.(type) {
	case bool:
		return s.Kind == KindBool
	case int64:
		return s.Kind == KindInt
	case string:
		return s.Kind == KindString || s.Kind == KindChoice
	}
	return false
}

// DefaultValue is s's value until the user sets one: a bool, an int
// or a string.
func (s Setting) DefaultValue() any {
	if s.Default != nil {
		if v, err := s.Parse(s.Format(s.Default)); err == nil {
			return v
		}
	}
	switch s.Kind {
	case KindBool:
		return false
	case KindInt:
		var n int64
		if s.Min != nil && n < *s.Min {
			n = *s.Min
		}
		if s.Max != nil && n > *s.Max {
			n = *s.Max
		}
		return int(n)
	case KindChoice:
		return s.Choices[0]
	}
	return ""
}

// Parse reads text as a value of s, or says why it can't be one.
func (s Setting) Parse(text string) (any, error) {
	switch s.Kind {
	case KindBool:
		switch strings.ToLower(strings.TrimSpace(text)) {
		case "true", "on", "yes", "1":
			return true, nil
		case "false", "off", "no", "0":
			return false, nil
		}
		return nil, fmt.Errorf("%s is on or off, not %q", s.Name, text)
	case KindInt:
		n, err := strconv.ParseInt(strings.TrimSpace(text), 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%s is a whole number, not %q", s.Name, text)
		}
		if (s.Min != nil && n < *s.Min) || (s.Max != nil && n > *s.Max) {
			return nil, fmt.Errorf("%s is %s, not %d", s.Name, s.Range(), n)
		}
		return int(n), nil
	case KindChoice:
		if !slices.Contains(s.Choices, text) {
			return nil, fmt.Errorf("%s is one of %s, not %q", s.Name, strings.Join(s.Choices, ", "), text)
		}
		return text, nil
	case KindString:
		if len(text) > MaxSettingText || !utf8.ValidString(text) {
			return nil, fmt.Errorf("%s is text of %d bytes at most", s.Name, MaxSettingText)
		}
		return text, nil
	}
	return nil, fmt.Errorf("%s is of a kind this mdsh doesn't know, %q", s.Name, s.Kind)
}

// Format is v, a value of s, as Parse reads it and the store keeps it.
func (s Setting) Format(v any) string {
	switch v := v.(type) {
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case string:
		return v
	}
	return fmt.Sprint(v)
}

// Range is an int's bounds, as words: "from 1 to 10", "at least 0".
func (s Setting) Range() string {
	switch {
	case s.Min != nil && s.Max != nil:
		return fmt.Sprintf("from %d to %d", *s.Min, *s.Max)
	case s.Min != nil:
		return fmt.Sprintf("at least %d", *s.Min)
	case s.Max != nil:
		return fmt.Sprintf("at most %d", *s.Max)
	}
	return "any whole number"
}

// checkSettings reports what is wrong with m's settings.
func (m Manifest) checkSettings() []error {
	var errs []error
	if len(m.Settings) > MaxSettings {
		errs = append(errs, fmt.Errorf("settings: %d at most", MaxSettings))
	}
	for i, s := range m.Settings {
		if err := s.check(); err != nil {
			errs = append(errs, err)
		}
		if slices.ContainsFunc(m.Settings[:i], func(o Setting) bool { return o.Name == s.Name }) {
			errs = append(errs, fmt.Errorf("setting %s is declared twice", s.Name))
		}
	}
	return errs
}

// Setting is m's setting name.
func (m Manifest) Setting(name string) (Setting, bool) {
	i := slices.IndexFunc(m.Settings, func(s Setting) bool { return s.Name == name })
	if i < 0 {
		return Setting{}, false
	}
	return m.Settings[i], true
}

// Values are m's settings as the user set them in set, by name, each
// typed as its kind: what a render and a player get. One the user
// didn't set, or set to what it can no longer be (the plugin changed),
// is its default. Nil when m declares none.
func (m Manifest) Values(set map[string]string) map[string]any {
	if len(m.Settings) == 0 {
		return nil
	}
	out := make(map[string]any, len(m.Settings))
	for _, s := range m.Settings {
		out[s.Name] = s.DefaultValue()
		if text, ok := set[s.Name]; ok {
			if v, err := s.Parse(text); err == nil {
				out[s.Name] = v
			}
		}
	}
	return out
}

// SettingInfo is a setting as Settings › Plugins and mdsh plugin info
// show it.
type SettingInfo struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Label   string   `json:"label"`
	Help    string   `json:"help"`
	Choices []string `json:"choices"`
	Min     *int64   `json:"min,omitempty"`
	Max     *int64   `json:"max,omitempty"`
	Default any      `json:"default"`
	// Value is what it is, and Set whether the user set it.
	Value any  `json:"value"`
	Set   bool `json:"set"`
}

// settingInfos are m's settings, as g has them set.
func settingInfos(m Manifest, g Grant) []SettingInfo {
	vals := m.Values(g.Settings)
	out := make([]SettingInfo, 0, len(m.Settings))
	for _, s := range m.Settings {
		label := s.Label
		if label == "" {
			label = s.Name
		}
		_, set := g.Settings[s.Name]
		out = append(out, SettingInfo{Name: s.Name, Kind: s.Kind, Label: label, Help: s.Help, Choices: nonNil(s.Choices),
			Min: s.Min, Max: s.Max, Default: s.DefaultValue(), Value: vals[s.Name], Set: set && s.Format(vals[s.Name]) == g.Settings[s.Name]})
	}
	return out
}

// Set sets name's setting key to value, as text Setting.Parse reads,
// and logs it. Setting it to what it is already logs nothing.
func (mg *Manager) Set(name, key, value string) error {
	s, g, err := mg.setting(name, key)
	if err != nil {
		return err
	}
	v, err := s.Parse(value)
	if err != nil {
		return err
	}
	text := s.Format(v)
	if old, ok := g.Settings[key]; ok && old == text {
		return nil
	}
	if err := mg.Store.setSetting(name, key, &text); err != nil {
		return err
	}
	mg.event(EventSetting, audit.Fields{FieldPlugin: name, FieldSetting: key, FieldValue: v, audit.FieldBy: mg.By})
	return nil
}

// Reset puts name's setting key back to its default, and logs it.
// One the user never set logs nothing.
func (mg *Manager) Reset(name, key string) error {
	_, g, err := mg.setting(name, key)
	if err != nil {
		return err
	}
	if _, ok := g.Settings[key]; !ok {
		return nil
	}
	if err := mg.Store.setSetting(name, key, nil); err != nil {
		return err
	}
	mg.event(EventSetting, audit.Fields{FieldPlugin: name, FieldSetting: key, audit.FieldBy: mg.By})
	return nil
}

// setting is name's setting key, from its manifest as approved.
func (mg *Manager) setting(name, key string) (Setting, Grant, error) {
	g, err := mg.grant(name)
	if err != nil {
		return Setting{}, g, err
	}
	m, _, err := Verify(filepath.Join(mg.Dir, name), g)
	if err != nil {
		return Setting{}, g, fmt.Errorf("%s can't be changed: %w", name, err)
	}
	s, ok := m.Setting(key)
	if !ok {
		if len(m.Settings) == 0 {
			return s, g, fmt.Errorf("%s has no settings", name)
		}
		names := make([]string, len(m.Settings))
		for i, s := range m.Settings {
			names[i] = s.Name
		}
		return s, g, fmt.Errorf("%s has no setting %q; it has %s", name, key, strings.Join(names, ", "))
	}
	return s, g, nil
}
