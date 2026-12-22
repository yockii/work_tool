package qrcode

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/clipimg"
)

// TestPasteReadShortcut Ctrl+V 粘贴剪贴板图片即读取：在生成页按也会切到读取页；
// 剪贴板没有图片时，生成页不打扰，读取页提示原因；焦点在输入框时不拦截。
func TestPasteReadShortcut(t *testing.T) {
	const want = "粘贴读取 https://example.com"
	data, err := Generate(want, 300, 1, 4)
	if err != nil {
		t.Fatal(err)
	}
	qr := filepath.Join(t.TempDir(), "剪贴板图片-x.png")
	os.WriteFile(qr, data, 0o644)

	calls := 0
	var src func() ([]string, error)
	pasteSource = func() ([]string, error) { calls++; return src() }
	defer func() { pasteSource = clipimg.Paste }()

	p := newPage() // 默认在生成页
	tt := ui.NewTester(p.View, 880, 580)

	// 剪贴板为空：生成页不提示错误、不切页
	src = func() ([]string, error) { return nil, clipimg.ErrEmpty }
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if calls != 1 || p.tab != 0 || p.readErr != "" {
		t.Fatalf("空剪贴板在生成页: calls=%d tab=%d err=%q", calls, p.tab, p.readErr)
	}

	// 有图片：切到读取页并读出内容
	src = func() ([]string, error) { return []string{qr}, nil }
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if p.tab != 1 || p.readRes != want {
		t.Fatalf("粘贴读取: tab=%d res=%q err=%q", p.tab, p.readRes, p.readErr)
	}

	// 读取页 + 空剪贴板：提示原因并清掉旧结果
	src = func() ([]string, error) { return nil, clipimg.ErrEmpty }
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if p.readErr == "" || p.readRes != "" {
		t.Fatalf("读取页空剪贴板: res=%q err=%q", p.readRes, p.readErr)
	}

	// 焦点在生成页输入框：Ctrl+V 留给输入框，不读剪贴板图片
	p.tab = 0
	tt.Frame()
	r, ok := tt.Find("二维码内容") // 输入框紧跟在标签下方
	if !ok {
		t.Fatal("找不到生成页输入框的标签")
	}
	tt.ClickAt(r.X+100, r.Y+r.H+12+14)
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("点击后输入框没有获得焦点")
	}
	before := calls
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if calls != before {
		t.Fatal("输入框聚焦时 Ctrl+V 被拦截去读剪贴板图片")
	}
}
