package app

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/chrome"
)

// macOS 上：不画自己的关闭按钮，标题避开左上角的红黄绿按钮；全屏时按钮隐藏，标题回到原位。
func TestMacTitleBar(t *testing.T) {
	defer chrome.SetMac(true)()
	appearance.Headless()
	sw := &settingsWindow{app: &App{}}
	sw.syncFromApp()
	tt := ui.NewTester(sw.view, 480, 900)
	tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 68, Bottom: 27})
	tt.Frame()
	r, ok := tt.Find("设置")
	if !ok || r.X < 68 {
		t.Errorf("标题应在红黄绿按钮右侧: %+v %v", r, ok)
	}
	for _, s := range []string{"半透明", "关闭主窗口后继续在后台运行（点程序坞图标可再打开）"} {
		if _, ok := tt.Find(s); !ok {
			t.Errorf("缺少「%s」", s)
		}
	}
	if _, ok := tt.Find("云母"); ok {
		t.Error("macOS 上不应出现云母")
	}
	tt.SetTitleBar(ui.TitleBar{})
	tt.Frame()
	if r, _ := tt.Find("设置"); r.X > 20 {
		t.Errorf("全屏时标题应回到左侧: %+v", r)
	}
}

// 菜单栏图标是模板图：只有透明度，四角的方块可见，右下角空心。
func TestTemplateIcon(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(templateIcon()))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		x, y int
		want bool
	}{{15, 15, true}, {39, 15, true}, {15, 39, true}, {39, 39, false}, {31, 39, true}, {27, 27, false}, {1, 1, false}} {
		r, g, b, a := img.At(p.x, p.y).RGBA()
		if r|g|b != 0 || (a > 0x8000) != p.want {
			t.Errorf("(%d,%d) = %d %d %d %d", p.x, p.y, r, g, b, a)
		}
	}
}

// 给 Agent 的文件不能写进应用包：放用户目录，并有指向程序的 work_tool.exe 链接。
func TestMacAgentDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AppData", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	exe := filepath.Join(home, "App")
	if err := os.WriteFile(exe, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := macAgentDir(exe)
	if err != nil || !strings.HasPrefix(dir, home) || filepath.Base(dir) != "work_tool" {
		t.Fatalf("目录 = %s %v", dir, err)
	}
	want, _ := filepath.EvalSymlinks(exe)
	got, err := os.Readlink(filepath.Join(dir, "work_tool.exe"))
	if err != nil {
		t.Skip("系统不允许建立链接：", err) // Windows 需要特殊权限
	}
	if got != want {
		t.Errorf("链接 = %s，期望 %s", got, want)
	}
}

func TestDefaultBallPosition(t *testing.T) {
	wa := mygo.Rectangle{X: 0, Y: 30, Width: 1600, Height: 900}
	defer chrome.SetMac(false)()
	if _, y := defaultBallPosition(wa); y != 330 {
		t.Errorf("Windows y = %d", y)
	}
	chrome.SetMac(true)
	if _, y := defaultBallPosition(wa); y != 705 {
		t.Errorf("macOS y = %d", y)
	}
}
