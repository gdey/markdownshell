package main

import (
	"context"
	"flag"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/gdey/markdownshell/bridge"
)

// mcpCmd is mdsh mcp: an MCP server on stdin and stdout that reads the
// live sessions a person opened with --mcp. An MCP client starts it:
// claude mcp add mdsh -- mdsh mcp.
func mcpCmd(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mdsh mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "serve only the live session that has this file open")
	session := fs.String("session", "", "serve only the live session with this id")
	fs.Usage = func() {
		io.WriteString(stderr, "usage: mdsh mcp [--file FILE] [--session ID]\n\n"+
			"An MCP server, on stdin and stdout, that lets an assistant read the mdsh\n"+
			"sessions started with --mcp (mdsh -i --mcp FILE, mdsh --serve --mcp,\n"+
			"mdsh FILE --mcp). Each session asks you before an assistant attaches.\n"+
			"Add it to a client with: claude mcp add mdsh -- mdsh mcp\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	b := bridge.New(bridge.Options{Version: versionString(), File: *file, Session: *session, Cwd: cwd})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return b.Run(ctx, &mcp.StdioTransport{})
}
