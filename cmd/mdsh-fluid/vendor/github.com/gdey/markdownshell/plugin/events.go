package plugin

import "github.com/gdey/markdownshell/pluginabi"

// The audit events about plugins are pluginabi's, so a tool that reads
// the audit log has them without mdsh.
const (
	EventLoad      = pluginabi.EventLoad
	EventRender    = pluginabi.EventRender
	EventRun       = pluginabi.EventRun
	EventWorkspace = pluginabi.EventWorkspace
	EventFault     = pluginabi.EventFault
	EventEvent     = pluginabi.EventEvent
	EventRefused   = pluginabi.EventRefused
	EventInstall   = pluginabi.EventInstall
	EventGrant     = pluginabi.EventGrant
	EventRevoke    = pluginabi.EventRevoke
	EventRemove    = pluginabi.EventRemove
)

// The fields only plugin events have; the rest are audit's, which a
// test checks against pluginabi's.
const (
	FieldPlugin  = pluginabi.FieldPlugin
	FieldHashes  = pluginabi.FieldHashes
	FieldLangs   = pluginabi.FieldLangs
	FieldLang    = pluginabi.FieldLang
	FieldType    = pluginabi.FieldType
	FieldBytes   = pluginabi.FieldBytes
	FieldNote    = pluginabi.FieldNote
	FieldDropped = pluginabi.FieldDropped
)

// What a Manager's events give as by.
const (
	ByCLI      = pluginabi.ByCLI
	BySettings = pluginabi.BySettings
	ByApprove  = pluginabi.ByApprove
	ByChanged  = pluginabi.ByChanged
)
