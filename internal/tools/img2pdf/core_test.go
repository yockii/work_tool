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
