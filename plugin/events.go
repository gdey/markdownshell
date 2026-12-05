package plugin

// The audit events plugins log, as docs/plugins/design.md lists them.
const (
	// A Host logs these, to the file whose fences it draws.
	EventLoad    = "plugin.load"    // a plugin's module compiled, on its first use
	EventRender  = "plugin.render"  // a fence drawn
	EventFault   = "plugin.fault"   // a fence the plugin failed to draw
	EventEvent   = "plugin.event"   // one of the plugin's own events
	EventRefused = "plugin.refused" // what a plugin asked for past its limits, dropped

	// A Manager logs these, for the user's changes.
	EventInstall = "plugin.install" // installed, or approved again as it is now
	EventGrant   = "plugin.grant"   // turned on, or a language turned on
	EventRevoke  = "plugin.revoke"  // turned off, or a language turned off
	EventRemove  = "plugin.remove"  // deleted
)

// The fields only plugin events have; the rest are audit's.
const (
	FieldPlugin  = "plugin"  // the plugin's name
	FieldHashes  = "hashes"  // each of its files' SHA-256
	FieldLangs   = "langs"   // the languages it draws here
	FieldLang    = "lang"    // the fence's language
	FieldType    = "type"    // the type it answered with
	FieldBytes   = "bytes"   // the answer's size
	FieldNote    = "note"    // what it said went wrong
	FieldDropped = "dropped" // how many it asked for past its limits
)

// What a Manager's events give as by.
const (
	ByCLI      = "cli"      // mdsh plugin
	BySettings = "settings" // Settings › Plugins
	ByApprove  = "approve"  // approved again as it is now
	ByChanged  = "changed"  // taken back as its files changed
)
