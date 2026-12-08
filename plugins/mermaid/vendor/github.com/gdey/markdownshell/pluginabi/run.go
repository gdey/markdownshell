package pluginabi

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"
)

// Version2 is the run protocol: the abi of a plugin that runs blocks,
// listed under [[run]] in its manifest, and a RunRequest's v. A run
// plugin's render.wasm, if it has one, still speaks Version.
const Version2 = 2

// RunModuleFile is a run plugin's module: a WASI command whose _start
// loops, reading RunRequests and answering each, until stdin closes.
const RunModuleFile = "run.wasm"

// The ops a RunRequest names.
const (
	// OpRun runs a block in the workspace.
	OpRun = "run"
	// OpVars reads variables without running anything.
	OpVars = "vars"
	// OpClose asks the plugin to end cleanly: mdsh closes stdin after
	// it, and kills the process if it is still there a second later.
	OpClose = "close"
)

// The out= kinds a run plugin can list, and mdsh writes back.
const (
	OutMarkdown = "markdown"
	OutText     = "text"
	OutImage    = "image"
	OutFile     = "file"
)

// OutKinds are the out= kinds a [[run]] may list.
var OutKinds = []string{OutMarkdown, OutText, OutImage, OutFile}

// Limits on a run plugin. Past one of mdsh's, the block fails, the
// process is killed and the workspace is lost.
const (
	// RunTimeout is a block's budget when it has no timeout=.
	RunTimeout = 30 * time.Second
	// RunGrace is how long past a block's budget mdsh waits for the
	// plugin to answer before it kills the process.
	RunGrace = 5 * time.Second
	// RunMemoryPages caps a run plugin's memory: 16384 pages of 64
	// KiB, 1 GiB.
	RunMemoryPages = 16384
	// RunGOMEMLIMIT is the module's only environment variable, a little
	// below RunMemoryPages, so a Go plugin collects before it hits it.
	RunGOMEMLIMIT = "900MiB"
	// MaxRunEnv is the most a request's Env may hold, names and values
	// together. The body is held to MaxBody.
	MaxRunEnv = 1 << 20
	// MaxRunOutput is the most text one block may write: what streams
	// and the response's Stdout and Stderr together.
	MaxRunOutput = 8 << 20
	// MaxFigures is the most figure data one block may send, decoded,
	// streamed or in the response.
	MaxFigures = 32 << 20
	// MaxStreamLine is the longest stream line, as JSON.
	MaxStreamLine = 64 << 10
)

// The figure types a run plugin can send.
const (
	FigurePNG = "png"
	FigureSVG = "svg"
)

// The audit events and fields mdsh logs about run plugins, besides
// those it logs about every plugin.
const (
	EventRun       = "plugin.run"       // a block run
	EventWorkspace = "plugin.workspace" // a workspace dropped

	FieldExit    = "exit"    // the block's exit status
	FieldFigures = "figures" // how many figures it sent
	FieldVars    = "vars"    // the names of the variables read, never their values
)

// What plugin.workspace gives as reason.
const (
	DropStop    = "stop"    // Stop, or Kill in the Processes tab
	DropFault   = "fault"   // the process died or answered badly
	DropTimeout = "timeout" // the block ran past its budget and the grace after it
	DropClosed  = "closed"  // the session ended
)

// What plugin.refused gives as what, for a run plugin.
const (
	RefusedSecret = "secret" // a secret input's value kept back
	RefusedRun    = "run"    // a block run with no run grant
)

// RunRequest is one line of a run plugin's stdin.
type RunRequest struct {
	// V is the protocol, Version2.
	V int `json:"v"`
	// Op is OpRun, OpVars or OpClose.
	Op   string `json:"op"`
	Lang string `json:"lang"`
	// ID is the block's id, and Name how messages name it.
	ID   string `json:"id"`
	Name string `json:"name"`
	Body string `json:"body"`
	// Line is the document line the body starts on, counting from 1,
	// so errors can name the file's lines.
	Line int `json:"line"`
	// Attrs are the fence's attributes as written, less its id.
	Attrs map[string]string `json:"attrs"`
	// Out is the out= kind mdsh will write back: one of the manifest's.
	// Figures is how mdsh wants figures: FigurePNG or FigureSVG.
	Out     string `json:"out"`
	Figures string `json:"figures,omitempty"`
	// Timeout is the block's budget, in milliseconds. The plugin stops
	// the block at it, answers TimedOut and keeps its workspace; mdsh
	// kills the process RunGrace after it.
	Timeout int `json:"timeout"`
	// Env is what the block may read of the environment: the only
	// environment the plugin has.
	Env map[string]string `json:"env,omitempty"`
	// Vars are the variables prose reads after the block, by name.
	Vars []string `json:"vars,omitempty"`
	// Settings are the user's settings for the plugin, as a Request's.
	Settings map[string]any `json:"settings,omitempty"`
}

