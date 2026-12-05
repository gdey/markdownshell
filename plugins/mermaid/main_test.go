package main

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"regexp"
	"strings"
	"testing"

	abi "github.com/gdey/markdownshell/pluginabi"
)

const flow = "flowchart LR\n  A[Write] --> B[Draw]"

func TestDraw(t *testing.T) {
	for _, c := range []struct {
		want []string
		typ  string
	}{
		{[]string{abi.HTML, abi.SVG, abi.PNG, abi.Text}, abi.SVG},
		{[]string{abi.PNG, abi.Text}, abi.PNG},
		{[]string{abi.ANSI, abi.Text}, abi.ANSI},
		{[]string{abi.Text}, abi.Text},
	} {
		r, err := draw(abi.Request{Body: flow, Want: c.want})
		if err != nil {
			t.Fatalf("%v: %v", c.want, err)
		}
		if r.Type != c.typ {
			t.Fatalf("%v: answered %s, want %s", c.want, r.Type, c.typ)
		}
		switch r.Type {
		case abi.SVG:
			if !strings.Contains(r.Data, "<svg") || !strings.Contains(r.Data, "Write") || r.Dark == "" || r.Dark == r.Data {
				t.Errorf("SVG: light %d bytes, dark %d bytes, same %v", len(r.Data), len(r.Dark), r.Dark == r.Data)
			}
		case abi.PNG:
			for _, s := range []string{r.Data, r.Dark} {
				data, err := base64.StdEncoding.DecodeString(s)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := png.Decode(bytes.NewReader(data)); err != nil {
					t.Errorf("PNG: %v", err)
				}
			}
		case abi.ANSI:
			if !strings.Contains(r.Data, "\x1b[") || plain(r.Data) != flow {
				t.Errorf("ANSI: %q", r.Data)
			}
		case abi.Text:
			if r.Data != flow {
				t.Errorf("text: %q", r.Data)
			}
		}
	}
}

func TestDrawFaults(t *testing.T) {
	for _, body := range []string{"", "  \n", "flowchart LR\n  A -->", "not a diagram"} {
		if r, err := draw(abi.Request{Body: body, Want: []string{abi.SVG, abi.Text}}); err == nil {
			t.Errorf("%q drew as %s", body, r.Type)
		}
	}
	if _, err := draw(abi.Request{Body: flow, Want: []string{abi.HTML}}); err == nil {
		t.Error("answered a type it doesn't draw")
	}
}

// plain is s with its SGR codes taken out.
func plain(s string) string {
	return regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(s, "")
}

func TestHighlight(t *testing.T) {
	for _, src := range []string{
		flow,
		"---\ntitle: Flow\n---\n%% a comment\nflowchart TD\n  A(\"quoted\") -.->|why| B{{hex}}\n  subgraph S [Group]\n    C --o D\n  end\n",
		"sequenceDiagram\n  participant A as Alice\n  A->>B: hello [not a node]\n  Note over A,B: both\n",
		"classDiagram\n  Animal <|-- Duck : is\n  Animal : +int age\n",
		"unclosed [label\nand \"quote\n",
	} {
		got := highlight(src)
		if plain(got) != src {
			t.Errorf("highlight lost text:\n%q\n%q", src, plain(got))
		}
	}
	got := highlight("flowchart LR\n  A -- yes --> B[Done] %% note\n  subgraph x\n  end\n")
	for _, want := range []string{
		sgrHeader + "flowchart" + sgrReset,
		sgrHeader + "LR" + sgrReset,
		sgrArrow + "--" + sgrReset,
		sgrArrow + "-->" + sgrReset,
		sgrText + "[Done]" + sgrReset,
		sgrComment + "%% note" + sgrReset,
		sgrKeyword + "subgraph" + sgrReset,
		sgrKeyword + "end" + sgrReset,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if strings.Contains(got, sgrKeyword+"yes") || strings.Contains(got, sgrHeader+"A") {
		t.Errorf("colored a plain word: %q", got)
	}
}
