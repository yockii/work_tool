package img2pdf

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

// tiltedLines 合成“扫描件”：白底上若干条略微倾斜的 1px 黑线（模拟表格线）。
func tiltedLines(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for y0 := 100; y0 < h-100; y0 += 97 {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y0+x/100, color.RGBA{0, 0, 0, 255}) // 每 100px 下沉 1px
		}
	}
	return img
}

// TestDownscaleKeepsThinLines 大幅缩小（3500→800）后，倾斜的细线沿途都
// 必须仍然可见：ApproxBiLinear 只采样 2×2 源像素，会把这类线拆成虚线
// （用户反馈“缩略图表格不齐”）。
func TestDownscaleKeepsThinLines(t *testing.T) {
	const w, h = 3500, 2400
	small := downscale(tiltedLines(w, h), 800)
	sx := float64(small.Bounds().Dx()) / w
	sy := float64(small.Bounds().Dy()) / h
	for y0 := 100; y0 < h-100; y0 += 97 {
		for x := 20; x < w-20; x += 7 {
			cx, cy := int(float64(x)*sx), int(float64(y0+x/100)*sy)
			darkest := 255
			for dy := -2; dy <= 2; dy++ { // 线落在 ±2 行内
				if v := int(small.RGBAAt(cx, cy+dy).R); v < darkest {
					darkest = v
				}
			}
			if darkest > 235 { // 1px 黑线缩到 0.23 倍约暗 ~55 级；几乎全白即为断线
				t.Fatalf("细线在 (%d,%d) 处断开（最暗 %d）", cx, cy, darkest)
			}
		}
	}
}

// TestResultViewZeroZoom 结果视图的缩放为零值（未初始化）时也必须画出图：
// 修复前编辑器创建时漏设 vzoom，结果图被画成 0×0，大图一片空白。
func TestResultViewZeroZoom(t *testing.T) {
	src := tiltedLines(1600, 1100)
	p := newPage()
	p.items = append(p.items, &item{id: 1, name: "scan.png", small: downscale(src, 800)})
	pw := &imageEditor{page: p, itemID: 1, title: "scan.png", zoom: 1} // 故意不设 vzoom
	pw.resultImg = src

	if ui.Render(pw.view, 824, 952, 1) == nil {
		t.Fatal("渲染结果为空")
	}
	if pw.viewBuf == nil {
		t.Fatal("结果视图未合成")
	}
	opaque := 0
	for i := 3; i < len(pw.viewBuf.Pix); i += 4 {
		if pw.viewBuf.Pix[i] != 0 {
			opaque++
		}
	}
	if opaque < len(pw.viewBuf.Pix)/4/3 {
		t.Fatalf("结果视图几乎是空白：不透明像素 %d", opaque)
	}
}
