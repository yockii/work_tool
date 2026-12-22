package batchprint

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"

	"github.com/yockii/work_tool/internal/printing"
)

func writePNG(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0xFF
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	png.Encode(f, img)
	f.Close()
	return path
}

// writePDF 生成 n 页的 PDF。
func writePDF(t *testing.T, dir, name string, n int) string {
	t.Helper()
	var imgs []string
	for i := 0; i < n; i++ {
		imgs = append(imgs, writePNG(t, dir, name+string(rune('a'+i))+".png", 300, 420))
	}
	out := filepath.Join(dir, name+".pdf")
	if err := api.ImportImagesFile(context.Background(), imgs, out, api.DefaultImportConfig(), nil); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestParseScheme(t *testing.T) {
	cases := []struct {
		in   string
		want Scheme
	}{
		{"3:A3:彩色", Scheme{Copies: 3, Paper: "A3"}},
		{"2:a4:黑白:长边", Scheme{Copies: 2, Paper: "A4", Mono: true, Sides: SidesLong}},
		{"1份:B5:mono:short:EPSON L3150", Scheme{Copies: 1, Paper: "B5", Mono: true, Sides: SidesShort, Printer: "EPSON L3150"}},
		{"5:letter", Scheme{Copies: 5, Paper: "Letter"}},
		{"报价,汇总=3:A3:彩色", Scheme{Copies: 3, Paper: "A3", Worksheets: []string{"报价", "汇总"}}},
		{"a=b=1:A4", Scheme{Copies: 1, Paper: "A4", Worksheets: []string{"a=b"}}},
		{"1:A4:彩色:单面:P=2:x", Scheme{Copies: 1, Paper: "A4", Printer: "P=2:x"}},
	}
	for _, c := range cases {
		got, err := ParseScheme(c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseScheme(%q) = %+v, %v；期望 %+v", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"3", "0:A4", "x:A4", "2:A9", "2:A4:紫色", "2:A4:彩色:三面", "=1:A4"} {
		if _, err := ParseScheme(bad); err == nil {
			t.Errorf("ParseScheme(%q) 应报错", bad)
		}
	}
}

func TestSchemeString(t *testing.T) {
	s := Scheme{Copies: 3, Paper: "A3", Mono: true, Sides: SidesLong, Printer: "HP"}
	if got := s.String(); got != "3 份 A3 黑白 双面 @HP" {
		t.Errorf("String = %q", got)
	}
	if got := (Scheme{}).String(); got != "1 份 A4 彩色" {
		t.Errorf("零值 String = %q", got)
	}
}

func TestKindLabel(t *testing.T) {
	cases := map[string]string{"a.PDF": "PDF", "b.jpg": "图片", "c.docx": "Word", "d.wps": "Word", "e.xlsx": "Excel",
		"f.et": "Excel", "g.pptx": "PPT", "h.txt": "", "i.zip": ""}
	for f, want := range cases {
		if got := KindLabel(f); got != want {
			t.Errorf("KindLabel(%q) = %q，期望 %q", f, got, want)
		}
	}
}

// 用户的例子：一份文件 3 份 A3 彩色 + 2 份 A4 彩色 + 3 份 A4 黑白 → 三个打印任务。
func TestJobsMixedSchemes(t *testing.T) {
	d := Doc{Path: "报价.xlsx", Pages: "1-2", Schemes: []Scheme{
		{Copies: 3, Paper: "A3"}, {Copies: 2, Paper: "A4"}, {Copies: 3, Paper: "A4", Mono: true, Sides: SidesLong, Printer: "HP"},
	}}
	jobs, err := Jobs(d, Prepared{Count: 5}, "EPSON")
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 {
		t.Fatalf("应有 3 个任务，得到 %d", len(jobs))
	}
	j := jobs[0]
	if j.Copies != 3 || j.Paper != printing.PaperA3 || j.Color != printing.ColorColor || j.Printer != "EPSON" ||
		!slices.Equal(j.Pages, []int{1, 2}) || j.Title != "报价" || j.Duplex != printing.DuplexNone {
		t.Errorf("第 1 个任务: %+v", j)
	}
	if j := jobs[2]; j.Color != printing.ColorMono || j.Duplex != printing.DuplexLong || j.Printer != "HP" || j.Paper != printing.PaperA4 {
		t.Errorf("第 3 个任务: %+v", j)
	}
	if n := Sheets(d, Prepared{Count: 5}); n != 2*3+2*2+1*3 {
		t.Errorf("用纸 = %d", n)
	}
	if n := Copies(d); n != 8 {
		t.Errorf("总份数 = %d", n)
	}
	if _, err := Jobs(Doc{Pages: "9"}, Prepared{Count: 5}, ""); err == nil {
		t.Error("超出页数应报错")
	}
	if jobs, _ := Jobs(Doc{Path: "a.pdf"}, Prepared{Count: 1}, ""); len(jobs) != 1 || jobs[0].Copies != 1 {
		t.Errorf("没有方案时应按默认 1 份: %+v", jobs)
	}
}

func TestPrepare(t *testing.T) {
	dir := t.TempDir()
	pdf := writePDF(t, dir, "doc", 3)
	got, err := Prepare(context.Background(), pdf)
	if err != nil || got.PDF != pdf || got.Count != 3 {
		t.Errorf("PDF: %+v %v", got, err)
	}
	img := writePNG(t, dir, "scan.png", 400, 300)
	got, err = Prepare(context.Background(), img)
	if err != nil || got.Count != 1 || !strings.HasSuffix(got.PDF, ".pdf") {
		t.Errorf("图片: %+v %v", got, err)
	}
	if again, _ := Prepare(context.Background(), img); again.PDF != got.PDF {
		t.Error("同一张图片应复用转换结果")
	}
	if _, err := Prepare(context.Background(), filepath.Join(dir, "a.txt")); err == nil {
		t.Error("不支持的文件应报错")
	}
}

func TestParseBatchArgs(t *testing.T) {
	o, err := parseBatchArgs([]string{"a.pdf", "--scheme", "3:A3:彩色", "b.docx", "--scheme", "2:A4:黑白:长边",
		"--pages", "1-2", "--orient", "landscape", "--scale", "actual", "--printer", "HP", "--dry-run"})
	if err != nil {
		t.Fatal(err)
	}
	if len(o.docs) != 2 || o.printer != "HP" || !o.dryRun {
		t.Fatalf("%+v", o)
	}
	d := o.docs[1]
	if d.Pages != "1-2" || d.Orient != printing.OrientLandscape || d.Scale != printing.ScaleActual || len(d.Schemes) != 2 || !d.Schemes[1].Mono {
		t.Errorf("%+v", d)
	}
	if o, _ := parseBatchArgs([]string{"a.pdf"}); len(o.docs[0].Schemes) != 1 || !reflect.DeepEqual(o.docs[0].Schemes[0], DefaultScheme()) {
		t.Errorf("缺省方案: %+v", o.docs[0].Schemes)
	}
	for _, bad := range [][]string{{}, {"a.txt"}, {"a.pdf", "--scheme"}, {"a.pdf", "--scheme", "x"}, {"a.pdf", "--bogus"},
		{"a.pdf", "--scale", "huge"}} {
		if _, err := parseBatchArgs(bad); err == nil {
			t.Errorf("应报错: %v", bad)
		}
	}
}

// 文件夹展开：只要支持的文件，跳过 Office 锁文件与隐藏目录，按路径排序。
func TestExpand(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "附件")
	hidden := filepath.Join(dir, ".git")
	os.MkdirAll(sub, 0o755)
	os.MkdirAll(hidden, 0o755)
	for _, f := range []string{"b.pdf", "a.docx", "~$a.docx", "notes.txt", "附件/c.xlsx", ".git/x.pdf"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644)
	}
	single := filepath.Join(dir, "b.pdf")
	got := expand([]string{dir, single})
	want := []string{filepath.Join(dir, "a.docx"), filepath.Join(dir, "b.pdf"), filepath.Join(sub, "c.xlsx"), single}
	if !slices.Equal(got, want) {
		t.Errorf("expand = %v\n期望 %v", got, want)
	}
}

