// Command mermaid is the mdsh plugin that draws mermaid fences, with
// go-mermaid (https://github.com/zkrebbekx/go-mermaid, MIT), in pure
// Go. It answers with SVG, PNG or the fence's text, highlighted for a
// terminal or plain, whichever mdsh asks for first, and a picture comes light and dark in one answer.
//
// mdsh bundles it: plugin/bundled holds the module built from here.
// After changing this module, run go generate ./plugin/bundled in the
// root module.
package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	abi "github.com/gdey/markdownshell/pluginabi"
	mermaid "github.com/zkrebbekx/go-mermaid"
	"github.com/zkrebbekx/go-mermaid/raster"
)

// pngScale draws PNGs at twice the SVG's size, sharp on a high
// density screen and in a PDF.
const pngScale = 2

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

// draw answers req with the first type it asks for that the plugin
// draws: SVG, PNG, or the fence as text.
func draw(req abi.Request) (abi.Response, error) {
	if strings.TrimSpace(req.Body) == "" {
		return abi.Response{}, fmt.Errorf("an empty diagram: start with a type, such as flowchart LR")
	}
	for _, t := range req.Want {
		switch t {
		case abi.SVG:
			light, err := mermaid.Render(req.Body, mermaid.WithTransparentBackground())
			if err != nil {
				return abi.Response{}, err
			}
			dark, err := mermaid.Render(req.Body, mermaid.WithTheme(mermaid.Dark), mermaid.WithTransparentBackground())
			if err != nil {
				return abi.Response{}, err
			}
			return abi.Response{Type: abi.SVG, Data: string(light), Dark: string(dark)}, nil
		case abi.PNG:
			light, err := raster.PNG(req.Body, pngScale)
			if err != nil {
				return abi.Response{}, err
			}
			dark, err := raster.PNG(req.Body, pngScale, mermaid.WithTheme(mermaid.Dark))
			if err != nil {
				return abi.Response{}, err
			}
			enc := base64.StdEncoding.EncodeToString
			return abi.Response{Type: abi.PNG, Data: enc(light), Dark: enc(dark)}, nil
		case abi.ANSI, abi.Text:
			// A terminal without pictures shows the diagram's source,
			// highlighted where it takes color, checked: a diagram
			// that doesn't parse is a fault, said once, not a quiet
			// wrong printout.
			if _, err := mermaid.Render(req.Body); err != nil {
				return abi.Response{}, err
			}
			if t == abi.ANSI {
				return abi.Response{Type: abi.ANSI, Data: highlight(req.Body)}, nil
			}
			return abi.Response{Type: abi.Text, Data: req.Body}, nil
		}
	}
	return abi.Response{}, fmt.Errorf("mdsh asked for %v; mermaid draws SVG, PNG, ANSI and text", req.Want)
}
