// Package png renders plot figures as PNG images in pure Go.
//
// The output is laid out exactly like the SVG renderer's (package
// plot/svg): the same margins, tick placement, legend geometry, line
// widths, dash patterns, marker shapes and theme colours. Shapes are
// rasterised with anti-aliasing by golang.org/x/image/vector and text is
// drawn from the outlines of the embedded Go fonts (or fonts supplied in
// Options), so the image does not depend on anything installed on the
// host. Unlike the SVG renderer, which has to estimate text widths, this
// package measures text exactly; margins and legend boxes therefore differ
// from the SVG output by a few pixels.
//
// Rendering is deterministic: the same figure and options produce the same
// bytes.
package png

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/gdey/goctave/internal/clockctx"
	"image"
	"image/draw"
	stdpng "image/png"
	"io"
	"math"

	"github.com/gdey/goctave/plot"
)

// Theme selects the colours of everything that is not a series.
type Theme int

// Themes; the palettes are the ones of the SVG renderer.
const (
	// ThemeLight draws dark axes and text on a white background.
	ThemeLight Theme = iota
	// ThemeDark draws light axes and text on a dark background; series
	// colours that would be illegible on it are lightened.
	ThemeDark
)

// DefaultScale is the device pixel ratio used when Options.Scale is zero.
const DefaultScale = 2

// DefaultMaxPixels is the pixel budget used when Options.MaxPixels is zero.
const DefaultMaxPixels = 64_000_000

// Options control rendering. The zero value renders the figure at its own
// size, at two device pixels per figure pixel, with the light theme.
type Options struct {
	// Width and Height override the figure size in (unscaled) pixels when
	// positive. The layout is recomputed for the new size; text keeps its
	// size. When only one is given the aspect ratio is kept.
	Width, Height float64
	// Scale is the device pixel ratio: the image measures Width*Scale by
	// Height*Scale pixels and everything, including text and line widths,
	// is magnified by it. Zero (or an invalid value) selects DefaultScale.
	Scale float64
	// Theme selects the light or dark colours.
	Theme Theme
	// Transparent leaves the figure background (and the background of
	// axes with an automatic colour) transparent.
	Transparent bool
	// FontRegular and FontBold are optional TrueType/OpenType fonts that
	// replace the embedded Go fonts. With only FontRegular set, bold text
	// uses it too; italics are synthesised by slanting.
	FontRegular, FontBold []byte
	// MaxPixels is the largest number of device pixels an image may have;
	// larger requests fail with a *SizeError. Zero selects
	// DefaultMaxPixels.
	MaxPixels int
	// DecimateThreshold is the number of points above which a line is
	// reduced to its per-pixel-column extremes; 0 selects the default
	// (4000) and a negative value disables decimation.
	DecimateThreshold int
}

// SizeError reports that the requested image exceeds Options.MaxPixels.
type SizeError struct {
	// Width and Height are the requested size in device pixels.
	Width, Height int
	// MaxPixels is the limit that was exceeded.
	MaxPixels int
}

func (e *SizeError) Error() string {
	return fmt.Sprintf("png: image of %dx%d pixels exceeds the limit of %d pixels", e.Width, e.Height, e.MaxPixels)
}

// FontError reports an unusable font in Options.
type FontError struct {
	// Which names the option: "FontRegular" or "FontBold".
	Which string
	// Err is the parse error.
	Err error
}

func (e *FontError) Error() string { return "png: " + e.Which + ": " + e.Err.Error() }

// Unwrap returns the underlying parse error.
func (e *FontError) Unwrap() error { return e.Err }

// ptPx converts typographic points to pixels, as in the SVG renderer.
const ptPx = 1.25

type theme struct {
	bg, plotBg, fg, grid, minorGrid, legendBg plot.Color
	dark                                      bool
}

func themeFor(t Theme) theme {
	if t == ThemeDark {
		return theme{
			bg: hex(0x1b1d23), plotBg: hex(0x20232a), fg: hex(0xd6d9e0),
			grid: hex(0x3b404c), minorGrid: hex(0x2c3039), legendBg: hex(0x20232a), dark: true,
		}
	}
	return theme{
		bg: plot.White, plotBg: plot.White, fg: hex(0x262626),
		grid: hex(0xdcdcdc), minorGrid: hex(0xececec), legendBg: plot.White,
	}
}

func hex(v int) plot.Color {
	return plot.RGB(float64(v>>16&0xff)/255, float64(v>>8&0xff)/255, float64(v&0xff)/255)
}

type box struct{ x, y, w, h float64 }

func (b box) right() float64  { return b.x + b.w }
func (b box) bottom() float64 { return b.y + b.h }

// canvas holds the state of one rendering.
type canvas struct {
	opts  Options
	th    theme
	fig   *plot.Figure
	w, h  float64 // logical size
	p     *painter
	fonts *fontSet
	// clip is the device rectangle of the plot area being drawn.
	clip image.Rectangle
}

