// Package ctl is the control socket that lets a block talk back to the
// run that started it: mdsh ctl on one side, the run on the other.
//
// Each call opens a connection, sends one line of JSON, reads one line
// of JSON back, and closes. The server handles calls one at a time, in
// the order they arrive.
//
// An operator, the bridge an assistant reaches a session through (mdsh
// mcp), is a second kind of caller. It gets its token from hello, the
// one call that needs none, and its calls are answered on goroutines of
// their own, so they never hold up a block's. Its events call doesn't
// close: the server writes one line per event until it hangs up.
package ctl

import (
	"encoding/json"
	"fmt"
)

// Version is the protocol version this package speaks.
const Version = 1

// The variables mdsh exports in every block's prelude.
const (
	// SockVar holds the socket's path.
	SockVar = "MDSH_SOCK"
	// TokenVar holds the token for this run of this block.
	TokenVar = "MDSH_TOKEN"
)

// Exit codes, the same for every command.
const (
	// OK is done, or confirm was answered yes.
	OK = 0
	// No is confirm answered no.
	No = 1
	// Refused is bad arguments, an unknown task, a token that has
	// stopped working, or a name that an input binds.
	Refused = 2
	// NotRunning is $MDSH_SOCK unset, or nothing listening on it.
	NotRunning = 3
	// NoAnswer is ask or confirm with nobody to answer and no default.
	NoAnswer = 4
	// Busy is an operator call the session can't do now, such as
	// reading a shell's environment while a block runs in it.
	Busy = 5
	// NoTabs is open where mdsh has no tabs to open a file in, as when
	// mdsh runs a file in the terminal.
	NoTabs = 6
)

// The calls only an operator makes. Hello needs no token; its answer
// carries one. The rest need an operator's token, and a block's token
// is refused on them, as an operator's is on a block's calls.
const (
	CmdHello    = "hello"
	CmdEvents   = "events"
	CmdDocument = "document"
	CmdOutput   = "output"
	CmdEnv      = "env"
	CmdVars     = "vars"
	CmdStatus   = "status"
)

// NoAnswerError is the error for a NoAnswer response: what mdsh ctl
// prints, and what the run shows under the block.
func NoAnswerError(question string) string { return "no answer: " + question }

// Request is one call.
type Request struct {
	V     int             `json:"v"`
	Token string          `json:"token"`
	Cmd   string          `json:"cmd"`
	Args  json.RawMessage `json:"args,omitempty"`
}

// Response is the answer to one call. Value is what the command prints,
// such as the value get read. An operator's read calls put JSON there.
type Response struct {
	V     int    `json:"v"`
	OK    bool   `json:"ok"`
	Value string `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
	Code  int    `json:"code,omitempty"`
	// Stream, if set, keeps the connection open once the response is
	// written: the server calls it with send, which writes v as one
	// line of JSON, and closed, which closes when the caller hangs up
	// or the server closes. The connection closes when it returns.
	Stream func(send func(v any) error, closed <-chan struct{}) `json:"-"`
}

// HelloCaller is the caller a Handler gets for a hello call, which has no
// token: the call says who is asking, and the handler decides.
type HelloCaller struct{}

// Detached is a caller whose calls the server answers each on a
// goroutine of its own, rather than in turn with the rest. An operator
// is one: its calls may wait on the front end, and must not hold up a
// block's.
type Detached interface{ Detached() }

// HelloArgs are the arguments to hello: who is asking to attach.
type HelloArgs struct {
	// Client is the name the assistant's program gave, such as
	// "claude-code", from MCP's initialize.
	Client string `json:"client"`
	// PID is the asking process's id, the bridge's own.
	PID int `json:"pid"`
}

// HelloReply is hello's value, as JSON, once the person said yes.
type HelloReply struct {
	// Token is the operator's token, for every later call. It is never
	// written to disk.
	Token string `json:"token"`
	// Level is the most the session lets an operator do: read, run or
	// answer.
	Level string `json:"level"`
	File  string `json:"file"`
	Front string `json:"front"`
}

// Done is a response for a call that succeeded and prints value.
func Done(value string) Response { return Response{V: Version, OK: true, Value: value} }

// Refuse is a response for a call that was refused, with code Refused.
func Refuse(format string, a ...any) Response {
	return Response{V: Version, Error: fmt.Sprintf(format, a...), Code: Refused}
}

// SetArgs are the arguments to set.
type SetArgs struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Secret bool   `json:"secret,omitempty"`
}

// NameArgs are the arguments to unset and get.
type NameArgs struct {
	Name string `json:"name"`
}

// StatusArgs are the arguments to status. Step and Of are 0 when the
// call gave no count.
type StatusArgs struct {
	Text string `json:"text"`
	Step int    `json:"step,omitempty"`
	Of   int    `json:"of,omitempty"`
	// State is --state: working, blocked, done or error, or "" for
	// plain progress; Kind is --kind, what a blocked block waits for:
	// permission, question or auth.
	State string `json:"state,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

// AskArgs are the arguments to ask and confirm. Default is nil when the
// call gave no --default; for confirm it is "yes" or "no". Choices and
// Secret are for ask only.
type AskArgs struct {
	Question string   `json:"question"`
	Choices  []string `json:"choices,omitempty"`
	Default  *string  `json:"default,omitempty"`
	Secret   bool     `json:"secret,omitempty"`
}

// OpenArgs are the arguments to open. Path is absolute: mdsh ctl makes
// it so from the block's working directory.
type OpenArgs struct {
	Path string `json:"path"`
}

// The values a confirm call answers with.
const (
	Yes = "yes"
	// NoValue is confirm answered no; mdsh ctl exits with No.
	NoValue = "no"
)
