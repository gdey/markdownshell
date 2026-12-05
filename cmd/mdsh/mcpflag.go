package main

import (
	"flag"

	"github.com/gdey/markdownshell/run"
)

// mcpFlag is --mcp, with an optional level: --mcp alone lets an
// assistant attach at level read, and --mcp=LEVEL names the level. It
// is a bool-style flag, so the level needs the =.
type mcpFlag struct {
	on    bool
	level run.Level
}

func addMCPFlag(fs *flag.FlagSet) *mcpFlag {
	f := &mcpFlag{}
	fs.Var(f, "mcp", "let an assistant attach to this session with mdsh mcp, at `level` read (the default; run and answer come later): it can read the blocks, their output, the shells' variables and what is running, and the session asks you before it attaches")
	return f
}

func (f *mcpFlag) String() string   { return string(f.level) }
func (f *mcpFlag) IsBoolFlag() bool { return true }

func (f *mcpFlag) Set(v string) error {
	switch v {
	case "true":
		f.on, f.level = true, run.LevelRead
		return nil
	case "false":
		f.on, f.level = false, ""
		return nil
	}
	l, err := run.ParseLevel(v)
	if err != nil {
		return err
	}
	f.on, f.level = true, l
	return nil
}

// operator is the run.OperatorOptions --mcp asks for in front end
// front, or nil without --mcp.
func (f *mcpFlag) operator(front string) *run.OperatorOptions {
	if f == nil || !f.on {
		return nil
	}
	return &run.OperatorOptions{Level: f.level, Front: front, Version: versionString()}
}
