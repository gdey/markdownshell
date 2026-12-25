// Package pluginabi is what an mdsh plugin and mdsh agree on: the
// request a plugin reads on stdin, the response it writes on stdout,
// the types it can answer with, the files it is made of, and the limits
// mdsh holds it to. It has no dependencies, so a plugin can import it
// without the rest of mdsh, and it builds for GOOS=wasip1 GOARCH=wasm.
//
// A plugin is a WASI command: it reads one Request as JSON, writes one
// Response as JSON and exits 0. See docs/plugins/writing.md in mdsh's
// repository.
package pluginabi

import (
	"encoding/json"
	"io"
	"time"
)

// Version is the render protocol: a manifest's abi and a request's v.
const Version = 1

// ManifestFile and ModuleFile are the files every plugin has.
const (
	ManifestFile = "plugin.toml"
	ModuleFile   = "render.wasm"
)

// The types a plugin can answer with.
const (
	HTML     = "text/html"
	SVG      = "image/svg+xml"
	PNG      = "image/png"
	Markdown = "text/markdown"
	Text     = "text/plain"
	ANSI     = "text/x-ansi"
)

// Types are the types mdsh knows, in no order.
var Types = []string{HTML, SVG, PNG, Markdown, Text, ANSI}

// Limits on one render. A plugin past any of them draws nothing: the
// fence shows as code, with why under it.
const (
	// Timeout is how long one render may take.
	Timeout = 10 * time.Second
	// MemoryPages caps memory: 4096 pages of 64 KiB, 256 MiB.
	MemoryPages = 4096
	// MaxBody is the largest fence handed to a plugin.
	MaxBody = 1 << 20
	// MaxResponse is the most a plugin may write on stdout.
	MaxResponse = 8 << 20
	// MaxStderr is how much of its stderr mdsh keeps.
	MaxStderr = 64 << 10
	// MaxEvents is how many of its own events one render may log, and
	// MaxEventBytes how large each one's fields may be, as JSON.
	MaxEvents     = 20
	MaxEventBytes = 4 << 10
)

// EventNamePattern is what an Event's Name must match. mdsh logs it as
// plugin.event, named <plugin>.<name>.
const EventNamePattern = `^[a-z][a-z0-9_.-]{0,63}$`

// The fields mdsh sets on every event, which an Event can't set.
const (
	FieldV      = "v"      // the log's format version
	FieldSeq    = "seq"    // the event's number in the log
	FieldT      = "t"      // when it happened
	FieldEvent  = "event"  // the event's name
	FieldPlugin = "plugin" // the plugin's name
	FieldBlock  = "block"  // the block's ID
	FieldName   = "name"   // a plugin's own event's name, as <plugin>.<name>
	FieldActor  = "actor"  // who asked
	FieldBy     = "by"     // what made a change
)

// ReservedFields are the field names an Event can't set: mdsh drops
// them, as it sets them itself.
var ReservedFields = []string{FieldV, FieldSeq, FieldT, FieldEvent, FieldPlugin, FieldBlock, FieldName, FieldActor, FieldBy}

// The audit events mdsh logs about plugins, for a tool that reads its
// audit log. A plugin doesn't log these; its own events are logged as
// EventEvent.
const (
	// Drawing a fence logs these, to the file's log.
	EventLoad    = "plugin.load"    // a plugin's module compiled, on its first use
	EventRender  = "plugin.render"  // a fence drawn
	EventFault   = "plugin.fault"   // a fence the plugin failed to draw
	EventEvent   = "plugin.event"   // one of the plugin's own events
	EventRefused = "plugin.refused" // what a plugin asked for past its limits, dropped

	// The user's changes log these.
	EventInstall = "plugin.install" // installed, or approved again as it is now
	EventGrant   = "plugin.grant"   // turned on, or a language turned on
	EventRevoke  = "plugin.revoke"  // turned off, or a language turned off
	EventRemove  = "plugin.remove"  // deleted
	EventSetting = "plugin.setting" // one of its settings set, or put back to its default
)

