// Command echo is mdsh's test plugin, built with GOOS=wasip1
// GOARCH=wasm into render.wasm. It draws a fence back as the first type
// asked for, or, as the fence's first line says, misbehaves:
//
//	exit N     exit with status N, after a line on stderr
//	panic      panic
//	loop       never return
//	oom        allocate past mdsh's limit
//	bad        write something that isn't JSON
//	wrongtype  return a type that wasn't asked for
//	big        write more than mdsh reads
//	badpng     return image/png that isn't one
//	probe      report what it can reach: files, environment, clock
//	events N   log N events of its own, and one that isn't flat
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

type request struct {
	V     int               `json:"v"`
	Lang  string            `json:"lang"`
	ID    string            `json:"id"`
	Name  string            `json:"name"`
	Body  string            `json:"body"`
	Attrs map[string]string `json:"attrs"`
	Want  []string          `json:"want"`
}

type event struct {
	Name   string         `json:"name"`
	Fields map[string]any `json:"fields,omitempty"`
}

type response struct {
	Type   string   `json:"type"`
	Data   string   `json:"data"`
	Dark   string   `json:"dark,omitempty"`
	Note   string   `json:"note,omitempty"`
	Events []event  `json:"events,omitempty"`
	Copies []string `json:"copies,omitempty"`
}

var sink [][]byte

func main() {
	in, _ := io.ReadAll(os.Stdin)
	var req request
	if err := json.Unmarshal(in, &req); err != nil {
		fmt.Fprintln(os.Stderr, "bad request:", err)
		os.Exit(3)
	}
	cmd, arg, _ := strings.Cut(strings.TrimSpace(firstLine(req.Body)), " ")
	resp := response{Type: req.Want[0]}
	switch cmd {
	case "exit":
		n, _ := strconv.Atoi(arg)
		fmt.Fprintln(os.Stderr, "giving up as asked")
		os.Exit(n)
	case "panic":
		panic("asked to")
	case "loop":
		for i := 0; ; i++ {
			if i < 0 {
				break
			}
		}
	case "oom":
		sink = append(sink, make([]byte, 512<<20))
	case "bad":
		os.Stdout.WriteString("this is not json")
		return
	case "wrongtype":
		resp.Type = "application/x-nope"
	case "big":
		os.Stdout.Write(bytes.Repeat([]byte("x"), 9<<20))
		return
	case "badpng":
		resp.Type, resp.Data = "image/png", base64.StdEncoding.EncodeToString([]byte("not a png"))
	case "probe":
		_, ferr := os.ReadFile("/etc/passwd")
		_, derr := os.ReadDir(".")
		resp.Type = "text/plain"
		resp.Data = fmt.Sprintf("file=%v\ndir=%v\nenv=%d\nargs=%d\nyear=%d\n", ferr != nil, derr != nil, len(os.Environ()), len(os.Args), time.Now().Year())
	case "events":
		n, _ := strconv.Atoi(arg)
		for i := range n {
			resp.Events = append(resp.Events, event{Name: "drew", Fields: map[string]any{"i": i, "actor": "me"}})
		}
		resp.Events = append(resp.Events, event{Name: "nested", Fields: map[string]any{"x": map[string]any{"y": 1}}})
		resp.Data = "events"
	default:
		draw(&resp, req)
	}
	json.NewEncoder(os.Stdout).Encode(resp)
}

func draw(resp *response, req request) {
	body := strings.TrimRight(req.Body, "\n")
	switch resp.Type {
	case "text/html":
		resp.Data = "<p class=\"x\" onclick=\"alert(1)\">" + body + "</p><script>alert(2)</script>"
		resp.Dark = "<p>dark " + body + "</p>"
	case "image/svg+xml":
		resp.Data = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><text>` + body + `</text></svg>`
		resp.Dark = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><text>dark</text></svg>`
	case "image/png":
		img := image.NewRGBA(image.Rect(0, 0, 4, 2))
		for x := range 4 {
			img.Set(x, 0, color.RGBA{255, 0, 0, 255})
			img.Set(x, 1, color.RGBA{0, 0, 255, 255})
		}
		var b bytes.Buffer
		png.Encode(&b, img)
		resp.Data = base64.StdEncoding.EncodeToString(b.Bytes())
	case "text/markdown":
		resp.Data = "**" + body + "**\n"
	case "text/x-ansi":
		resp.Data = "\x1b[31m" + body + "\x1b[0m\x1b]52;c;aGk=\x07\n"
	default:
		resp.Data = "drawn: " + body + "\n"
	}
	resp.Note = req.Attrs["note"]
	resp.Copies = []string{body}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}
