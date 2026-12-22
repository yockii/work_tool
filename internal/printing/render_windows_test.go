//go:build windows

package printing

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// 系统 PDF 渲染：页数、各页宽高比、单页渲染。
func TestRenderPDF(t *testing.T) {
	pdf := writeTestPDF(t, t.TempDir(), [2]int{300, 400}, [2]int{400, 300})
	imgs, err := RenderPDF(pdf, 72, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(imgs) != 2 {
		t.Fatalf("应渲染 2 页，得到 %d", len(imgs))
	}
	if b := imgs[1].Bounds(); b.Dx() <= b.Dy() {
		t.Errorf("第 2 页应为横版: %v", b)
	}
	img, n, err := RenderPage(pdf, 2, 36)
	if err != nil || n != 2 {
		t.Fatalf("RenderPage: n=%d err=%v", n, err)
	}
	if b := img.Bounds(); b.Dx()*3 < b.Dy()*4-4 || b.Dx()*3 > b.Dy()*4+4 || b.Dx() > imgs[1].Bounds().Dx()/2+1 {
		t.Errorf("36dpi 下第 2 页应为 4:3、72dpi 的一半: %v vs %v", b, imgs[1].Bounds())
	}
	if _, _, err := RenderPage(pdf, 3, 36); err == nil {
		t.Error("超出页数应报错")
	}
}

// 打印到「Microsoft Print to PDF」（打印到文件，不弹对话框、不出纸）：
// 只打第 2、3 页、自动方向、黑白。
//
// 需显式开启（WORK_TOOL_PRINT_TEST=1）：系统开着「让 Windows 管理默认打印机」时，
// 打印一次就会把默认打印机切换成刚用过的这台，测试不应悄悄改用户的系统设置。
func TestPrintToPDFPrinter(t *testing.T) {
	if os.Getenv("WORK_TOOL_PRINT_TEST") != "1" {
		t.Skip("设置 WORK_TOOL_PRINT_TEST=1 运行（会改变「Windows 管理默认打印机」下的默认打印机）")
	}
	const printer = "Microsoft Print to PDF"
	dir := t.TempDir()
	pdf := writeTestPDF(t, dir, [2]int{300, 400}, [2]int{400, 300}, [2]int{300, 400})
	printed := filepath.Join(dir, "printed.pdf")
	err := Print(context.Background(), pdf, Job{Printer: printer, Pages: []int{2, 3}, Color: ColorMono, OutputFile: printed})
	if err != nil {
		t.Fatal(err)
	}
	imgs, err := RenderPDF(printed, 36, 0)
	if err != nil || len(imgs) != 2 {
		t.Fatalf("打印结果应为 2 页: %d %v", len(imgs), err)
	}
	if b := imgs[0].Bounds(); b.Dx() <= b.Dy() {
		t.Errorf("横版页应自动用横向纸: %v", b)
	}
	if b := imgs[1].Bounds(); b.Dx() >= b.Dy() {
		t.Errorf("竖版页应用纵向纸: %v", b)
	}
	// 黑白：红线应变成灰
	img := imgs[0]
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		r, g, bl, _ := img.At(b.Dx()/2, y).RGBA()
		if r>>8 > 150 && g>>8 < 100 && bl>>8 < 100 {
			t.Fatalf("黑白打印里仍有红色 (%d,%d,%d) at y=%d", r>>8, g>>8, bl>>8, y)
		}
	}
}
