// Command slider is an example mdsh control plugin. In mdsh-gui and
// --serve its player draws a slider fence as a slider and a chips fence
// as a row of toggles; mdsh keeps their values and binds var= to them.
// render.wasm draws them as text for everywhere else (the PDF, the
// printout, the terminal). Build it with
//
//	GOOS=wasip1 GOARCH=wasm go build -o render.wasm .
//
// and install the folder with mdsh plugin install. See
// docs/plugins/controls.md and docs/plugins/writing.md.
package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	abi "github.com/gdey/markdownshell/pluginabi"
)

var option = regexp.MustCompile(`^\s*[-*+]\s+\[([ xX])\]\s+(.*?)\s*$`)

func main() {
	req, err := abi.ReadRequest(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad request:", err)
		os.Exit(1)
	}
	name := req.ID
	if name == "" {
		name = req.Lang
	}
	var text string
	switch req.Lang {
	case "slider":
		v := strings.TrimSpace(req.Body)
		if v == "" {
			v = req.Attrs["min"]
		}
		text = fmt.Sprintf("%s: %s", name, v)
		if lo, hi := req.Attrs["min"], req.Attrs["max"]; lo != "" && hi != "" {
			text += fmt.Sprintf(" (%s to %s)", lo, hi)
		}
	default:
		var on []string
		for _, line := range strings.Split(req.Body, "\n") {
			if m := option.FindStringSubmatch(line); m != nil && m[1] != " " {
				on = append(on, m[2])
			}
		}
		text = name + ": " + strings.Join(on, ", ")
		if len(on) == 0 {
			text = name + ": none"
		}
	}
	if err := abi.WriteResponse(os.Stdout, abi.Response{Type: abi.Text, Data: text + "\n"}); err != nil {
		os.Exit(1)
	}
}
