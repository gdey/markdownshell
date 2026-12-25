package audit

// The events mdsh logs, besides plugins' (see the plugin package).
const (
	EventRunStart        = "run.start"        // mdsh started running a file
	EventRunEnd          = "run.end"          // and ended
	EventSessionStart    = "session.start"    // a file's shells are ready, or started again
	EventSessionEnd      = "session.end"      // a file's shells ended
	EventRestartNeeded   = "restart.needed"   // a change takes Restart Shells
	EventArgs            = "args"             // the arguments, $1 and on, were set
	EventOutputsClear    = "outputs.clear"    // every output was cleared
	EventFileChanged     = "file.changed"     // the file changed on disk
	EventFileReload      = "file.reload"      // the file was read again from disk
	EventFileSave        = "file.save"        // the file was saved
	EventWrite           = "write"            // a file was written, as --write does
	EventEnvStart        = "env.start"        // a shell started for an env
	EventEnvEnd          = "env.end"          // an env's shell ended
	EventBlockStart      = "block.start"      // a block started
	EventBlockEnd        = "block.end"        // a block ended
	EventBlockSkip       = "block.skip"       // a block didn't run
	EventJobStopped      = "job.stopped"      // a shell job stopped
	EventJobBackgrounded = "job.backgrounded" // a shell job went on in the background
	EventJobEnded        = "job.ended"        // a shell job ended
	EventCtl             = "ctl"              // an mdsh ctl command
	EventVar             = "var"              // a variable changed by mdsh ctl
	EventAsk             = "ask"              // a question asked by mdsh ctl, and its answer
)

// Every event's own fields, which Fields can't set.
const (
	FieldV     = "v"
	FieldSeq   = "seq"
	FieldT     = "t"
	FieldEvent = "event"
)

// The fields events have. Which event has which is in
// site/content/docs/control.md's list of events.
const (
	FieldActor        = "actor"          // who asked: block or operator
	FieldAgain        = "again"          // a shell started again, without what blocks set
	FieldAnswer       = "answer"         // a question's answer
	FieldArgs         = "args"           // the arguments
	FieldBlock        = "block"          // the block's ID
	FieldBy           = "by"             // what made the change
	FieldCheck        = "check"          // a check's text
	FieldChecks       = "checks"         // a block's checks
	FieldClient       = "client"         // the operator's name
	FieldCmd          = "cmd"            // the mdsh ctl command
	FieldCode         = "code"           // the mdsh ctl answer's code
	FieldCommand      = "command"        // a job's command
	FieldCond         = "cond"           // a block's condition
	FieldDependedOnBy = "depended_on_by" // the block that needed this one
	FieldEnv          = "env"            // the env, or "" for the top level
	FieldError        = "error"          // what went wrong
	FieldExit         = "exit"           // the exit status
	FieldExited       = "exited"         // the block's command exited, rather than being interrupted
	FieldFailed       = "failed"         // the block this one depended on, which failed
	FieldFile         = "file"           // the file
	FieldID           = "id"             // a question's ID
	FieldInteractive  = "interactive"    // the shell is interactive
	FieldJob          = "job"            // a job's number
	FieldKind         = "kind"           // a question's kind: ask or confirm
	FieldLost         = "lost"           // what blocks set in the shells went with them
	FieldMethod       = "method"         // an http block's method
	FieldMode         = "mode"           // how mdsh runs the file
	FieldMs           = "ms"             // how long it took, in milliseconds
	FieldName         = "name"           // the name of what it is about
	FieldNew          = "new"            // a value after
	FieldOK           = "ok"             // whether it succeeded
	FieldOld          = "old"            // a value before
	FieldParent       = "parent"         // a sub-env's parent
	FieldPGID         = "pgid"           // a job's process group
	FieldPID          = "pid"            // the operator's process
	FieldQuestion     = "question"       // a question's text
	FieldReason       = "reason"         // why, as a word
	FieldSaw          = "saw"            // what a condition saw
	FieldSHA256       = "sha256"         // the file's SHA-256
	FieldShared       = "shared"         // the shell is shared with other envs
	FieldShell        = "shell"          // the shell
	FieldStatus       = "status"         // an http response's status
	FieldStopped      = "stopped"        // the run was stopped
	FieldTerminal     = "terminal"       // the shells run on a terminal
	FieldURL          = "url"            // an http block's URL
	FieldVersion      = "version"        // a version
	FieldWhat         = "what"           // what it is about
)
