package invoiceprint

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/printing"
)

// waitPreview 推进帧直到后台拼版完成。
func waitPreview(t *testing.T, tt *ui.Tester, p *page) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if p.cur != nil && !p.composing && p.cur.sig == p.signature() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("预览超时")
}

// 拖入/粘贴的发票加入列表，自动拼版预览；改版式后预览刷新；按钮在可见范围。
func TestPageFlow(t *testing.T) {
	dir := t.TempDir()
	wide := writePDF(t, dir, "wide", 600, 400)
	photo := writePNG(t, dir, "photo.png", 600, 400)
	pasteSource = func() ([]string, error) { return []string{photo, dir + "/notes.docx"}, nil }
	defer func() { pasteSource = nil }()

	p := newPage()
	p.perPage, p.orient = 1, 0 // 每张 2 张、自动方向
	p.printers = []printing.Printer{{Name: "测试打印机", Default: true}}
	p.printerSel = "测试打印机（默认）"
	const w, h = 880, 620
	tt := ui.NewTester(p.View, w, h)

	p.OpenFiles([]string{wide})
	p.later(p.paste)
	tt.Frame()
	if len(p.items) != 2 {
		t.Fatalf("应有 2 份发票，得到 %d（status=%q）", len(p.items), p.status)
	}
	if p.status == "" {
		t.Error("跳过不支持的文件时应提示")
	}
	waitPreview(t, tt, p)
	if p.cur.err != "" || p.cur.result.Sheets != 1 {
		t.Fatalf("预览: %+v", p.cur)
	}
	for _, label := range []string{"打印（1 张纸）", "导出 PDF"} {
		r, ok := tt.Find(label)
		if !ok || r.Y+r.H > h || r.X+r.W > w {
			t.Errorf("「%s」不在可见范围: %+v %v", label, r, ok)
		}
	}

	p.perPage = 0 // 每张 1 张 → 2 张纸
	waitPreview(t, tt, p)
	if p.cur.result.Sheets != 2 {
		t.Errorf("改版式后应为 2 张纸: %+v", p.cur.result)
	}
	if _, ok := tt.Find("第 1 / 2 张 · 2 页发票 · A4 横向"); !ok {
		t.Error("缺少翻页信息")
	}

	// 完成后可一键清空；加入新发票后提示收起
	p.done, p.status = true, "已发送到「测试打印机」：2 张纸 × 1 份"
	tt.Frame()
	tt.Frame()
	if dir := os.Getenv("WORK_TOOL_SHOT_DIR"); dir != "" {
		f, _ := os.Create(filepath.Join(dir, "inv-next.png"))
		png.Encode(f, tt.Image())
		f.Close()
	}
	for _, label := range []string{"清空，处理下一批", "导出 PDF"} {
		if r, ok := tt.Find(label); !ok || r.Y+r.H > h || r.X+r.W > w {
			t.Errorf("完成后「%s」不在可见范围: %+v %v", label, r, ok)
		}
	}
	if err := tt.Click("清空，处理下一批"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if len(p.items) != 0 || p.done || p.status != "" || p.cur != nil {
		t.Errorf("清空后仍有残留: %d 份 %v %q", len(p.items), p.done, p.status)
	}
	p.items, p.done = []*item{{id: 99, path: "旧.pdf", pdf: true}}, true
	p.addFiles([]string{photo})
	if p.done {
		t.Error("加入新发票后不应再提示下一批")
	}
}
