package screenshot

import (
	"errors"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// 标注的绘制。预览（缩放后的舞台）与导出（原尺寸）走同一个函数：标注在原图上的
// 坐标经 view 映射到位图坐标，所以任何缩放下线条与文字都清晰。
// 线条的抗锯齿用距离场：像素中心到线条边缘的距离换算成 0..1 的覆盖率。

// view 是原图坐标到位图坐标的映射：先乘 Scale，再加偏移。
type view struct {
	Scale float64
	OX    float64
	OY    float64
}

var identityView = view{Scale: 1}

func (v view) pt(x, y float64) (float64, float64) {
	return x*v.Scale + v.OX, y*v.Scale + v.OY
}

func (v view) rect(r image.Rectangle) (x0, y0, x1, y1 float64) {
	x0, y0 = v.pt(float64(r.Min.X), float64(r.Min.Y))
	x1, y1 = v.pt(float64(r.Max.X), float64(r.Max.Y))
	return x0, y0, x1, y1
}

// 预设的颜色、线宽、字号与马赛克块大小（与界面上的一致）。
var (
	paletteHex = []string{"#E03E36", "#F58A1F", "#1FA75E", "#2F7CF6", "#171717", "#FFFFFF"}
	palette    = []color.RGBA{{0xE0, 0x3E, 0x36, 255}, {0xF5, 0x8A, 0x1F, 255}, {0x1F, 0xA7, 0x5E, 255},
		{0x2F, 0x7C, 0xF6, 255}, {0x17, 0x17, 0x17, 255}, {0xFF, 0xFF, 0xFF, 255}}
	paletteNames = []string{"红", "橙", "绿", "蓝", "黑", "白"}
	widths       = []int{2, 4, 8}
	widthNames   = []string{"细", "中", "粗"}
	fontSizes    = []int{18, 28, 44}
	fontNames    = []string{"小", "中", "大"}
	mosaicBlocks = []int{8, 14, 22}
)

// hexColor 解析 #RRGGBB；解析不了用预设的第一个颜色。
func hexColor(s string) color.RGBA {
	if len(s) == 7 && s[0] == '#' {
		var rgb [3]uint8
		for i := range rgb {
			if hi, ok := hexDigit(s[1+i*2]); ok {
				if lo, ok2 := hexDigit(s[2+i*2]); ok2 {
					rgb[i] = hi<<4 | lo
					continue
				}
			}
			return palette[0]
		}
		return color.RGBA{rgb[0], rgb[1], rgb[2], 255}
	}
	return palette[0]
}

func hexDigit(c byte) (uint8, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func toHex(c color.RGBA) string {
	const digits = "0123456789ABCDEF"
	buf := []byte{'#', 0, 0, 0, 0, 0, 0}
	for i, v := range []uint8{c.R, c.G, c.B} {
		buf[1+i*2], buf[2+i*2] = digits[v>>4], digits[v&15]
	}
	return string(buf)
}

// drawShapes 把标注画到 dst 上。
func drawShapes(dst *image.RGBA, shapes []shape, v view) {
	for _, s := range shapes {
		drawShape(dst, s, v)
	}
}

func drawShape(dst *image.RGBA, s shape, v view) {
	c := hexColor(s.Color)
	x0, y0, x1, y1 := v.rect(s.rect())
	switch s.Kind {
	case shapeRect:
		strokeBox(dst, x0, y0, x1, y1, float64(s.Width)*v.Scale, c)
	case shapeEllipse:
		strokeEllipse(dst, x0, y0, x1, y1, float64(s.Width)*v.Scale, c)
	case shapeArrow:
		ax, ay := v.pt(float64(s.A[0]), float64(s.A[1]))
		bx, by := v.pt(float64(s.B[0]), float64(s.B[1]))
		drawArrow(dst, ax, ay, bx, by, float64(s.Width)*v.Scale, c)
	case shapeText:
		ax, ay := v.pt(float64(s.A[0]), float64(s.A[1]))
		_ = drawText(dst, s.Text, ax, ay, float64(s.Size)*v.Scale, c) // 没有字体时文字不显示
	case shapeMosaic:
		r := image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1)), int(math.Ceil(y1)))
		pixelate(dst, r, max(2, int(math.Round(float64(s.Blk)*v.Scale))))
	}
}

// blend 把颜色 c 按覆盖率 a 盖到 dst 的一个像素上（dst 是预乘 alpha，按 over 合成）。
func blend(dst *image.RGBA, x, y int, c color.RGBA, a float64) {
	if x < 0 || y < 0 || x >= dst.Rect.Dx() || y >= dst.Rect.Dy() || a <= 0 {
		return
	}
	if a > 1 {
		a = 1
	}
	i := y*dst.Stride + x*4
	for k, cv := range []uint8{c.R, c.G, c.B} {
		dst.Pix[i+k] = uint8(float64(cv)*a + float64(dst.Pix[i+k])*(1-a) + 0.5)
	}
	dst.Pix[i+3] = uint8(255*a + float64(dst.Pix[i+3])*(1-a) + 0.5)
}

