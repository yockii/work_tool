package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"github.com/yockii/work_tool/internal/chrome"
)

// SetupLanguage 声明界面语言：macOS 的菜单（文件、编辑、窗口…）由框架提供文字，
// 不声明时是英文。启动前调用。系统对话框的语言另由 mygo.json 的 macos.infoPlist 声明。
func SetupLanguage() {
	if chrome.Mac() {
		mygo.App.SetLanguages("zh-Hans")
	}
}

// macAgentDir 返回并建好 ~/Library/Application Support/work_tool。
// 工具说明里写的命令行是同目录的 work_tool.exe，所以在这里放一个指向应用程序的链接；
// 应用被移动后，下次启动会更新链接。
func macAgentDir(exe string) (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "work_tool")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil { // 经链接启动时取真正的程序
		exe = real
	}
	link := filepath.Join(dir, "work_tool.exe")
	if cur, err := os.Readlink(link); err != nil || cur != exe {
		_ = os.Remove(link)
		_ = os.Symlink(exe, link)
	}
	return dir, nil
}

// defaultBallPosition 是悬浮球的默认位置：工作区右侧约 1/3 高处；
// macOS 的桌面图标从右上角往下排，改放右侧 3/4 高处，免得挡住。
func defaultBallPosition(wa mygo.Rectangle) (x, y int) {
	y = wa.Y + wa.Height/3
	if chrome.Mac() {
		y = wa.Y + wa.Height*3/4
	}
	return wa.X + wa.Width - ballWindowSize - 24, y
}

// trayIcon 返回托盘图标：macOS 菜单栏用单色模板图标（系统按深浅色自动着色），
// 其它系统用彩色应用图标。
func (a *App) trayIcon() (icon []byte, template bool) {
	if chrome.Mac() {
		return templateIcon(), true
	}
	return a.icon, false
}

// templateIcon 画出应用图标的单色轮廓：四个圆角方块，右下角空心以保留辨识度。
// 菜单栏图标高 18 点，按 3 倍画，在高分屏上也清晰。
func templateIcon() []byte {
	const n, margin, cell, radius, stroke = 54, 5, 20, 5, 4
	const far = n - margin - cell
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	inside := func(x, y, x0, y0, size, r float64) bool { // 圆角方块
		x, y = x-x0, y-y0
		if x < 0 || y < 0 || x > size || y > size {
			return false
		}
		dx, dy := max(r-x, x-(size-r), 0), max(r-y, y-(size-r), 0)
		return dx*dx+dy*dy <= r*r
	}
	const sub = 4 // 每个像素 4×4 采样抗锯齿
	for py := range n {
		for px := range n {
			hits := 0
			for i := range sub * sub {
				x := float64(px) + (float64(i%sub)+0.5)/sub
				y := float64(py) + (float64(i/sub)+0.5)/sub
				hollow := inside(x, y, far+stroke, far+stroke, cell-2*stroke, radius-stroke+1)
				if inside(x, y, margin, margin, cell, radius) || inside(x, y, far, margin, cell, radius) ||
					inside(x, y, margin, far, cell, radius) || inside(x, y, far, far, cell, radius) && !hollow {
					hits++
				}
			}
			img.SetNRGBA(px, py, color.NRGBA{A: uint8(hits * 255 / (sub * sub))})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// handleDock 在点击程序坞图标时恢复主窗口（macOS）：主窗口关闭后只是隐藏，
// 不处理的话点程序坞没有反应。系统给的「有没有可见窗口」会把悬浮球也算上，所以自己判断。
func (a *App) handleDock() {
	if !chrome.Mac() {
		return
	}
	mygo.App.OnActivate(func(bool) {
		if !a.anyWindowVisible() {
			a.showLauncher()
		}
	})
}

// anyWindowVisible 报告主窗口、设置或任一工具窗口是否可见（悬浮球不算）。
func (a *App) anyWindowVisible() bool {
	wins := []*mygo.Window{a.launcher}
	if a.settingsWin != nil {
		wins = append(wins, a.settingsWin.win)
	}
	for _, tw := range a.tools {
		wins = append(wins, tw.win)
	}
	for _, w := range wins {
		if w != nil && w.IsVisible() {
			return true
		}
	}
	return false
}
