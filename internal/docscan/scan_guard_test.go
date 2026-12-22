package docscan

import (
	"image"
	"image/color"
	"testing"
)

// minSideDIP 校验四角无退化边（与 quadPlausible 同规）。
func minSideOK(q [4]image.Point, w, h int) bool {
	minSide := float64(min(w, h)) * 0.20
	for i := 0; i < 4; i++ {
		a, b := q[i], q[(i+1)%4]
		dx, dy := float64(a.X-b.X), float64(a.Y-b.Y)
		if dx*dx+dy*dy < minSide*minSide {
			return false
		}
	}
	return true
}

// TestDetectScanScenes 扫描件场景（背景与纸张亮度接近、无桌面）下，
// 检测要么明确失败（不矫正=正确行为），要么给出无退化边的四角——
// 决不能像修复前那样返回两角重合的三角形还 ok=true（会导致所有
// 扫描件被同一类形变矫正，用户实测报障）。
func TestDetectScanScenes(t *testing.T) {
	cases := []struct {
		name string
		desk [3]uint8
	}{
		{"白底白纸", [3]uint8{250, 250, 250}},
		{"灰底", [3]uint8{205, 205, 205}},
	}
	for _, tc := range cases {
		img, want := synthSceneDesk(800, 600,
			[4]image.Point{{50, 40}, {750, 40}, {750, 560}, {50, 560}},
			700, 520, false, tc.desk)
		q, ok := Detect(img)
		if !ok {
			continue // 检测失败=不矫正=正确行为
		}
		if !minSideOK(q, 800, 600) {
			t.Fatalf("%s: 检测返回退化四角 %v（期望纸 %v）", tc.name, q, want)
		}
	}
	// 无边框扫描件（纸铺满整图）：mask 覆盖近全图，必须失败或非退化
	imgB, _ := synthSceneDesk(800, 600,
		[4]image.Point{{0, 0}, {800, 0}, {800, 600}, {0, 600}},
		800, 600, false, [3]uint8{250, 250, 250})
	if q, ok := Detect(imgB); ok && !minSideOK(q, 800, 600) {
		t.Fatalf("无边框扫描件返回退化四角 %v", q)
	}
}

// TestRectifyIdentity 四角=整图矩形时矫正应为恒等（±2 量化误差）。
// 曾因 16 位差阈值误判过恒等性，阈值按 8 位差计。
func TestRectifyIdentity(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 128, 255})
		}
	}
	quad := [4]image.Point{{0, 0}, {400, 0}, {400, 300}, {0, 300}}
	out := Rectify(img, quad, 400, 300)
	bad := 0
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			r1, g1, b1, _ := img.At(x, y).RGBA()
			r2, g2, b2, _ := out.At(x, y).RGBA()
			d := absdiff8(r1, r2) + absdiff8(g1, g2) + absdiff8(b1, b2)
			if d > 6 { // 双线性重采样量化容差（8 位差 ≤2/通道）
				bad++
			}
		}
	}
	if bad > 120000/100 { // 1% 以上像素超容差才算破坏恒等
		t.Fatalf("整图四角矫正不恒等：超容差像素 %d", bad)
	}
}

func absdiff8(a, b uint32) uint32 {
	a, b = a>>8, b>>8
	if a > b {
		return a - b
	}
	return b - a
}