// series adapts a series colour to the theme.
func (c *canvas) series(col plot.Color) plot.Color {
	if !c.th.dark || col.Luminance() >= 0.12 {
		return col
	}
	if math.Max(col.R, math.Max(col.G, col.B)) < 0.3 {
		return c.th.fg
	}
	const k = 0.5
	return plot.Color{R: col.R + (1-col.R)*k, G: col.G + (1-col.G)*k, B: col.B + (1-col.B)*k, A: col.A}
}

// Image renders fig to a new RGBA image.
func Image(fig *plot.Figure, opts Options) (*image.RGBA, error) {
	return imageContext(context.Background(), fig, opts)
}

// ImageContext is like Image but stops with ctx.Err() when ctx is
// cancelled.
func ImageContext(ctx context.Context, fig *plot.Figure, opts Options) (*image.RGBA, error) {
	return imageContext(ctx, fig, opts)
}

func imageContext(ctx context.Context, fig *plot.Figure, opts Options) (*image.RGBA, error) {
	if fig == nil {
		return nil, errors.New("png: nil figure")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = clockctx.With(ctx) // honour the deadline even where timers starve (wasm)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := &canvas{opts: opts, th: themeFor(opts.Theme), fig: fig}
	c.w, c.h = fig.Width, fig.Height
	if !(c.w >= 1) || math.IsInf(c.w, 0) {
		c.w = plot.DefaultWidth
	}
	if !(c.h >= 1) || math.IsInf(c.h, 0) {
		c.h = plot.DefaultHeight
	}
	okDim := func(v float64) bool { return v > 0 && !math.IsInf(v, 0) }
	switch {
	case okDim(opts.Width) && okDim(opts.Height):
		c.w, c.h = opts.Width, opts.Height
	case okDim(opts.Width):
		c.w, c.h = opts.Width, c.h*opts.Width/c.w
	case okDim(opts.Height):
		c.w, c.h = c.w*opts.Height/c.h, opts.Height
	}
	scale := opts.Scale
	if !(scale > 0) || math.IsInf(scale, 0) {
		scale = DefaultScale
	}
	maxPix := opts.MaxPixels
	if maxPix <= 0 {
		maxPix = DefaultMaxPixels
	}
	fw, fh := math.Round(c.w*scale), math.Round(c.h*scale)
	if fw < 1 {
		fw = 1
	}
	if fh < 1 {
		fh = 1
	}
	const maxSide = 1 << 24
	if fw > maxSide || fh > maxSide || fw*fh > float64(maxPix) {
		clampInt := func(v float64) int {
			if v > math.MaxInt32 {
				return math.MaxInt32
			}
			return int(v)
		}
		return nil, &SizeError{Width: clampInt(fw), Height: clampInt(fh), MaxPixels: maxPix}
	}
	if c.opts.DecimateThreshold == 0 {
		c.opts.DecimateThreshold = 4000
	}
	fonts, err := newFontSet(&opts)
	if err != nil {
		return nil, err
	}
	c.fonts = fonts
	img := image.NewRGBA(image.Rect(0, 0, int(fw), int(fh)))
	c.p = &painter{img: img, s: scale, ctx: ctx}
	c.draw()
	if c.p.err != nil {
		return nil, c.p.err
	}
	return img, nil
}

func (c *canvas) draw() {
	if !c.opts.Transparent {
		bg := c.th.bg
		if col, ok := c.fig.Color.Or(bg); ok && !c.fig.Color.IsAuto() && !c.th.dark {
			bg = col
		}
		bg.A = 1
		draw.Draw(c.p.img, c.p.img.Bounds(), image.NewUniform(nrgba(bg, 1)), image.Point{}, draw.Src)
	}
	for _, l := range c.layout() {
		if c.p.pollNow() {
			return
		}
		c.axes(l)
	}
}

// Render writes fig as a PNG image to w.
func Render(w io.Writer, fig *plot.Figure, opts Options) error {
	return RenderContext(context.Background(), w, fig, opts)
}

// RenderContext is like Render but stops with ctx.Err() when ctx is
// cancelled.
func RenderContext(ctx context.Context, w io.Writer, fig *plot.Figure, opts Options) error {
	img, err := imageContext(ctx, fig, opts)
	if err != nil {
		return err
	}
	return Encode(w, img)
}

// Encode writes img as a PNG with the fixed encoder settings used by
// Render, so equal images give equal bytes.
func Encode(w io.Writer, img image.Image) error {
	enc := stdpng.Encoder{CompressionLevel: stdpng.DefaultCompression}
	return enc.Encode(w, img)
}

// RenderBytes renders fig and returns the PNG file contents.
func RenderBytes(fig *plot.Figure, opts Options) ([]byte, error) {
	var b bytes.Buffer
	if err := Render(&b, fig, opts); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
