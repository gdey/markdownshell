// Command bars is an example mdsh plugin: it draws a bars fence, one
// "label value" per line, as a bar chart, as SVG, PNG, colored text or
// text, whichever mdsh asks for first. Build it with
//
//	GOOS=wasip1 GOARCH=wasm go build -o render.wasm .
//
// and install the folder with mdsh plugin install. See
// docs/plugins/writing.md.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"os"
	"strconv"
	"strings"
)

type request struct {
	Body string   `json:"body"`
	Want []string `json:"want"`
	Look struct {
		Width int `json:"width"`
	} `json:"look"`
}

type response struct {
	Type string `json:"type"`
	Data string `json:"data"`
	Dark string `json:"dark,omitempty"`
	Note string `json:"note,omitempty"`
}

type bar struct {
	label string
	value float64
}

// palette is the bars' colors, in turn.
var palette = []color.RGBA{{0x3b, 0x82, 0xf6, 255}, {0x10, 0xb9, 0x81, 0xff}, {0xf5, 0x9e, 0x0b, 255}, {0xef, 0x44, 0x44, 255}, {0x8b, 0x5c, 0xf6, 255}}

func main() {
	var req request
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		fmt.Fprintln(os.Stderr, "bad request:", err)
		os.Exit(1)
	}
	bars, skipped := parse(req.Body)
	if len(bars) == 0 {
		fmt.Fprintln(os.Stderr, "no bars: write one \"label value\" per line")
		os.Exit(1)
	}
	resp := response{Type: req.Want[0]}
	if skipped > 0 {
		resp.Note = fmt.Sprintf("%d line(s) without a number were left out", skipped)
	}
	switch resp.Type {
	case "image/svg+xml":
		resp.Data, resp.Dark = svg(bars, "#1e1e1e"), svg(bars, "#e8e8e8")
	case "image/png":
		resp.Data = base64.StdEncoding.EncodeToString(pngOf(bars, req.Look.Width))
	case "text/x-ansi":
		resp.Data = text(bars, true, columns(req.Look.Width))
	default:
		resp.Type = "text/plain"
		resp.Data = text(bars, false, columns(req.Look.Width))
	}
	json.NewEncoder(os.Stdout).Encode(resp)
}

func parse(body string) (bars []bar, skipped int) {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		i := strings.LastIndexAny(line, " \t")
		if i < 0 {
			skipped++
			continue
		}
		v, err := strconv.ParseFloat(line[i+1:], 64)
		if err != nil || v < 0 {
			skipped++
			continue
		}
		bars = append(bars, bar{strings.TrimSpace(line[:i]), v})
	}
	return bars, skipped
}

func most(bars []bar) float64 {
	m := 0.0
	for _, b := range bars {
		m = max(m, b.value)
	}
	if m == 0 {
		return 1
	}
	return m
}

func labelWidth(bars []bar) int {
	w := 0
	for _, b := range bars {
		w = max(w, len([]rune(b.label)))
	}
	return w
}

func columns(width int) int {
	if width <= 0 {
		return 60
	}
	return min(width, 100)
}

// text draws the bars with block characters, colored with ANSI escapes
// if asked.
func text(bars []bar, ansi bool, width int) string {
	lw := labelWidth(bars)
	room := max(width-lw-12, 10)
	m := most(bars)
	var b strings.Builder
	for i, br := range bars {
		n := int(br.value / m * float64(room))
		fmt.Fprintf(&b, "%-*s ", lw, br.label)
		bar := strings.Repeat("█", n)
		if ansi {
			c := palette[i%len(palette)]
			bar = fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[0m", c.R, c.G, c.B, bar)
		}
		fmt.Fprintf(&b, "%s %g\n", bar, br.value)
	}
	return b.String()
}

func svg(bars []bar, ink string) string {
	const rowH, barH, labelW, barW = 28, 18, 120, 360
	h := len(bars)*rowH + 8
	m := most(bars)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" font-family="sans-serif" font-size="13">`, labelW+barW+60, h)
	for i, br := range bars {
		y := 4 + i*rowH
		c := palette[i%len(palette)]
		w := int(br.value / m * barW)
		fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="end" fill="%s">%s</text>`, labelW-8, y+barH-4, ink, html.EscapeString(br.label))
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="3" fill="#%02x%02x%02x"/>`, labelW, y, w, barH, c.R, c.G, c.B)
		fmt.Fprintf(&b, `<text x="%d" y="%d" fill="%s">%g</text>`, labelW+w+6, y+barH-4, ink, br.value)
	}
	b.WriteString("</svg>")
	return b.String()
}

// pngOf draws the bars alone, without labels: a PNG has no fonts here.
// For a width of 200 or less, columns of a terminal, it is a pixel a
// column and two a bar, so each bar is a row of half blocks; otherwise
// it is 480 pixels wide.
func pngOf(bars []bar, width int) []byte {
	barW, rowH, barH := 480, 24, 16
	if width > 0 && width <= 200 {
		barW, rowH, barH = width, 4, 2
	}
	img := image.NewRGBA(image.Rect(0, 0, barW, len(bars)*rowH))
	m := most(bars)
	for i, br := range bars {
		c := palette[i%len(palette)]
		w := max(int(br.value/m*float64(barW)), 1)
		for y := i * rowH; y < i*rowH+barH; y++ {
			for x := range w {
				img.Set(x, y, c)
			}
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}
