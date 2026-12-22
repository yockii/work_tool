package app

import (
	"image"
	"image/color"
	"math"

	"github.com/egoist/mygo/ui"
)

// chipBitmap 生成工具卡片图标底座位图：88×88 像素（DIP 44×44 的 2x），
// 圆角矩形 + 对角渐变（accent → 同色系加深）。渐变这类矢量观感必须
// 位图合成（GPU 窗口矢量绘制不渲染，见 img2pdf 调整视图的教训）。
func chipBitmap(accent ui.Color) *ui.Bitmap {
	const size = 88
	const radius = 24 // ≈ DIP 12 的圆角
	const fade = 0.60 // 渐变末端的加深系数

	a := color.RGBA{R: accent.R, G: accent.G, B: accent.B, A: 255}
	lo := color.RGBA{
		R: uint8(float64(a.R) * fade),
		G: uint8(float64(a.G) * fade),
		B: uint8(float64(a.B) * fade),
		A: 255,
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			cov := roundedCoverage(float64(x)+0.5, float64(y)+0.5, size, size, radius)
			if cov <= 0 {
				continue
			}
			t := (float64(x) + float64(y)) / (2 * size) // 对角渐变
			i := img.PixOffset(x, y)
			img.Pix[i] = uint8(float64(a.R) + (float64(lo.R)-float64(a.R))*t)
			img.Pix[i+1] = uint8(float64(a.G) + (float64(lo.G)-float64(a.G))*t)
			img.Pix[i+2] = uint8(float64(a.B) + (float64(lo.B)-float64(a.B))*t)
			img.Pix[i+3] = uint8(255 * cov)
		}
	}
	return ui.NewBitmap(img)
}

// chipBmp 取（并缓存）某个点缀色的渐变底座位图。
func (a *App) chipBmp(accent ui.Color) *ui.Bitmap {
	if a.chips == nil {
		a.chips = map[ui.Color]*ui.Bitmap{}
	}
	if b, ok := a.chips[accent]; ok {
		return b
	}
	b := chipBitmap(accent)
	a.chips[accent] = b
	return b
}

// roundedCoverage 返回点 (px,py) 对圆角矩形的覆盖率（0–1，边缘平滑抗锯齿）。
func roundedCoverage(px, py, w, h, r float64) float64 {
	qx := math.Abs(px-w/2) - (w/2 - r)
	qy := math.Abs(py-h/2) - (h/2 - r)
	d := min(max(qx, qy), 0) + math.Hypot(max(qx, 0), max(qy, 0)) - r
	return max(0, min(1, 0.5-d))
}
