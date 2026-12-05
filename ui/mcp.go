package ui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/gdey/markdownshell/live"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/settings"
)

// mcpFor is the options file opens with: the App's, as mdsh --serve
// --mcp sets them, or, for a file Start MCP Server made live and that
// hasn't been stopped since, the app's own.
func (a *App) mcpFor(file string) *run.OperatorOptions {
	if a.mcp != nil {
		return a.mcp
	}
	if a.settings != nil && slices.Contains(a.settings.Get().MCPFiles, file) {
		return a.mcpOptions()
	}
	return nil
}

// mcpOptions are the options Start MCP Server makes a file live with:
// level read, the only one built so far.
func (a *App) mcpOptions() *run.OperatorOptions {
	front := live.FrontGUI
	if a.mcpFront != "" {
		front = a.mcpFront
	}
	return &run.OperatorOptions{Level: run.LevelRead, Front: front, Version: a.build.Version}
}

// MCPInfo is what Start MCP Server shows: how to add mdsh mcp to an
// assistant.
type MCPInfo struct {
	// ID is the session's id in its live record.
	ID   string `json:"id"`
	File string `json:"file"`
	// Level is the most an assistant may do: read.
	Level string `json:"level"`
	// Command adds the server to Claude Code; Config is the JSON for a
	// client configured with a file, such as Claude Desktop.
	Command string `json:"command"`
	Config  string `json:"config"`
	// Clients are the names of the assistants attached now.
	Clients []string `json:"clients"`
}

// mcpChanged redraws the tab's plug and tells its page, which names
// the attached assistants in its toolbar.
func (t *docTab) mcpChanged() {
	t.changed()
	t.emit(EmitMCP, nil)
}

// StartMCP lets an assistant attach to the tab's file through mdsh mcp,
// asking each time one does, and remembers to again when the file
// opens. The shells keep running.
func (a *App) StartMCP(ctx context.Context) (MCPInfo, error) {
	t, n, err := a.notebook(ctx)
	if err != nil {
		return MCPInfo{}, err
	}
	o := n.MCP()
	if o == nil {
		o = a.mcpOptions()
		n.SetMCP(o)
	}
	file := n.File()
	if a.mcp == nil && a.settings != nil {
		a.settings.Update(func(s *settings.Settings) {
			if !slices.Contains(s.MCPFiles, file) {
				s.MCPFiles = append(s.MCPFiles, file)
			}
		})
	}
	t.mcpChanged()
	id := n.LiveID()
	if id == "" {
		return MCPInfo{}, errors.New("this file couldn't be made live: the control socket isn't running")
	}
	return mcpInfo(id, file, o.Level, nil), nil
}

// mcpInfo is the client configuration for file's session.
func mcpInfo(id, file string, level run.Level, clients []run.Client) MCPInfo {
	cfg, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"mdsh": map[string]any{"command": "mdsh", "args": []string{"mcp", "--file", file}}}}, "", "  ")
	names := []string{}
	for _, c := range clients {
		names = append(names, c.Name)
	}
	return MCPInfo{ID: id, File: file, Level: string(level), Command: "claude mcp add mdsh -- mdsh mcp --file " + shellQuote(file), Config: string(cfg), Clients: names}
}

// shellQuote quotes s for a shell when it needs it.
func shellQuote(s string) string {
	safe := s != ""
	for _, c := range s {
		if !(c == '/' || c == '.' || c == '-' || c == '_' || c == '~' || c == '+' || c == ',' || c == ':' || c == '@' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z') {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	out := "'"
	for _, c := range s {
		if c == '\'' {
			out += `'\''`
		} else {
			out += string(c)
		}
	}
	return out + "'"
}

// MCPStatus is the tab's file's MCP state: whether it is live, and the
// client configuration if so.
func (a *App) MCPStatus(ctx context.Context) (*MCPInfo, error) {
	_, n, err := a.notebook(ctx)
	if err != nil {
		return nil, err
	}
	o := n.MCP()
	id := n.LiveID()
	if o == nil || id == "" {
		return nil, nil
	}
	info := mcpInfo(id, n.File(), o.Level, n.MCPClients())
	return &info, nil
}

// StopMCP ends the tab's file being live: attached assistants are
// disconnected, and it doesn't start live when it opens again.
func (a *App) StopMCP(ctx context.Context) error {
	t, n, err := a.notebook(ctx)
	if err != nil {
		return err
	}
	n.SetMCP(nil)
	file := n.File()
	if a.settings != nil {
		a.settings.Update(func(s *settings.Settings) {
			s.MCPFiles = slices.DeleteFunc(s.MCPFiles, func(f string) bool { return f == file })
		})
	}
	t.mcpChanged()
	return nil
}

// DisconnectMCP disconnects the assistants attached to the tab's file.
// It stays live, so one may attach again, after asking.
func (a *App) DisconnectMCP(ctx context.Context) error {
	t, n, err := a.notebook(ctx)
	if err != nil {
		return err
	}
	n.DisconnectMCP()
	t.mcpChanged()
	return nil
}
