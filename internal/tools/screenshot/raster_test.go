package screenshot

import (
	"image"
	"image/color"
	"math"
	"os"
	"testing"
)

func white(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 255, 255, 255, 255
	}
	return img
}

func px(img *image.RGBA, x, y int) [3]uint8 {
	i := y*img.Stride + x*4
	return [3]uint8{img.Pix[i], img.Pix[i+1], img.Pix[i+2]}
}

var red = [3]uint8{0xE0, 0x3E, 0x36}

// nearly 报告一个像素的红蓝灰度是否落在两种颜色的按比例混合上。
func mixed(a, b [3]uint8, got [3]uint8) float64 { // 返回 got 中 a 所占的比例
	num, den := 0.0, 0.0
	for k := range a {
		num += float64(int(got[k])-int(b[k])) * float64(int(a[k])-int(b[k]))
		den += math.Pow(float64(int(a[k])-int(b[k])), 2)
	}
	return num / den
}

func TestHexColor(t *testing.T) {
	if c := hexColor("#2F7CF6"); c.R != 0x2F || c.G != 0x7C || c.B != 0xF6 || c.A != 255 {
		t.Fatalf("解析：%v", c)
	}
	if c := hexColor("red"); c != palette[0] {
		t.Fatalf("解析不了应用默认色：%v", c)
	}
	if s := toHex(color.RGBA{R: 1, G: 2, B: 3, A: 255}); s != "#010203" {
		t.Fatalf("toHex：%q", s)
	}
	for i, hex := range paletteHex {
		if c := hexColor(hex); c.R != palette[i].R || c.G != palette[i].G || c.B != palette[i].B {
			t.Errorf("预设 %s 与颜色不一致：%v", hex, c)
		}
	}
}

func TestDrawShapesAtIdentity(t *testing.T) {
	img := white(60, 60)
	drawShapes(img, []shape{
		{Kind: shapeRect, A: [2]int{10, 10}, B: [2]int{30, 30}, Color: "#E03E36", Width: 2},
		{Kind: shapeEllipse, A: [2]int{40, 5}, B: [2]int{56, 19}, Color: "#E03E36", Width: 2},
		{Kind: shapeArrow, A: [2]int{5, 45}, B: [2]int{30, 50}, Color: "#E03E36", Width: 2},
	}, identityView)
	whitePx := [3]uint8{255, 255, 255}
	// 矩形：边线上的像素是红色，里面与外面是白色
	if got := px(img, 10, 20); got != red {
		t.Errorf("矩形左边线上应全是红色：%v", got)
	}
	if got := px(img, 30, 20); got != red {
		t.Errorf("矩形右边线上应全是红色：%v", got)
	}
	if got := px(img, 20, 20); got != whitePx {
		t.Errorf("矩形内部应是白色：%v", got)
	}
	if got := px(img, 32, 20); got != whitePx {
		t.Errorf("矩形外面应是白色：%v", got)
	}
	// 椭圆：顶点与中心
	if got := px(img, 48, 5); mixed(red, whitePx, got) < 0.4 {
		t.Errorf("椭圆顶点处应有较多红色：%v（占比 %.2f）", got, mixed(red, whitePx, got))
	}
	if got := px(img, 48, 12); got != whitePx {
		t.Errorf("椭圆内部应是白色：%v", got)
	}
	// 箭头：线上、箭头底边中心（尖端处三角形宽度为零，只会有部分覆盖）
	if got := px(img, 10, 46); mixed(red, whitePx, got) < 0.9 {
		t.Errorf("箭杆上应是红色：%v", got)
	}
	if got := px(img, 20, 48); got != red {
		t.Errorf("箭头底边中心应是红色：%v", got)
	}
	if got := px(img, 29, 49); mixed(red, whitePx, got) < 0.15 {
		t.Errorf("箭头尖端附近应有红色：%v", got)
	}
	if got := px(img, 30, 54); got != whitePx {
		t.Errorf("箭头下方应是白色：%v", got)
	}
}

