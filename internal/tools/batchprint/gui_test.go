package batchprint

import (
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/printing"
)

// waitReady 推进帧直到所有文件准备完。
func waitReady(t *testing.T, tt *ui.Tester, p *page) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		done := true
		for _, it := range p.items {
			done = done && it.state != stPreparing
		}
		if done {
			tt.Frame()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("准备文件超时")
}

// 加入文件 → 准备完成；选中文件编辑页码与方案；应用到全部；按钮在可见范围。
func TestPageFlow(t *testing.T) {
	dir := t.TempDir()
	pdf := writePDF(t, dir, "报价", 3)
	img := writePNG(t, dir, "扫描.png", 400, 560)

	p := newPage()
	p.defaults = []Scheme{DefaultScheme()}
	p.printers = []printing.Printer{{Name: "测试打印机", Default: true}}
	p.printerSel = "测试打印机（默认）"
	p.papers["测试打印机"] = []printing.Paper{printing.PaperA4} // 只支持 A4
	const w, h = 880, 620
	tt := ui.NewTester(p.View, w, h)

	p.OpenFiles([]string{pdf, img, dir + "/说明.txt"})
	tt.Frame()
	if len(p.items) != 2 {
		t.Fatalf("应加入 2 个文件，得到 %d（status=%q）", len(p.items), p.status)
	}
	waitReady(t, tt, p)
	if p.items[0].prep.Count != 3 || p.items[1].prep.Count != 1 || p.items[0].state != stReady {
		t.Fatalf("页数/状态: %d %d %v %q", p.items[0].prep.Count, p.items[1].prep.Count, p.items[0].state, p.items[0].msg)
	}
	if p.sel != 0 {
		t.Errorf("应自动选中第一个文件: %d", p.sel)
	}
	if _, ok := tt.Find("开始打印（2 份）"); !ok {
		t.Error("缺少开始打印按钮")
	}

	// 页码范围有误 → 标出，且这份不计入打印
	it := p.items[0]
	it.pages = "2-9"
	tt.Frame()
	if _, ok := tt.Find("页码有误"); !ok {
		t.Error("页码超出时应标出")
	}
	if _, ok := tt.Find("开始打印（1 份）"); !ok {
		t.Error("页码有误的文件不应计入")
	}
	it.pages = "2-3"

	// 添加方案：3 份 A3 彩色 + 2 份 A4 黑白
	it.schemes[0].copies, it.schemes[0].paper = 3, "A3"
	tt.Frame() // 页码改对后错误提示消失、按钮上移：先重新布局再点
	if err := tt.Click("＋ 添加"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(it.schemes) != 2 {
		t.Fatalf("应有 2 条方案，得到 %d", len(it.schemes))
	}
	it.schemes[1].copies, it.schemes[1].paper, it.schemes[1].color = 2, "A4", 1
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("「测试打印机」不支持 A3 纸"); !ok {
		t.Error("打印机不支持的纸张应提示")
	}
	d := it.doc()
	if len(d.Schemes) != 2 || d.Schemes[0].String() != "3 份 A3 彩色" || !d.Schemes[1].Mono {
		t.Errorf("方案: %+v", d.Schemes)
	}
	if n := Sheets(d, it.prep); n != 2*3+2*2 {
		t.Errorf("用纸 = %d", n)
	}

	// 应用到全部
	if err := tt.Click("应用到全部"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := p.items[1].doc().Schemes; len(got) != 2 || got[0].Paper != "A3" {
		t.Errorf("应用到全部后第二个文件的方案: %+v", got)
	}
	if p.items[1].pages != "" {
		t.Error("应用到全部不应改页码范围")
	}

	for _, label := range []string{"开始打印（10 份）", "添加文件", "添加文件夹"} {
		r, ok := tt.Find(label)
		if !ok || r.Y+r.H > h || r.X+r.W > w {
			t.Errorf("「%s」不在可见范围: %+v %v", label, r, ok)
		}
	}

	// 移除第一个 → 选中跟随
	p.later(func() { p.remove(0) })
	tt.Frame()
	if len(p.items) != 1 || p.sel != 0 {
		t.Errorf("移除后: %d 个，选中 %d", len(p.items), p.sel)
	}
}

// 每条方案各自勾选工作表；一张不勾时拦下；新方案与应用到全部都默认全选。
func TestWorksheetPicker(t *testing.T) {
	p := newPage()
	p.printers = []printing.Printer{{Name: "测试打印机", Default: true}}
	p.printerSel = "测试打印机（默认）"
	it := &item{id: 1, name: "报价.xlsx", path: "报价.xlsx", kind: "Excel", scale: scaleNames[0], state: stReady,
		prep: Prepared{Count: 6, Worksheets: []Worksheet{{"报价", 1, 2}, {"空表", 0, 0}, {"明细", 3, 3}, {"汇总", 6, 1}}}}
	it.addScheme(2, Scheme{Copies: 3, Paper: "A3"})
	it.addScheme(3, Scheme{Copies: 3, Paper: "A4", Mono: true})
	p.items, p.sel, p.nextID = []*item{it}, 0, 10
	tt := ui.NewTester(p.View, 880, 900)
	tt.Frame()

	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	click("工作表：全部 3 张 ▾") // 展开第一条
	click("明细")
	d := it.doc()
	if got := d.Schemes[0].Worksheets; len(got) != 2 || got[0] != "报价" || got[1] != "汇总" {
		t.Errorf("第 1 条方案的工作表: %v", got)
	}
	if d.Schemes[1].Worksheets != nil {
		t.Errorf("第 2 条方案应仍为全部: %v", d.Schemes[1].Worksheets)
	}
	if out := os.Getenv("WORK_TOOL_SHOT"); out != "" {
		f, _ := os.Create(out)
		png.Encode(f, tt.Image())
		f.Close()
	}
	click("全选")
	click("全不选")
	if it.printable() || it.schemeErr(it.schemes[0]) == "" {
		t.Error("一张都没勾时不应能打印")
	}
	click("全选")
	if !it.printable() || it.doc().Schemes[0].Worksheets != nil {
		t.Error("全选后应可打印全部")
	}
}
