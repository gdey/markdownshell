package ui

// The names of the events the window gets, as web/src listens for them.
// A tab's come wrapped with the tab's ID.
const (
	// A tab's.
	EmitBlock       = "block"        // a notebook.Event
	EmitOpened      = "opened"       // a file opened in the tab
	EmitRan         = "ran"          // a run from the tab ended
	EmitSaved       = "saved"        // the file was saved
	EmitFileChanged = "file-changed" // the file changed on disk
	EmitAudit       = "audit"        // a new event in the file's log
	EmitMenu        = "menu"         // a menu item or key for the tab
	EmitViewImage   = "view-image"   // an image to show in the viewer
	EmitSettingsTab = "settings-tab" // Settings opened at a tab
	EmitAsk         = "ask"          // a question from mdsh ctl ask or confirm
	EmitAskGone     = "ask-gone"     // a question withdrawn
	EmitMCP         = "mcp"          // the assistants attached over MCP changed
	EmitNvimRedraw  = "nvim-redraw"  // the Neovim pane
	EmitNvimLines   = "nvim-lines"
	EmitNvimWrite   = "nvim-write"
	EmitNvimEvent   = "nvim-event"
	EmitNvimExit    = "nvim-exit"

	// A window's.
	EmitTabs = "tabs" // the window's tabs

	// Every window's.
	EmitSettings       = "settings"        // the settings changed
	EmitTabDrag        = "tab-drag"        // a tab is being dragged between windows
	EmitConsole        = "console"         // a new Console line
	EmitConsoleStale   = "console-stale"   // Console lines to draw again
	EmitConsoleCleared = "console-cleared" // the Console was cleared
	EmitCLI            = "cli"             // the command line tool was installed
	EmitPluginMenu     = "plugin-menu"     // a player's menu item picked: PluginMenuPick
	EmitPinned         = "pinned"          // the pinned files changed: their paths
)
