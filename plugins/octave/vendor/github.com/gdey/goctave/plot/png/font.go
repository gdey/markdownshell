package png

import (
	"fmt"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/gdey/goctave/plot"
)

// obliqueShear is the horizontal shear of a synthesised italic.
const obliqueShear = 0.2

// maxFontPx bounds the font size in logical pixels.
const maxFontPx = 400

var defaultFonts struct {
	once                  sync.Once
	regular, bold, italic *opentype.Font
	err                   error
}

func loadDefaultFonts() error {
	d := &defaultFonts
	d.once.Do(func() {
		if d.regular, d.err = opentype.Parse(goregular.TTF); d.err != nil {
			return
		}
		if d.bold, d.err = opentype.Parse(gobold.TTF); d.err != nil {
			return
		}
		d.italic, d.err = opentype.Parse(goitalic.TTF)
	})
	return d.err
}

// seg is one outline segment in em units, y down.
type seg struct {
	op   sfnt.SegmentOp
	args [3][2]float32
}

type glyph struct {
	adv  float64 // advance in em
	segs []seg
	// fallback is the face the glyph was taken from when the selected
	// face does not have it.
	missing bool
}

// face is one font with a per-render glyph cache.
type face struct {
	f      *opentype.Font
	upem   float64
	shear  float64
	glyphs map[rune]*glyph
	buf    sfnt.Buffer
	// fallback supplies glyphs the font lacks.
	fallback *face
	noSubst  bool
}

// substitutes maps symbols the Go fonts lack to a similar glyph they have.
var substitutes = map[rune]rune{
	'∘': '°', '∗': '*', '⋯': '…', 'ℏ': 'ħ', '⟨': '‹', '⟩': '›', '∼': '~',
	'ϕ': 'φ', 'ϑ': 'θ', '∨': 'v', '∧': '^',
}

// rotated maps symbols the Go fonts lack to a glyph that looks like them
// when turned upside down.
var rotated = map[rune]rune{'∇': 'Δ', '∀': 'A', '∃': 'E', '∓': '±'}

// substitute builds a stand-in for a rune the font does not have, or
// returns nil.
func (fc *face) substitute(r rune) *glyph {
	fc.noSubst = true
	defer func() { fc.noSubst = false }()
	if s, ok := substitutes[r]; ok {
		if g := fc.load(s); !g.missing {
			return g
		}
		return nil
	}
	s, ok := rotated[r]
	if !ok {
		return nil
	}
	src := fc.load(s)
	if src.missing || len(src.segs) == 0 {
		return nil
	}
	ymin, ymax := float32(math.Inf(1)), float32(math.Inf(-1))
	for _, sg := range src.segs {
		n := 1
		switch sg.op {
		case sfnt.SegmentOpQuadTo:
			n = 2
		case sfnt.SegmentOpCubeTo:
			n = 3
		}
		for _, a := range sg.args[:n] {
			ymin, ymax = min(ymin, a[1]), max(ymax, a[1])
		}
	}
	g := &glyph{adv: src.adv, segs: make([]seg, len(src.segs))}
	for i, sg := range src.segs {
		g.segs[i].op = sg.op
		for j, a := range sg.args {
			g.segs[i].args[j] = [2]float32{float32(src.adv) - a[0], ymin + ymax - a[1]}
		}
	}
	return g
}

func newFace(f *opentype.Font, shear float64) *face {
	return &face{f: f, upem: float64(f.UnitsPerEm()), shear: shear, glyphs: map[rune]*glyph{}}
}

// maxCachedGlyphs bounds the per-render glyph cache of a face.
const maxCachedGlyphs = 4096

func (fc *face) glyph(r rune) *glyph {
	if g, ok := fc.glyphs[r]; ok {
		return g
	}
	g := fc.load(r)
	if len(fc.glyphs) < maxCachedGlyphs {
		fc.glyphs[r] = g
	}
	return g
}

