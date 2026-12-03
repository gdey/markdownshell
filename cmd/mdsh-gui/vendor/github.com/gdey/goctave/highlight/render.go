package highlight

import (
	"html"
	"strings"
)

// DefaultCSS is a style sheet for the output of HTML with the default
// class prefix. It has a light theme and, through prefers-color-scheme, a
// dark theme.
const DefaultCSS = `.oct-code {
  margin: 0;
  padding: 0.75em 1em;
  overflow-x: auto;
  border-radius: 6px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace;
  font-size: 0.9em;
  line-height: 1.45;
  tab-size: 4;
  color: #24292f;
  background: #f6f8fa;
}
.oct-keyword { color: #cf222e; font-weight: 600; }
.oct-identifier { color: #24292f; }
.oct-function { color: #8250df; }
.oct-number { color: #0550ae; }
.oct-string { color: #0a3069; }
.oct-comment { color: #6e7781; font-style: italic; }
.oct-operator { color: #0550ae; }
.oct-punctuation { color: #57606a; }
.oct-command { color: #116329; }
.oct-error { color: #82071e; background: #ffebe9; text-decoration: underline wavy; }
@media (prefers-color-scheme: dark) {
  .oct-code { color: #c9d1d9; background: #0d1117; }
  .oct-keyword { color: #ff7b72; }
  .oct-identifier { color: #c9d1d9; }
  .oct-function { color: #d2a8ff; }
  .oct-number { color: #79c0ff; }
  .oct-string { color: #a5d6ff; }
  .oct-comment { color: #8b949e; }
  .oct-operator { color: #79c0ff; }
  .oct-punctuation { color: #8b949e; }
  .oct-command { color: #7ee787; }
  .oct-error { color: #ffa198; background: #490202; }
}
`

// HTML renders src as HTML with one <span class="oct-CLASS"> per
// classified span (whitespace is left bare). All source text is escaped.
// Unless opts.Fragment is set the result is wrapped in
// <pre class="oct-code"><code>...</code></pre>.
func HTML(src []byte, opts Options) string {
	prefix := opts.ClassPrefix
	if prefix == "" {
		prefix = "oct-"
	}
	var b strings.Builder
	b.Grow(len(src) * 3)
	if !opts.Fragment {
		b.WriteString(`<pre class="` + html.EscapeString(prefix) + `code"><code>`)
	}
	for _, sp := range Classify(src, opts) {
		text := html.EscapeString(string(src[sp.Start:sp.End]))
		if sp.Class == Whitespace {
			b.WriteString(text)
			continue
		}
		b.WriteString(`<span class="`)
		b.WriteString(html.EscapeString(prefix))
		b.WriteString(sp.Class.String())
		b.WriteString(`">`)
		b.WriteString(text)
		b.WriteString(`</span>`)
	}
	if !opts.Fragment {
		b.WriteString("</code></pre>")
	}
	return b.String()
}

var ansiCodes = [...]string{
	Whitespace:  "",
	Keyword:     "1;35",
	Identifier:  "",
	Function:    "34",
	Number:      "36",
	String:      "32",
	Comment:     "2;37",
	Operator:    "33",
	Punctuation: "",
	Command:     "32",
	Error:       "1;31",
}

// ANSI renders src with ANSI SGR colour escapes for display in a terminal.
// Removing the escape sequences from the result gives back src.
func ANSI(src []byte, opts Options) string {
	var b strings.Builder
	b.Grow(len(src) * 2)
	for _, sp := range Classify(src, opts) {
		code := ""
		if int(sp.Class) < len(ansiCodes) {
			code = ansiCodes[sp.Class]
		}
		text := string(src[sp.Start:sp.End])
		if code == "" {
			b.WriteString(text)
			continue
		}
		// Colour each line separately so pagers that reset attributes at
		// line ends still show multi-line comments correctly.
		for len(text) > 0 {
			line := text
			if i := strings.IndexByte(text, '\n'); i >= 0 {
				line = text[:i]
				text = text[i:]
			} else {
				text = ""
			}
			if line != "" {
				b.WriteString("\x1b[" + code + "m" + line + "\x1b[0m")
			}
			if strings.HasPrefix(text, "\n") {
				b.WriteByte('\n')
				text = text[1:]
			}
		}
	}
	return b.String()
}
