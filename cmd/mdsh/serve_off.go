//go:build !serve

package main

import (
	"errors"
	"flag"
	"io"

	"github.com/gdey/markdownshell/run"
)

// serveBuilt is false: this mdsh was built without -tags serve, so it
// has no --serve.
const serveBuilt = false

// serveFlag is never set in an mdsh without --serve.
type serveFlag struct {
	on   bool
	addr string
}

// addServeFlag adds nothing: this mdsh has no --serve.
func addServeFlag(*flag.FlagSet) *serveFlag { return &serveFlag{} }

func serveCmd(addr, file string, args []string, source string, mcp *run.OperatorOptions, stderr io.Writer) error {
	return errors.New("this mdsh was built without --serve; build it with -tags serve")
}
