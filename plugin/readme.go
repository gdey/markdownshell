package plugin

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/gdey/markdownshell/rawhtml"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"golang.org/x/net/html"
)

// MaxReadmeImage is the largest image a README may show, and
// MaxReadmeImages how much of them it may show in all.
const (
	MaxReadmeImage  = 2 << 20
	MaxReadmeImages = 8 << 20
)

// readmeImageTypes are the images a README may show, by extension.
var readmeImageTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".svg": "image/svg+xml",
}

// readmeMarkdown renders a README: GitHub's markdown, its raw HTML
// kept for rawhtml.Clean to clean after. A fence is code, as written:
// no plugin draws it.
var readmeMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithRendererOptions(gmhtml.WithUnsafe()))

// ReadmeHTML is the plugin name's README.md, as approved, as HTML for
// Settings to show: its markdown drawn, its HTML cleaned as a
// document's is, its fences as code. An image shows only when it is a
// file of the plugin's own, beside the README or below it, approved
// with the rest, of a picture type, and not too large: it is inlined
// as a data: URL, so the page loads nothing. Any other image shows as
// its alt text. Links are left as written, for the window to ask
// before it opens one.
func ReadmeHTML(dir string, st *Store, name string) ([]byte, error) {
	src, err := Readme(dir, st, name)
	if err != nil {
		return nil, err
	}
	g, _ := st.Grant(name)
	var raw bytes.Buffer
	if err := readmeMarkdown.Convert(src, &raw); err != nil {
		return nil, err
	}
	clean := rawhtml.Clean(raw.Bytes())
	pdir := filepath.Join(dir, name)
	budget := MaxReadmeImages
	image := func(src string) string {
		file, ok := readmeFile(src)
		if !ok || g.Hashes[file] == "" {
			return ""
		}
		typ := readmeImageTypes[strings.ToLower(path.Ext(file))]
		if typ == "" {
			return ""
		}
		data, err := readVerified(pdir, file, g)
		if err != nil || len(data) > MaxReadmeImage || len(data) > budget {
			return ""
		}
		budget -= len(data)
		return "data:" + typ + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	var out bytes.Buffer
	z := html.NewTokenizer(bytes.NewReader(clean))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return out.Bytes(), nil
		}
		raw := z.Raw()
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			out.Write(raw)
			continue
		}
		t := z.Token()
		if t.Data != "img" {
			out.Write(raw)
			continue
		}
		var src, alt string
		kept := t.Attr[:0]
		for _, a := range t.Attr {
			switch a.Key {
			case "src":
				src = a.Val
				continue
			case "alt":
				alt = a.Val
			}
			kept = append(kept, a)
		}
		load := image(src)
		if load == "" {
			if alt == "" {
				alt = "image"
			}
			out.WriteString(`<span class="readme-no-image" title="` + html.EscapeString("not shown: "+src) + `">[` + html.EscapeString(alt) + `]</span>`)
			continue
		}
		t.Attr = append(kept, html.Attribute{Key: "src", Val: load})
		out.WriteString(t.String())
	}
}

// readmeFile is the file of the plugin's folder that src, an image's
// address in its README, names, in the slash form the grant's hashes
// use: a relative path that stays in the folder, with no scheme, query
// or fragment.
func readmeFile(src string) (string, bool) {
	u, err := url.Parse(src)
	if err != nil || u.Scheme != "" || u.Host != "" || u.RawQuery != "" || u.Fragment != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") || strings.Contains(u.Path, "\\") {
		return "", false
	}
	p := path.Clean(u.Path)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}
