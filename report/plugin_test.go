package report

import (
	"bytes"
	"testing"

	"github.com/gdey/markdownshell/plugin"
)

// A plugin's drawing is drawn where its fence is: HTML cleaned, a
// picture as an image. A fence a document writes in the same shape, not
// knowing the report's nonce, is code.
func TestDrawings(t *testing.T) {
	dr := newDrawings()
	md := dr.markdown(nil, &plugin.Rendering{Plugin: "p", Type: plugin.HTML, Data: []byte(`<p onclick="x()">hi</p><script>x()</script>`)}) +
		"\n" + dr.markdown(nil, &plugin.Rendering{Plugin: "p", Type: plugin.SVG, Data: []byte(`<svg><script>x()</script></svg>`)}) +
		"\n```mdsh-drawn-000000000000000000000000 0\n```\n" +
		"\n" + dr.markdown(nil, &plugin.Rendering{Plugin: "p", Type: plugin.Markdown, Data: []byte("**bold**\n")})
	out, err := page([]byte(md), Options{drawn: dr})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<figure class="plugin"><p>hi</p></figure>`,
		`<figure class="plugin"><img alt="p" src="data:image/svg+xml;base64,`,
		`<code class="language-mdsh-drawn-000000000000000000000000">`,
		`<strong>bold</strong>`,
	} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
	if bytes.Contains(out, []byte("onclick")) || bytes.Contains(out, []byte("<script")) {
		t.Errorf("not cleaned:\n%s", out)
	}
}
