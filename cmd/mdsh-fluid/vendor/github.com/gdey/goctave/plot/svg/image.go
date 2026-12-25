package svg

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"math"

	"github.com/gdey/goctave/plot"
)

// maxImageSide bounds the size in pixels of the embedded bitmap.
const maxImageSide = 2048

// image draws a matrix as an embedded PNG. Every cell is replicated to
// roughly its on-screen size so the picture stays sharp in viewers that
// smooth scaled images.
func (c *canvas) image(l *axesLayout, im *plot.Image) {
	rows, cols := im.Size()
	if rows == 0 || cols == 0 {
		return
	}
	x0, x1, y0, y1 := im.Extent()
	pa, pb, qa, qb := l.px(x0), l.px(x1), l.py(y0), l.py(y1)
	if math.IsNaN(pa) || math.IsNaN(pb) || math.IsNaN(qa) || math.IsNaN(qb) {
		return
	}
	flipX, flipY := pa > pb, qa > qb
	left, top := math.Min(pa, pb), math.Min(qa, qb)
	w, h := math.Abs(pb-pa), math.Abs(qb-qa)
	if w <= 0 || h <= 0 {
		return
	}
	k := int(math.Ceil(math.Max(w/float64(cols), h/float64(rows))))
	k = clampInt(k, 1, 64)
	for k > 1 && (cols*k > maxImageSide || rows*k > maxImageSide) {
		k--
	}
	cellColor := func(r, q int) (plot.Color, bool) {
		if im.RGB != nil {
			if q < len(im.RGB[r]) {
				return im.RGB[r][q], true
			}
			return plot.Color{}, false
		}
		if q >= len(im.C[r]) {
			return plot.Color{}, false
		}
		v := im.C[r][q]
		if im.Scaled {
			return plot.MapColor(l.cmap, v, l.clim[0], l.clim[1])
		}
		if math.IsNaN(v) || len(l.cmap) == 0 {
			return plot.Color{}, false
		}
		return l.cmap[clampInt(int(v)-1, 0, len(l.cmap)-1)], true
	}
	to8 := func(v float64) uint8 {
		if !(v > 0) {
			return 0
		}
		if v >= 1 {
			return 255
		}
		return uint8(math.Round(v * 255))
	}
	// A matrix with more cells than maxImageSide in a direction is
	// sampled (nearest cell) down to that many pixels, so the bitmap is
	// bounded whatever the size of the data.
	outW, outH := cols*k, rows*k
	stepX, stepY := k, k
	if cols > maxImageSide {
		outW, stepX = maxImageSide, 1
	}
	if rows > maxImageSide {
		outH, stepY = maxImageSide, 1
	}
	// sample maps drawn cell i of out to a source cell of n.
	sample := func(i, n, out int) int {
		if n <= out {
			return i
		}
		return int(int64(i) * int64(n) / int64(out))
	}
	nx, ny := outW/stepX, outH/stepY // cells drawn in each direction
	img := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	for r := 0; r < ny; r++ {
		if r&63 == 63 && c.stopped() {
			return
		}
		sr := sample(r, rows, ny)
		if flipY {
			sr = rows - 1 - sr
		}
		rowStart := r * stepY * img.Stride
		for q := 0; q < nx; q++ {
			sq := sample(q, cols, nx)
			if flipX {
				sq = cols - 1 - sq
			}
			col, ok := cellColor(sr, sq)
			if !ok {
				continue // stays transparent
			}
			px := [4]uint8{to8(col.R), to8(col.G), to8(col.B), to8(col.A)}
			for dx := 0; dx < stepX; dx++ {
				copy(img.Pix[rowStart+(q*stepX+dx)*4:], px[:])
			}
		}
		for dy := 1; dy < stepY; dy++ {
			copy(img.Pix[rowStart+dy*img.Stride:rowStart+(dy+1)*img.Stride], img.Pix[rowStart:rowStart+img.Stride])
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return
	}
	c.f(`<image class="image"%s x="%s" y="%s" width="%s" height="%s" preserveAspectRatio="none" image-rendering="pixelated" style="image-rendering:pixelated" xlink:href="data:image/png;base64,%s"/>`+"\n",
		c.clip, num(left), num(top), num(w), num(h), base64.StdEncoding.EncodeToString(buf.Bytes()))
}