// coverage 把像素中心到图形边缘的距离换成覆盖率：边缘跨过一个像素，抗锯齿。
func coverage(dist, half float64) float64 {
	return math.Min(1, math.Max(0, half+0.5-dist))
}

// strokeLine 画圆头的粗线段。
func strokeLine(dst *image.RGBA, x0, y0, x1, y1, width float64, c color.RGBA) {
	half := width / 2
	px0, py0 := int(math.Floor(math.Min(x0, x1)-half-1)), int(math.Floor(math.Min(y0, y1)-half-1))
	px1, py1 := int(math.Ceil(math.Max(x0, x1)+half+1)), int(math.Ceil(math.Max(y0, y1)+half+1))
	for py := py0; py <= py1; py++ {
		for px := px0; px <= px1; px++ {
			blend(dst, px, py, c, coverage(distSeg(float64(px)+0.5, float64(py)+0.5, x0, y0, x1, y1), half))
		}
	}
}

// distSeg 是点到线段的最短距离。
func distSeg(px, py, x0, y0, x1, y1 float64) float64 {
	dx, dy := x1-x0, y1-y0
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-x0, py-y0)
	}
	t := ((px-x0)*dx + (py-y0)*dy) / l2
	t = math.Min(1, math.Max(0, t))
	return math.Hypot(px-(x0+t*dx), py-(y0+t*dy))
}

// strokeBox 画矩形边框。
func strokeBox(dst *image.RGBA, x0, y0, x1, y1, width float64, c color.RGBA) {
	half := width / 2
	cx, cy, hw, hh := (x0+x1)/2, (y0+y1)/2, (x1-x0)/2, (y1-y0)/2
	if hw <= 0 || hh <= 0 {
		return
	}
	for py := int(math.Floor(y0 - half - 1)); py <= int(math.Ceil(y1+half+1)); py++ {
		for px := int(math.Floor(x0 - half - 1)); px <= int(math.Ceil(x1+half+1)); px++ {
			dx := math.Abs(float64(px)+0.5-cx) - hw
			dy := math.Abs(float64(py)+0.5-cy) - hh
			blend(dst, px, py, c, coverage(math.Abs(math.Max(dx, dy)), half))
		}
	}
}

// strokeEllipse 画椭圆边框。
func strokeEllipse(dst *image.RGBA, x0, y0, x1, y1, width float64, c color.RGBA) {
	half := width / 2
	cx, cy := (x0+x1)/2, (y0+y1)/2
	rx, ry := math.Max(1, (x1-x0)/2), math.Max(1, (y1-y0)/2)
	for py := int(math.Floor(y0 - half - 1)); py <= int(math.Ceil(y1+half+1)); py++ {
		for px := int(math.Floor(x0 - half - 1)); px <= int(math.Ceil(x1+half+1)); px++ {
			f := math.Hypot((float64(px)+0.5-cx)/rx, (float64(py)+0.5-cy)/ry)
			blend(dst, px, py, c, coverage(math.Abs(f-1)*math.Min(rx, ry), half))
		}
	}
}

// drawArrow 画从 (x0,y0) 指向 (x1,y1) 的箭头：一条线加一个实心三角。
func drawArrow(dst *image.RGBA, x0, y0, x1, y1, width float64, c color.RGBA) {
	dx, dy := x1-x0, y1-y0
	l := math.Hypot(dx, dy)
	if l < 1 {
		return
	}
	ux, uy := dx/l, dy/l
	headLen := math.Min(l, math.Max(4*width, 10))
	headW := headLen * 0.6
	ex, ey := x1-ux*headLen*0.8, y1-uy*headLen*0.8
	strokeLine(dst, x0, y0, ex, ey, width, c)
	// 三角形三个顶点：尖端与两侧的底角
	tx, ty := x1, y1
	b1x, b1y := x1-ux*headLen-uy*headW/2, y1-uy*headLen+ux*headW/2
	b2x, b2y := x1-ux*headLen+uy*headW/2, y1-uy*headLen-ux*headW/2
	px0 := int(math.Floor(math.Min(tx, math.Min(b1x, b2x)) - 1))
	py0 := int(math.Floor(math.Min(ty, math.Min(b1y, b2y)) - 1))
	px1 := int(math.Ceil(math.Max(tx, math.Max(b1x, b2x)) + 1))
	py1 := int(math.Ceil(math.Max(ty, math.Max(b1y, b2y)) + 1))
	for py := py0; py <= py1; py++ {
		for px := px0; px <= px1; px++ {
			x, y := float64(px)+0.5, float64(py)+0.5
			d := math.Min(edgeDist(x, y, b1x, b1y, b2x, b2y, tx, ty),
				math.Min(edgeDist(x, y, b2x, b2y, tx, ty, b1x, b1y), edgeDist(x, y, tx, ty, b1x, b1y, b2x, b2y)))
			blend(dst, px, py, c, math.Min(1, math.Max(0, d+0.5)))
		}
	}
}

