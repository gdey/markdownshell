package notebook

// The kinds of Event: see Event.Kind for what each says.
const (
	// A block's run.
	KindStarted    = "started"
	KindStdout     = "stdout"
	KindStderr     = "stderr"
	KindDone       = "done"
	KindBackground = "background"
	// A tty block's terminal, and what the program on it reports.
	KindTerminal    = "terminal"
	KindTTY         = "tty"
	KindTerminalEnd = "terminal-end"
	KindStatus      = "status"
	// The live History pane's, with Block -1.
	KindShell     = "shell"
	KindShellExit = "shell-exit"
	KindShellEnv  = "shell-env"
	KindJobs      = "jobs"
	KindLive      = "live"
	KindChanged   = "changed"
	KindError     = "error"
)

// DataBackground is the Data of a background block's terminal and tty
// events, as its terminal stays open while other blocks run.
const DataBackground = "background"
