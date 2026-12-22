package qrcode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestReadTabAcceptsDroppedImage 读取页整页接收拖入的图片并读出二维码；
// 拖入读不出的文件时报错，并清掉上一次的结果。
func TestReadTabAcceptsDroppedImage(t *testing.T) {
	dir := t.TempDir()
	const want = "https://example.com/拖入读取"
	data, err := Generate(want, 400, 1, 4)
	if err != nil {
		t.Fatal(err)
	}
	qr := filepath.Join(dir, "qr.png")
	if err := os.WriteFile(qr, data, 0o644); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(bad, []byte("不是图片"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := newPage()
	p.tab = 1
	tt := ui.NewTester(p.View, 880, 580)

	if !tt.DragFiles(440, 400) {
		t.Fatal("读取页不接收拖入的文件")
	}
	if !tt.DropFiles(440, 400, qr) {
		t.Fatal("放下的文件没有被接收")
	}
	tt.Frame() // 读取排在下一帧构建前执行
	if p.readRes != want || p.readErr != "" {
		t.Fatalf("读取结果 = %q，错误 = %q", p.readRes, p.readErr)
	}
	if !strings.Contains(p.readName, "qr.png") {
		t.Fatalf("未显示读取的文件名：%q", p.readName)
	}

	tt.DropFiles(440, 400, bad)
	tt.Frame()
	if p.readErr == "" || p.readRes != "" {
		t.Fatalf("读不出时应报错并清掉旧结果：结果 %q，错误 %q", p.readRes, p.readErr)
	}
}