func (fc *face) load(r rune) *glyph {
	switch r {
	case '\t', '\r', '\n', 0x00a0:
		r = ' '
	}
	idx, err := fc.f.GlyphIndex(&fc.buf, r)
	if err != nil {
		return &glyph{missing: true}
	}
	if idx == 0 && fc.fallback != nil {
		if g := fc.fallback.glyph(r); !g.missing {
			return g
		}
	}
	if idx == 0 && !fc.noSubst {
		if g := fc.substitute(r); g != nil {
			return g
		}
	}
	ppem := fixed.I(int(fc.upem))
	g := &glyph{missing: idx == 0}
	adv, err := fc.f.GlyphAdvance(&fc.buf, idx, ppem, font.HintingNone)
	if err != nil {
		return &glyph{missing: true, adv: 0.5}
	}
	k := 1 / (64 * fc.upem)
	g.adv = float64(adv) * k
	segs, err := fc.f.LoadGlyph(&fc.buf, idx, ppem, nil)
	if err != nil {
		return g
	}
	g.segs = make([]seg, len(segs))
	for i, s := range segs {
		g.segs[i].op = s.Op
		for j, a := range s.Args {
			g.segs[i].args[j] = [2]float32{float32(float64(a.X) * k), float32(float64(a.Y) * k)}
		}
	}
	return g
}

// fontSet holds the faces of one rendering.
type fontSet struct {
	regular, bold, italic, boldItalic *face
}

func newFontSet(opts *Options) (*fontSet, error) {
	if err := loadDefaultFonts(); err != nil {
		return nil, fmt.Errorf("png: embedded fonts: %w", err)
	}
	d := &defaultFonts
	fs := &fontSet{}
	defRegular := newFace(d.regular, 0)
	fs.regular, fs.italic = defRegular, newFace(d.italic, 0)
	fs.bold = newFace(d.bold, 0)
	fs.boldItalic = newFace(d.bold, obliqueShear)
	fs.bold.fallback, fs.italic.fallback, fs.boldItalic.fallback = defRegular, defRegular, defRegular
	if len(opts.FontRegular) > 0 {
		f, err := opentype.Parse(opts.FontRegular)
		if err != nil {
			return nil, &FontError{Which: "FontRegular", Err: err}
		}
		fs.regular = newFace(f, 0)
		fs.regular.fallback = defRegular
		fs.italic = newFace(f, obliqueShear)
		fs.italic.fallback = defRegular
		// without a bold override, bold text uses the regular face
		fs.bold, fs.boldItalic = fs.regular, fs.italic
	}
	if len(opts.FontBold) > 0 {
		f, err := opentype.Parse(opts.FontBold)
		if err != nil {
			return nil, &FontError{Which: "FontBold", Err: err}
		}
		fs.bold = newFace(f, 0)
		fs.bold.fallback = defRegular
		fs.boldItalic = newFace(f, obliqueShear)
		fs.boldItalic.fallback = defRegular
	}
	return fs, nil
}

func (fs *fontSet) face(bold, italic bool) *face {
	switch {
	case bold && italic:
		return fs.boldItalic
	case bold:
		return fs.bold
	case italic:
		return fs.italic
	}
	return fs.regular
}

// runWidth is the advance of a run in logical pixels at base size.
func (fs *fontSet) runWidth(r run, size float64, bold bool) float64 {
	fc := fs.face(bold || r.bold, r.italic)
	w := 0.0
	for _, ch := range r.s {
		w += fc.glyph(ch).adv
	}
	return w * size * r.scale()
}

func (fs *fontSet) runsWidth(runs []run, size float64, bold bool) float64 {
	w := 0.0
	for _, r := range runs {
		w += fs.runWidth(r, size, bold)
	}
	return w
}

// labelWidth is the exact width in logical pixels of the widest line of a
// label.
func (fs *fontSet) labelWidth(s, interpreter string, size float64, bold bool) float64 {
	w := 0.0
	for _, line := range strings.Split(s, "\n") {
		if lw := fs.runsWidth(markup(line, interpreter), size, bold); lw > w {
			w = lw
		}
	}
	return w
}