// 不同方案打不同的工作表：各自换算成页，并与页码范围取交集。
func TestJobsWorksheets(t *testing.T) {
	prep := Prepared{Count: 6, Worksheets: []Worksheet{{"报价", 1, 2}, {"空表", 0, 0}, {"明细", 3, 3}, {"汇总", 6, 1}}}
	d := Doc{Path: "报价.xlsx", Schemes: []Scheme{
		{Copies: 3, Paper: "A3", Worksheets: []string{"报价", "汇总"}},
		{Copies: 2, Paper: "A4", Worksheets: []string{"明细"}},
		{Copies: 1, Paper: "A4"},
	}}
	pagesOf := func() (out [][]int) {
		jobs, err := Jobs(d, prep, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			out = append(out, j.Pages)
		}
		return out
	}
	if got := pagesOf(); !reflect.DeepEqual(got, [][]int{{1, 2, 6}, {3, 4, 5}, nil}) {
		t.Errorf("各方案的页 = %v", got)
	}
	if n := Sheets(d, prep); n != 3*3+2*3+6 {
		t.Errorf("用纸 = %d", n)
	}
	d.Pages = "2-4"
	if got := pagesOf(); !reflect.DeepEqual(got, [][]int{{2}, {3, 4}, {2, 3, 4}}) {
		t.Errorf("加页码范围后 = %v", got)
	}
	for _, bad := range []struct {
		pages, sheet string
		prep         Prepared
	}{{"", "没有这张", prep}, {"", "空表", prep}, {"1", "明细", prep}, {"", "报价", Prepared{Count: 3}}} {
		d := Doc{Pages: bad.pages, Schemes: []Scheme{{Worksheets: []string{bad.sheet}}}}
		if _, err := Jobs(d, bad.prep, ""); err == nil {
			t.Errorf("应报错: %+v", bad)
		}
	}
}
