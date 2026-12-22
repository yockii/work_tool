package printing

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

func TestParsePages(t *testing.T) {
	cases := []struct {
		spec string
		want []int
	}{
		{"", nil},
		{"全部", nil},
		{"1-3,5", []int{1, 2, 3, 5}},
		{" 5，1-2、 2 ", []int{1, 2, 5}},
		{"8-", []int{8, 9, 10}},
		{"3～4", []int{3, 4}},
	}
	for _, c := range cases {
		got, err := ParsePages(c.spec, 10)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("ParsePages(%q) = %v, %v；期望 %v", c.spec, got, err, c.want)
		}
	}
	for _, bad := range []string{"0", "3-1", "11", "1-12", "a", "1-x", ","} {
		if _, err := ParsePages(bad, 10); err == nil {
			t.Errorf("ParsePages(%q) 应报错", bad)
		}
	}
}

func TestFormatPages(t *testing.T) {
	if got := FormatPages([]int{1, 2, 3, 5, 7, 8}); got != "1-3,5,7-8" {
		t.Errorf("FormatPages = %q", got)
	}
	if got := FormatPages(nil); got != "" {
		t.Errorf("nil 应为空串: %q", got)
	}
}

// A4 纸、600dpi、四周各 1/6 英寸不可打印。
var a4Geom = sheetGeom{DPIX: 600, DPIY: 600, PhysW: 4960, PhysH: 7016, OffX: 100, OffY: 100, PrintW: 4760, PrintH: 6816}

func near(a, b float64) bool { return math.Abs(a-b) < 2 }

func TestPlace(t *testing.T) {
	a4W, a4H := 210/25.4, 297/25.4
	// 适合：A4 页缩进可打印区域，居中
	x, y, w, h, s := place(a4W, a4H, a4Geom, ScaleFit)
	if s >= 1 || x < 0 || y < 0 || x+w > a4Geom.PrintW+0.5 || y+h > a4Geom.PrintH+0.5 {
		t.Errorf("适合: %v %v %v %v %v", x, y, w, h, s)
	}
	// 铺满：整张纸，原点在 -偏移
	x, y, w, h, _ = place(a4W, a4H, a4Geom, ScaleFill)
	if !near(x, -100) || !near(y, -100) || !near(w, 4960) || !near(h, 7016) {
		t.Errorf("铺满: %v %v %v %v", x, y, w, h)
	}
	// 实际大小：A5 页 1:1 居中在 A4 纸上
	a5W, a5H := 148/25.4, 210/25.4
	x, _, w, _, s = place(a5W, a5H, a4Geom, ScaleActual)
	if s != 1 || !near(w, a5W*600) || !near(x, (4960-a5W*600)/2-100) {
		t.Errorf("实际大小: x=%v w=%v s=%v", x, w, s)
	}
	// 缩小过大页面：A5 不缩，A3 缩
	if _, _, _, _, s = place(a5W, a5H, a4Geom, ScaleShrink); s != 1 {
		t.Errorf("A5 不应缩小: %v", s)
	}
	if _, _, _, _, s = place(297/25.4, 420/25.4, a4Geom, ScaleShrink); s >= 0.75 {
		t.Errorf("A3 应缩到 A4: %v", s)
	}
	// 适合：A4 内容放大到 A3 纸
	a3Geom := sheetGeom{DPIX: 600, DPIY: 600, PhysW: 7016, PhysH: 9921, OffX: 100, OffY: 100, PrintW: 6816, PrintH: 9721}
	if _, _, _, _, s = place(a4W, a4H, a3Geom, ScaleFit); s < 1.3 {
		t.Errorf("A4 到 A3 应放大: %v", s)
	}
}

func TestParseLpstat(t *testing.T) {
	out := []byte("printer HP_LaserJet is idle.  enabled since Mon 21 Dec\nprinter Office disabled since Mon 21 Dec -\n\treason unknown\nprinter EPSON now printing EPSON-12.\n")
	ps := parseLpstat(out, "EPSON")
	if len(ps) != 3 || ps[0].Name != "EPSON" || !ps[0].Default {
		t.Fatalf("默认打印机应排第一: %+v", ps)
	}
	if ps[2].Name != "Office" || ps[2].Problem == "" || ps[1].Problem != "" {
		t.Errorf("停用状态解析错误: %+v", ps)
	}
}

func TestParseLpoptionsPapers(t *testing.T) {
	out := []byte("ColorModel/Color Mode: *RGB Gray\nPageSize/Media Size: Letter *A4 A3 Env10 B5\nDuplex/2-Sided: *None DuplexNoTumble\n")
	ps := parseLpoptionsPapers(out)
	if !slices.Equal(ps, []Paper{PaperA4, PaperA3, PaperB5, PaperLetter}) {
		t.Errorf("纸张解析: %+v", ps)
	}
	if parseLpoptionsPapers([]byte("ColorModel/Color Mode: *RGB\n")) != nil {
		t.Error("没有 PageSize 行应返回 nil")
	}
}

func TestPaperByName(t *testing.T) {
	if p, ok := PaperByName("a3"); !ok || p != PaperA3 {
		t.Errorf("a3: %+v %v", p, ok)
	}
	if _, ok := PaperByName("A9"); ok {
		t.Error("A9 不应找到")
	}
	if (Job{}).paper() != PaperA4 {
		t.Error("零值纸张应为 A4")
	}
}

// writeTestPDF 生成一份多页 PDF：sizes 是各页的像素宽高（72dpi，即点）。
func writeTestPDF(t *testing.T, dir string, sizes ...[2]int) string {
	t.Helper()
	var imgs []string
	for i, sz := range sizes {
		img := image.NewRGBA(image.Rect(0, 0, sz[0], sz[1]))
		for p := 0; p < len(img.Pix); p += 4 {
			img.Pix[p], img.Pix[p+1], img.Pix[p+2], img.Pix[p+3] = 255, 255, 255, 255
		}
		for x := 0; x < sz[0]; x++ { // 一条红线，检验颜色
			img.Set(x, sz[1]/2, color.RGBA{220, 30, 30, 255})
		}
		f := filepath.Join(dir, "p"+string(rune('a'+i))+".png")
		fh, err := os.Create(f)
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(fh, img)
		fh.Close()
		imgs = append(imgs, f)
	}
	out := filepath.Join(dir, "doc.pdf")
	if err := api.ImportImagesFile(context.Background(), imgs, out, api.DefaultImportConfig(), nil); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPageCount(t *testing.T) {
	pdf := writeTestPDF(t, t.TempDir(), [2]int{300, 400}, [2]int{400, 300}, [2]int{300, 400})
	if n, err := PageCount(pdf); err != nil || n != 3 {
		t.Errorf("PageCount = %d, %v", n, err)
	}
}
