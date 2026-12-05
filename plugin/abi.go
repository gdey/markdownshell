package plugin

// Request is what a plugin reads on stdin: one JSON object.
type Request struct {
	// V is the ABI.
	V    int    `json:"v"`
	Lang string `json:"lang"`
	// ID is the block's id, and Name how messages name it: its id, or
	// "at line N" (doc.Document.Label).
	ID   string `json:"id"`
	Name string `json:"name"`
	Body string `json:"body"`
	// Attrs are the fence's attributes as written, less id.
	Attrs map[string]string `json:"attrs"`
	// Want are the types the surface can show, best first, filtered to
	// the manifest's Outputs. The plugin returns one of them.
	Want []string `json:"want"`
	Look Look     `json:"look"`
}

// Look is what the surface draws with, so a picture can match it.
type Look struct {
	// Width is in pixels or columns, 0 if unknown.
	Width int    `json:"width"`
	Font  string `json:"font,omitempty"`
}

// Response is what a plugin writes on stdout: one JSON object.
type Response struct {
	// Type is one of Request.Want.
	Type string `json:"type"`
	// Data is the rendering: the text for text types, base64 for
	// image/png.
	Data string `json:"data"`
	// Dark is the same rendering for the dark look, so one render
	// serves both. Text types leave it empty.
	Dark string `json:"dark,omitempty"`
	// Note is shown under the code: a warning, or why Data is poor.
	Note string `json:"note,omitempty"`
	// Events are the plugin's own audit events.
	Events []Event `json:"events,omitempty"`
	// Copies are texts the rendering offers to copy.
	Copies []string `json:"copies,omitempty"`
}

// Event is one of a plugin's own audit events. Fields is a flat object
// of strings, numbers and booleans.
type Event struct {
	Name   string         `json:"name"`
	Fields map[string]any `json:"fields,omitempty"`
}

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
