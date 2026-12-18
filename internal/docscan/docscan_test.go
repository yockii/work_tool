package docscan

import (
	"image"
	"image/color"
	"math/rand"
	"testing"
)

// synthScene 渲染一张“桌面上的纸”的合成照片（默认偏灰的木色桌面）。
func synthScene(w, h int, quad [4]image.Point, pw, ph int, noise bool) (*image.RGBA, [4]image.Point) {
	return synthSceneDesk(w, h, quad, pw, ph, noise, [3]uint8{150, 120, 90})
}

// synthSceneDesk 同 synthScene，桌面颜色可指定。
func synthSceneDesk(w, h int, quad [4]image.Point, pw, ph int, noise bool, desk [3]uint8) (*image.RGBA, [4]image.Point) {
	// canvas 像素 → 纸面 uv 的单应：canvas 四角处 = quad，纸面角 = (0,0)-(pw,ph)
	dstC := [4]vec{
		{float64(quad[0].X), float64(quad[0].Y)},
		{float64(quad[1].X), float64(quad[1].Y)},
		{float64(quad[2].X), float64(quad[2].Y)},
		{float64(quad[3].X), float64(quad[3].Y)},
	}
	srcC := [4]vec{{0, 0}, {float64(pw), 0}, {float64(pw), float64(ph)}, {0, float64(ph)}}
	H := homography(dstC, srcC)

	out := image.NewRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(42))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			u, v := applyH(H, float64(x), float64(y))
			var c color.RGBA
			switch {
			case u < 0 || v < 0 || u >= float64(pw) || v >= float64(ph):
				// 桌面：指定颜色 + 噪声
				n := 0.0
				if noise {
					n = (rng.Float64() - 0.5) * 40
				}
				c = color.RGBA{clamp8(float64(desk[0]) + n), clamp8(float64(desk[1]) + n),
					clamp8(float64(desk[2]) + n), 255}
			default:
				if v >= 100 && v < float64(ph)-100 && int(v)%80 < 26 {
					// 文字条：深灰
					c = color.RGBA{60, 60, 62, 255}
				} else {
					// 纸面：白
					n := 0.0
					if noise {
						n = (rng.Float64() - 0.5) * 8
					}
					c = color.RGBA{clamp8(232 + n), clamp8(230 + n), clamp8(226 + n), 255}
				}
			}
			out.SetRGBA(x, y, c)
		}
	}
	return out, quad
}

func clamp8(v float64) uint8 {
	switch {
	case v < 0:
		return 0
	case v > 255:
		return 255
	}
	return uint8(v)
}

func lumAt(img *image.RGBA, x, y int) int {
	i := (y-img.Bounds().Min.Y)*img.Stride + (x-img.Bounds().Min.X)*4
	p := img.Pix[i:]
	return (299*int(p[0]) + 587*int(p[1]) + 114*int(p[2])) / 1000
}

// TestDetect 检出的四角应接近真实纸张四角（容差 ~4%）。
func TestDetect(t *testing.T) {
	w, h := 1200, 900
	gt := [4]image.Point{{300, 150}, {950, 120}, {990, 760}, {260, 700}}
	scene, _ := synthScene(w, h, gt, 1000, 1100, true)

	got, ok := Detect(scene)
	if !ok {
		t.Fatal("未检出纸张四角")
	}
	tol := float64(max(w, h)) * 0.04
	for i := 0; i < 4; i++ {
		if d := dist(got[i], gt[i]); d > tol {
			t.Fatalf("第 %d 角偏差过大: got %v, want %v, dist %.1f > %.1f",
				i, got[i], gt[i], d, tol)
		}
	}
}

// TestRectify 用真实四角矫正后，输出四角应是纸面白色。
func TestRectify(t *testing.T) {
	gt := [4]image.Point{{300, 150}, {950, 120}, {990, 760}, {260, 700}}
	scene, _ := synthScene(1200, 900, gt, 1000, 1100, true)

	outW, outH := OutputSize(gt)
	out := Rectify(scene, gt, outW, outH)
	if out.Bounds().Dx() != outW || out.Bounds().Dy() != outH {
		t.Fatalf("输出尺寸异常: %v, want %dx%d", out.Bounds(), outW, outH)
	}
	for _, p := range [4]image.Point{
		{6, 6}, {outW - 7, 6}, {outW - 7, outH - 7}, {6, outH - 7},
	} {
		if lumAt(out, p.X, p.Y) < 190 {
			t.Fatalf("输出角点 (%d,%d) 亮度 %d，应为纸面白色", p.X, p.Y, lumAt(out, p.X, p.Y))
		}
	}
}

// TestEnhance 灰纸应被压白，文字条保持深色。
func TestEnhance(t *testing.T) {
	gt := [4]image.Point{{300, 150}, {950, 120}, {990, 760}, {260, 700}}
	scene, _ := synthScene(1200, 900, gt, 1000, 1100, false)
	out := Rectify(scene, gt, 1000, 1100)
	enhanced := Enhance(out)

	// 纸面采样点（避开文字条 v∈[100,ph-100) 的条纹区）
	for _, p := range [4]image.Point{{500, 40}, {40, 550}, {960, 550}, {500, 1060}} {
		if lumAt(enhanced, p.X, p.Y) < 238 {
			t.Fatalf("增强后纸面 (%d,%d) 亮度 %d，应压白 ≥238", p.X, p.Y, lumAt(enhanced, p.X, p.Y))
		}
	}
	// 文字条：v∈[160,186)（80 取模），取中间 y=170
	if lumAt(enhanced, 500, 170) > 140 {
		t.Fatalf("增强后文字条亮度 %d，应保持深色", lumAt(enhanced, 500, 170))
	}
}

// TestDetectBrightDesk 浅色偏色桌面（亮度接近纸张）：单靠亮度分不开，
// 依赖饱和度维度把纸从木纹桌面上分离出来（用户实测翻车的场景）。
func TestDetectBrightDesk(t *testing.T) {
	w, h := 1200, 900
	gt := [4]image.Point{{300, 150}, {950, 120}, {990, 760}, {260, 700}}
	scene, _ := synthSceneDesk(w, h, gt, 1000, 1100, true, [3]uint8{215, 190, 155})

	got, ok := Detect(scene)
	if !ok {
		t.Fatal("浅色桌面上未检出纸张四角")
	}
	tol := float64(max(w, h)) * 0.04
	for i := 0; i < 4; i++ {
		if d := dist(got[i], gt[i]); d > tol {
			t.Fatalf("第 %d 角偏差过大: got %v, want %v, dist %.1f > %.1f",
				i, got[i], gt[i], d, tol)
		}
	}
}

// TestDetectRejectsPaperless 场景里纸张占比过小时应判定检测失败。
func TestDetectRejectsPaperless(t *testing.T) {
	// 1200×900 里放一张极小的纸（<15%）
	small := [4]image.Point{{560, 400}, {660, 390}, {665, 500}, {555, 505}}
	scene, _ := synthScene(1200, 900, small, 200, 220, true)
	if _, ok := Detect(scene); ok {
		t.Fatal("小纸张不应判定为成功")
	}
}