// edgeDist 是点到三角形一条边的有符号距离（边从 a 到 b，i 是对面那个顶点）：
// 与 i 同一侧为正。
func edgeDist(x, y, ax, ay, bx, by, ix, iy float64) float64 {
	l := math.Hypot(bx-ax, by-ay)
	if l == 0 {
		return 0
	}
	d := ((bx-ax)*(y-ay) - (by-ay)*(x-ax)) / l
	if (bx-ax)*(iy-ay)-(by-ay)*(ix-ax) < 0 {
		d = -d
	}
	return d
}

// pixelate 把 dst 上的一块区域打码：每 block×block 像素取平均色填满。
func pixelate(dst *image.RGBA, r image.Rectangle, block int) {
	r = r.Intersect(dst.Bounds())
	if r.Empty() {
		return
	}
	for by := r.Min.Y; by < r.Max.Y; by += block {
		for bx := r.Min.X; bx < r.Max.X; bx += block {
			var sum [4]int
			n := 0
			for y := by; y < min(by+block, r.Max.Y); y++ {
				for x := bx; x < min(bx+block, r.Max.X); x++ {
					i := y*dst.Stride + x*4
					sum[0], sum[1], sum[2], sum[3] = sum[0]+int(dst.Pix[i]), sum[1]+int(dst.Pix[i+1]),
						sum[2]+int(dst.Pix[i+2]), sum[3]+int(dst.Pix[i+3])
					n++
				}
			}
			avg := [4]uint8{uint8(sum[0] / n), uint8(sum[1] / n), uint8(sum[2] / n), uint8(sum[3] / n)}
			for y := by; y < min(by+block, r.Max.Y); y++ {
				for x := bx; x < min(bx+block, r.Max.X); x++ {
					i := y*dst.Stride + x*4
					dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = avg[0], avg[1], avg[2], avg[3]
				}
			}
		}
	}
}

// exportImage 返回原图加上标注后的副本（不含标注时就是原图的副本）。
func exportImage(img *image.RGBA, shapes []shape, withShapes bool) *image.RGBA {
	out := cloneRGBA(img)
	if withShapes {
		drawShapes(out, shapes, identityView)
	}
	return out
}

// 文字标注用的字体：系统自带的微软雅黑，没有就退到宋体、黑体。用到时才加载一次。
var (
	fontOnce sync.Once
	sysFont  *opentype.Font
	fontErr  error
	// fontsDir 是字体文件所在目录；测试可改。
	fontsDir = func() string { return filepath.Join(os.Getenv("WINDIR"), "Fonts") }
)

var fontCandidates = []string{"msyh.ttc", "msyh.ttf", "simsun.ttc", "simhei.ttf"}

var errNoFont = errors.New("找不到可用的字体")

func loadFont() (*opentype.Font, error) {
	fontOnce.Do(func() {
		fontErr = errNoFont
		for _, name := range fontCandidates {
			data, err := os.ReadFile(filepath.Join(fontsDir(), name))
			if err != nil {
				continue
			}
			if coll, err := opentype.ParseCollection(data); err == nil && coll.NumFonts() > 0 {
				sysFont, fontErr = coll.Font(0)
			} else if f, err := opentype.Parse(data); err == nil {
				sysFont, fontErr = f, nil
			}
			if fontErr == nil {
				return
			}
		}
	})
	return sysFont, fontErr
}

// textFace 取一个字号的字体面（字号就是像素）。Face 不能并发使用，每次新建。
func textFace(px float64) (font.Face, error) {
	f, err := loadFont()
	if err != nil {
		return nil, err
	}
	return opentype.NewFace(f, &opentype.FaceOptions{Size: px, DPI: 72, Hinting: font.HintingNone})
}

// measureText 返回一行文字的宽与高（像素）。
func measureText(s string, px float64) (w, h float64, err error) {
	face, err := textFace(px)
	if err != nil {
		return 0, 0, err
	}
	defer face.Close()
	d := font.Drawer{Face: face}
	return fixedToFloat(d.MeasureString(s)), fixedToFloat(face.Metrics().Height), nil
}

// drawText 在 (x, y)（文字框左上角）起画一行文字。
func drawText(dst *image.RGBA, s string, x, y, px float64, c color.RGBA) error {
	if s == "" || px <= 0 {
		return nil
	}
	face, err := textFace(px)
	if err != nil {
		return err
	}
	defer face.Close()
	baseline := y + fixedToFloat(face.Metrics().Ascent)
	d := font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: face,
		Dot: fixed.Point26_6{X: fixed.Int26_6(x * 64), Y: fixed.Int26_6(baseline * 64)}}
	d.DrawString(s)
	return nil
}

func fixedToFloat(v fixed.Int26_6) float64 { return float64(v) / 64 }

// textBoxRect 算出一条文字标注占的矩形（原图坐标），B 由文字宽度决定。
func textBoxRect(s shape) image.Rectangle {
	w, h, err := measureText(s.Text, float64(max(s.Size, 1)))
	if err != nil {
		h = float64(max(s.Size, 1))
	}
	return image.Rect(s.A[0], s.A[1], s.A[0]+int(math.Ceil(w)), s.A[1]+int(math.Ceil(h)))
}
