package img2pdf

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// solidPNG 生成纯色图片文件，返回路径。
func solidPNG(t *testing.T, dir, name string, w, h int, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = c.R, c.G, c.B, c.A
	}
	f := filepath.Join(dir, name)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	if err := os.WriteFile(f, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestConvertBasic(t *testing.T) {
	dir := t.TempDir()
	p1 := solidPNG(t, dir, "a.png", 800, 600, color.RGBA{230, 230, 226, 255})
	p2 := solidPNG(t, dir, "b.png", 600, 800, color.RGBA{200, 210, 220, 255})
	out := filepath.Join(dir, "out.pdf")

	reports, finalOut, err := Convert(context.Background(), []string{p1, p2}, out, ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if finalOut != out { // 已带 .pdf 后缀，不应改动
		t.Fatalf("finalOut=%s, want %s", finalOut, out)
	}
	if len(reports) != 2 {
		t.Fatalf("reports=%d", len(reports))
	}
	if cnt, err := api.PageCountFile(context.Background(), out); err != nil || cnt != 2 {
		t.Fatalf("页数=%d err=%v, want 2 页", cnt, err)
	}
	if err := api.ValidateFile(context.Background(), out, nil, nil); err != nil {
		t.Fatalf("输出 PDF 校验失败: %v", err)
	}
}

// 覆盖导出：已存在的旧 PDF 被替换（而非追加），页数回到本次的页数。
func TestConvertOverwrite(t *testing.T) {
	dir := t.TempDir()
	p1 := solidPNG(t, dir, "a.png", 800, 600, color.RGBA{230, 230, 226, 255})
	out := filepath.Join(dir, "out.pdf")

	if _, _, err := Convert(context.Background(), []string{p1}, out, ConvertOptions{}); err != nil {
		t.Fatal(err)
	}
	// 再导 2 张（覆盖）：若实现是追加，页数会是 3
	p2 := solidPNG(t, dir, "b.png", 800, 600, color.RGBA{180, 200, 220, 255})
	p3 := solidPNG(t, dir, "c.png", 800, 600, color.RGBA{200, 220, 180, 255})
	if _, _, err := Convert(context.Background(), []string{p2, p3}, out, ConvertOptions{}); err != nil {
		t.Fatal(err)
	}
	if cnt, err := api.PageCountFile(context.Background(), out); err != nil || cnt != 2 {
		t.Fatalf("覆盖后页数=%d err=%v, want 2", cnt, err)
	}
}

// 追加导出：保留原页，接在末尾。
func TestConvertAppend(t *testing.T) {
	dir := t.TempDir()
	p1 := solidPNG(t, dir, "a.png", 800, 600, color.RGBA{230, 230, 226, 255})
	out := filepath.Join(dir, "out.pdf")

	if _, _, err := Convert(context.Background(), []string{p1}, out, ConvertOptions{}); err != nil {
		t.Fatal(err)
	}
	p2 := solidPNG(t, dir, "b.png", 800, 600, color.RGBA{180, 200, 220, 255})
	if _, _, err := Convert(context.Background(), []string{p2}, out, ConvertOptions{Append: true}); err != nil {
		t.Fatal(err)
	}
	if cnt, err := api.PageCountFile(context.Background(), out); err != nil || cnt != 2 {
		t.Fatalf("追加后页数=%d err=%v, want 2", cnt, err)
	}
}

// 缺后缀自动补 .pdf。
func TestConvertAutoExt(t *testing.T) {
	dir := t.TempDir()
	p1 := solidPNG(t, dir, "a.png", 800, 600, color.RGBA{230, 230, 226, 255})
	out := filepath.Join(dir, "noext")
	if _, finalOut, err := Convert(context.Background(), []string{p1}, out, ConvertOptions{}); err != nil {
		t.Fatal(err)
	} else if finalOut != out+".pdf" {
		t.Fatalf("finalOut=%s, want %s.pdf", finalOut, out)
	}
	if _, err := os.Stat(out + ".pdf"); err != nil {
		t.Fatal(err)
	}
}

// 按图选项：只有显式要求的图片被处理，其余原图直出（Quad=nil）。
// 手动四角按图生效（自动检测不再隐式发生——扫描件误矫正，2026-12-21 用户决策）。
func TestConvertPerImageOptions(t *testing.T) {
	dir := t.TempDir()
	p1 := solidPNG(t, dir, "a.png", 800, 600, color.RGBA{230, 230, 226, 255})
	p2 := solidPNG(t, dir, "b.png", 800, 600, color.RGBA{180, 200, 220, 255})
	p3 := solidPNG(t, dir, "c.png", 800, 600, color.RGBA{200, 220, 180, 255})
	out := filepath.Join(dir, "out.pdf")

	inner := [4]image.Point{{100, 75}, {700, 75}, {700, 525}, {100, 525}}
	reports, _, err := Convert(context.Background(), []string{p1, p2, p3}, out, ConvertOptions{
		Images: map[int]ImageOptions{
			1: {Rectify: true, Corners: &inner}, // 只有第 2 张被矫正
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if reports[0].Quad != nil || reports[2].Quad != nil {
		t.Fatalf("未开启处理的图片不应有四角: %v %v", reports[0].Quad, reports[2].Quad)
	}
	if reports[1].Quad == nil {
		t.Fatal("第 2 张应使用手动四角矫正")
	}
	if cnt, err := api.PageCountFile(context.Background(), out); err != nil || cnt != 3 {
		t.Fatalf("页数=%d err=%v, want 3", cnt, err)
	}
	if err := api.ValidateFile(context.Background(), out, nil, nil); err != nil {
		t.Fatalf("输出 PDF 校验失败: %v", err)
	}
}

// rotImage/cropFrac：旋转方向与裁剪几何。
func TestRotateAndCrop(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			c := color.RGBA{B: 255, A: 255}
			if x < 200 && y < 150 {
				c = color.RGBA{R: 255, A: 255} // 左上四分之一为红
			}
			img.SetRGBA(x, y, c)
		}
	}
	// 顺时针 90°：400×300 → 300×400；原图左上(0,0) 应到新图右上(299,0)
	r1 := rotImage(img, 1)
	if b := r1.Bounds(); b.Dx() != 300 || b.Dy() != 400 {
		t.Fatalf("rot90 尺寸=%dx%d, want 300x400", b.Dx(), b.Dy())
	}
	gr, _, _, _ := r1.At(299, 0).RGBA()
	if gr>>8 != 255 {
		t.Fatalf("rot90 右上角应来自原图左上（红）: %v", r1.At(299, 0))
	}
	_, _, gb, _ := r1.At(0, 0).RGBA()
	if gb>>8 != 255 {
		t.Fatalf("rot90 左上角应来自原图左下（蓝）: %v", r1.At(0, 0))
	}
	// 180°：尺寸不变，对角镜像
	r2 := rotImage(img, 2)
	if b := r2.Bounds(); b.Dx() != 400 || b.Dy() != 300 {
		t.Fatalf("rot180 尺寸=%dx%d", b.Dx(), b.Dy())
	}
	gr2, _, _, _ := r2.At(399, 299).RGBA()
	if gr2>>8 != 255 {
		t.Fatalf("rot180 右下角应来自原图左上（红）: %v", r2.At(399, 299))
	}
	// 裁剪：左半 → 200×300
	c := rotImage(img, 0)
	cp := cropFrac(c, [4]float64{0, 0, 0.5, 1})
	if b := cp.Bounds(); b.Dx() != 200 || b.Dy() != 300 {
		t.Fatalf("crop 尺寸=%dx%d, want 200x300", b.Dx(), b.Dy())
	}
	// 过小的裁剪区被放弃（返回原图）
	if cp2 := cropFrac(c, [4]float64{0, 0, 0.01, 0.01}); cp2.Bounds().Dx() != 400 {
		t.Fatalf("过小裁剪应返回原图")
	}
}

// Convert 集成：rotation 换页尺寸（宽高互换）。
func TestConvertRotation(t *testing.T) {
	dir := t.TempDir()
	p1 := solidPNG(t, dir, "a.png", 400, 300, color.RGBA{230, 230, 226, 255})
	out := filepath.Join(dir, "out.pdf")
	reports, _, err := Convert(context.Background(), []string{p1}, out, ConvertOptions{
		Images: map[int]ImageOptions{0: {Rotation: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if reports[0].Width != 300 || reports[0].Height != 400 {
		t.Fatalf("旋转后尺寸=%dx%d, want 300x400", reports[0].Width, reports[0].Height)
	}
}

// Inspect：返回尺寸；无法解码的文件带 Err。
func TestInspect(t *testing.T) {
	dir := t.TempDir()
	p1 := solidPNG(t, dir, "a.png", 800, 600, color.RGBA{230, 230, 226, 255})
	bad := filepath.Join(dir, "bad.jpg")
	os.WriteFile(bad, []byte("not an image"), 0o644)

	reports, err := Inspect([]string{p1, bad})
	if err != nil {
		t.Fatal(err)
	}
	if reports[0].Width != 800 || reports[0].Height != 600 {
		t.Fatalf("尺寸不对: %v", reports[0])
	}
	if reports[1].Err == "" {
		t.Fatal("坏文件应带 Err")
	}
}