// textOpt describes how text is drawn; the point passed to text is the
// anchor on the baseline.
type textOpt struct {
	size   float64
	anchor string // start | middle | end
	bold   bool
	rotate float64 // degrees counter-clockwise
	fill   plot.Color
	interp string
}

// text draws a (possibly multi-line) label like the SVG renderer does.
func (c *canvas) text(x, y float64, s string, o textOpt) {
	if s == "" || !(o.size > 0) {
		return
	}
	if o.size > maxFontPx {
		o.size = maxFontPx
	}
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		return
	}
	theta := -o.rotate * math.Pi / 180
	if math.IsNaN(theta) || math.IsInf(theta, 0) {
		theta = 0
	}
	sin, cos := math.Sin(theta), math.Cos(theta)
	for i, line := range strings.Split(s, "\n") {
		if c.p.pollNow() {
			return
		}
		d := float64(i) * o.size * 1.2
		c.textLine(x-d*sin, y+d*cos, markup(line, o.interp), o, sin, cos)
	}
}

func (c *canvas) textLine(lx, ly float64, runs []run, o textOpt, sin, cos float64) {
	if len(runs) == 0 {
		return
	}
	p := c.p
	width := c.fonts.runsWidth(runs, o.size, o.bold)
	start := 0.0
	switch o.anchor {
	case "middle":
		start = -width / 2
	case "end":
		start = -width
	}
	// bounding box of the rotated line (generous vertical extent)
	up, down := o.size*1.6, o.size*0.9
	var bx0, by0, bx1, by1 float64
	for i, q := range [4][2]float64{{start, -up}, {start + width, -up}, {start + width, down}, {start, down}} {
		px, py := lx+q[0]*cos-q[1]*sin, ly+q[0]*sin+q[1]*cos
		if i == 0 {
			bx0, by0, bx1, by1 = px, py, px, py
		}
		bx0, by0 = math.Min(bx0, px), math.Min(by0, py)
		bx1, by1 = math.Max(bx1, px), math.Max(by1, py)
	}
	if !p.begin(p.devRect(bx0, by0, bx1, by1, 2)) {
		return
	}
	s := p.s
	ox, oy := float64(p.rect.Min.X), float64(p.rect.Min.Y)
	rw, rh := float64(p.rect.Dx()), float64(p.rect.Dy())
	pen := start
	for _, r := range runs {
		fc := c.fonts.face(o.bold || r.bold, r.italic)
		size := o.size * r.scale()
		base := r.off * o.size
		for _, ch := range r.s {
			if p.poll() {
				return
			}
			g := fc.glyph(ch)
			gx := pen
			pen += g.adv * size
			if len(g.segs) == 0 {
				continue
			}
			// glyph origin in device pixels relative to the raster
			dx := (lx+gx*cos-base*sin)*s - ox
			dy := (ly+gx*sin+base*cos)*s - oy
			ext := 2 * size * s
			if dx < -ext || dy < -ext || dx > rw+ext || dy > rh+ext {
				continue
			}
			k := size * s
			sh := fc.shear
			tr := func(a [2]float32) (float32, float32) {
				ux := (float64(a[0]) - sh*float64(a[1])) * k
				uy := float64(a[1]) * k
				return float32(dx + ux*cos - uy*sin), float32(dy + ux*sin + uy*cos)
			}
			for _, sg := range g.segs {
				x0, y0 := tr(sg.args[0])
				switch sg.op {
				case sfnt.SegmentOpMoveTo:
					p.ras.ClosePath()
					p.ras.MoveTo(x0, y0)
				case sfnt.SegmentOpLineTo:
					p.ras.LineTo(x0, y0)
				case sfnt.SegmentOpQuadTo:
					x1, y1 := tr(sg.args[1])
					p.ras.QuadTo(x0, y0, x1, y1)
				case sfnt.SegmentOpCubeTo:
					x1, y1 := tr(sg.args[1])
					x2, y2 := tr(sg.args[2])
					p.ras.CubeTo(x0, y0, x1, y1, x2, y2)
				}
			}
			p.ras.ClosePath()
			p.dirty = true
		}
	}
	p.fill(o.fill)
}
