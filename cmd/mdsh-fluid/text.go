package main

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// outputText is a block's output, which the notebook renders as HTML for
// mdsh-gui's page, as plain text.
func outputText(h string) string {
	if strings.TrimSpace(h) == "" {
		return ""
	}
	var b strings.Builder
	z := html.NewTokenizer(strings.NewReader(h))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.TrimRight(b.String(), "\n")
		case html.TextToken:
			b.Write(z.Text())
		case html.StartTagToken, html.SelfClosingTagToken:
			if name, _ := z.TagName(); string(name) == "br" {
				b.WriteByte('\n')
			}
		}
	}
}

// ansi matches the terminal escape sequences a block may write: CSI and
// OSC sequences and two-byte escapes.
var ansi = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)

// cleanTerminal is what a block wrote, as it would read on a terminal,
// near enough for a live view: escapes dropped, a carriage return
// starting its line again and a backspace taking back a character.
func cleanTerminal(out []byte) string {
	s := ansi.ReplaceAllString(string(out), "")
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if i := strings.LastIndexByte(line, '\r'); i >= 0 {
			line = line[i+1:]
		}
		if strings.ContainsRune(line, '\b') {
			var r []rune
			for _, c := range line {
				if c == '\b' {
					if len(r) > 0 {
						r = r[:len(r)-1]
					}
					continue
				}
				r = append(r, c)
			}
			line = string(r)
		}
		lines = append(lines, line)
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}
