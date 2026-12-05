package main

import (
	"strings"
	"unicode"
)

// The colors highlight uses: the terminal's own 16, so they suit its
// theme, light or dark.
const (
	sgrHeader  = "\x1b[1;34m" // the diagram's type, and its direction
	sgrKeyword = "\x1b[35m"   // subgraph, end, participant, ...
	sgrArrow   = "\x1b[36m"   // -->, ->>, ==>, -.->, ...
	sgrText    = "\x1b[32m"   // labels: [..], (..), {..}, |..|, "..", after :
	sgrComment = "\x1b[2m"    // %% to the end of the line
	sgrReset   = "\x1b[0m"
)

// keywords are the words mermaid's diagrams give a meaning, colored
// wherever they stand as a word of their own.
var keywords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`subgraph end direction style classDef class
		linkStyle click callback call href participant actor as autonumber
		activate deactivate note Note over of left right loop alt else opt par and
		critical break rect box create destroy state title section dateFormat
		axisFormat excludes includes todayMarker accTitle accDescr`) {
		keywords[w] = true
	}
}

// directions follow a flowchart's type.
var directions = map[string]bool{"TB": true, "TD": true, "BT": true, "LR": true, "RL": true}

// highlight colors mermaid source for a terminal, with SGR codes and
// nothing else: taking them out gives src back.
func highlight(src string) string {
	var b strings.Builder
	named, front := false, false
	for i, line := range strings.SplitAfter(src, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "---" && (i == 0 || front):
			// Front matter, before the diagram: config and a title.
			front = !front
			b.WriteString(line)
		case front:
			highlightLine(&b, line, false)
		case !named && t != "" && !strings.HasPrefix(t, "%%"):
			// The first line that isn't blank or a comment names the
			// diagram.
			named = true
			highlightLine(&b, line, true)
		default:
			highlightLine(&b, line, false)
		}
	}
	return b.String()
}

func paint(b *strings.Builder, sgr, s string) {
	if s == "" {
		return
	}
	b.WriteString(sgr)
	b.WriteString(s)
	b.WriteString(sgrReset)
}

// highlightLine colors one line; head is whether it names the diagram.
func highlightLine(b *strings.Builder, line string, head bool) {
	rs := []rune(line)
	first := true
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case r == '%' && i+1 < len(rs) && rs[i+1] == '%':
			end := len(rs)
			if rs[end-1] == '\n' {
				end--
			}
			paint(b, sgrComment, string(rs[i:end]))
			b.WriteString(string(rs[end:]))
			return
		case r == '"':
			j := i + 1
			for j < len(rs) && rs[j] != '"' && rs[j] != '\n' {
				j++
			}
			if j < len(rs) && rs[j] == '"' {
				j++
			}
			paint(b, sgrText, string(rs[i:j]))
			i = j
		case r == '[' || r == '(' || r == '{':
			j := closing(rs, i)
			paint(b, sgrText, string(rs[i:j]))
			i = j
		case r == '|':
			j := i + 1
			for j < len(rs) && rs[j] != '|' && rs[j] != '\n' {
				j++
			}
			if j < len(rs) && rs[j] == '|' {
				j++
			}
			paint(b, sgrText, string(rs[i:j]))
			i = j
		case r == ':' && !head:
			// A message, a label or a member: the rest of the line.
			end := len(rs)
			if rs[end-1] == '\n' {
				end--
			}
			b.WriteRune(':')
			paint(b, sgrText, string(rs[i+1:end]))
			b.WriteString(string(rs[end:]))
			return
		case strings.ContainsRune("-=.<>~", r):
			j := i
			for j < len(rs) && strings.ContainsRune("-=.<>~", rs[j]) {
				j++
			}
			// An arrow's head may be x, o, ) or a second arrow.
			if j-i >= 2 && strings.ContainsAny(string(rs[i:j]), "-=~") {
				paint(b, sgrArrow, string(rs[i:j]))
			} else {
				b.WriteString(string(rs[i:j]))
			}
			i = j
		case unicode.IsLetter(r) || r == '_':
			j := i
			for j < len(rs) && (unicode.IsLetter(rs[j]) || unicode.IsDigit(rs[j]) || rs[j] == '_' || rs[j] == '-' && j+1 < len(rs) && unicode.IsLetter(rs[j+1])) {
				j++
			}
			w := string(rs[i:j])
			switch {
			case head && (first || directions[w]):
				paint(b, sgrHeader, w)
			case keywords[w]:
				paint(b, sgrKeyword, w)
			default:
				b.WriteString(w)
			}
			first = false
			i = j
		default:
			b.WriteRune(r)
			i++
		}
	}
}

// closing is where the bracketed label opening at rs[i] ends: past its
// matching close, or at the end of the line.
func closing(rs []rune, i int) int {
	depth := 0
	for j := i; j < len(rs); j++ {
		switch rs[j] {
		case '[', '(', '{':
			depth++
		case ']', ')', '}':
			depth--
			if depth == 0 {
				return j + 1
			}
		case '\n':
			return j
		}
	}
	return len(rs)
}