// RunResponse is the line that ends a run.
type RunResponse struct {
	// Stdout is the output in the Out kind asked for: text, or
	// Markdown; Stderr the error and its trace, if the block failed.
	// Both are complete: they replace anything streamed.
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr,omitempty"`
	Status int    `json:"status"`
	// TimedOut says the block hit Timeout.
	TimedOut bool `json:"timed_out,omitempty"`
	// Figures are what the block drew or changed, in order: mdsh saves
	// each and links it. Markdown links one as ![alt](fig:N).
	Figures []Figure `json:"figures,omitempty"`
	// Vars are the values asked for, as text, "" for one not set.
	Vars   map[string]string `json:"vars,omitempty"`
	Events []Event           `json:"events,omitempty"`
	Note   string            `json:"note,omitempty"`
}

// Figure is a picture a block drew. Data is base64.
type Figure struct {
	Number int    `json:"number"`
	MIME   string `json:"mime"` // PNG or SVG
	Alt    string `json:"alt"`
	Data   string `json:"data"`
}

// The streams a Stream line can be on.
const (
	StreamStdout = "stdout"
	StreamStderr = "stderr"
	StreamFigure = "figure"
)

// Stream is a line a run plugin with stream = true writes while a
// block runs, before its response: some output, or a figure.
type Stream struct {
	Stream string  `json:"stream"`
	Data   string  `json:"data,omitempty"`
	Figure *Figure `json:"figure,omitempty"`
}

// RunLine is a line a run plugin writes: a Stream when Stream is set,
// else the RunResponse that ends the run.
type RunLine struct {
	Stream
	RunResponse
}

// ParseRunLine reads one line a run plugin wrote.
func ParseRunLine(line []byte) (RunLine, error) {
	var l RunLine
	err := json.Unmarshal(line, &l)
	return l, err
}

// RunReader reads a run plugin's requests from its stdin, one at a
// time, as its loop does.
type RunReader struct {
	dec *json.Decoder
}

// NewRunReader reads requests from r, a plugin's stdin.
func NewRunReader(r io.Reader) *RunReader {
	return &RunReader{dec: json.NewDecoder(bufio.NewReader(r))}
}

// Next is the next request. It returns io.EOF when stdin closes, and
// a request with Op OpClose when mdsh asks the plugin to end.
func (rr *RunReader) Next() (RunRequest, error) {
	var req RunRequest
	err := rr.dec.Decode(&req)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = io.EOF
	}
	return req, err
}

// RunWriter writes a run plugin's lines to its stdout, one JSON object
// a line. It is safe to use from more than one goroutine.
type RunWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// NewRunWriter writes to w, a plugin's stdout.
func NewRunWriter(w io.Writer) *RunWriter { return &RunWriter{w: w} }

func (rw *RunWriter) line(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	rw.mu.Lock()
	defer rw.mu.Unlock()
	_, err = rw.w.Write(append(b, '\n'))
	return err
}

// Stdout streams text the block printed.
func (rw *RunWriter) Stdout(s string) error {
	return rw.line(Stream{Stream: StreamStdout, Data: s})
}

// Stderr streams text the block wrote as an error.
func (rw *RunWriter) Stderr(s string) error {
	return rw.line(Stream{Stream: StreamStderr, Data: s})
}

// Figure streams a figure the block showed.
func (rw *RunWriter) Figure(f Figure) error {
	return rw.line(Stream{Stream: StreamFigure, Figure: &f})
}

// Done writes the response that ends the run.
func (rw *RunWriter) Done(resp RunResponse) error { return rw.line(resp) }

// SettingBool is the bool setting name, or false.
func (req RunRequest) SettingBool(name string) bool {
	return Request{Settings: req.Settings}.SettingBool(name)
}

// SettingInt is the int setting name, or 0.
func (req RunRequest) SettingInt(name string) int {
	return Request{Settings: req.Settings}.SettingInt(name)
}

// SettingString is the string or choice setting name, or "".
func (req RunRequest) SettingString(name string) string {
	return Request{Settings: req.Settings}.SettingString(name)
}