// 视图变换：标注按缩放与偏移落到该落的地方。
func TestDrawShapesWithView(t *testing.T) {
	img := white(80, 80)
	drawShapes(img, []shape{{Kind: shapeRect, A: [2]int{10, 10}, B: [2]int{20, 20}, Color: "#E03E36", Width: 2}},
		view{Scale: 2, OX: 5, OY: 7})
	// 原图 (10,10)-(20,20) 的框 → 位图 (25,27)-(45,47)，线宽 4（中心在 26、46 一带）
	if got := px(img, 26, 36); got != red {
		t.Errorf("左边线上应全是红色：%v", got)
	}
	if got := px(img, 36, 28); got != red {
		t.Errorf("上边线上应全是红色：%v", got)
	}
	if got := px(img, 36, 36); got != [3]uint8{255, 255, 255} {
		t.Errorf("内部应是白色：%v", got)
	}
	if got := px(img, 10, 36); got != [3]uint8{255, 255, 255} {
		t.Errorf("框外应是白色：%v", got)
	}
}

func TestPixelate(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ { // 左上 4×4 全黑，其余全白
		for x := 0; x < 8; x++ {
			v := uint8(255)
			if x < 4 && y < 4 {
				v = 0
			}
			i := y*img.Stride + x*4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = v, v, v, 255
		}
	}
	pixelate(img, img.Bounds(), 4)
	for _, c := range [][2]int{{0, 0}, {3, 3}} {
		if got := px(img, c[0], c[1]); got != [3]uint8{0, 0, 0} {
			t.Errorf("(%d,%d) 应仍是黑：%v", c[0], c[1], got)
		}
	}
	for _, c := range [][2]int{{4, 4}, {7, 7}} {
		if got := px(img, c[0], c[1]); got != [3]uint8{255, 255, 255} {
			t.Errorf("(%d,%d) 应仍是白：%v", c[0], c[1], got)
		}
	}
	// 一个 4×4 块里一半黑一半白：整块变成平均的灰
	gray := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < len(gray.Pix); i += 4 {
		gray.Pix[i], gray.Pix[i+1], gray.Pix[i+2], gray.Pix[i+3] = 255, 255, 255, 255
	}
	for y := 0; y < 4; y++ {
		for x := 0; x < 2; x++ {
			i := y*gray.Stride + x*4
			gray.Pix[i], gray.Pix[i+1], gray.Pix[i+2] = 0, 0, 0
		}
	}
	pixelate(gray, gray.Bounds(), 4)
	if got := px(gray, 0, 0); got[0] < 120 || got[0] > 136 {
		t.Errorf("半黑半白的块应平均成中灰：%v", got)
	}
}

func TestExportImage(t *testing.T) {
	src := white(20, 20)
	out := exportImage(src, []shape{{Kind: shapeRect, A: [2]int{2, 2}, B: [2]int{18, 18}, Color: "#E03E36", Width: 2}}, true)
	if px(out, 2, 10) != red {
		t.Fatal("导出应带标注")
	}
	if px(src, 2, 10) != [3]uint8{255, 255, 255} {
		t.Fatal("原图不该被改动")
	}
	if px(exportImage(src, nil, true), 2, 10) != [3]uint8{255, 255, 255} {
		t.Fatal("没有标注的导出就是原图")
	}
}

// 文字要有系统字体才能画；没有字体的环境（如 Linux 的测试机）跳过。
func TestText(t *testing.T) {
	if _, err := loadFont(); err != nil {
		t.Skipf("没有可用字体：%v", err)
	}
	if _, err := os.Stat(fontsDir()); err != nil {
		t.Skip("没有字体目录")
	}
	w, h, err := measureText("重点 A", 24)
	if err != nil || w <= 0 || h <= 0 {
		t.Fatalf("量文字：%v %v %v", w, h, err)
	}
	img := white(200, 80)
	if err := drawText(img, "重点", 10, 10, 24, palette[4]); err != nil {
		t.Fatal(err)
	}
	dark := 0
	for y := 10; y < 10+int(h); y++ {
		for x := 10; x < 10+int(w); x++ {
			if px(img, x, y)[0] < 128 {
				dark++
			}
		}
	}
	if dark < 20 {
		t.Fatalf("文字应画出深色像素，实际 %d 个", dark)
	}
	if err := drawText(img, "", 0, 0, 24, palette[4]); err != nil {
		t.Fatal(err)
	}
}
