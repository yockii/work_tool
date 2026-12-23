package scan

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/pdfcpu/pdfcpu/pkg/api"

	"github.com/yockii/work_tool/internal/printing"
	"github.com/yockii/work_tool/internal/scanner"
)

// sheet 画一张 100 DPI 的 A4：纸色略灰，lines 行「文字」。
func sheet(lines int, accent color.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 827, 1169))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{246, 246, 243, 255}), image.Point{}, draw.Src)
	img.Set(400, 700, color.Black) // 灰尘
	for i := range lines {
		draw.Draw(img, image.Rect(90, 150+i*40, 700-(i%4)*90, 162+i*40), image.NewUniform(color.RGBA{40, 40, 40, 255}), image.Point{}, draw.Src)
	}
	if accent != nil {
		draw.Draw(img, image.Rect(90, 60, 400, 110), image.NewUniform(accent), image.Point{}, draw.Src)
	}
	return img
}

func writeRef(t *testing.T, dir, name string, img image.Image) Ref {
	t.Helper()
	data, err := encodePNG(img, 100)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return Ref{Path: p, DPI: 100}
}

func TestSavePDF(t *testing.T) {
	dir := t.TempDir()
	col := writeRef(t, dir, "a.png", sheet(10, color.RGBA{200, 30, 30, 255}))
	gray := writeRef(t, dir, "b.png", normalize(sheet(10, nil), scanner.Gray))
	bw := writeRef(t, dir, "c.png", normalize(sheet(10, nil), scanner.BlackWhite))
	turned := col
	turned.Rot = 1
	out := filepath.Join(dir, "out")
	files, err := Save(context.Background(), []Ref{col, gray, bw, turned}, out, "合同:第1版", PDF, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || filepath.Base(files[0]) != "合同_第1版.pdf" {
		t.Fatalf("文件: %v", files)
	}
	if err := api.ValidateFile(context.Background(), files[0], nil, nil); err != nil {
		t.Errorf("PDF 不合规: %v", err)
	}
	f, _ := os.Open(files[0])
	defer f.Close()
	dims, err := api.PageDims(context.Background(), f, nil)
	if err != nil || len(dims) != 4 {
		t.Fatalf("页面: %v %v", dims, err)
	}
	// 页面应是 A4 的真实大小（595×842 点），旋转的那页横过来
	if math.Abs(dims[0].Width-595) > 2 || math.Abs(dims[0].Height-842) > 2 || math.Abs(dims[3].Width-842) > 2 {
		t.Errorf("页面大小: %v", dims)
	}
	if img, _, err := printing.RenderPage(files[0], 3, 50); err == nil { // 黑白页能渲染且不是反色
		if r, _, _, _ := img.At(img.Bounds().Dx()-5, 5).RGBA(); r < 0xE000 {
			t.Error("黑白页底色应为白")
		}
	}
	// 同名不覆盖
	again, err := Save(context.Background(), []Ref{bw}, out, "合同:第1版", PDF, false, nil)
	if err != nil || filepath.Base(again[0]) != "合同_第1版 (2).pdf" {
		t.Errorf("同名: %v %v", again, err)
	}
}

func TestSaveImages(t *testing.T) {
	dir := t.TempDir()
	r := writeRef(t, dir, "a.png", sheet(5, nil))
	for _, f := range []Format{PNG, JPG} {
		files, err := Save(context.Background(), []Ref{r, r}, dir, "扫描", f, false, nil)
		if err != nil || len(files) != 2 || !strings.HasPrefix(filepath.Base(files[1]), "扫描_02.") {
			t.Fatalf("%v: %v %v", f, files, err)
		}
		data, _ := os.ReadFile(files[0])
		if f == PNG {
			if _, err := png.Decode(bytes.NewReader(data)); err != nil || !bytes.Contains(data[:80], []byte("pHYs")) {
				t.Errorf("PNG: %v", err)
			}
		} else if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil || !bytes.Equal(data[13:18], []byte{1, 0, 100, 0, 100}) {
			t.Errorf("JPG 分辨率: %v %v", data[:20], err)
		}
	}
	// 取消后不留下半成品
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Save(ctx, []Ref{r}, dir, "半成品", PDF, false, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("取消: %v", err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "半成品*")); len(m) != 0 {
		t.Errorf("留下了 %v", m)
	}
}

func TestIsBlank(t *testing.T) {
	for _, c := range []struct {
		name string
		img  image.Image
		want bool
	}{{"只有灰尘", sheet(0, nil), true}, {"一行字", sheet(1, nil), false}, {"满页", sheet(20, nil), false}} {
		if got := isBlank(c.img); got != c.want {
			t.Errorf("%s: isBlank = %v", c.name, got)
		}
	}
}

func TestParseScanArgs(t *testing.T) {
	j, err := parseScanArgs([]string{"-o", "a.pdf", "--source", "feeder", "--duplex", "--color", "gray", "--dpi", "200", "--paper", "A3", "--enhance", "--scanner", "HP"})
	if err != nil {
		t.Fatal(err)
	}
	if j.opts.Source != scanner.Feeder || !j.opts.Duplex || j.opts.Color != scanner.Gray || j.opts.DPI != 200 ||
		math.Abs(j.opts.W-11.69) > 0.01 || !j.enhance || j.device != "HP" {
		t.Errorf("%+v", j)
	}
	for _, bad := range [][]string{{}, {"-o", "a.doc"}, {"-o", "a.pdf", "--duplex"}, {"-o"}, {"-o", "a.pdf", "--dpi", "x"}, {"-o", "a.pdf", "--paper", "Z9"}, {"x"}} {
		if _, err := parseScanArgs(bad); err == nil {
			t.Errorf("%v 应报错", bad)
		}
	}
}

// 扫描 → 追加 → 排序/旋转/删空白 → 保存；没保存的页关掉后还能恢复。
func TestPageFlow(t *testing.T) {
	base := t.TempDir()
	for _, k := range []string{"AppData", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "HOME", "USERPROFILE"} {
		t.Setenv(k, base)
	}
	caps := scanner.Capabilities{
		Flatbed: &scanner.Caps{DPIs: []int{100, 300}, Colors: []scanner.Color{0, 1, 2}},
		Feeder:  &scanner.Caps{DPIs: []int{100, 300}, Colors: []scanner.Color{0, 1, 2}, Duplex: true},
	}
	var asked scanner.Options
	create := func() *page {
		p := newPage()
		p.listFn = func() ([]scanner.Device, error) {
			return []scanner.Device{{ID: "1", Name: "EPSON272264 (WF-C869R Series)"}}, nil
		}
		p.queryFn = func(string) (scanner.Capabilities, error) { return caps, nil }
		p.scanFn = func(ctx context.Context, id string, o scanner.Options, ev scanner.Events) error {
			asked = o
			imgs := []image.Image{sheet(20, color.RGBA{190, 40, 40, 255})}
			if o.Source == scanner.Feeder {
				imgs = []image.Image{sheet(24, nil), sheet(0, nil), sheet(9, color.RGBA{30, 90, 200, 255})}
			}
			for i, img := range imgs {
				ev.Progress(i+1, 50)
				if err := ev.Page(scanner.Page{Image: img, DPI: 100}); err != nil {
					return err
				}
			}
			return nil
		}
		return p
	}
	p := create()
	tt := ui.NewTester(p.View, 880, 620)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			tt.Frame()
			if ok() {
				tt.Frame()
				tt.Frame()
				return
			}
		}
		t.Fatalf("等待超时：%s（%q）", what, p.status)
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	shot := func(name string) {
		if dir := os.Getenv("WORK_TOOL_SHOT_DIR"); dir != "" {
			f, _ := os.Create(filepath.Join(dir, name))
			png.Encode(f, tt.Image())
			f.Close()
		}
	}
	p.SetWindow(nil)
	wait("读到能力", func() bool { return p.sourceCaps() != nil })
	shot("scan-empty.png")
	click("开始扫描")
	wait("平板一页", func() bool { return p.busy == idle && len(p.items) == 1 })
	click("进纸器")
	click("双面扫描")
	click("继续扫描（追加）")
	wait("进纸器三页", func() bool { return p.busy == idle && len(p.items) == 4 })
	if !asked.Duplex || asked.Source != scanner.Feeder || asked.DPI != 300 || math.Abs(asked.W-8.27) > 0.01 {
		t.Errorf("扫描设置: %+v", asked)
	}
	var blanks []bool
	for _, it := range p.items {
		blanks = append(blanks, it.blank)
	}
	if !slices.Equal(blanks, []bool{false, false, true, false}) {
		t.Errorf("空白页: %v", blanks)
	}
	shot("scan-pages.png")
	click("删除 1 张空白页")
	last := p.items[2].id
	p.later(func() { p.move(2, 0); p.rotate(p.items[1]) })
	tt.Frame()
	if p.items[0].id != last || p.items[1].rot != 1 {
		t.Error("排序或旋转没有生效")
	}
	p.later(func() { p.remove(p.items[2]) })
	tt.Frame()
	click("撤销删除")
	if len(p.items) != 3 {
		t.Errorf("撤销后 %d 页", len(p.items))
	}

	// 误关窗口：重新打开后恢复，包括顺序与旋转
	p = create()
	tt = ui.NewTester(p.View, 880, 620)
	p.SetWindow(nil)
	wait("恢复", func() bool { return p.sourceCaps() != nil && len(p.items) == 3 && p.items[2].thumb != nil })
	if p.items[1].rot != 1 {
		t.Error("恢复后旋转丢失")
	}
	p.later(func() { p.open(p.items[0]) })
	wait("放大", func() bool { return p.viewBmp != nil })
	shot("scan-view.png")
	click("返回")

	p.c.Dir, p.name = filepath.Join(base, "out"), "合同"
	tt.Frame()
	click("合成 PDF 保存")
	wait("保存", func() bool { return p.busy == idle && p.status != "" && p.saved })
	if n, err := printing.PageCount(filepath.Join(base, "out", "合同.pdf")); err != nil || n != 3 {
		t.Errorf("PDF %d 页 %v", n, err)
	}
	shot("scan-saved.png")
	if _, ok := tt.Find("扫描下一份"); !ok {
		t.Error("保存后应可直接扫描下一份")
	}
	// 已保存的下次不再恢复
	if left := openSession().load(); len(left) != 0 {
		t.Errorf("已保存的页不应再恢复: %v", left)
	}
}
