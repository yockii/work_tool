package invoiceprint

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
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// writePNG 生成一张 w×h 的测试"发票"图片（白底黑框）。
func writePNG(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{255, 255, 255, 255}
			if x < 4 || y < 4 || x >= w-4 || y >= h-4 {
				c = color.RGBA{180, 30, 30, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// writePDF 把图片转成单页 PDF（模拟 PDF 电子发票）。
func writePDF(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := writePNG(t, dir, name+".png", w, h)
	out := filepath.Join(dir, name+".pdf")
	if err := api.ImportImagesFile(context.Background(), []string{img}, out, api.DefaultImportConfig(), nil); err != nil {
		t.Fatal(err)
	}
	return out
}

func sheetDims(t *testing.T, path string) []types.Dim {
	t.Helper()
	dims, err := api.PageDimsFile(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return dims
}

// 版式：张数决定纸张数；自动方向让格子与横版发票同向。
func TestComposeLayouts(t *testing.T) {
	dir := t.TempDir()
	wide := writePDF(t, dir, "wide", 600, 400) // 横版，如数电发票
	photo := writePNG(t, dir, "photo.png", 600, 400)
	inputs := []Input{{Path: wide}, {Path: photo}, {Path: wide}}
	cases := []struct {
		layout    Layout
		sheets    int
		landscape bool
		desc      string
	}{
		{Layout{PerPage: 2}, 2, false, "2 张：纵向纸上下排"},
		{Layout{PerPage: 4}, 1, true, "4 张：横向纸 2×2"},
		{Layout{PerPage: 1}, 3, true, "1 张：横向纸"},
		{Layout{PerPage: 2, Orient: OrientLandscape}, 2, true, "手动横向"},
		{Layout{PerPage: 4, Orient: OrientPortrait}, 1, false, "手动纵向"},
	}
	for _, c := range cases {
		out := filepath.Join(dir, "out.pdf")
		res, err := Compose(context.Background(), inputs, c.layout, out)
		if err != nil {
			t.Fatalf("%s: %v", c.desc, err)
		}
		if res.Pages != 3 || res.Sheets != c.sheets || res.Landscape != c.landscape {
			t.Errorf("%s: %+v", c.desc, res)
		}
		dims := sheetDims(t, out)
		if len(dims) != c.sheets {
			t.Fatalf("%s: 纸张数 %d", c.desc, len(dims))
		}
		for _, d := range dims {
			long, short := max(d.Width, d.Height), min(d.Width, d.Height)
			if long < 840 || long > 843 || short < 594 || short > 596 { // A4 = 595×842pt
				t.Errorf("%s: 不是 A4: %v", c.desc, d)
			}
			if (d.Width > d.Height) != c.landscape {
				t.Errorf("%s: 方向不对: %v", c.desc, d)
			}
		}
	}
}

// 开票平台常把 CropBox 写反（上下颠倒），拼版前要规整，否则 n-up 结果颠倒溢出。
func TestNormalizeInvertedBoxes(t *testing.T) {
	dir := t.TempDir()
	src := writePDF(t, dir, "inv", 600, 400)
	ctx := context.Background()
	pctx, err := api.ReadContextFile(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	d, _, _, err := pctx.PageDict(ctx, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	d["CropBox"] = types.NewNumberArray(0, 400, 600, 0)
	bad := filepath.Join(dir, "bad.pdf")
	f, _ := os.Create(bad)
	if err := api.WriteContext(ctx, pctx, f); err != nil {
		t.Fatal(err)
	}
	f.Close()

	// 前提：写出的文件里 CropBox 确实是反的
	if bc, err := api.ReadContextFile(ctx, bad); err == nil {
		bd, _, _, _ := bc.PageDict(ctx, 1, false)
		if arr, _ := bd["CropBox"].(types.Array); arr.String() == "[0.00 0.00 600.00 400.00]" || arr.String() == "[0 0 600 400]" {
			t.Fatal("测试数据未能构造出颠倒的 CropBox")
		}
	}
	data, n, wide, err := normalizeBoxes(ctx, bad)
	if err != nil || n != 1 || !wide {
		t.Fatalf("n=%d wide=%v err=%v", n, wide, err)
	}
	good := filepath.Join(dir, "good.pdf")
	if err := os.WriteFile(good, data, 0o644); err != nil {
		t.Fatal(err)
	}
	fixed, err := api.ReadContextFile(ctx, good)
	if err != nil {
		t.Fatal(err)
	}
	d2, _, _, _ := fixed.PageDict(ctx, 1, false)
	arr, _ := d2["CropBox"].(types.Array)
	got := arr.String()
	if got != "[0.00 0.00 600.00 400.00]" && got != "[0 0 600 400]" {
		t.Errorf("CropBox 未规整: %s", got)
	}
}

func TestComposeErrors(t *testing.T) {
	if _, err := Compose(context.Background(), nil, DefaultLayout(), filepath.Join(t.TempDir(), "x.pdf")); err == nil {
		t.Error("空输入应报错")
	}
	if _, err := Compose(context.Background(), []Input{{Path: "不存在.pdf"}}, DefaultLayout(), filepath.Join(t.TempDir(), "x.pdf")); err == nil {
		t.Error("不存在的文件应报错")
	}
}

func TestParsePrintArgs(t *testing.T) {
	o, err := parsePrintArgs([]string{"a.pdf", "--per-page", "4", "b.jpg", "--rectify", "-o", "out.pdf", "--orient", "landscape", "--no-border"})
	if err != nil {
		t.Fatal(err)
	}
	if len(o.inputs) != 2 || o.inputs[0].Rectify || !o.inputs[1].Rectify {
		t.Errorf("矫正只作用于图片: %+v", o.inputs)
	}
	if o.layout.PerPage != 4 || o.layout.Orient != OrientLandscape || o.layout.Border || o.out != "out.pdf" {
		t.Errorf("版式解析错误: %+v out=%s", o.layout, o.out)
	}
	for _, bad := range [][]string{{}, {"a.pdf", "--per-page", "3"}, {"a.docx"}, {"a.pdf", "--orient", "up"}, {"a.pdf", "--bogus"}} {
		if _, err := parsePrintArgs(bad); err == nil {
			t.Errorf("应报错: %v", bad)
		}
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
