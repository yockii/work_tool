//go:build windows

package invoiceprint

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// 系统 PDF 渲染：每张纸一张图，宽高比为 A4。
func TestRenderPDF(t *testing.T) {
	dir := t.TempDir()
	wide := writePDF(t, dir, "wide", 600, 400)
	out := filepath.Join(dir, "out.pdf")
	if _, err := Compose(context.Background(), []Input{{Path: wide}, {Path: wide}, {Path: wide}}, Layout{PerPage: 2}, out); err != nil {
		t.Fatal(err)
	}
	imgs, err := RenderPDF(out, 72, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(imgs) != 2 {
		t.Fatalf("应渲染 2 张纸，得到 %d", len(imgs))
	}
	b := imgs[0].Bounds()
	if r := float64(b.Dy()) / float64(b.Dx()); r < 1.40 || r > 1.43 {
		t.Errorf("不是纵向 A4 比例: %v", b)
	}
	if one, err := RenderPDF(out, 72, 1); err != nil || len(one) != 1 {
		t.Errorf("maxPages=1 应只渲染 1 页: %d %v", len(one), err)
	}
}

// 打印到「Microsoft Print to PDF」（打印到文件，不弹对话框、不出纸）。
//
// 需显式开启（WORK_TOOL_PRINT_TEST=1）：系统开着「让 Windows 管理默认打印机」时，
// 打印一次就会把默认打印机切换成刚用过的这台，测试不应悄悄改用户的系统设置。
func TestPrintToPDFPrinter(t *testing.T) {
	if os.Getenv("WORK_TOOL_PRINT_TEST") != "1" {
		t.Skip("设置 WORK_TOOL_PRINT_TEST=1 运行（会改变「Windows 管理默认打印机」下的默认打印机）")
	}
	ps, err := Printers()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range ps {
		found = found || p.Name == "Microsoft Print to PDF"
	}
	if !found {
		t.Skip("没有 Microsoft Print to PDF 打印机")
	}
	dir := t.TempDir()
	wide := writePDF(t, dir, "wide", 600, 400)
	printed := filepath.Join(dir, "printed.pdf")
	res, err := ComposeAndPrint(context.Background(), []Input{{Path: wide}, {Path: wide}}, Layout{PerPage: 2},
		PrintJob{Printer: "Microsoft Print to PDF", OutputFile: printed})
	if err != nil {
		t.Fatal(err)
	}
	if res.Sheets != 1 {
		t.Errorf("sheets=%d", res.Sheets)
	}
	if st, err := os.Stat(printed); err != nil || st.Size() == 0 {
		t.Fatalf("没有打印输出: %v", err)
	}
	imgs, err := RenderPDF(printed, 36, 0)
	if err != nil || len(imgs) != 1 {
		t.Fatalf("打印结果应为 1 页: %d %v", len(imgs), err)
	}
}
