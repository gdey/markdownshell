package main

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"

	abi "github.com/gdey/markdownshell/pluginabi"
)

// rec writes "one", then, a second later, clears and writes "two".
const rec = `{"version": 2, "width": 20, "height": 3}
[0.1, "o", "one"]
[1.2, "o", "\u001b[2J\u001b[Htwo"]
`

func TestDraw(t *testing.T) {
	for _, c := range []struct {
		frame, want string
	}{
		{"", "two"},
		{"1", "one"},
		{"2", "two"},
		{"9", "two"},
	} {
		r, err := draw(abi.Request{Body: rec, Attrs: map[string]string{"frame": c.frame}, Want: []string{abi.Text}})
		if err != nil || r.Type != abi.Text || r.Data != c.want {
			t.Errorf("frame=%s: %+v %v, want %q", c.frame, r, err, c.want)
		}
	}
	r, err := draw(abi.Request{Body: rec, Want: []string{abi.HTML, abi.PNG, abi.Text}})
	if err != nil || r.Type != abi.PNG {
		t.Fatalf("png: %+v %v", r.Type, err)
	}
	data, _ := base64.StdEncoding.DecodeString(r.Data)
	if img, err := png.Decode(bytes.NewReader(data)); err != nil || img.Bounds().Dx() == 0 {
		t.Errorf("png: %v", err)
	}
	for _, bad := range []struct{ body, frame, why string }{
		{"flowchart LR", "", "not an asciinema recording"},
		{rec, "0", "counts from 1"},
		{rec, "x", "counts from 1"},
	} {
		if _, err := draw(abi.Request{Body: bad.body, Attrs: map[string]string{"frame": bad.frame}, Want: []string{abi.Text}}); err == nil || !strings.Contains(err.Error(), bad.why) {
			t.Errorf("%q frame=%q: %v", bad.body, bad.frame, err)
		}
	}
}