// The other fields those events have.
const (
	FieldVersion = "version" // the plugin's version
	FieldHashes  = "hashes"  // each of its files' SHA-256
	FieldLangs   = "langs"   // the languages it draws here
	FieldLang    = "lang"    // the fence's language
	FieldType    = "type"    // the type it answered with
	FieldBytes   = "bytes"   // the answer's size
	FieldMs      = "ms"      // how long it took, in milliseconds
	FieldReason  = "reason"  // why it failed, as a word
	FieldNote    = "note"    // what it said went wrong
	FieldWhat    = "what"    // what was granted, revoked or refused
	FieldDropped = "dropped" // how many it asked for past its limits
	FieldSetting = "setting" // the setting changed
	FieldValue   = "value"   // what it was set to; none put it back to its default
)

// What plugin.install, plugin.grant, plugin.revoke, plugin.remove and
// plugin.setting give as by.
const (
	ByCLI      = "cli"      // mdsh plugin
	BySettings = "settings" // Settings › Plugins
	ByApprove  = "approve"  // approved again as it is now
	ByChanged  = "changed"  // taken back as its files changed
)

// Request is what a plugin reads on stdin.
type Request struct {
	// V is the protocol, Version.
	V    int    `json:"v"`
	Lang string `json:"lang"`
	// ID is the block's id, and Name how messages name it: its id, or
	// "at line N".
	ID   string `json:"id"`
	Name string `json:"name"`
	Body string `json:"body"`
	// Attrs are the fence's attributes as written, less its id.
	Attrs map[string]string `json:"attrs"`
	// Want are the types the surface can show, best first, filtered to
	// those the manifest's outputs list. The plugin answers with one.
	Want []string `json:"want"`
	Look Look     `json:"look"`
	// Settings are the user's settings for the plugin, by name: every
	// one its manifest declares, as the user set it or its default. A
	// bool setting is a JSON boolean, an int one a number, and a string
	// or choice one a string. SettingBool, SettingInt and SettingString
	// read one.
	Settings map[string]any `json:"settings,omitempty"`
}

// Look is what the surface draws with, so a picture can match it.
type Look struct {
	// Width is in pixels or columns, 0 if unknown.
	Width int    `json:"width"`
	Font  string `json:"font,omitempty"`
}

// Response is what a plugin writes on stdout.
type Response struct {
	// Type is one of Request.Want.
	Type string `json:"type"`
	// Data is the drawing: the text for text types, base64 for PNG.
	Data string `json:"data"`
	// Dark is the same drawing for a dark look, so one render serves
	// both. Text types leave it empty.
	Dark string `json:"dark,omitempty"`
	// Note is shown under the drawing: a warning, or why it is poor.
	Note string `json:"note,omitempty"`
	// Events are the plugin's own audit events.
	Events []Event `json:"events,omitempty"`
	// Copies are texts the drawing offers to copy.
	Copies []string `json:"copies,omitempty"`
}

// Event is one of a plugin's own audit events. Its Fields are flat:
// strings, numbers and booleans.
type Event struct {
	Name   string         `json:"name"`
	Fields map[string]any `json:"fields,omitempty"`
}

// ReadRequest reads the request, as a plugin's main does first.
func ReadRequest(r io.Reader) (Request, error) {
	var req Request
	err := json.NewDecoder(r).Decode(&req)
	return req, err
}

// WriteResponse writes resp, as a plugin's main does last.
func WriteResponse(w io.Writer, resp Response) error {
	return json.NewEncoder(w).Encode(resp)
}

// SettingBool is the bool setting name, or false.
func (req Request) SettingBool(name string) bool {
	v, _ := req.Settings[name].(bool)
	return v
}

// SettingInt is the int setting name, or 0.
func (req Request) SettingInt(name string) int {
	switch v := req.Settings[name].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	}
	return 0
}

// SettingString is the string or choice setting name, or "".
func (req Request) SettingString(name string) string {
	v, _ := req.Settings[name].(string)
	return v
}

// Wants reports whether req asks for typ.
func (req Request) Wants(typ string) bool {
	for _, t := range req.Want {
		if t == typ {
			return true
		}
	}
	return false
}
