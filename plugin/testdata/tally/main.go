// Command tally is mdsh's test run plugin, built with GOOS=wasip1
// GOARCH=wasm into run.wasm. It runs tally, a made-up language of one
// command a line, in a workspace that lasts from block to block:
//
//	print TEXT   print TEXT, streaming it
//	add N        add N to the count, the variable n
//	show         print the count
//	set NAME V   set variable NAME to V
//	env NAME     print the environment variable NAME
//	figure       draw a 2x2 PNG, linked from the Markdown as fig:1
//	sleep MS     sleep, stopping at the block's budget
//	fail TEXT    write TEXT as the error and end with status 1
//	quit N       end the block with status N
//	note TEXT    say TEXT under the block
//	event        log an event of its own
//	probe        print what it can reach: files, environment, clocks
//	exit N       exit the process with status N
//	panic        panic
//	hang         never answer, whatever the budget
//	oom          allocate past mdsh's limit
//	big          stream more than mdsh reads
//	bad          write a line that isn't JSON
package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strconv"
	"strings"
	"time"

	abi "github.com/gdey/markdownshell/pluginabi"
)

var (
	count int
	vars  = map[string]string{}
	sink  [][]byte
)

func main() {
	rr := abi.NewRunReader(os.Stdin)
	w := abi.NewRunWriter(os.Stdout)
	for {
		req, err := rr.Next()
		if err != nil || req.Op == abi.OpClose {
			return
		}
		w.Done(run(req, w))
	}
}

func run(req abi.RunRequest, w *abi.RunWriter) abi.RunResponse {
	var out, errs strings.Builder
	resp := abi.RunResponse{}
	deadline := time.Now().Add(time.Duration(req.Timeout) * time.Millisecond)
	print := func(s string) {
		out.WriteString(s + "\n")
		w.Stdout(s + "\n")
	}
	for _, line := range strings.Split(strings.TrimRight(req.Body, "\n"), "\n") {
		cmd, arg, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch cmd {
		case "":
		case "print":
			print(arg)
		case "add":
			n, _ := strconv.Atoi(arg)
			count += n
		case "show":
			print(fmt.Sprintf("n = %d", count))
		case "set":
			name, v, _ := strings.Cut(arg, " ")
			vars[name] = v
		case "env":
			print(arg + "=" + req.Env[arg])
		case "figure":
			f := abi.Figure{Number: 1, MIME: abi.PNG, Alt: "a tally", Data: picture()}
			w.Figure(f)
			resp.Figures = append(resp.Figures, f)
			out.WriteString("![a tally](fig:1)\n")
		case "sleep":
			ms, _ := strconv.Atoi(arg)
			until := time.Now().Add(time.Duration(ms) * time.Millisecond)
			for time.Now().Before(until) {
				if time.Now().After(deadline) {
					resp.TimedOut, resp.Status = true, 1
					errs.WriteString("stopped at the budget\n")
					return finish(req, resp, out, errs)
				}
				time.Sleep(5 * time.Millisecond)
			}
		case "fail":
			errs.WriteString("error: " + arg + "\n")
			w.Stderr("error: " + arg + "\n")
			resp.Status = 1
			return finish(req, resp, out, errs)
		case "quit":
			resp.Status, _ = strconv.Atoi(arg)
			return finish(req, resp, out, errs)
		case "note":
			resp.Note = arg
		case "event":
			resp.Events = append(resp.Events, abi.Event{Name: "counted", Fields: map[string]any{"n": count}})
		case "probe":
			_, ferr := os.ReadFile("/etc/passwd")
			t0 := time.Now()
			time.Sleep(20 * time.Millisecond)
			print(fmt.Sprintf("file=%v env=%q args=%d year=%d moves=%v", ferr != nil, os.Environ(), len(os.Args), time.Now().Year(), time.Since(t0) >= 10*time.Millisecond))
		case "exit":
			n, _ := strconv.Atoi(arg)
			fmt.Fprintln(os.Stderr, "leaving as asked")
			os.Exit(n)
		case "panic":
			panic("asked to")
		case "hang":
			for {
				time.Sleep(time.Second)
			}
		case "oom":
			for {
				sink = append(sink, make([]byte, 64<<20))
			}
		case "big":
			chunk := strings.Repeat("x", 60<<10)
			for range 200 {
				w.Stdout(chunk)
			}
		case "bad":
			os.Stdout.WriteString("this is not json\n")
		default:
			errs.WriteString("error: unknown command " + cmd + "\n")
			resp.Status = 1
			return finish(req, resp, out, errs)
		}
	}
	return finish(req, resp, out, errs)
}

func finish(req abi.RunRequest, resp abi.RunResponse, out, errs strings.Builder) abi.RunResponse {
	resp.Stdout, resp.Stderr = out.String(), errs.String()
	if req.Out == abi.OutMarkdown {
		// A paragraph a line, so the lines stay apart.
		resp.Stdout = strings.ReplaceAll(resp.Stdout, "\n", "\n\n")
	}
	if len(req.Vars) > 0 {
		resp.Vars = map[string]string{}
		for _, name := range req.Vars {
			if name == "n" {
				resp.Vars[name] = strconv.Itoa(count)
			} else {
				resp.Vars[name] = vars[name]
			}
		}
	}
	return resp
}

func picture() string {
	// A bar for each of the count's units, up to 20.
	img := image.NewRGBA(image.Rect(0, 0, 200, 60))
	for x := range 200 {
		for y := range 60 {
			img.Set(x, y, color.RGBA{245, 245, 245, 255})
		}
	}
	for i := range min(max(count, 0), 20) {
		for x := i*10 + 1; x < i*10+9; x++ {
			for y := 10; y < 60; y++ {
				img.Set(x, y, color.RGBA{40, 110, 200, 255})
			}
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return base64.StdEncoding.EncodeToString(b.Bytes())
}
