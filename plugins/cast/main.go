// Command cast is an mdsh plugin that draws a cast fence, an asciinema
// (asciicast v2) recording. Its render.wasm draws one frame as a still,
// a PNG or the screen's text, for --html, --pdf, mdsh -i and the
// printout, and for the window until its player is allowed to run.
// Its player, player.js, plays the recording in mdsh-gui and --serve.
//
// It draws what mdsh's own cast player draws, with termrec, and is the
// test that a plugin's player can do what that player does: see
// docs/plugins/design.md, "cast as a plugin".
package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image/png"
	"os"
	"strconv"
	"strings"

	abi "github.com/gdey/markdownshell/pluginabi"
	"github.com/gdey/markdownshell/termrec"
)

func main() {
	req, err := abi.ReadRequest(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad request:", err)
		os.Exit(1)
	}
	resp, err := draw(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	abi.WriteResponse(os.Stdout, resp)
}

// draw answers req with frame= of the recording, or its last frame: a
// PNG, or the screen's text.
func draw(req abi.Request) (abi.Response, error) {
	if !termrec.IsCast([]byte(req.Body)) {
		return abi.Response{}, fmt.Errorf("not an asciinema recording: a cast fence holds an asciicast v2 file, a JSON header line and then one line per event")
	}
	rec, err := termrec.ReadCast(strings.NewReader(req.Body))
	if err != nil {
		return abi.Response{}, err
	}
	frame := 0
	if v := req.Attrs["frame"]; v != "" {
		if frame, err = strconv.Atoi(v); err != nil || frame < 1 {
			return abi.Response{}, fmt.Errorf("frame=%s: a frame counts from 1", v)
		}
	}
	for _, t := range req.Want {
		switch t {
		case abi.PNG:
			img, err := termrec.Still(rec, frame)
			if err != nil {
				return abi.Response{}, err
			}
			var b bytes.Buffer
			if err := png.Encode(&b, img); err != nil {
				return abi.Response{}, err
			}
			// A terminal's colours, the same in a light or dark look.
			return abi.Response{Type: abi.PNG, Data: base64.StdEncoding.EncodeToString(b.Bytes())}, nil
		case abi.ANSI, abi.Text:
			text, err := termrec.StillText(rec, frame)
			if err != nil {
				return abi.Response{}, err
			}
			return abi.Response{Type: t, Data: text}, nil
		}
	}
	return abi.Response{}, fmt.Errorf("can't draw any of %s", strings.Join(req.Want, ", "))
}
