package img2pdf

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/clipimg"
)

// TestPasteShortcut Ctrl+V 把剪贴板图片加入列表；重复粘贴不重复加入并提示；
// 剪贴板没有图片时在状态栏说明原因。
func TestPasteShortcut(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	for _, n := range []string{"剪贴板图片-1.png", "复制的.png"} {
		path := filepath.Join(dir, n)
		f, _ := os.Create(path)
		png.Encode(f, image.NewRGBA(image.Rect(0, 0, 40, 30)))
		f.Close()
		paths = append(paths, path)
	}

	var src func() ([]string, error)
	pasteSource = func() ([]string, error) { return src() }
	defer func() { pasteSource = clipimg.Paste }()

	p := newPage()
	tt := ui.NewTester(p.View, 880, 620)

	src = func() ([]string, error) { return paths, nil }
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if len(p.items) != 2 {
		t.Fatalf("粘贴后应有 2 张，实际 %d", len(p.items))
	}

	tt.Key(ui.Cmd, ui.KeyV) // 同样的图片再粘贴一次
	tt.Frame()
	if len(p.items) != 2 || !strings.Contains(p.status, "没有新的图片") {
		t.Fatalf("重复粘贴: %d 张，状态 %q", len(p.items), p.status)
	}

	src = func() ([]string, error) { return nil, clipimg.ErrEmpty }
	if err := tt.Click("粘贴"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.status != clipimg.ErrEmpty.Error() {
		t.Fatalf("空剪贴板状态 = %q", p.status)
	}

	// 导出完成后可一键开始下一批
	p.exported, p.status = true, "已导出：图片.pdf"
	tt.Frame()
	tt.Frame()
	if dir := os.Getenv("WORK_TOOL_SHOT_DIR"); dir != "" {
		f, _ := os.Create(filepath.Join(dir, "img-next.png"))
		png.Encode(f, tt.Image())
		f.Close()
	}
	if err := tt.Click("清空，处理下一批"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(p.items) != 0 || p.exported || p.status != "" {
		t.Fatalf("清空后仍有残留: %d 张 %v %q", len(p.items), p.exported, p.status)
	}
}
