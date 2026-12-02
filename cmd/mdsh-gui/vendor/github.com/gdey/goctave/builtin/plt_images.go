package builtin

// Plotting family: images (imagesc, image, imshow, pcolor) and contour
// lines.

import (
	"math"
	"strings"

	"github.com/gdey/goctave/interp"
	"github.com/gdey/goctave/plot"
	"github.com/gdey/goctave/value"
)

func pltRegisterImages(in *interp.Interp) {
	reg(in, pltImage, "imagesc", "image", "imshow", "pcolor")
	reg(in, pltContour, "contour")
}

// pltImgData is image data: an indexed / intensity matrix or true colour.
type pltImgData struct {
	rows, cols int
	c          [][]float64
	rgb        [][]plot.Color
	class      value.Class
}

// pltImgArg converts an M x N matrix or an M x N x 3 true-colour array.
func pltImgArg(v value.Value) (d pltImgData, ok bool) {
	a, isArr := v.(*value.Array)
	if !isArr || a.Class() == value.Char || a.IsComplex() {
		return d, false
	}
	if !a.Class().IsNumeric() && a.Class() != value.Logical {
		return d, false
	}
	dims := a.Dims()
	d.class = a.Class()
	data := a.Float64s()
	switch {
	case len(dims) == 2:
		m := pltMat{r: dims[0], c: dims[1], d: data}
		d.rows, d.cols, d.c = m.r, m.c, pltRows(m)
		return d, true
	case len(dims) == 3 && dims[2] == 3:
		d.rows, d.cols = dims[0], dims[1]
		scale := 1.0
		switch d.class {
		case value.UInt8:
			scale = 1.0 / 255
		case value.UInt16:
			scale = 1.0 / 65535
		}
		n := d.rows * d.cols
		clamp := func(x float64) float64 {
			if math.IsNaN(x) {
				return 0
			}
			return math.Max(0, math.Min(1, x*scale))
		}
		d.rgb = make([][]plot.Color, d.rows)
		for i := range d.rgb {
			d.rgb[i] = make([]plot.Color, d.cols)
			for j := range d.rgb[i] {
				k := j*d.rows + i
				d.rgb[i][j] = plot.RGB(clamp(data[k]), clamp(data[n+k]), clamp(data[2*n+k]))
			}
		}
		return d, true
	}
	return d, false
}

// pltEnds returns the first and last element of a coordinate vector.
func pltEnds(m pltMat) [2]float64 {
	return [2]float64{m.d[0], m.d[m.n()-1]}
}

// pltImage implements imagesc, image, imshow and pcolor:
//
//	imagesc(C)  imagesc(x, y, C)  imagesc(..., [lo hi])
//	image(C)    image(x, y, C)    (C may be M x N x 3 true colour)
//	imshow(I)   imshow(I, [lo hi])  imshow(I, [])  imshow(I, map)
//	pcolor(C)   pcolor(X, Y, C)   (drawn as an image with y pointing up)
func pltImage(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	var nums []value.Value
	for len(args) > 0 && !value.IsString(args[0]) {
		nums = append(nums, args[0])
		args = args[1:]
	}
	if len(nums) == 0 {
		return nil, c.InvalidCall()
	}
	var xv, yv, lim *pltMat
	var cv value.Value
	getMat := func(v value.Value) (*pltMat, bool) {
		m, ok := pltNum(v)
		return &m, ok && m.im == nil
	}
	var ok1, ok2, ok3 bool = true, true, true
	switch {
	case c.Name == "imshow":
		cv = nums[0]
		if len(nums) == 2 {
			lim, ok1 = getMat(nums[1])
		} else if len(nums) > 2 {
			return nil, c.InvalidCall()
		}
	case len(nums) == 1:
		cv = nums[0]
	case len(nums) == 2:
		cv = nums[0]
		lim, ok1 = getMat(nums[1])
	case len(nums) == 3 || len(nums) == 4:
		xv, ok1 = getMat(nums[0])
		yv, ok2 = getMat(nums[1])
		cv = nums[2]
		if len(nums) == 4 {
			lim, ok3 = getMat(nums[3])
		}
	default:
		return nil, c.InvalidCall()
	}
	if !ok1 || !ok2 || !ok3 {
		return nil, c.Errorf("X, Y and LIMITS must be real numeric arrays")
	}
	img, ok := pltImgArg(cv)
	if !ok {
		return nil, c.Errorf("IMG must be a numeric M x N matrix or M x N x 3 array")
	}
	if img.rows == 0 || img.cols == 0 {
		return nil, c.Errorf("IMG must not be empty")
	}
	var cmap []plot.Color
	if c.Name == "imshow" && lim != nil && lim.c == 3 && lim.r > 1 {
		// imshow(I, map)
		cs, ok := pltColorsFromMat(*lim)
		if !ok {
			return nil, c.Errorf("invalid colormap MAP")
		}
		cmap, lim = cs, nil
	}
	if lim != nil && lim.n() != 2 && !(c.Name == "imshow" && lim.isEmpty()) {
		return nil, c.Errorf("LIMITS must be a 2-element vector")
	}
	if lim != nil && lim.n() == 2 && !(lim.d[0] < lim.d[1]) {
		return nil, c.Errorf("LIMITS(1) must be less than LIMITS(2)")
	}
	if len(args)%2 != 0 {
		return nil, c.Errorf("properties must appear followed by a value")
	}
	var im *plot.Image
	if img.rgb != nil {
		im = plot.NewImageRGB(img.rgb)
	} else {
		im = plot.NewImage(img.c)
	}
	if xv != nil && !xv.isEmpty() {
		im.XData = pltEnds(*xv)
	}
	if yv != nil && !yv.isEmpty() {
		im.YData = pltEnds(*yv)
	}
	ax.NewPlot()
	switch c.Name {
	case "imagesc":
		im.Scaled = true
		if lim != nil {
			ax.CLim, ax.CLimMode = [2]float64{lim.d[0], lim.d[1]}, plot.Manual
		}
		ax.SetAxisMode("ij")
		ax.SetAxisMode("tight")
	case "image":
		im.Scaled = false
		ax.SetAxisMode("ij")
		ax.SetAxisMode("tight")
	case "pcolor":
		im.Scaled = true
		ax.SetAxisMode("tight")
	case "imshow":
		im.Scaled = true
		if img.rgb == nil {
			if cmap != nil {
				im.Scaled = false
				// Indexed image: integer classes are 0-based.
				if img.class != value.Double && img.class != value.Single {
					for _, row := range im.C {
						for j := range row {
							row[j]++
						}
					}
				}
				ax.Colormap = cmap
			} else {
				ax.Colormap, _ = plot.Colormap("gray", 0)
				cl := [2]float64{0, 1}
				switch {
				case lim != nil && lim.n() == 2:
					cl = [2]float64{lim.d[0], lim.d[1]}
				case lim != nil: // imshow(I, []): the data range
					if lo, hi, ok := im.Range(); ok && lo < hi {
						cl = [2]float64{lo, hi}
					}
				case img.class == value.UInt8:
					cl = [2]float64{0, 255}
				case img.class == value.UInt16:
					cl = [2]float64{0, 65535}
				case img.class == value.Int16:
					cl = [2]float64{-32768, 32767}
				}
				ax.CLim, ax.CLimMode = cl, plot.Manual
			}
		}
		ax.SetAxisMode("ij")
		ax.SetAxisMode("image")
		ax.SetAxisMode("off")
	}
	if err := pltAdd(c, ax, im); err != nil {
		return nil, err
	}
	if err := pltSetPairs(c, im, args); err != nil {
		return nil, err
	}
	return pltRet(c, im), nil
}

