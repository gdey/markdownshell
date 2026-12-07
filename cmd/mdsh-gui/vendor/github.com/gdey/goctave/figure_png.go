//go:build !goctave_nopng

// PNG output. Build with -tags goctave_nopng to leave the PNG renderer and
// its embedded fonts out of the binary: FigurePNG then fails with "PNG
// rendering is not available in this build", and the PNG methods of Figure
// do not exist.

package goctave

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/gdey/goctave/plot/png"
)

// PNGOption configures Figure.PNG and Figure.WritePNG.
type PNGOption func(*pngConfig)

type pngConfig struct {
	png.Options
	maxBytes int64
}

// PNGTheme selects the light or dark theme.
func PNGTheme(t Theme) PNGOption {
	return func(o *pngConfig) {
		if t == ThemeDark {
			o.Theme = png.ThemeDark
		} else {
			o.Theme = png.ThemeLight
		}
	}
}

// PNGSize overrides the figure size in (unscaled) pixels; a non-positive
// value keeps the figure's own width or height. The image measures
// width*scale by height*scale device pixels, see PNGScale.
func PNGSize(width, height float64) PNGOption {
	return func(o *pngConfig) { o.Width, o.Height = width, height }
}

// PNGScale sets the device pixel ratio. The default is 2, which gives
// crisp images on high-density displays; 1 gives an image of exactly the
// figure size.
func PNGScale(scale float64) PNGOption { return func(o *pngConfig) { o.Scale = scale } }

// PNGTransparent leaves the figure background transparent so the page
// shows through.
func PNGTransparent() PNGOption { return func(o *pngConfig) { o.Transparent = true } }

// PNGFonts replaces the embedded fonts by the given TrueType or OpenType
// fonts; a nil slice keeps the default for that weight.
func PNGFonts(regular, bold []byte) PNGOption {
	return func(o *pngConfig) { o.FontRegular, o.FontBold = regular, bold }
}

// PNGMaxPixels overrides the largest number of device pixels the image
// may have (default png.DefaultMaxPixels); larger images fail with
// ErrFigureTooLarge.
func PNGMaxPixels(n int) PNGOption { return func(o *pngConfig) { o.MaxPixels = n } }

// PNGMaxBytes limits the size of the encoded file; a larger image fails
// with ErrFigureTooLarge. n <= 0 means no limit, which is the default.
func PNGMaxBytes(n int64) PNGOption { return func(o *pngConfig) { o.maxBytes = n } }

// PNG renders the figure as a PNG image with the same look as SVG, using
// fonts embedded in the program. It fails with ErrFigureTooLarge when the
// image would exceed the pixel or byte limit.
func (f *Figure) PNG(opts ...PNGOption) ([]byte, error) {
	return f.PNGContext(context.Background(), opts...)
}

// PNGContext is PNG under a context: rendering stops with the context's
// error when ctx is cancelled or its deadline passes.
func (f *Figure) PNGContext(ctx context.Context, opts ...PNGOption) ([]byte, error) {
	if f == nil || f.model == nil {
		return nil, errors.New("goctave: nil figure")
	}
	var o pngConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	var buf bytes.Buffer
	if err := png.RenderContext(ctx, &buf, f.model, o.Options); err != nil {
		var se *png.SizeError
		if errors.As(err, &se) {
			return nil, ErrFigureTooLarge
		}
		return nil, err
	}
	if o.maxBytes > 0 && int64(buf.Len()) > o.maxBytes {
		return nil, ErrFigureTooLarge
	}
	return buf.Bytes(), nil
}

// WritePNG renders the figure as a PNG image to w. Nothing is written when
// rendering fails.
func (f *Figure) WritePNG(w io.Writer, opts ...PNGOption) error {
	return f.WritePNGContext(context.Background(), w, opts...)
}

// WritePNGContext is WritePNG under a context, see PNGContext.
func (f *Figure) WritePNGContext(ctx context.Context, w io.Writer, opts ...PNGOption) error {
	b, err := f.PNGContext(ctx, opts...)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// renderPNG has the signature of the PNG hook of RunBlock: it renders f
// with the given theme and fails with ErrFigureTooLarge when the encoded
// image exceeds maxBytes (> 0).
func renderPNG(ctx context.Context, f *Figure, theme Theme, maxBytes int64) ([]byte, error) {
	return f.PNGContext(ctx, PNGTheme(theme), PNGMaxBytes(maxBytes))
}

func init() { pngRender = renderPNG }
