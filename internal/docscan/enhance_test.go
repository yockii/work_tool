package docscan

import (
	"image"
	"image/color"
	"testing"
)

// bleedSample 造一张扫描件：偏灰的纸、黑字、背面透过来的浅灰镜像字、红章、浅蓝表格线。
func bleedSample() *image.RGBA {
	const w, h = 600, 400
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := uint8(232 - x/60) // 纸面略有渐变
			img.SetRGBA(x, y, color.RGBA{p, p, p - 6, 255})
		}
	}
	rect := func(x0, y0, x1, y1 int, c color.RGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetRGBA(x, y, c)
			}
		}
	}
	mul := func(x0, y0, x1, y1 int, f float64) { // 透字：纸色按比例变暗
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				c := img.RGBAAt(x, y)
				img.SetRGBA(x, y, color.RGBA{uint8(float64(c.R) * f), uint8(float64(c.G) * f), uint8(float64(c.B) * f), 255})
			}
		}
	}
	for i := 0; i < 8; i++ { // 背面透字：一行行浅灰横条
		mul(300, 40+i*40, 560, 52+i*40, 0.86)
	}
	for i := 0; i < 8; i++ { // 正面黑字
		rect(40, 40+i*40, 280, 50+i*40, color.RGBA{35, 35, 40, 255})
	}
	rect(40, 360, 560, 362, color.RGBA{150, 185, 230, 255}) // 浅蓝表格线
	rect(420, 300, 500, 350, color.RGBA{205, 50, 50, 255})  // 红章
	return img
}

// 压白要去掉背面透过来的浅灰字，同时保留正面文字、红章与浅蓝表格线。
func TestEnhanceRemovesShowThrough(t *testing.T) {
	e := Enhance(bleedSample())
	lum := func(c color.RGBA) float64 { return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B) }
	if c := e.RGBAAt(320, 45); lum(c) < 250 {
		t.Errorf("透字应压成白: %v", c)
	}
	if c := e.RGBAAt(200, 20); lum(c) < 250 {
		t.Errorf("纸面应为白: %v", c)
	}
	if c := e.RGBAAt(100, 45); lum(c) > 80 {
		t.Errorf("正面文字应保持深色: %v", c)
	}
	if c := e.RGBAAt(450, 320); int(c.R)-int(c.G) < 80 {
		t.Errorf("红章应保持红色: %v", c)
	}
	if c := e.RGBAAt(200, 361); int(c.B)-int(c.R) < 50 {
		t.Errorf("浅蓝表格线应保留: %v", c)
	}
}