// pltContour implements contour(Z), contour(X, Y, Z), contour(..., n),
// contour(..., levels) with an optional line format and property pairs.
// X and Y may be vectors or meshgrid matrices. [c, h] = contour(...)
// returns an empty contour matrix and the handle.
func pltContour(c *interp.Call) ([]value.Value, error) {
	ax, args := pltLeadingAxes(c, c.Args, 1)
	var nums []pltMat
	for len(args) > 0 && len(nums) < 4 {
		m, ok := pltNum(args[0])
		if !ok || m.im != nil {
			break
		}
		nums = append(nums, m)
		args = args[1:]
	}
	var x, y []float64
	var z, lv pltMat
	hasLv := false
	switch len(nums) {
	case 1:
		z = nums[0]
	case 2:
		z, lv, hasLv = nums[0], nums[1], true
	case 3:
		z = nums[2]
	case 4:
		z, lv, hasLv = nums[2], nums[3], true
	default:
		return nil, c.InvalidCall()
	}
	if z.r < 2 || z.c < 2 {
		return nil, c.Errorf("Z must be at least a 2x2 matrix")
	}
	if len(nums) >= 3 {
		xm, ym := nums[0], nums[1]
		switch {
		case xm.isVec() && xm.n() == z.c:
			x = xm.d
		case xm.r == z.r && xm.c == z.c:
			x = xm.row(0)
		default:
			return nil, c.Errorf("X, Y, and Z must have compatible dimensions")
		}
		switch {
		case ym.isVec() && ym.n() == z.r:
			y = ym.d
		case ym.r == z.r && ym.c == z.c:
			y = ym.col(0)
		default:
			return nil, c.Errorf("X, Y, and Z must have compatible dimensions")
		}
	}
	ct := plot.NewContour(x, y, pltRows(z))
	if hasLv {
		if lv.n() == 1 && lv.d[0] == math.Trunc(lv.d[0]) && lv.d[0] >= 1 {
			ct.NLevels = int(lv.d[0])
		} else if !lv.isEmpty() {
			ct.Levels = append([]float64(nil), lv.d...)
		}
	}
	if len(args) > 0 {
		if s, ok := pltStr(args[0]); ok && !plot.HasProperty(ct, strings.ToLower(s)) {
			sp, err := plot.ParseLineSpec(s)
			if err != nil {
				return nil, c.Errorf("invalid line specification \"%s\"", s)
			}
			if sp.HasColor {
				ct.Color = plot.Solid(sp.Color)
			}
			if sp.HasLineStyle {
				ct.LineStyle = sp.LineStyle
			}
			args = args[1:]
		}
	}
	if len(args)%2 != 0 {
		return nil, c.Errorf("properties must appear followed by a value")
	}
	ax.NewPlot()
	if err := pltAdd(c, ax, ct); err != nil {
		return nil, err
	}
	if err := pltSetPairs(c, ct, args); err != nil {
		return nil, err
	}
	h := num(c.Interp.Plots().Handle(ct))
	switch c.Nargout {
	case 0:
		return none(), nil
	case 1:
		return one(value.Zeros(value.Double, 2, 0)), nil
	}
	return []value.Value{value.Zeros(value.Double, 2, 0), h}, nil
}
