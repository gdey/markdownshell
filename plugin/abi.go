package plugin

import "github.com/gdey/markdownshell/pluginabi"

// The protocol's types are pluginabi's, which a plugin imports
// without the rest of mdsh.
type (
	// Request is what a plugin reads on stdin: one JSON object.
	Request = pluginabi.Request
	// Look is what the surface draws with, so a picture can match it.
	Look = pluginabi.Look
	// Response is what a plugin writes on stdout: one JSON object.
	Response = pluginabi.Response
	// Event is one of a plugin's own audit events.
	Event = pluginabi.Event
)

// What each surface asks for, best first.
var (
	// WantHTML is for mdsh --html.
	WantHTML = []string{HTML, SVG, PNG, Markdown, Text}
	// WantPDF is for mdsh --pdf. The PDF draws PNG; it can't draw SVG.
	WantPDF = []string{PNG, Text}
	// WantTUI is for mdsh -i.
	WantTUI = []string{PNG, ANSI, Text}
	// WantTerminal is for mdsh's printout to a terminal, WantPlain for
	// one to a file or a pipe.
	WantTerminal = []string{ANSI, Text}
	WantPlain    = []string{Text}
)
